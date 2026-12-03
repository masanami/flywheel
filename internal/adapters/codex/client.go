// Package codex connects to the Codex App Server over its stdio JSON-RPC
// transport. It does not own workflow state, approvals, or the store.
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Message is a JSON-RPC request, notification, or response.
type Message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

// RPCError describes an error returned by the App Server.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("codex RPC %d: %s", e.Code, e.Message) }

// Client has one reader. Calls may be issued concurrently, while Events
// delivers requests and notifications in wire order.
type Client struct {
	cmd       *exec.Cmd
	in        io.WriteCloser
	events    chan Message
	done      chan struct{}
	stop      chan struct{}
	mu        sync.Mutex
	writeMu   sync.Mutex
	next      uint64
	pending   map[string]chan Message
	readErr   error
	closeOnce sync.Once
	// fence は、Run が最初に確かめるフック（StartFenced が起動したときだけ）。
	fence *fenceCheck
}

// Start starts a process with the user's Codex configuration. The caller
// chooses the cwd and optional environment (nil means inherit). No approval
// or sandbox override is passed at process startup.
func Start(bin, dir string, env []string, stderr io.Writer) (*Client, error) {
	return start(bin, dir, env, stderr)
}

// start は Start に、app-server の起動の引数（`-c key=value` など）を足したもの。
func start(bin, dir string, env []string, stderr io.Writer, extra ...string) (*Client, error) {
	cmd := exec.Command(bin, append([]string{"app-server", "--listen", "stdio://"}, extra...)...)
	cmd.Dir, cmd.Env, cmd.Stderr = dir, env, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, err
	}
	c := &Client{cmd: cmd, in: in, events: make(chan Message, 256), done: make(chan struct{}), stop: make(chan struct{}), pending: make(map[string]chan Message)}
	go c.read(out)
	return c, nil
}

func (c *Client) read(out io.Reader) {
	s := bufio.NewScanner(out)
	s.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var err error
loop:
	for s.Scan() {
		var m Message
		if e := json.Unmarshal(s.Bytes(), &m); e != nil {
			err = fmt.Errorf("invalid codex JSON: %w", e)
			break
		}
		if m.Method == "" && len(m.ID) > 0 {
			c.mu.Lock()
			ch := c.pending[string(m.ID)]
			delete(c.pending, string(m.ID))
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		select {
		case c.events <- m:
		case <-c.stop:
			break loop
		}
	}
	if err == nil {
		err = s.Err()
	}
	if err != nil {
		c.kill()
	}
	waitErr := c.cmd.Wait()
	if err == nil {
		err = waitErr
	}
	if err == nil {
		err = io.EOF
	}
	c.mu.Lock()
	c.readErr = err
	c.mu.Unlock()
	close(c.events)
	close(c.done)
}

func (c *Client) write(value any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if p, ok := c.in.(interface{ SetWriteDeadline(time.Time) error }); ok {
		_ = p.SetWriteDeadline(time.Now().Add(10 * time.Second))
		defer func() { _ = p.SetWriteDeadline(time.Time{}) }()
	}
	return json.NewEncoder(c.in).Encode(value)
}

// Call sends a request and waits for the response matching its ID.
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.next++
	id := c.next
	key := fmt.Sprint(id)
	ch := make(chan Message, 1)
	c.pending[key] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, key); c.mu.Unlock() }()
	if err := c.write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return m.Error
		}
		if out != nil {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		// A response may have arrived immediately before process exit.
		select {
		case m := <-ch:
			if m.Error != nil {
				return m.Error
			}
			if out != nil {
				return json.Unmarshal(m.Result, out)
			}
			return nil
		default:
			return c.Err()
		}
	}
}

// Initialize completes the App Server protocol handshake.
func (c *Client) Initialize(ctx context.Context) error {
	err := c.Call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "flywheel", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}, nil)
	if err != nil {
		return err
	}
	return c.write(map[string]string{"method": "initialized"})
}

// Answer replies to a server-initiated request with a result.
func (c *Client) Answer(id json.RawMessage, result any) error {
	if len(id) == 0 {
		return errors.New("codex: missing request id")
	}
	return c.write(map[string]any{"id": id, "result": result})
}

// Reject replies to an unsupported server request without granting permission.
func (c *Client) Reject(id json.RawMessage) error {
	if len(id) == 0 {
		return errors.New("codex: missing request id")
	}
	return c.write(map[string]any{"id": id, "error": RPCError{Code: -32601, Message: "Request not supported by Flywheel"}})
}

// Events delivers requests and notifications until the connection ends.
func (c *Client) Events() <-chan Message { return c.events }

// Done closes after the process and reader end.
func (c *Client) Done() <-chan struct{} { return c.done }

// PID is the app-server process group leader.
func (c *Client) PID() int { return c.cmd.Process.Pid }

// Err returns the terminal connection error.
func (c *Client) Err() error { c.mu.Lock(); defer c.mu.Unlock(); return c.readErr }

func (c *Client) kill() {
	if c.cmd.Process != nil {
		_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
	}
}

// Close stops the process group and waits for the sole reader to exit.
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		close(c.stop)
		_ = c.in.Close()
		// Let the provider persist the completed turn on EOF when possible.
		select {
		case <-c.done:
		case <-time.After(time.Second):
			c.kill()
		}
	})
	<-c.done
}

// ReadOnlyThreadParams restricts a judgment to a read-only sandbox and refuses permission escalation.
func ReadOnlyThreadParams(dir string) map[string]any {
	return map[string]any{"cwd": dir, "sandbox": "read-only", "approvalPolicy": "never"}
}
