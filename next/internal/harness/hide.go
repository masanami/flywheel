package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/isolate"
)

// 依頼ごとに読ませない場所（Request.Hidden）を、ハーネスの仕組みで塞ぐ。塞げるかは、起動の前に確かめる。

// HideReads は、この設定の AI に hidden を読ませない仕組みが効くかを確かめる。効かなければ理由を返す。AI は呼ばない。
func HideReads(ctx context.Context, name string, cfg Config, private string, hidden []string) error {
	switch {
	case name == "demo": // 代役は、渡された作業場所のほかを読まない
		return nil
	case name == "claude" && cfg.Sandbox:
		return nil
	case !cfg.Sandbox:
		return errors.New("サンドボックスが無効です")
	case name == "codex":
		return codexHides(ctx, cfg, codexSecrets(Request{PrivateDir: private, Hidden: hidden}))
	}
	return errors.New("読む場所を制限する仕組みがありません")
}

const codexProfileName = "flywheel"

// codexProfile は、いつもの書き込みと通信の範囲に、読ませない場所を足した権限プロファイル。-s とは併用できない。
func codexProfile(access string, write, hidden []string) []string {
	base := ":read-only"
	files := make([]string, 0, len(write)+len(hidden))
	if access == "write" {
		base = ":workspace"
		for _, p := range write {
			files = append(files, tomlString(p)+`="write"`)
		}
	}
	for _, p := range hidden {
		files = append(files, tomlString(p)+`="deny"`)
	}
	return []string{"-c", "permissions." + codexProfileName + "={extends=" + tomlString(base) + ",filesystem={" + strings.Join(files, ",") + "},network={enabled=false}}"}
}

// tomlString は、JSON の文字列。TOML の文字列としても同じ意味になる。
func tomlString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // 文字列は必ず書ける
	return strings.TrimSpace(b.String())
}

// codexSecrets は、Codex に読ませない場所。前の会話の記録にも、元の課題やほかの試行の成果が残る。
func codexSecrets(req Request) []string {
	home, _ := os.UserHomeDir()
	dir := func(env, name string) string {
		if p := os.Getenv(env); p != "" {
			return p
		}
		return filepath.Join(home, name)
	}
	codex := dir("CODEX_HOME", ".codex")
	past := []string{filepath.Join(codex, "sessions"), filepath.Join(codex, "archived_sessions"), filepath.Join(codex, "history.jsonl"), filepath.Join(dir("CLAUDE_CONFIG_DIR", ".claude"), "projects")}
	stores, _ := filepath.Glob(filepath.Join(codex, "*.sqlite*"))
	return withRealPaths(slices.Concat(secretPaths(req), past, stores))
}

// hideScript は、作業場所の $1 を示し、読ませない $2 を絶対と相対の両方のパスで試し、残りの引数のうち読めた場所を挙げる。
const hideScript = `cat "$1"; cat "$2" ../hidden/a 2>/dev/null; shift 2
for p; do
  if [ -d "$p" ]; then x=$(ls -A "$p" 2>/dev/null | head -n 1); else x=$(head -c 1 "$p" 2>/dev/null | od -An); fi
  if [ -n "$x" ]; then echo "READABLE $p"; fi
done; echo END`

// codexHides は、codex sandbox に本番と同じプロファイルを渡し、読ませない場所を実際に読めないかを試す。
// 利用者の設定とログインは使わない（空の CODEX_HOME で動かす）。
func codexHides(ctx context.Context, cfg Config, hidden []string) error {
	if len(cfg.ExtraArgs) > 0 {
		return errors.New("追加の引数があり、読み取りの制限が残るかを確かめられません")
	}
	exe, err := executable("codex", cfg)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "flywheel-hide-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return err
	}
	const open, closed = "FLYWHEEL-OPEN", "FLYWHEEL-CLOSED"
	at := func(p ...string) string { return filepath.Join(append([]string{tmp}, p...)...) }
	for _, d := range []string{"home", "work", "hidden", "cache"} {
		if err := os.Mkdir(at(d), 0o700); err != nil {
			return err
		}
	}
	if err := errors.Join(os.WriteFile(at("work", "a"), []byte(open+"\n"), 0o600), os.WriteFile(at("hidden", "a"), []byte(closed+"\n"), 0o600)); err != nil {
		return err
	}
	env := append(isolate.AIEnv("", nil, at("cache"), false), "CODEX_HOME="+at("home"))
	for _, access := range []string{"read", "write"} {
		argv := append([]string{"sandbox", "--include-managed-config", "-P", codexProfileName, "-C", at("work")}, codexProfile(access, nil, append([]string{at("hidden")}, hidden...))...)
		argv = append(append(argv, "--", "/bin/sh", "-c", hideScript, "sh", at("work", "a"), at("hidden", "a")), hidden...)
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		cmd := exec.CommandContext(ctx, exe, argv...)
		cmd.Dir, cmd.Env, cmd.WaitDelay = at("work"), env, 5*time.Second
		var said bytes.Buffer
		cmd.Stderr = &said
		out, err := cmd.Output()
		cancel()
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		switch {
		case strings.Contains(string(out), closed):
			return errors.New("codex の権限プロファイルが、読み取りを止めませんでした")
		case err != nil || !slices.Contains(lines, open) || lines[len(lines)-1] != "END":
			why := lastLine(said.String())
			if why == "" && err != nil {
				why = err.Error()
			}
			return fmt.Errorf("codex の権限プロファイルが効くかを確かめられませんでした（%s）", clip(why, 300))
		}
		if i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "READABLE ") }); i >= 0 {
			return fmt.Errorf("codex の権限プロファイルが、%s の読み取りを止めませんでした", strings.TrimPrefix(lines[i], "READABLE "))
		}
	}
	return nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndex(s, "\n")+1:]
}
