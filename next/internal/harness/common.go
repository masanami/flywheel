package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// 試行のディレクトリに置くファイルの名前。
const (
	promptFile   = "prompt.md"
	schemaFile   = "schema.json"
	settingsFile = "claude-settings.json"
	lastFile     = "last-message.txt"
	stdoutFile   = "0.out"
	stderrFile   = "0.err"
)

// New は名前からハーネスを返す。知らない名前なら nil。
func New(name string) Harness {
	switch name {
	case "claude":
		return Claude{}
	case "codex":
		return Codex{}
	case "demo":
		return Demo{}
	}
	return nil
}

// HidesReads は、この設定の AI に、指定した場所を読ませない仕組みがあるか。無ければ、場所を伝えないことしかできない。
func HidesReads(name string, cfg Config) bool {
	return name == "demo" || name == "claude" && cfg.Sandbox // 代役は、渡された作業場所のほかを読まない
}

func available(name string, cfg Config) error {
	if !cfg.Enabled {
		return fmt.Errorf("%s は設定で無効です", name)
	}
	_, err := executable(name, cfg)
	return err
}

// executable は実行ファイルの絶対パス。試行の環境の PATH ではなく、管理側の PATH で決めて固定する。
func executable(name string, cfg Config) (string, error) {
	cmd := cfg.Command
	if cmd == "" {
		cmd = name
	}
	p, err := exec.LookPath(cmd)
	if err != nil {
		return "", fmt.Errorf("%s の実行ファイル（%s）が見つかりません", name, cmd)
	}
	return filepath.Abs(p)
}

// Resolve は、実行ファイルを管理側の場所と PATH で決めて固定する。別の作業ディレクトリのプロセスへ設定を渡すときに使う。
func Resolve(name string, cfg Config) (Config, error) {
	p, err := executable(name, cfg)
	cfg.Command = p
	return cfg, err
}

func writePrompt(req Request) (string, error) {
	if err := os.MkdirAll(req.Dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(req.Dir, promptFile)
	return p, os.WriteFile(p, []byte(req.Prompt), 0o600)
}

// secretPaths は、作業のプロセスに読ませない場所。コマンドの制限と同じ一覧を使う。
func secretPaths(req Request) []string {
	return withRealPaths(slices.Concat(isolate.SecretPaths(req.PrivateDir), req.Hidden))
}

// withRealPaths は、シンボリックリンクを解決したパスも並べる（/var と /private/var のように、ハーネスがどちらで照合するか決まらないため）。
func withRealPaths(ps []string) []string {
	var out []string
	add := func(p string) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, p := range ps {
		add(p)
		if r, err := filepath.EvalSymlinks(p); err == nil {
			add(r)
		} else if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			add(filepath.Join(r, filepath.Base(p)))
		}
	}
	return out
}

// ---- 出力の照合 ----

type noExternal struct{}

func (noExternal) Load(url string) (any, error) {
	return nil, fmt.Errorf("外部のスキーマは参照できません: %s", url)
}

func compileSchema(raw json.RawMessage) (*jsonschema.Schema, map[string]any, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	m, ok := doc.(map[string]any)
	if !ok {
		return nil, nil, errors.New("出力のスキーマはオブジェクトで書いてください")
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(noExternal{})
	const url = "https://flywheel.invalid/output.json"
	if err := c.AddResource(url, doc); err != nil {
		return nil, nil, err
	}
	s, err := c.Compile(url)
	return s, m, err
}

// ValidateOutput は、元のスキーマで出力を確かめる。
func ValidateOutput(schema, output json.RawMessage) error {
	s, _, err := compileSchema(schema)
	if err != nil {
		return err
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(output))
	if err != nil {
		return err
	}
	return s.Validate(v)
}

// readCapped はファイルを上限つきで読む。暴走した出力で管理側のメモリを使い切らない。
func readCapped(path string) []byte {
	const limit = 64 << 20
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return b
}

// ---- 失敗の分類 ----

// statusError は、プロセスの終わり方だけで決まる失敗。
func statusError(res attempt.Result) *Failure {
	switch res.Status {
	case "timeout":
		return &Failure{Kind: "timeout", Message: "制限時間を超えたため止めました"}
	case "cancelled":
		return &Failure{Kind: "cancelled", Message: "取り消しました"}
	case "spawn_error", "not_started":
		return &Failure{Kind: "spawn", Message: "起動できませんでした: " + res.Error}
	case "lost":
		return &Failure{Kind: "lost", Message: "結果を残さずに終わりました"}
	}
	return nil
}

var (
	reLimit = regexp.MustCompile(`(?i)^you['’]ve (hit|reached) your |usage limit reached|usage_limit_reached|hit your usage limit|usage limit has been reached|credit balance is too low|insufficient_quota|quota exceeded|out of credits`)
	reAuth  = regexp.MustCompile(`(?i)please run /login|not logged in|invalid api key|invalid x-api-key|authentication_error|oauth token|codex login|401 unauthorized|status 401|token (has )?expired|refresh token`)
	// 会話が無い・続けられない。呼び手は新しい会話でやり直す。
	reSession   = regexp.MustCompile(`(?i)no conversation found|no rollout found|thread not found|session not found|no saved session`)
	reTransient = regexp.MustCompile(`(?i)overloaded|internal server error|bad gateway|service unavailable|gateway timeout|unable to connect|connection (error|reset|refused|closed)|econnre|etimedout|enotfound|fetch failed|network error|stream (disconnected|error)|rate.?limit|too many requests|at capacity|high demand|timed? ?out|\b(429|500|502|503|504|529)\b`)
)

// classify は、ハーネスが失敗を報告したときの文面と HTTP の状態を種類に分ける。
// AI の発言ではなく、失敗のときにハーネスが出した文だけを渡す。
func classify(status int, text string, at time.Time) *Failure {
	text = strings.TrimSpace(text)
	e := &Failure{Kind: "other", Message: clip(text, 1000)}
	switch {
	case reLimit.MatchString(text):
		e.Kind, e.RetryAt = "usage_limit", retryAt(text, at)
	case reSession.MatchString(text):
		e.Kind = "session"
	case status == 401 || status == 403 || reAuth.MatchString(text):
		e.Kind = "auth"
	case status == 408 || status == 429 || status >= 500 || (status == 0 && reTransient.MatchString(text)):
		e.Kind = "transient"
	}
	if e.Message == "" {
		e.Message = "理由の出力がありません"
	}
	return e
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

var (
	reEpoch    = regexp.MustCompile(`\|(\d{10})\b`)
	reResets   = regexp.MustCompile(`(?i)(?:resets|try again)(?: at| on)? (?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]* (\d{1,2})(?:st|nd|rd|th)?(?:, (\d{4}))?,?(?: at)? )?(\d{1,2})(?::(\d{2}))? ?([ap]m)?(?: \(([A-Za-z_]+(?:/[A-Za-z_+\-0-9]+)*)\))?`)
	reIn       = regexp.MustCompile(`(?i)(?:resets|try again) in ((?:\d+(?:\.\d+)? ?(?:days?|hours?|minutes?|seconds?|d|h|m|s)\b,? ?(?:and )?)+)`)
	reDuration = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?) ?(d|h|m|s)`)
	months     = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
)

// retryAt は文面から回復の時刻を読む。読めなければ nil（推測しない）。
func retryAt(text string, at time.Time) *time.Time {
	if at.IsZero() {
		at = time.Now()
	}
	utc := func(t time.Time) *time.Time { t = t.UTC(); return &t }
	if m := reEpoch.FindStringSubmatch(text); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return utc(time.Unix(n, 0))
	}
	if m := reIn.FindStringSubmatch(text); m != nil {
		units := map[string]time.Duration{"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute, "s": time.Second}
		var d time.Duration
		for _, p := range reDuration.FindAllStringSubmatch(m[1], -1) {
			f, _ := strconv.ParseFloat(p[1], 64)
			d += time.Duration(f * float64(units[strings.ToLower(p[2])]))
		}
		return utc(at.Add(d))
	}
	m := reResets.FindStringSubmatch(text)
	if m == nil || (m[5] == "" && m[6] == "") {
		return nil
	}
	loc := time.Local
	if m[7] != "" {
		l, err := time.LoadLocation(m[7])
		if err != nil {
			return nil
		}
		loc = l
	}
	now := at.In(loc)
	hour, _ := strconv.Atoi(m[4])
	minute, _ := strconv.Atoi(m[5])
	switch strings.ToLower(m[6]) {
	case "pm":
		hour = hour%12 + 12
	case "am":
		hour %= 12
	}
	if hour > 23 || minute > 59 {
		return nil
	}
	if m[1] == "" {
		t := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, loc)
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return utc(t)
	}
	month := time.Month(slices.Index(months, strings.ToLower(m[1])) + 1)
	day, _ := strconv.Atoi(m[2])
	year := now.Year()
	if m[3] != "" {
		year, _ = strconv.Atoi(m[3])
	}
	t := time.Date(year, month, day, hour, minute, 0, 0, loc)
	if m[3] == "" && t.Before(now.AddDate(0, -1, 0)) {
		t = t.AddDate(1, 0, 0) // 年末に出た「1 月の回復」
	}
	return utc(t)
}
