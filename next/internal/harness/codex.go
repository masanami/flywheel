package harness

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Codex は Codex CLI（codex exec）との接続。
type Codex struct{}

func (Codex) Name() string               { return "codex" }
func (Codex) Available(cfg Config) error { return available("codex", cfg) }

func (Codex) Spec(req Request) (attempt.Spec, error) {
	exe, err := executable("codex", req.Config)
	if err != nil {
		return attempt.Spec{}, err
	}
	prompt, err := writePrompt(req)
	if err != nil {
		return attempt.Spec{}, err
	}
	sandbox := "read-only"
	switch req.Access {
	case "none", "read":
	case "write":
		sandbox = "workspace-write"
	default:
		return attempt.Spec{}, fmt.Errorf("access %q は使えません", req.Access)
	}
	if !req.Config.Sandbox {
		sandbox = "danger-full-access"
	}
	limits, fenced := []string{"-s", sandbox}, len(req.Hidden) > 0 && !req.Exposed
	if fenced {
		if !req.Config.Sandbox {
			return attempt.Spec{}, errors.New("サンドボックスが無効なため、読ませない場所を塞げません")
		}
		limits = append(codexProfile(req.Access, withRealPaths(req.WriteDirs), codexSecrets(req)), "-c", "default_permissions="+tomlString(codexProfileName))
	}
	argv := slices.Concat([]string{exe, "exec", "--json", "-o", filepath.Join(req.Dir, lastFile), "-C", req.WorkDir}, limits, []string{
		"--skip-git-repo-check", "--ignore-user-config",
		"-c", `approval_policy="never"`, "-c", `web_search="disabled"`,
		// 作業先より上のディレクトリの AGENTS.md（ワークスペースの運用の指示）を読み込ませない。
		"-c", "project_root_markers=[]",
		"-c", "features.apps=false"})
	if req.Access == "none" {
		argv = append(argv, "-c", "features.shell_tool=false")
	}
	if len(req.Schema) > 0 {
		wire, err := codexSchema(req.Schema)
		if err != nil {
			return attempt.Spec{}, fmt.Errorf("出力のスキーマ: %w", err)
		}
		p := filepath.Join(req.Dir, schemaFile)
		if err := os.WriteFile(p, wire, 0o600); err != nil {
			return attempt.Spec{}, err
		}
		argv = append(argv, "--output-schema", p)
	}
	if req.Model != "" {
		argv = append(argv, "-m", req.Model)
	}
	if req.Effort != "" {
		argv = append(argv, "-c", "model_reasoning_effort="+strconv.Quote(req.Effort))
	}
	if req.Access == "write" && !fenced {
		// 参照の場所はもともと読めるので渡さない（--add-dir は書き込みを許す）。
		for _, d := range req.WriteDirs {
			argv = append(argv, "--add-dir", d)
		}
	}
	argv = append(argv, req.Config.ExtraArgs...)
	// -C・-s・--add-dir は resume の後ろには書けないので、共通の引数は全部 resume の前に置く。
	if req.Resume {
		if req.SessionID == "" {
			return attempt.Spec{}, fmt.Errorf("続ける会話の ID がありません")
		}
		argv = append(argv, "resume", req.SessionID)
	}
	argv = append(argv, "-")
	return attempt.Spec{
		AttemptID: req.AttemptID, Env: req.Env, StdinFile: prompt, TimeoutS: req.TimeoutS,
		Commands: []attempt.Command{{Label: "codex", Argv: argv, Dir: req.WorkDir}},
	}, nil
}

type codexEvent struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    *struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage *struct {
		Input      int64 `json:"input_tokens"`
		Cached     int64 `json:"cached_input_tokens"`
		CacheWrite int64 `json:"cache_write_input_tokens"`
		Output     int64 `json:"output_tokens"`
	} `json:"usage"`
	Item *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
}

func (Codex) Parse(req Request, res attempt.Result) Outcome {
	// 出力のイベントに実モデルは載らないので、-m で指定した名前を使う。
	out := Outcome{ModelActual: req.Model}
	if req.Resume {
		out.SessionID = req.SessionID
	}
	var completed, failed bool
	var failure, thread string
	sc := bufio.NewScanner(bytes.NewReader(readCapped(filepath.Join(req.Dir, stdoutFile))))
	sc.Buffer(nil, 32<<20)
	for sc.Scan() {
		var ev codexEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue // 途中で切れた行
		}
		switch ev.Type {
		case "thread.started":
			thread, out.SessionID = ev.ThreadID, ev.ThreadID
		case "turn.completed":
			completed = true
			if u := ev.Usage; u != nil {
				if out.Usage == nil {
					out.Usage = &Usage{}
				}
				// input_tokens はキャッシュの分を含む。Claude と同じ数え方（別々）にそろえる。
				out.Usage.InputTokens += u.Input - u.Cached - u.CacheWrite
				out.Usage.CacheReadTokens += u.Cached
				out.Usage.CacheWriteTokens += u.CacheWrite
				out.Usage.OutputTokens += u.Output
			}
		case "turn.failed":
			failed = true
			if ev.Error != nil {
				failure = ev.Error.Message
			}
		case "error":
			// 再接続の途中経過も error で出るので、これだけでは失敗にしない。
			if failure == "" {
				failure = ev.Message
			}
		case "item.completed":
			if ev.Item != nil && ev.Item.Type == "agent_message" {
				out.Text = ev.Item.Text
			}
		}
	}
	if b := readCapped(filepath.Join(req.Dir, lastFile)); completed && len(bytes.TrimSpace(b)) > 0 {
		out.Text = string(b)
	}
	ok := completed && !failed
	if e := statusError(res); e != nil && (res.Status != "lost" || !ok) {
		out.Error = e
		return out
	}
	if !ok || (res.Status == "exited" && res.ExitCode != 0) {
		if failure == "" {
			failure = string(readCapped(filepath.Join(req.Dir, stderrFile)))
		}
		out.Error = classify(0, failure, res.EndedAt)
		return out
	}
	if req.Resume && thread != "" && thread != req.SessionID {
		// 見つからない会話の resume は、誤りにならず新しい会話で始まることがある。前提を知らない回答なので使わない。
		out.Error = &Failure{Kind: "session", Message: "前の会話を続けられず、新しい会話で始まりました"}
		return out
	}
	if len(req.Schema) == 0 {
		return out
	}
	output, err := codexOutput(req.Schema, out.Text)
	if err != nil {
		out.Error = &Failure{Kind: "schema", Message: clip("出力がスキーマに合いません: "+err.Error(), 2000)}
		return out
	}
	out.Output = output
	return out
}

// codexSchema は、Codex の構造化出力の制約（全項目 required・additionalProperties:false）に合わせて写す。
// 受け付けない制約は外し、任意の項目は null 可の必須にする。外した制約は Parse が元のスキーマで確かめる。
func codexSchema(raw json.RawMessage) (json.RawMessage, error) {
	_, doc, err := compileSchema(raw)
	if err != nil {
		return nil, err
	}
	wire, err := codexSubset(doc)
	if err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

func codexSubset(src map[string]any) (map[string]any, error) {
	out := map[string]any{}
	child := func(v any) (map[string]any, error) {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("codex に渡せない書き方です: %v", v)
		}
		return codexSubset(m)
	}
	for k, v := range src {
		switch k {
		case "$schema", "$id", "if", "then", "else", "allOf", "not", "dependentRequired", "dependentSchemas", "default", "uniqueItems", "required", "additionalProperties":
		case "properties", "$defs", "definitions":
			nodes, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s はオブジェクトで書いてください", k)
			}
			built, names := map[string]any{}, []string{}
			for name, n := range nodes {
				sub, err := child(n)
				if err != nil {
					return nil, err
				}
				if k == "properties" {
					names = append(names, name)
					if !isRequired(src, name) {
						sub = map[string]any{"anyOf": []any{sub, map[string]any{"type": "null"}}}
					}
				}
				built[name] = sub
			}
			out[k] = built
			if k == "properties" {
				slices.Sort(names)
				out["required"] = names
			}
		case "items":
			sub, err := child(v)
			if err != nil {
				return nil, err
			}
			out[k] = sub
		case "anyOf", "oneOf":
			list, _ := v.([]any)
			branches := []any{}
			for _, b := range list {
				sub, err := child(b)
				if err != nil {
					return nil, err
				}
				branches = append(branches, sub)
			}
			out["anyOf"] = branches
		default:
			out[k] = v
		}
	}
	if isObject(src) {
		if ap, ok := src["additionalProperties"]; ok && ap != false {
			return nil, fmt.Errorf("codex には、項目の決まっていないオブジェクトの出力を求められません")
		}
		if out["properties"] == nil {
			out["properties"], out["required"] = map[string]any{}, []string{}
		}
		out["additionalProperties"] = false
	}
	return out, nil
}

func isObject(schema map[string]any) bool {
	if schema["properties"] != nil {
		return true
	}
	switch t := schema["type"].(type) {
	case string:
		return t == "object"
	case []any:
		return slices.Contains(t, any("object"))
	}
	return false
}

func isRequired(schema map[string]any, name string) bool {
	list, _ := schema["required"].([]any)
	return slices.Contains(list, any(name))
}

// codexOutput は最後の発言を読み、任意の項目の null を「無い」に戻してから元のスキーマで確かめる。
func codexOutput(schema json.RawMessage, text string) (json.RawMessage, error) {
	compiled, doc, err := compileSchema(schema)
	if err != nil {
		return nil, err
	}
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(text))
	if err != nil {
		return nil, err
	}
	pruneNulls(doc, v)
	if err := compiled.Validate(v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func pruneNulls(schema map[string]any, value any) {
	switch data := value.(type) {
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		for k, v := range data {
			sub, ok := props[k].(map[string]any)
			if !ok {
				continue
			}
			if v == nil && !isRequired(schema, k) {
				delete(data, k)
				continue
			}
			pruneNulls(sub, v)
		}
	case []any:
		if sub, ok := schema["items"].(map[string]any); ok {
			for _, v := range data {
				pruneNulls(sub, v)
			}
		}
	}
}

func (Codex) Limits(cfg Config) (enforced, notEnforced []string) {
	enforced = []string{"出力の形（JSON Schema）", "確認の求めはすべて拒否", "上位のディレクトリの AGENTS.md を読み込ませない", "利用者の config.toml を使わない（会話を除く）",
		"会話では、利用者の config.toml にある MCP サーバ・フック・プラグイン・通知を止める"}
	notEnforced = []string{
		"読み取りの制限（この PC のファイルは、管理用のトークンも含めて読める。ベンチマークの試行だけは、権限プロファイルが効くことを確かめてから、見せない場所を塞ぐ）",
		"実際に使われたモデルの確認（出力に載らないので、指定した名前を記録する）",
		"費用の取得（出力に載らないので、不明として扱う）",
		"利用者の共通の AGENTS.md（~/.codex/AGENTS.md）は読み込まれる",
		"会話では、利用者の config.toml のそのほかの設定が読み込まれる（Codex に止める指定が無い）",
	}
	if cfg.Sandbox {
		enforced = append(enforced, "シェルの書き込み先（読むだけの担当は書けない）と、外部への通信の遮断（OS のサンドボックス）")
	} else {
		notEnforced = append(notEnforced, "書き込み先と通信（サンドボックスが無効。読むだけの担当も書ける）")
	}
	if len(cfg.ExtraArgs) > 0 {
		notEnforced = append(notEnforced, "追加の引数（"+strings.Join(cfg.ExtraArgs, " ")+"）による変更")
	}
	return enforced, notEnforced
}
