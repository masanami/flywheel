// Package isolate は、作業のプロセスへ渡す環境変数を作る。管理側の環境は引き継がず、許したものだけを渡す。
//
// ここで防ぐのは、うっかり・普通の手順での外部への書き込み。環境変数は渡された側が上書きできるので、
// git -c や別の設定で作り直した接続までは止められない（認証情報を渡さないことと、ハーネスのサンドボックスで補う）。
package isolate

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

var allowed = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "TERM", "TZ"}

// aiAuth は、そのハーネスの起動だけに渡すログインの情報。
var aiAuth = map[string][]string{
	"claude": {"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "CLAUDE_CONFIG_DIR"},
	"codex":  {"OPENAI_API_KEY", "CODEX_HOME"},
}

// noExtra は、設定で足せないもの。リポジトリへの書き込みは external だけが行う。
var noExtra = []string{"SSH_AUTH_SOCK", "GITHUB_TOKEN", "GH_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}

// remotePush・localPush は push 先の URL・パスの書き出し。空の接頭辞で全部に当たるが、長い接頭辞の書き換えに負けないよう並べる。
var (
	remotePush = []string{"http://", "https://", "ssh:", "git@", "git:"}
	localPush  = []string{"", "/", ".", "~", "file:"}
)

// Env はコマンドの環境。extra は設定で足すもの、cacheDir は書き込んでよいキャッシュの置き場（空なら指定しない）。
// confined は、書き込み先を OS の仕組みで限っているか。限っていれば、手元のパスへの push は通す
// （git を使う試験は一時の場所へ push する。限った範囲の外へは、もともと書けない）。
func Env(extra map[string]string, cacheDir string, confined bool) []string {
	return build(nil, extra, cacheDir, confined)
}

// AIEnv は AI のハーネスの環境。harness のログインの情報だけを足す。
func AIEnv(harness string, extra map[string]string, cacheDir string, confined bool) []string {
	return build(aiAuth[harness], extra, cacheDir, confined)
}

func build(auth []string, extra map[string]string, cacheDir string, confined bool) []string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if slices.Contains(allowed, k) || slices.Contains(auth, k) || strings.HasPrefix(k, "LC_") {
			env[k] = v
		}
	}
	// キャッシュを移しても、取得済みのモジュールは元の場所から読めるようにする。
	if p := goModCache(); p != "" {
		env["GOMODCACHE"] = p
	}
	if cacheDir != "" {
		for k, sub := range map[string]string{"GOCACHE": "go-build", "TMPDIR": "tmp", "npm_config_cache": "npm", "XDG_CACHE_HOME": "xdg", "PIP_CACHE_DIR": "pip"} {
			env[k] = filepath.Join(cacheDir, sub)
			_ = os.MkdirAll(env[k], 0o700) // TMPDIR が無いと、多くの道具がすぐに失敗する
		}
	}
	for k, v := range extra {
		if !slices.Contains(noExtra, k) && !strings.HasPrefix(k, "GIT_") {
			env[k] = v
		}
	}
	block(env, cacheDir, confined)
	out := make([]string, 0, len(env))
	for _, k := range slices.Sorted(maps.Keys(env)) {
		out = append(out, k+"="+env[k])
	}
	return out
}

// block は利用者の git・gh の設定と認証を見せず、push を失敗させる。
func block(env map[string]string, cacheDir string, confined bool) {
	env["GIT_CONFIG_NOSYSTEM"] = "1"
	env["GIT_CONFIG_GLOBAL"] = os.DevNull
	env["GIT_TERMINAL_PROMPT"] = "0"
	env["GIT_ASKPASS"] = "/usr/bin/false"
	env["GIT_SSH_COMMAND"] = "/usr/bin/false"
	env["GH_CONFIG_DIR"] = filepath.Join(cacheDir, "gh")
	if cacheDir == "" {
		env["GH_CONFIG_DIR"] = os.DevNull
	}
	// gh は設定が空でもキーチェーンのトークンを使う。環境変数が優先されるので、効かない値で塞ぐ。
	env["GH_TOKEN"], env["GH_ENTERPRISE_TOKEN"] = "flywheel-blocked", "flywheel-blocked"

	conf := [][2]string{{"user.name", "Flywheel"}, {"user.email", "flywheel@localhost"}, {"credential.helper", ""}}
	blocked := remotePush
	if !confined {
		blocked = slices.Concat(remotePush, localPush)
	}
	for _, p := range blocked {
		conf = append(conf, [2]string{"url.flywheel-blocked://.pushInsteadOf", p})
	}
	env["GIT_CONFIG_COUNT"] = strconv.Itoa(len(conf))
	for i, kv := range conf {
		env["GIT_CONFIG_KEY_"+strconv.Itoa(i)], env["GIT_CONFIG_VALUE_"+strconv.Itoa(i)] = kv[0], kv[1]
	}
}

func goModCache() string {
	if p := os.Getenv("GOMODCACHE"); p != "" {
		return p
	}
	if p := filepath.SplitList(os.Getenv("GOPATH")); len(p) > 0 && p[0] != "" {
		return filepath.Join(p[0], "pkg", "mod")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "go", "pkg", "mod")
}

// SecretPaths は、作業のプロセスに読ませない場所（ファイルかディレクトリ）。private はワークスペースの保存先（空なら含めない）。
func SecretPaths(private string) []string {
	var out []string
	if private != "" {
		for _, n := range []string{"token", "flywheel.db", "flywheel.db-wal", "flywheel.db-shm", "attempts", "chats"} {
			out = append(out, filepath.Join(private, n))
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, n := range []string{".ssh", ".aws", ".config/gh", ".netrc", ".git-credentials"} {
			out = append(out, filepath.Join(home, n))
		}
	}
	for _, d := range claudeDirs() {
		out = append(out, filepath.Join(d, ".credentials.json"))
	}
	for _, d := range codexDirs() {
		out = append(out, filepath.Join(d, "auth.json"))
	}
	return out
}

func claudeDirs() []string { return configDirs("CLAUDE_CONFIG_DIR", ".claude") }
func codexDirs() []string  { return configDirs("CODEX_HOME", ".codex") }

// configDirs は、ハーネスが設定・ログイン・会話の記録を置く場所。env で変えていても、変える前のものが残る既定の場所を必ず含める。
func configDirs(env, name string) []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, name))
	}
	if v := os.Getenv(env); v != "" {
		if p, err := filepath.Abs(v); err == nil && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// PastTalks は、この PC に残る Claude Code と Codex の前の会話の記録。元の課題やほかの試行の成果が残るので、ベンチマークの試行に見せない。
func PastTalks() []string {
	var out []string
	for _, d := range claudeDirs() {
		for _, n := range []string{"projects", "file-history", "history.jsonl", "plans", "paste-cache"} {
			out = append(out, filepath.Join(d, n))
		}
	}
	for _, d := range codexDirs() {
		for _, n := range []string{"sessions", "archived_sessions", "history.jsonl"} {
			out = append(out, filepath.Join(d, n))
		}
		entries, _ := os.ReadDir(d) // 場所の名前に [1] などがあっても、パターンとして読まない
		for _, e := range entries {
			if strings.Contains(e.Name(), ".sqlite") {
				out = append(out, filepath.Join(d, e.Name()))
			}
		}
	}
	return out
}
