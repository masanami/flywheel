package harness

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
)

// Claude は Claude Code（claude -p）との接続。
type Claude struct{}

func (Claude) Name() string               { return "claude" }
func (Claude) Available(cfg Config) error { return available("claude", cfg) }

func (Claude) Spec(req Request) (attempt.Spec, error) {
	prompt, err := writePrompt(req)
	if err != nil {
		return attempt.Spec{}, err
	}
	argv, err := claudeArgs(req, false)
	if err != nil {
		return attempt.Spec{}, err
	}
	return attempt.Spec{
		AttemptID: req.AttemptID, Env: claudeEnv(req.Env), StdinFile: prompt, TimeoutS: req.TimeoutS,
		Commands: []attempt.Command{{Label: "claude", Argv: argv, Dir: req.WorkDir}},
	}, nil
}

// claudeEnv は、並列の試行の途中で実行ファイルを入れ替えさせない。
func claudeEnv(env []string) []string { return append(slices.Clone(env), "DISABLE_AUTOUPDATER=1") }

// claudeArgs は起動の引数を作り、設定を req.Dir に書く。talk なら、起動したまま標準入力から発言を受ける形にする。
func claudeArgs(req Request, talk bool) ([]string, error) {
	exe, err := executable("claude", req.Config)
	if err != nil {
		return nil, err
	}
	settings := filepath.Join(req.Dir, settingsFile)
	b, err := json.MarshalIndent(claudeSettings(req), "", " ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(settings, b, 0o600); err != nil {
		return nil, err
	}
	argv := []string{exe, "-p"}
	if talk {
		argv = append(argv, "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--permission-prompts", "host", "--permission-prompt-tool", "stdio")
	} else {
		argv = append(argv, "--output-format", "json", "--permission-prompts", "none")
	}
	argv = append(argv, "--settings", settings, "--setting-sources", "project", "--strict-mcp-config")
	mode, tools := "dontAsk", "" // 答える人がいないので、許していない操作は拒否にする
	switch req.Access {
	case "none":
	case "read":
		tools = "Read,Grep,Glob"
		if req.Config.Sandbox {
			tools += ",Bash" // 書き込みはサンドボックスの denyWrite が止める。サンドボックスが無ければ止められないので渡さない
		}
		if talk {
			// dontAsk は利用者への質問も断るので使わない。質問のほかの確認は claudeTalk がすべて断り、許す操作は変わらない。
			mode, tools = "manual", tools+","+questionTool
		}
	case "write":
		// 内部の分担や計画の道具はハーネスの既定に任せる。通信と書き込みの範囲はサンドボックスと許可の設定で限る。
		mode, tools = "acceptEdits", "default"
	default:
		return nil, fmt.Errorf("access %q は使えません", req.Access)
	}
	argv = append(argv, "--permission-mode", mode, "--tools", tools)
	if req.Model != "" {
		argv = append(argv, "--model", req.Model)
	}
	if req.Effort != "" {
		argv = append(argv, "--effort", req.Effort)
	}
	if len(req.Schema) > 0 {
		wire, err := claudeSchema(req.Schema)
		if err != nil {
			return nil, fmt.Errorf("出力のスキーマ: %w", err)
		}
		argv = append(argv, "--json-schema", wire)
	}
	switch {
	case req.Resume && req.SessionID == "":
		return nil, fmt.Errorf("続ける会話の ID がありません")
	case req.Resume:
		argv = append(argv, "--resume", req.SessionID)
	case req.SessionID != "":
		argv = append(argv, "--session-id", req.SessionID)
	}
	argv = append(argv, "--disallowedTools", "Bash(git push:*)", "Bash(gh:*)", "WebFetch", "WebSearch")
	return append(argv, req.Config.ExtraArgs...), nil
}

// claudeSettings は、この試行だけに効かせる設定（--settings で渡す）。
func claudeSettings(req Request) map[string]any {
	secrets := secretPaths(req)
	if len(req.Hidden) > 0 {
		secrets = hiddenPaths(req)
	}
	secrets = literalPatterns(secrets)
	allow, deny := []string{}, []string{}
	for _, p := range secrets {
		deny = append(deny, "Read(/"+p+")", "Read(/"+p+"/**)")
	}
	readDirs := withRealPaths(req.ReadDirs)
	for _, d := range readDirs {
		// --add-dir は acceptEdits で書き込みも許すので使わず、読み取りだけを許す。
		allow = append(allow, "Read(/"+d+"/**)")
		deny = append(deny, "Edit(/"+d+"/**)")
	}
	allowWrite, denyWrite := withRealPaths(req.WriteDirs), readDirs
	for _, d := range allowWrite {
		allow = append(allow, "Read(/"+d+"/**)")
	}
	if req.Access != "write" {
		denyWrite = append(denyWrite, withRealPaths([]string{req.WorkDir})...)
	}
	// 自動の許可（autoAllowBashIfSandboxed）は、$? などを含むコマンドを確認の対象に残し、答える人がいないので拒否になる。
	// 範囲はサンドボックスと deny が決めるので、コマンド自体は許す。サンドボックスが無い read には Bash を渡していない。
	allow = append(allow, "Bash")
	return map[string]any{
		"claudeMdExcludes": ancestorInstructions(req.WorkDir),
		// フックはサンドボックスの外で動く。前のステップの AI が書いたフックを、後のステップで動かさない。
		"disableAllHooks":   true,
		"autoMemoryEnabled": false,
		"permissions":       map[string]any{"allow": allow, "deny": deny},
		"sandbox": map[string]any{
			"enabled": req.Config.Sandbox, "autoAllowBashIfSandboxed": true, "allowUnsandboxedCommands": false, "failIfUnavailable": req.Config.Sandbox,
			"filesystem": map[string]any{"allowWrite": orEmpty(allowWrite), "denyWrite": orEmpty(denyWrite), "denyRead": secrets},
			// 試験が自分で立てたサーバへつなげるようにする。
			"network": map[string]any{"allowLocalBinding": true},
		},
	}
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ancestorInstructions は、作業先より上のディレクトリの指示書。作業領域はワークスペースの中にあるため、
// 除かないとワークスペースの運用の指示を作業のプロセスが読み込む。作業先自身の指示書は読ませる。
func ancestorInstructions(workDir string) []string {
	out := []string{}
	for _, w := range withRealPaths([]string{workDir}) {
		for d := filepath.Dir(w); ; d = filepath.Dir(d) {
			for _, n := range []string{"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", ".claude/CLAUDE.md", ".claude/rules/**"} {
				out = append(out, filepath.Join(d, n))
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	return out
}

// claudeSchema は --json-schema へ渡す形。CLI と API が受け付けない最上位の項目だけを外す（外した制約は Parse が元のスキーマで確かめる）。
func claudeSchema(raw json.RawMessage) (string, error) {
	_, doc, err := compileSchema(raw)
	if err != nil {
		return "", err
	}
	for _, k := range []string{"$schema", "$id", "allOf", "anyOf", "oneOf"} {
		delete(doc, k)
	}
	b, err := json.Marshal(doc)
	return string(b), err
}

type claudeResult struct {
	Subtype    string          `json:"subtype"`
	IsError    bool            `json:"is_error"`
	SessionID  string          `json:"session_id"`
	Result     string          `json:"result"`
	Structured json.RawMessage `json:"structured_output"`
	CostUSD    *float64        `json:"total_cost_usd"`
	APIStatus  *int            `json:"api_error_status"`
	Errors     []string        `json:"errors"`
	Usage      *struct {
		Input      int64 `json:"input_tokens"`
		Output     int64 `json:"output_tokens"`
		CacheRead  int64 `json:"cache_read_input_tokens"`
		CacheWrite int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
	ModelUsage map[string]struct {
		Output int64 `json:"outputTokens"`
	} `json:"modelUsage"`
}

func (r claudeResult) usage() *Usage {
	if r.Usage == nil {
		return nil
	}
	return &Usage{InputTokens: r.Usage.Input, OutputTokens: r.Usage.Output, CacheReadTokens: r.Usage.CacheRead, CacheWriteTokens: r.Usage.CacheWrite}
}

// failure は、ハーネスが失敗を報告した結果の種類。
func (r claudeResult) failure(stderr string, at time.Time) *Failure {
	status := 0
	if r.APIStatus != nil {
		status = *r.APIStatus
	}
	text := strings.TrimSpace(r.Result + "\n" + strings.Join(r.Errors, "\n"))
	f := classify(status, cmp.Or(text, stderr, r.Subtype), at)
	if r.Subtype == "error_max_structured_output_retries" {
		f.Kind = "schema"
	}
	return f
}

func (Claude) Parse(req Request, res attempt.Result) Outcome {
	out := Outcome{SessionID: req.SessionID}
	stderr := strings.TrimSpace(string(readCapped(filepath.Join(req.Dir, stderrFile))))
	var r claudeResult
	if err := json.Unmarshal(readCapped(filepath.Join(req.Dir, stdoutFile)), &r); err != nil {
		// 途中で止まった・起動時の誤り。結果の JSON は最後に 1 度だけ出るので、費用は分からない。
		if out.Error = statusError(res); out.Error == nil {
			out.Error = classify(0, stderr, res.EndedAt)
		}
		return out
	}
	if r.SessionID != "" {
		out.SessionID = r.SessionID
	}
	out.Text, out.Usage, out.CostUSD = r.Result, r.usage(), r.CostUSD
	if req.Resume && r.CostUSD != nil && *r.CostUSD >= req.SessionCostUSD {
		own := *r.CostUSD - req.SessionCostUSD
		out.CostUSD = &own
	}
	var most int64 = -1
	for m, u := range r.ModelUsage {
		// 要約などの補助に小さいモデルも載るので、出力が最も多いものを実モデルとみなす。
		if u.Output > most || (u.Output == most && m < out.ModelActual) {
			most, out.ModelActual = u.Output, m
		}
	}
	ok := !r.IsError && r.Subtype == "success"
	// 結果の JSON まで書けていれば、見張りが先に消えた（lost）ときも結果を使う。
	if e := statusError(res); e != nil && (res.Status != "lost" || !ok) {
		out.Error = e
		return out
	}
	if !ok {
		out.Error = r.failure(stderr, res.EndedAt)
		return out
	}
	if len(req.Schema) == 0 {
		return out
	}
	if s := strings.TrimSpace(string(r.Structured)); s == "" || s == "null" {
		out.Error = &Failure{Kind: "schema", Message: "決められた形の出力がありません"}
		return out
	}
	if err := ValidateOutput(req.Schema, r.Structured); err != nil {
		out.Error = &Failure{Kind: "schema", Message: clip("出力がスキーマに合いません: "+err.Error(), 2000)}
		return out
	}
	out.Output = r.Structured
	return out
}

func (Claude) Limits(cfg Config) (enforced, notEnforced []string) {
	enforced = []string{
		"使える道具（読むだけの担当には編集の道具を渡さない。ウェブの閲覧は渡さない）",
		"git push と gh の実行の拒否（コマンドの形での照合）",
		"上位のディレクトリの CLAUDE.md・AGENTS.md を読み込ませない",
		"フックを動かさない（リポジトリの .claude/settings.json に書かれたものを含む）",
		"出力の形（JSON Schema）",
		"会話の途中の確認は、利用者への質問だけを画面に出し、ほかはすべて拒否",
	}
	notEnforced = []string{
		"リポジトリ自身の .claude/settings.json の、フック以外の設定は有効のまま",
		"読み取りの拒否は、管理用のトークン・DB と主な認証情報の置き場だけ",
	}
	if cfg.Sandbox {
		enforced = append(enforced, "シェルから作業先の外への書き込みと、許していない外部への通信（OS のサンドボックス）")
	} else {
		notEnforced = append(notEnforced, "シェルからの書き込み先と通信（サンドボックスが無効）")
	}
	if len(cfg.ExtraArgs) > 0 {
		notEnforced = append(notEnforced, "追加の引数（"+strings.Join(cfg.ExtraArgs, " ")+"）による変更")
	}
	return enforced, notEnforced
}
