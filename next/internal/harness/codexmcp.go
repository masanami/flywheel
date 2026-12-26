package harness

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const tomlKey = `([A-Za-z0-9_-]+|"[^"\\]+"|'[^']+')`

var (
	mcpHeader  = regexp.MustCompile(`^\[\s*mcp_servers\s*\.\s*` + tomlKey + `\s*(?:\.[^\]]*)?\]\s*(?:#.*)?$`)
	mcpTable   = regexp.MustCompile(`^\[\s*mcp_servers\s*\]\s*(?:#.*)?$`)
	mcpDotted  = regexp.MustCompile(`^mcp_servers\s*\.\s*` + tomlKey + `\s*(?:\.[^=]*)?=`)
	mcpNone    = regexp.MustCompile(`^mcp_servers\s*=\s*\{\s*\}\s*(?:#.*)?$`)
	mcpEntry   = regexp.MustCompile(`^` + tomlKey + `\s*(?:\.[^=]*)?=`)
	tomlHidden = regexp.MustCompile(`^(?:\[.*\\|"(?:[^"\\]|\\.)*\\(?:[^"\\]|\\.)*"\s*[.=])`) // キーに逃がした文字があり、名前を文字どおりに読めない
	tomlTable  = regexp.MustCompile(`^\[.*\]\s*(?:#.*)?$`)
)

// codexServers は、利用者の config.toml にある MCP サーバの名前を読む。
// 読み落としたサーバは動いてしまうので、分からない書き方が 1 つでもあれば complete を偽にする。
func codexServers(env []string, dir string) (names []string, complete bool) {
	home := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok && v != "" {
			home = v
			break
		} else if v, ok := strings.CutPrefix(kv, "HOME="); ok {
			home = filepath.Join(v, ".codex")
		}
	}
	if !filepath.IsAbs(home) {
		home = filepath.Join(dir, home) // Codex は作業場所から読む
	}
	b, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		return nil, errors.Is(err, fs.ErrNotExist)
	}
	complete = true
	add := func(key string) {
		if key = strings.Trim(key, `"'`); !slices.Contains(names, key) {
			names = append(names, key)
		}
	}
	top, inside := true, false // 最初の表より前か、[mcp_servers] の中か
	for l := range strings.Lines(strings.TrimPrefix(string(b), "\ufeff")) {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		if tomlHidden.MatchString(l) {
			complete = false
		}
		if tomlTable.MatchString(l) {
			top, inside = false, mcpTable.MatchString(l)
			if m := mcpHeader.FindStringSubmatch(l); m != nil {
				add(m[1])
				continue
			}
			if inside {
				continue
			}
		}
		if inside {
			if m := mcpEntry.FindStringSubmatch(l); m != nil {
				add(m[1])
			} else {
				complete = false
			}
		} else if m := mcpDotted.FindStringSubmatch(l); top && m != nil {
			add(m[1])
		} else if strings.Contains(l, "mcp_servers") && !(top && mcpNone.MatchString(l)) {
			complete = false
		}
	}
	return names, complete
}
