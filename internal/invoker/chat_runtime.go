package invoker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// ChatRuntimeInfo uses a separate non-persistent CLI invocation, never the live conversation.
func (l *Launcher) ChatRuntimeInfo(ctx context.Context, workDir string) (core.ChatRuntimeInfo, error) {
	decl, err := core.LoadAgentDeclaration(workDir)
	if err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	return l.ChatRuntimeInfoForEngine(ctx, workDir, decl.Engine())
}

// ChatRuntimeInfoForEngine reports the active conversation provider catalog and quota.
func (l *Launcher) ChatRuntimeInfoForEngine(ctx context.Context, workDir, engine string) (core.ChatRuntimeInfo, error) {
	if engine == "codex" {
		return l.codexRuntimeInfo(ctx, workDir)
	}
	path, err := l.look("claude")
	if err != nil {
		return core.ChatRuntimeInfo{}, core.ErrChatEngineNotFound
	}
	id, err := controlID()
	if err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	init, err := hostControlLine(id, map[string]any{"subtype": "initialize"})
	if err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	usage, err := jsonLine(map[string]any{
		"type": "user", "session_id": "", "parent_tool_use_id": nil,
		"message": map[string]any{"role": "user", "content": "/usage"},
	})
	if err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--safe-mode", "--no-session-persistence", "--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`)
	cmd.Dir = workDir
	cmd.Env = chatEnv(os.Environ(), nil)
	cmd.WaitDelay = waitDelayAfterCancel
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	defer func() { _ = stdin.Close() }()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	if err := cmd.Start(); err != nil {
		return core.ChatRuntimeInfo{}, err
	}
	// Wait for the matching initialize response. An old CLI without the built-in
	// /usage command must not receive it as ordinary inference input.
	if _, err := stdin.Write(init); err != nil {
		cancel()
		_ = cmd.Wait()
		return core.ChatRuntimeInfo{}, err
	}
	var out limitedBuffer
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	initialized := false
	for scanner.Scan() {
		line := scanner.Bytes()
		_, _ = out.Write(line)
		_, _ = out.Write([]byte{'\n'})
		if !initialized {
			var m struct {
				Type     string          `json:"type"`
				Response controlResponse `json:"response"`
			}
			if json.Unmarshal(line, &m) == nil && m.Type == "control_response" && m.Response.RequestID == id {
				initialized = true
				if m.Response.Subtype == "success" && hasBuiltinUsage(m.Response.Response) {
					_, _ = stdin.Write(usage)
				}
				_ = stdin.Close()
			}
		}
	}
	if scanner.Err() != nil {
		cancel()
	}
	err = cmd.Wait()
	info, parseErr := parseChatRuntimeInfo(out.buf.Bytes(), id, time.Now())
	if parseErr == nil {
		return info, nil // the catalog can be available even when /usage is not
	}
	if err != nil {
		return core.ChatRuntimeInfo{}, fmt.Errorf("invoker: chat runtime information unavailable: %w", err)
	}
	return core.ChatRuntimeInfo{}, parseErr
}

func hasBuiltinUsage(raw json.RawMessage) bool {
	var data struct {
		Commands []struct {
			Name    string `json:"name"`
			Builtin bool   `json:"builtin"`
		} `json:"commands"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return false
	}
	for _, c := range data.Commands {
		if c.Name == "usage" && c.Builtin {
			return true
		}
	}
	return false
}

type runtimeUsageReport struct {
	RateLimits *struct {
		Limits []struct {
			Kind     string   `json:"kind"`
			Percent  *float64 `json:"percent"`
			ResetsAt string   `json:"resets_at"`
		} `json:"limits"`
	} `json:"rate_limits"`
}

func parseChatRuntimeInfo(raw []byte, id string, now time.Time) (core.ChatRuntimeInfo, error) {
	info := core.ChatRuntimeInfo{Models: []core.ChatModel{}, RateLimits: []core.ChatRateLimit{}, MeasuredAt: now}
	initialized := false
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		var msg struct {
			Type        string              `json:"type"`
			Response    controlResponse     `json:"response"`
			UsageReport *runtimeUsageReport `json:"usage_report"`
			Message     struct {
				UsageReport *runtimeUsageReport `json:"usage_report"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		if msg.Type == "control_response" && msg.Response.RequestID == id && msg.Response.Subtype == "success" {
			var data struct {
				Models []struct {
					Value   string   `json:"value"`
					Name    string   `json:"displayName"`
					Efforts []string `json:"supportedEffortLevels"`
				} `json:"models"`
			}
			if json.Unmarshal(msg.Response.Response, &data) != nil {
				continue
			}
			initialized = true
			for _, m := range data.Models {
				if m.Value == "" || m.Name == "" {
					continue
				}
				efforts := append([]string{}, m.Efforts...)
				info.Models = append(info.Models, core.ChatModel{Value: m.Value, Name: m.Name, Efforts: efforts})
			}
		}
		if msg.Type != "assistant" {
			continue
		}
		report := msg.UsageReport
		if report == nil {
			report = msg.Message.UsageReport
		}
		if report == nil || report.RateLimits == nil {
			continue
		}
		info.RateLimits = info.RateLimits[:0]
		for _, limit := range report.RateLimits.Limits {
			if (limit.Kind != "session" && limit.Kind != "weekly_all") || limit.Percent == nil || *limit.Percent < 0 || *limit.Percent > 100 {
				continue
			}
			reset, err := time.Parse(time.RFC3339Nano, limit.ResetsAt)
			if err != nil {
				reset = time.Time{}
			}
			info.RateLimits = append(info.RateLimits, core.ChatRateLimit{Kind: limit.Kind, UsedPercent: *limit.Percent, ResetsAt: reset, MeasuredAt: now})
		}
	}
	if !initialized {
		return core.ChatRuntimeInfo{}, errors.New("invoker: chat model catalog unavailable")
	}
	return info, nil
}

var _ core.ChatRuntimeProvider = (*Launcher)(nil)
