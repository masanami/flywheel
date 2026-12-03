package server

import (
	"context"
	"fmt"
	"net/http"

	"github.com/masanami/flywheel/internal/core"
)

// updateAdmission holds a shared gate for finite HTTP requests. SSE is read
// only and must remain interruptible by normal server shutdown.
func (s *Server) updateAdmission(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.updateGate.RLock()
		if s.updating {
			s.updateGate.RUnlock()
			writeError(w, http.StatusServiceUnavailable, CodeConflict, "Flywheel update is in progress")
			return
		}
		if r.URL.Path == "/api/v1/events" {
			s.updateGate.RUnlock()
		} else {
			defer s.updateGate.RUnlock()
		}
		next.ServeHTTP(w, r)
	})
}

// QuiesceForUpdate refuses maintenance while a request or chat reply is
// active. On success it leaves admission closed for Shutdown; on refusal the
// server continues serving normally.
func (s *Server) QuiesceForUpdate(ctx context.Context, check func() error) error {
	if !s.updateGate.TryLock() {
		return core.ErrUpdateInUse
	}
	defer s.updateGate.Unlock()
	if s.updating {
		return core.ErrUpdateInUse
	}
	if err := check(); err != nil {
		return err
	}
	if err := s.chat.stopIdleForUpdate(ctx); err != nil {
		return err
	}
	s.updating = true
	return nil
}

// stopIdleForUpdate checks every engine before stopping any of them, and
// waits for each idle engine to exit. The HTTP gate excludes new turns.
func (c *chatRunner) stopIdleForUpdate(ctx context.Context) error {
	c.mu.Lock()
	agents := make([]*chatAgent, 0, len(c.agents))
	for _, a := range c.agents {
		agents = append(agents, a)
	}
	c.mu.Unlock()
	for _, a := range agents {
		if _, id := a.replying(); id != 0 {
			return core.ErrUpdateWorkspaceActive
		}
	}
	for _, a := range agents {
		a.op.Lock()
		p := a.current()
		var err error
		if p != nil {
			err = c.stopProcess(ctx, a, p)
		}
		a.op.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// VerifyUpdateReady checks the served fleet after restarting the replacement.
// Unlike a normal startup, a managed update cannot report success while any
// served store fails to open or migrate.
func (s *Server) VerifyUpdateReady() error {
	for _, ws := range s.fleet.Statuses(context.Background()) {
		if ws.State != StateOK {
			return fmt.Errorf("workspace %s: %s: %w", ws.Name, ws.State, ws.Err)
		}
	}
	return nil
}
