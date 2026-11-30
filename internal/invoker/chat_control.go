package invoker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

const chatControlTimeout = 12 * time.Second

type controlResponse struct {
	Subtype   string          `json:"subtype"`
	RequestID string          `json:"request_id"`
	Response  json.RawMessage `json:"response"`
}

func controlID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	id := hex.EncodeToString(b[:])
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:], nil
}

func hostControlLine(id string, req map[string]any) ([]byte, error) {
	return jsonLine(map[string]any{"type": "control_request", "request_id": id, "request": req})
}

// receiveControl runs on the reader goroutine; it never waits for a sender.
func (c *conversation) receiveControl(resp controlResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch := c.controls[resp.RequestID]; ch != nil {
		delete(c.controls, resp.RequestID)
		ch <- resp
	}
}

func (c *conversation) requestControl(ctx context.Context, req map[string]any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, chatControlTimeout)
	defer cancel()
	id, err := controlID()
	if err != nil {
		return nil, err
	}
	line, err := hostControlLine(id, req)
	if err != nil {
		return nil, err
	}
	ch := make(chan controlResponse, 1)
	c.mu.Lock()
	c.controls[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.controls, id)
		c.mu.Unlock()
	}()
	if err := c.write(ctx, line); err != nil {
		return nil, err
	}
	select {
	case resp := <-ch:
		if resp.Subtype != "success" {
			return nil, errors.New("invoker: the chat engine rejected the settings")
		}
		return resp.Response, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("invoker: chat control: %w", ctx.Err())
	case <-c.exited:
		return nil, errChatProcessExited
	}
}

func (c *conversation) applySettings(ctx context.Context, next core.ChatSettings) error {
	settings := map[string]any{}
	value := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	if next.Model != c.settings.Model {
		settings["model"] = value(next.Model)
	}
	if next.Effort != c.settings.Effort {
		settings["effortLevel"] = value(next.Effort)
	}
	_, err := c.requestControl(ctx, map[string]any{"subtype": "apply_flag_settings", "settings": settings})
	return err
}

type chatInputUsage struct {
	Input         *int64 `json:"input_tokens"`
	CacheRead     int64  `json:"cache_read_input_tokens"`
	CacheCreation int64  `json:"cache_creation_input_tokens"`
}

func (u *chatInputUsage) inputTokens() (int64, bool) {
	if u == nil || u.Input == nil || *u.Input < 0 || u.CacheRead < 0 || u.CacheCreation < 0 ||
		u.CacheRead > math.MaxInt64-*u.Input || u.CacheCreation > math.MaxInt64-*u.Input-u.CacheRead {
		return 0, false
	}
	return *u.Input + u.CacheRead + u.CacheCreation, true
}
