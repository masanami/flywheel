package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/server"
)

const updateControlSocket = "update.sock"
const updateRestartEnv = "FLYWHEEL_UPDATE_RESTART"
const updateServerLockEnv = "FLYWHEEL_UPDATE_SERVER_LOCK_FD"
const updateAckEnv = "FLYWHEEL_UPDATE_ACK_FD"
const updateFleetEnv = "FLYWHEEL_UPDATE_FLEET_FD"

type updateControlResponse struct {
	State   string `json:"state"`
	Commit  string `json:"commit,omitempty"`
	Message string `json:"message,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Port    int    `json:"port,omitempty"`
}

// The socket lives in the account-private installation directory. Only the
// managed server opens it, protected by the stable server lease. The updater
// never identifies or kills arbitrary OS processes.
type managedUpdateControl struct {
	ln       *net.UnixListener
	lease    *core.InstallationLease
	requests chan net.Conn
	done     chan struct{}
	once     sync.Once
}

func listenManagedUpdateControl(m *core.ManagedInstallation, inheritedFD int) (*managedUpdateControl, error) {
	var lease *core.InstallationLease
	var err error
	if inheritedFD >= 3 {
		lease, err = m.AdoptServerControlLease(inheritedFD)
	} else {
		lease, err = m.AcquireServerControlLease()
	}
	if err != nil {
		return nil, err
	}
	path := filepath.Join(m.StateDir, updateControlSocket)
	fail := func(err error) (*managedUpdateControl, error) {
		_ = lease.Close()
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fail(fmt.Errorf("update control path is not a socket"))
		}
		if err := os.Remove(path); err != nil {
			return fail(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return fail(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return fail(err)
	}
	c := &managedUpdateControl{ln: ln, lease: lease, requests: make(chan net.Conn), done: make(chan struct{})}
	return c, nil
}

func (c *managedUpdateControl) accept(commit string, port int) {
	for {
		conn, err := c.ln.Accept()
		if err != nil {
			return
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		// A bounded line keeps the private protocol limited to ping/pause.
		command, err := bufio.NewReaderSize(conn, 32).ReadSlice('\n')
		if err != nil {
			_ = conn.Close()
			continue
		}
		switch string(command) {
		case "ping\n":
			_ = json.NewEncoder(conn).Encode(updateControlResponse{State: "running", Commit: commit, PID: os.Getpid(), Port: port})
			_ = conn.Close()
		case "pause\n":
			select {
			case c.requests <- conn:
			case <-c.done:
				_ = conn.Close()
				return
			}
		default:
			_ = conn.Close()
		}
	}
}

func (c *managedUpdateControl) stopAccepting() {
	c.once.Do(func() {
		close(c.done)
		_ = c.ln.Close()
	})
}

func (c *managedUpdateControl) close() {
	if c == nil {
		return
	}
	c.stopAccepting()
	_ = c.lease.Close()
}

// handleManagedUpdatePause checks every registered store and excludes new
// HTTP work before stopping the idle server. It then exits the old image
// only after the updater releases its locks, retaining the original args,
// environment, foreground process, and listening port.
func handleManagedUpdatePause(a Args, srv *server.Server, c *managedUpdateControl, conn net.Conn, serveErr <-chan error, port int, served []core.FleetWorkspace) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var fleetFile *os.File
	err := srv.QuiesceForUpdate(ctx, func() error {
		ws, err := a.Installation.UpdateWorkspaces("")
		if err != nil {
			return err
		}
		schema, err := core.LatestSchemaVersion()
		if err != nil {
			return err
		}
		if err := core.CheckUpdateWorkspaces(ctx, append(ws, served...), schema); err != nil {
			return err
		}
		frozen, err := core.FreezeUpdateFleet(served)
		if err != nil {
			return err
		}
		for _, ws := range frozen {
			if err := a.Installation.RegisterServedWorkspace(ws.Workspace.Path); err != nil {
				return err
			}
		}
		fleetFile, err = createUpdateFleetFile(a.Installation.StateDir, frozen)
		return err
	})
	if err != nil {
		if fleetFile != nil {
			_ = fleetFile.Close()
		}
		_ = json.NewEncoder(conn).Encode(updateControlResponse{State: "busy", Message: err.Error()})
		_ = conn.Close()
		return false, nil
	}
	defer func() { _ = fleetFile.Close() }()
	// The peer's EOF detects a lost updater. Do not stop a healthy long
	// migration merely because its database takes longer than a timer.
	_ = conn.SetDeadline(time.Time{})
	actualPort := srv.Addr().(*net.TCPAddr).Port
	shutdownErr := srv.Shutdown()
	<-serveErr
	c.stopAccepting()
	// Retain server.lock across the entire pause and exec handoff.
	_ = a.InstallationLease.Close()
	if shutdownErr == nil {
		_ = json.NewEncoder(conn).Encode(updateControlResponse{State: "ready", PID: os.Getpid(), Port: actualPort})
	} else {
		_ = json.NewEncoder(conn).Encode(updateControlResponse{State: "error", Message: shutdownErr.Error(), PID: os.Getpid(), Port: actualPort})
	}
	// A live updater sends restart after releasing installation.lock. If
	// it died, EOF also triggers restart after its intent lock is released.
	command, readErr := bufio.NewReaderSize(conn, 32).ReadSlice('\n')
	requested := readErr == nil && string(command) == "restart\n"
	var ack *os.File
	if requested {
		if uc, ok := conn.(*net.UnixConn); ok {
			ack, _ = uc.File()
		}
		if ack != nil {
			if err := preserveUpdateFD(ack.Fd()); err != nil {
				_ = ack.Close()
				ack = nil
			}
		}
	}
	_ = conn.Close()
	if !requested {
		if err := a.Installation.WaitUpdateIntent(context.Background()); err != nil {
			return true, err
		}
	}
	fd, err := c.lease.ServerHandoffFD()
	if err != nil {
		if ack != nil {
			_ = ack.Close()
		}
		return true, err
	}
	args := append([]string{a.Installation.Executable}, os.Args[1:]...)
	if port == 0 {
		// Keep the actual OS-selected port on restart.
		args = append(args, "--port", fmt.Sprint(actualPort))
	}
	if err := preserveUpdateFD(fleetFile.Fd()); err != nil {
		if ack != nil {
			_ = ack.Close()
		}
		return true, err
	}
	env := append(os.Environ(), updateRestartEnv+"=1", updateServerLockEnv+"="+strconv.Itoa(fd),
		updateFleetEnv+"="+strconv.Itoa(int(fleetFile.Fd())))
	if ack != nil {
		defer func() { _ = ack.Close() }()
		env = append(env, updateAckEnv+"="+strconv.Itoa(int(ack.Fd())))
	}
	return true, syscall.Exec(a.Installation.Executable, args, env)

}

type pausedManagedServer struct {
	conn      net.Conn
	pid, port int
}

func requestManagedPause(m *core.ManagedInstallation) (*pausedManagedServer, error) {
	conn, err := net.DialTimeout("unix", filepath.Join(m.StateDir, updateControlSocket), 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("%w: no managed server available", core.ErrUpdateInUse)
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := fmt.Fprintln(conn, "pause"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	var resp updateControlResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if resp.State == "error" {
		_ = conn.SetDeadline(time.Time{})
		return &pausedManagedServer{conn: conn, pid: resp.PID, port: resp.Port}, fmt.Errorf("server shutdown: %s", resp.Message)
	}
	if resp.State != "ready" {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: %s", core.ErrUpdateInUse, resp.Message)
	}
	_ = conn.SetDeadline(time.Time{})
	return &pausedManagedServer{conn: conn, pid: resp.PID, port: resp.Port}, nil
}

// restartManagedServer waits on the inherited connection for the exact
// original server process to report readiness after its actual migrations.
func restartManagedServer(paused *pausedManagedServer, commit string) error {
	defer func() { _ = paused.conn.Close() }()
	if _, err := fmt.Fprintln(paused.conn, "restart"); err != nil {
		return fmt.Errorf("request web server restart: %w", err)
	}
	var resp updateControlResponse
	if err := json.NewDecoder(paused.conn).Decode(&resp); err != nil {
		return fmt.Errorf("web server restart could not be confirmed: %w", err)
	}
	if resp.State != "running" || resp.Commit != commit || resp.PID != paused.pid || resp.Port != paused.port {
		return fmt.Errorf("web server restart could not be confirmed: %s", resp.Message)
	}
	return nil
}

func preserveUpdateFD(fd uintptr) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_SETFD, 0); errno != 0 {
		return errno
	}
	return nil
}

// The frozen fleet rides in an unlinked temporary file descriptor; it does
// not need to fit in the environment or reread a mutable fleet declaration.
func createUpdateFleetFile(stateDir string, fleet []core.FrozenUpdateWorkspace) (*os.File, error) {
	f, err := os.CreateTemp(stateDir, ".restart-fleet-")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := json.NewEncoder(f).Encode(fleet); err != nil {
		_ = f.Close()
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

type updateHandoff struct {
	serverFD int
	ack      net.Conn
	fleet    []core.FrozenUpdateWorkspace
}

// takeUpdateHandoff adopts the acknowledgment and frozen fleet before
// startup. The server-lock FD is passed to the validated core adoption path.
func takeUpdateHandoff() (updateHandoff, error) {
	h := updateHandoff{serverFD: -1}
	if os.Getenv(updateRestartEnv) != "1" {
		return h, nil
	}
	rawLock, rawAck, rawFleet := os.Getenv(updateServerLockEnv), os.Getenv(updateAckEnv), os.Getenv(updateFleetEnv)
	_ = os.Unsetenv(updateRestartEnv)
	_ = os.Unsetenv(updateServerLockEnv)
	_ = os.Unsetenv(updateAckEnv)
	_ = os.Unsetenv(updateFleetEnv)
	fd, err := strconv.Atoi(rawLock)
	if err != nil || fd < 3 {
		return h, fmt.Errorf("invalid update server handoff")
	}
	h.serverFD = fd
	fleetFD, err := strconv.Atoi(rawFleet)
	if err != nil || fleetFD < 3 || fleetFD == fd {
		return h, fmt.Errorf("invalid update fleet handoff")
	}
	fleetFile := os.NewFile(uintptr(fleetFD), "update-fleet")
	if fleetFile == nil {
		return h, fmt.Errorf("invalid update fleet handoff")
	}
	syscall.CloseOnExec(fleetFD)
	err = json.NewDecoder(fleetFile).Decode(&h.fleet)
	_ = fleetFile.Close()
	if err != nil {
		return h, err
	}
	if rawAck == "" {
		return h, nil
	}
	ackFD, err := strconv.Atoi(rawAck)
	if err != nil || ackFD < 3 || ackFD == fd || ackFD == fleetFD {
		return h, fmt.Errorf("invalid update acknowledgment handoff")
	}
	f := os.NewFile(uintptr(ackFD), "update-ack")
	if f == nil {
		return h, fmt.Errorf("invalid update acknowledgment handoff")
	}
	defer func() { _ = f.Close() }()
	syscall.CloseOnExec(ackFD)
	h.ack, err = net.FileConn(f)
	return h, err
}

func applyManagedUpdate(ctx context.Context, a Args, client core.ReleaseDownloader, release core.ReleaseInfo, current core.VersionInfo) (record *core.InstalledUpdate, restarted bool, err error) {
	prepared, err := core.PrepareInstalledUpdate(ctx, client, release, a.Installation.Executable, current)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = prepared.Close() }()
	return underManagedUpdateLease(ctx, a, current, func(lease *core.InstallationLease, workspaces []core.FleetWorkspace) (*core.InstalledUpdate, error) {
		return lease.ApplyPreparedUpdate(ctx, prepared, workspaces)
	})
}

// migrateManagedOldStores is the same-build update: it migrates every store
// older than the running build under the same exclusion and restart as a
// release update. It returns a nil record when no store needed migrating.
func migrateManagedOldStores(ctx context.Context, a Args, current core.VersionInfo) (record *core.InstalledUpdate, restarted bool, err error) {
	return underManagedUpdateLease(ctx, a, current, func(lease *core.InstallationLease, workspaces []core.FleetWorkspace) (*core.InstalledUpdate, error) {
		return lease.MigrateOldStores(ctx, a.Installation.Executable, current, workspaces)
	})
}

// underManagedUpdateLease runs apply under the exclusive installation lease,
// pausing the managed Web server first and restarting it afterwards on the
// build the record names (the current build when no record is returned).
func underManagedUpdateLease(ctx context.Context, a Args, current core.VersionInfo, apply func(*core.InstallationLease, []core.FleetWorkspace) (*core.InstalledUpdate, error)) (record *core.InstalledUpdate, restarted bool, err error) {
	m := a.Installation
	// A read-only early refusal avoids even briefly gating other commands
	// when a recorded cycle, delegation, or chat is already in progress.
	// This is not an authorization to apply; the check is repeated after
	// quiescing the server, under the exclusive installation lease.
	known, err := m.UpdateWorkspaces(a.Values["workspace"])
	if err != nil {
		return nil, false, err
	}
	if err := core.CheckUpdateWorkspaces(ctx, known, current.SchemaVersion); err != nil {
		return nil, false, err
	}
	intent, err := m.AcquireUpdateIntent()
	if err != nil {
		return nil, false, err
	}
	var lease *core.InstallationLease
	var paused *pausedManagedServer
	defer func() {
		if lease != nil {
			_ = lease.Close()
		}
		defer func() { _ = intent.Close() }()
		if paused == nil {
			return
		}
		commit := current.Commit
		if record != nil {
			commit = record.TargetCommit
		}
		restartErr := restartManagedServer(paused, commit)
		restarted = restartErr == nil
		err = errors.Join(err, restartErr)
	}()
	lease, err = core.AcquireInstallationLease(m.StateDir, true)
	if errors.Is(err, core.ErrUpdateInUse) {
		paused, err = requestManagedPause(m)
		if err != nil {
			return nil, false, err
		}
		lease, err = core.AcquireInstallationLease(m.StateDir, true)
	}
	if err != nil {
		return nil, false, err
	}
	if paused == nil {
		// A previous updater may have died while its server was paused.
		// Do not mistake that handoff window for an offline installation.
		serverLease, err := m.AcquireServerControlLease()
		if err != nil {
			return nil, false, err
		}
		defer func() { _ = serverLease.Close() }()
	}
	if err := m.VerifyRunningBuild(); err != nil {
		return nil, false, err
	}
	workspaces, err := m.UpdateWorkspaces(a.Values["workspace"])
	if err != nil {
		return nil, false, err
	}
	record, err = apply(lease, workspaces)
	return record, false, err
}
