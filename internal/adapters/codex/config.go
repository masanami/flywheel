package codex

import (
	"context"
	"encoding/json"
	"fmt"
)

// WorkspaceDefaults contains only the model and effort fields needed to restore
// the user's configured defaults. No credentials or other config are returned.
type WorkspaceDefaults struct {
	Model  string `json:"model"`
	Effort string `json:"model_reasoning_effort"`
}

// ReadWorkspaceDefaults reads effective defaults without modifying configuration.
func (c *Client) ReadWorkspaceDefaults(ctx context.Context, cwd string) (WorkspaceDefaults, error) {
	var out struct {
		Config WorkspaceDefaults `json:"config"`
	}
	err := c.Call(ctx, "config/read", map[string]any{"cwd": cwd, "includeLayers": false}, &out)
	return out.Config, err
}

// restrictReadOnlyTools disables external write-capable integrations in
// judgment threads. This is an in-memory override, not an edit to config.toml.
func (c *Client) restrictReadOnlyTools(ctx context.Context, params map[string]any) error {
	var out struct {
		Config struct {
			MCPServers map[string]json.RawMessage `json:"mcp_servers"`
		} `json:"config"`
	}
	if err := c.Call(ctx, "config/read", map[string]any{"cwd": params["cwd"], "includeLayers": false}, &out); err != nil {
		return fmt.Errorf("codex: cannot determine configured tools for read-only judgment: %w", err)
	}
	servers := map[string]any{}
	for name := range out.Config.MCPServers {
		servers[name] = map[string]bool{"enabled": false}
	}
	params["config"] = map[string]any{
		"mcp_servers": servers,
		"features":    map[string]bool{"apps": false, "multi_agent": false},
		"web_search":  "disabled",
	}
	return nil
}
