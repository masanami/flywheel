package harness

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Talk は、起動したまま続ける会話の入出力。会話の記憶はハーネスが持ち、ここは 1 行ずつの形だけを知る。
// 呼び手は 1 つの goroutine から使い、標準出力の行を順に Line へ渡す。
type Talk interface {
	// Open は会話を開く。ready なら、すぐに発言を送れる。そうでなければ Opened を待つ。
	Open() (ready bool, err error)
	Send(prompt string, task json.RawMessage) error
	// Answer は質問への回答。answers が nil なら、答えないと伝える。
	Answer(id string, answers map[string]string) error
	Line(line []byte) ([]TalkEvent, error)
}

// TalkEvent は、どれか 1 つの項目だけを持つ。
type TalkEvent struct {
	Opened  string   // 開いた会話の識別子
	Kept    bool     // 発言を受け取った。この会話は保存され、同じ識別子で再開できる
	Ask     *Ask     // 利用者への質問
	Unasked string   // 取り下げた質問
	Doubted string   // 取り下げられたかもしれない質問。答えは渡せる
	Early   bool     // 発言を渡していないのに、会話が動き始めた（質問、許可の求め、応答）。何も答えていない
	Done    *Outcome // 発言への応答の終わり
	Quota   []Window // ハーネスが知らせた契約枠
}

// Ask は、応答の途中での利用者への質問。答えるまで、応答は終わらない。
type Ask struct {
	ID        string     `json:"id"`
	Questions []Question `json:"questions"`
}

type Question struct {
	Key     string         `json:"key"` // 回答の対応付けに使う
	Text    string         `json:"text"`
	Options []AnswerOption `json:"options"`
	Multi   bool           `json:"multi"`
}

type AnswerOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// TalkCommand は、会話を続けるプロセスの起動の内容。設定の値は 1 回ごとの依頼と同じものを使う。
func TalkCommand(req Request) (argv, env []string, err error) {
	switch req.Harness {
	case "claude":
		argv, err = claudeArgs(req, true)
		// 裏で動く処理の終わりは、発言していないのに応答を始める。どの発言への応答かが分からなくなるので使わせない。
		return argv, append(claudeEnv(req.Env), "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1"), err
	case "codex":
		argv, err = codexTalkArgs(req)
		return argv, req.Env, err
	case "demo":
		exe, err := executable("demo", req.Config)
		return []string{exe, "__demo-talk", req.SessionID, strconv.FormatBool(req.Resume)}, demoEnv(req.Env), err
	}
	return nil, nil, fmt.Errorf("%s では会話を続けられません", req.Harness)
}

// NewTalk は、起動したプロセスの標準入力 w とつなぐ。stderr は失敗の理由を読むためのもの。
func NewTalk(req Request, w io.Writer, stderr func() string) (Talk, error) {
	p := pipe{w}
	switch req.Harness {
	case "claude":
		return &claudeTalk{req: req, pipe: p, stderr: stderr, cost: req.SessionCostUSD, asks: map[string]json.RawMessage{}}, nil
	case "codex":
		return &codexTalk{req: req, pipe: p, calls: map[string]func(json.RawMessage, *codexError) ([]TalkEvent, error){}, asks: map[string]json.RawMessage{}, seen: map[string]map[string]bool{}, turns: map[string]bool{}}, nil
	case "demo":
		return &demoTalk{pipe: p, model: req.Model}, nil
	}
	return nil, fmt.Errorf("%s では会話を続けられません", req.Harness)
}

// TalkExit は、応答の途中でプロセスが終わったときの失敗。
func TalkExit(stderr string, at time.Time) *Failure {
	if f := classify(0, stderr, at); f.Kind != "other" {
		return f
	}
	return &Failure{Kind: "lost", Message: clip("応答の途中でハーネスが終わりました。"+strings.TrimSpace(stderr), 1000)}
}

// NewSessionID は、新しい会話の識別子（UUID）。
func NewSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

const sessionChanged = "前の会話ではなく、別の会話が開きました"

// Strayed は、発言を渡した後に、別の会話が開いていたと分かった失敗。渡す前に分かれば session になる。
const Strayed = "strayed"

type pipe struct{ w io.Writer }

func (p pipe) put(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = p.w.Write(append(b, '\n'))
	return err
}

type object = map[string]any

// decode は 1 行を v へ読む。形の合わない項目は空のままにして、残りを読む。
func decode(line []byte, v any) bool {
	err := json.Unmarshal(line, v)
	var odd *json.UnmarshalTypeError
	return err == nil || errors.As(err, &odd)
}

func fails(kind, message string) []TalkEvent {
	return []TalkEvent{{Done: &Outcome{Error: &Failure{Kind: kind, Message: message}}}}
}

// settle は、終わった応答を元のスキーマと照合する。形に合わないときは、文章だけを返す。
// 会話では同じ発言を送り直さないので、読める応答を捨てない。
func (o *Outcome) settle(schema, output json.RawMessage) {
	if len(output) > 0 && ValidateOutput(schema, output) == nil {
		o.Output = output
	} else if strings.TrimSpace(o.Text) == "" {
		o.Error = &Failure{Kind: "schema", Message: "応答の内容がありませんでした"}
	}
}

// ---- Claude Code（stream-json） ----

const questionTool = "AskUserQuestion"

type claudeTalk struct {
	pipe
	req    Request
	stderr func() string
	cost   float64 // 会話の累計。報告は累計なので、前回との差を今回の費用にする
	model  string
	said   bool                       // 発言を渡した
	active bool                       // 渡した発言への応答が、まだ終わっていない
	known  bool                       // 開いた会話が、頼んだ会話だと確かめた
	asks   map[string]json.RawMessage // 答えを待つ質問の、道具の入力
}

// Open は、再開のときに、開いた会話の識別子を尋ねる。Claude Code は発言を受け取るまで自分からは知らせない。
// 会話が無ければ、答えずに終わる。
func (t *claudeTalk) Open() (bool, error) {
	if !t.req.Resume {
		return true, nil
	}
	return false, t.put(object{"type": "control_request", "request_id": statusRequest, "request": object{"subtype": "get_status"}})
}

const (
	statusRequest = "flywheel-status"
	quotaRequest  = "flywheel-quota"
)

// opened は、開いた会話の識別子 id を確かめる。渡す前に食い違えば、発言はどこにも届いていない。
func (t *claudeTalk) opened(id string) []TalkEvent {
	switch {
	case id == t.req.SessionID:
		t.known = true
		return []TalkEvent{{Opened: id}}
	case t.said:
		return fails(Strayed, sessionChanged)
	}
	return fails("session", sessionChanged)
}

// claudeSession は、get_status への答えから、開いている会話の識別子を読む。
func claudeSession(raw json.RawMessage) string {
	var r struct {
		Sections []struct {
			Rows []struct{ Label, Value string } `json:"rows"`
		} `json:"sections"`
	}
	_ = json.Unmarshal(raw, &r)
	for _, s := range r.Sections {
		for _, x := range s.Rows {
			if strings.EqualFold(x.Label, "Session ID") {
				return x.Value
			}
		}
	}
	return ""
}

// claudeOwner は、出力に付いた会話の識別子。ほかの項目がどんな形でも読む。
func claudeOwner(line []byte) string {
	var l struct {
		ID json.RawMessage `json:"session_id"`
	}
	_ = decode(line, &l)
	var id string
	if len(l.ID) > 0 && json.Unmarshal(l.ID, &id) != nil {
		return string(l.ID) // 文字列でない識別子は、頼んだ会話のものではない
	}
	return id
}

func (t *claudeTalk) Send(prompt string, _ json.RawMessage) error {
	t.model, t.said, t.active = "", true, true
	return t.put(object{"type": "user", "session_id": "", "parent_tool_use_id": nil, "message": object{"role": "user", "content": prompt}})
}

func (t *claudeTalk) reply(id string, response object) error {
	return t.put(object{"type": "control_response", "response": object{"subtype": "success", "request_id": id, "response": response}})
}

func (t *claudeTalk) deny(id, why string) error {
	return t.reply(id, object{"behavior": "deny", "message": why})
}

func (t *claudeTalk) Answer(id string, answers map[string]string) error {
	raw, ok := t.asks[id]
	if !ok {
		return nil // もう取り下げられている
	}
	delete(t.asks, id)
	if answers == nil {
		return t.deny(id, "利用者は答えずに続けることを選びました。いま分かる範囲で進めてください。")
	}
	input := object{}
	if err := json.Unmarshal(raw, &input); err != nil {
		return err
	}
	input["answers"] = answers
	return t.reply(id, object{"behavior": "allow", "updatedInput": input})
}

func (t *claudeTalk) Line(line []byte) ([]TalkEvent, error) {
	var l struct {
		claudeResult
		Type      string  `json:"type"`
		Parent    *string `json:"parent_tool_use_id"`
		RequestID string  `json:"request_id"`
		Message   struct {
			Model string `json:"model"`
		} `json:"message"`
		Request struct {
			Subtype string          `json:"subtype"`
			Tool    string          `json:"tool_name"`
			Input   json.RawMessage `json:"input"`
		} `json:"request"`
		Response struct {
			RequestID string          `json:"request_id"`
			Response  json.RawMessage `json:"response"`
			Error     string          `json:"error"`
		} `json:"response"`
	}
	if id := claudeOwner(line); id != "" && id != t.req.SessionID { // どの知らせでも、エラーの結果でも、食い違いを先に見る
		return t.opened(id), nil
	}
	if !decode(line, &l) {
		return nil, nil
	}
	switch l.Type {
	case "rate_limit_event":
		if ws := claudeQuota(line); len(ws) > 0 {
			return []TalkEvent{{Quota: ws}}, nil
		}
	case "system":
		if l.Subtype != "init" {
			return nil, nil
		}
		if es := t.opened(l.SessionID); !t.said || l.SessionID != t.req.SessionID {
			return es, nil
		}
		return []TalkEvent{{Kept: true}}, nil
	case "control_response":
		if l.Response.RequestID != statusRequest {
			return nil, nil
		}
		id := claudeSession(l.Response.Response)
		if t.known && (id == "" || id == t.req.SessionID) { // もう init で確かめている
			return nil, nil
		}
		if id == "" { // 確かめられないまま渡すと、別の会話に混ざっても止められない
			why := "識別子がありません"
			if e := l.Response.Error; e != "" {
				why = clip(e, 200)
			}
			return fails("session", "この Claude Code では、開いた会話を確かめられません（get_status への返事: "+why+"）"), nil
		}
		return t.opened(id), nil
	case "assistant":
		if !t.active {
			return []TalkEvent{{Early: true}}, nil
		}
		if m := l.Message.Model; l.Parent == nil && m != "" && m != "<synthetic>" {
			t.model = m
		}
	case "control_request":
		if l.Request.Subtype != "can_use_tool" {
			return nil, t.put(object{"type": "control_response", "response": object{"subtype": "error", "request_id": l.RequestID, "error": "unsupported"}})
		}
		if !t.active { // 質問の答えも断りも渡さない
			return []TalkEvent{{Early: true}}, nil
		}
		if qs := claudeQuestions(l.Request.Input); l.Request.Tool == questionTool && len(qs) > 0 {
			t.asks[l.RequestID] = l.Request.Input
			return []TalkEvent{{Ask: &Ask{ID: l.RequestID, Questions: qs}}}, nil
		}
		// 相談で許す操作は増やさない。
		return nil, t.deny(l.RequestID, "相談では許していない操作です。読むだけで分かる範囲で答えてください。")
	case "control_cancel_request":
		if _, ok := t.asks[l.RequestID]; ok {
			delete(t.asks, l.RequestID)
			return []TalkEvent{{Unasked: l.RequestID}}, nil
		}
	case "result":
		t.active = false
		clear(t.asks)
		return []TalkEvent{{Done: t.result(l.claudeResult)}}, nil
	}
	return nil, nil
}

func (t *claudeTalk) result(r claudeResult) *Outcome {
	o := &Outcome{Text: r.Result, SessionID: t.req.SessionID, ModelActual: t.model, Usage: r.usage()}
	if r.CostUSD != nil {
		own := *r.CostUSD
		if own >= t.cost {
			own -= t.cost
		}
		o.CostUSD, t.cost = &own, *r.CostUSD
	}
	switch {
	case r.IsError || r.Subtype != "success":
		o.Error = r.failure(t.stderr(), time.Now())
	case r.SessionID != t.req.SessionID:
		o.Error = &Failure{Kind: Strayed, Message: sessionChanged}
	default:
		out := bytes.TrimSpace(r.Structured)
		if bytes.Equal(out, []byte("null")) {
			out = nil
		}
		o.settle(t.req.Schema, out)
	}
	return o
}

func claudeQuestions(input json.RawMessage) []Question {
	var in struct {
		Questions []struct {
			Question    string         `json:"question"`
			Options     []AnswerOption `json:"options"`
			MultiSelect bool           `json:"multiSelect"`
		} `json:"questions"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var out []Question
	for _, q := range in.Questions {
		if q.Question == "" {
			return nil
		}
		out = append(out, Question{Key: q.Question, Text: q.Question, Options: orNone(q.Options), Multi: q.MultiSelect})
	}
	return out
}

func orNone(o []AnswerOption) []AnswerOption {
	if o == nil {
		return []AnswerOption{}
	}
	return o
}

// ---- Codex（app-server） ----

func codexTalkArgs(req Request) ([]string, error) {
	exe, err := executable("codex", req.Config)
	if err != nil {
		return nil, err
	}
	if req.Access != "read" {
		return nil, fmt.Errorf("access %q の会話は使えません", req.Access)
	}
	argv := []string{exe, "app-server", "-c", `approval_policy="never"`, "-c", "sandbox_mode=" + strconv.Quote(codexSandbox(req)), "-c", `web_search="disabled"`,
		"-c", "project_root_markers=[]", "-c", "features.apps=false",
		// app-server には、利用者の config.toml を読まない指定が無い。1 回ごとの依頼（--ignore-user-config）と
		// 同じになるよう、外へ出る入口を個別に閉じる。MCP サーバは会話を開くときに止める。
		"-c", `model_provider="openai"`, "-c", "notify=[]", "-c", "features.hooks=false", "-c", "features.plugins=false"}
	return append(argv, req.Config.ExtraArgs...), nil
}

func codexSandbox(req Request) string {
	switch {
	case !req.Config.Sandbox:
		return "danger-full-access"
	case req.Access == "write":
		return "workspace-write"
	}
	return "read-only"
}

type codexError struct {
	Message string `json:"message"`
}

type codexTokens struct {
	Input      int64 `json:"inputTokens"`
	Cached     int64 `json:"cachedInputTokens"`
	CacheWrite int64 `json:"cacheWriteInputTokens"`
	Output     int64 `json:"outputTokens"`
}

// under は、累計 n が t より進んでいるか。累計は減らないので、小さいものは前に届いたものの再送か、遅れて届いたもの。
func (t *codexTokens) under(n codexTokens) bool {
	return t == nil || t.Input+t.Output < n.Input+n.Output
}

type codexTalk struct {
	pipe
	req     Request
	next    int
	calls   map[string]func(json.RawMessage, *codexError) ([]TalkEvent, error)
	config  object
	thread  string
	model   string
	active  bool
	turn    string
	prev    string          // 1 つ前のターン
	turns   map[string]bool // このプロセスで発言に対応したターン
	text    string
	total   *codexTokens // 会話の累計。分からない間は nil で、その回は未計測になる
	base    *codexTokens // 前のターンまでの累計
	failure string
	asks    map[string]json.RawMessage // 答えを待つ質問 → 要求の番号
	seen    map[string]map[string]bool // 要求の番号 → 使ったターンと項目
	held    [][]byte                   // いまのターンが決まる前に届いた、この会話の知らせ
}

func (t *codexTalk) call(method string, params any, then func(json.RawMessage, *codexError) ([]TalkEvent, error)) error {
	t.next++
	t.calls[strconv.Itoa(t.next)] = then
	return t.put(object{"id": t.next, "method": method, "params": params})
}

func (t *codexTalk) Open() (bool, error) {
	return false, t.call("initialize", object{"clientInfo": object{"name": "flywheel", "title": "Flywheel", "version": "1"}, "capabilities": object{"experimentalApi": true, "requestAttestation": false}},
		func(_ json.RawMessage, e *codexError) ([]TalkEvent, error) {
			if e != nil {
				return t.refused(e), nil
			}
			if err := t.put(object{"method": "initialized"}); err != nil {
				return nil, err
			}
			// 設定をすべて読めたら尋ねない。答えを返さない Codex でも、読んだ名前を止めて始められる。
			names, complete := codexServers(t.req.Env, t.req.WorkDir)
			if complete {
				t.disable(names)
				return nil, t.open()
			}
			return nil, t.call("config/read", object{"includeLayers": false}, t.withoutMCP)
		})
}

// withoutMCP は、読み取れない書き方のある設定から、Codex 自身に尋ねて MCP サーバの名前を知る。答えが無ければ会話を始めない。
func (t *codexTalk) withoutMCP(raw json.RawMessage, e *codexError) ([]TalkEvent, error) {
	var r struct {
		Config *struct {
			MCP map[string]json.RawMessage `json:"mcp_servers"`
		} `json:"config"`
	}
	if e != nil || json.Unmarshal(raw, &r) != nil || r.Config == nil {
		return fails("other", "Codex の設定にある MCP サーバを止められるか確かめられないため、会話を始めませんでした"), nil
	}
	t.disable(slices.Collect(maps.Keys(r.Config.MCP)))
	return nil, t.open()
}

func (t *codexTalk) disable(servers []string) {
	if len(servers) == 0 {
		return
	}
	off := object{}
	for _, name := range servers {
		off[name] = object{"enabled": false}
	}
	t.config = object{"mcp_servers": off}
}

func (t *codexTalk) open() error {
	config := object{}
	for k, v := range t.config {
		config[k] = v
	}
	if t.req.Effort != "" {
		config["model_reasoning_effort"] = t.req.Effort
	}
	p := object{"cwd": t.req.WorkDir, "approvalPolicy": "never", "sandbox": codexSandbox(t.req), "config": config}
	if t.req.Model != "" {
		p["model"] = t.req.Model
	}
	method := "thread/start"
	if t.req.Resume {
		method, p["threadId"], p["excludeTurns"] = "thread/resume", t.req.SessionID, true
	} else {
		t.total = &codexTokens{}
	}
	return t.call(method, p, func(raw json.RawMessage, e *codexError) ([]TalkEvent, error) {
		if e != nil {
			return t.refused(e), nil
		}
		var r struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
			Model string `json:"model"`
		}
		if err := json.Unmarshal(raw, &r); err != nil || r.Thread.ID == "" {
			return fails("other", "Codex が会話の識別子を返しませんでした"), nil
		}
		if t.req.Resume && r.Thread.ID != t.req.SessionID {
			return fails("session", sessionChanged), nil
		}
		t.thread, t.model = r.Thread.ID, cmp.Or(r.Model, t.req.Model)
		// 契約枠を読む。モデルは呼ばない。答えが無くても会話は進め、会話を進める要求の番号とも混ぜない。
		t.calls[strconv.Quote(quotaRequest)] = func(raw json.RawMessage, _ *codexError) ([]TalkEvent, error) {
			if ws := codexQuota(raw); len(ws) > 0 {
				return []TalkEvent{{Quota: ws}}, nil
			}
			return nil, nil
		}
		return []TalkEvent{{Opened: t.thread}}, t.put(object{"id": quotaRequest, "method": "account/rateLimits/read", "params": object{"excludeResetCreditDetails": true}})
	})
}

func (t *codexTalk) refused(e *codexError) []TalkEvent {
	return []TalkEvent{{Done: &Outcome{Error: classify(0, e.Message, time.Now())}}}
}

func (t *codexTalk) Send(prompt string, _ json.RawMessage) error {
	t.active, t.prev, t.turn, t.text, t.failure, t.base, t.held = true, cmp.Or(t.turn, t.prev), "", "", "", t.total, nil
	p := object{"threadId": t.thread, "input": []object{{"type": "text", "text": prompt, "text_elements": []any{}}}}
	if t.req.Model != "" {
		p["model"] = t.req.Model
	}
	if t.req.Effort != "" {
		p["effort"] = t.req.Effort
	}
	if len(t.req.Schema) > 0 {
		wire, err := codexSchema(t.req.Schema)
		if err != nil {
			return err
		}
		p["outputSchema"] = wire
	}
	return t.call("turn/start", p, func(raw json.RawMessage, e *codexError) ([]TalkEvent, error) {
		if e != nil {
			t.active = false
			return t.release(t.refused(e))
		}
		var r struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		_ = decode(raw, &r)
		if r.Turn.ID == "" { // どの応答を待てばよいか分からない
			return nil, errors.New("Codex が、発言への応答の識別子を返しませんでした")
		}
		t.turns[r.Turn.ID] = true
		t.turn = r.Turn.ID // 発言に対応するターンは、この返事だけで決める。知らせには前のターンのものも混ざる
		return t.release([]TalkEvent{{Kept: true}})
	})
}

// release は、取っておいた知らせを届いた順に読み、es に続ける。
func (t *codexTalk) release(es []TalkEvent) ([]TalkEvent, error) {
	held := t.held
	t.held = nil
	for _, line := range held {
		more, err := t.Line(line)
		if err != nil {
			return nil, err
		}
		es = append(es, more...)
	}
	return es, nil
}

func (t *codexTalk) Answer(id string, answers map[string]string) error {
	req, ok := t.asks[id]
	if !ok {
		return nil
	}
	delete(t.asks, id)
	out := object{}
	for k, v := range answers {
		out[k] = object{"answers": []string{v}}
	}
	return t.put(object{"id": req, "result": object{"answers": out}})
}

type codexItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (t *codexTalk) Line(line []byte) ([]TalkEvent, error) {
	var l struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
		Params struct {
			ThreadID  string          `json:"threadId"`
			TurnID    string          `json:"turnId"`
			RequestID json.RawMessage `json:"requestId"`
			Turn      struct {
				ID     string      `json:"id"`
				Status string      `json:"status"`
				Error  *codexError `json:"error"`
				Items  []codexItem `json:"items"`
			} `json:"turn"`
			ItemID     string    `json:"itemId"`
			Item       codexItem `json:"item"`
			TokenUsage struct {
				Total codexTokens `json:"total"`
			} `json:"tokenUsage"`
			Error     *codexError `json:"error"`
			Questions []struct {
				ID       string         `json:"id"`
				Question string         `json:"question"`
				IsSecret bool           `json:"isSecret"`
				Options  []AnswerOption `json:"options"`
			} `json:"questions"`
		} `json:"params"`
	}
	if !decode(line, &l) {
		return nil, nil
	}
	p := l.Params
	if l.Method == "" {
		then := t.calls[string(l.ID)]
		delete(t.calls, string(l.ID))
		if then == nil {
			return nil, nil
		}
		var e *codexError
		if len(l.Error) > 0 && string(l.Error) != "null" {
			e = &codexError{}
			if json.Unmarshal(l.Error, e) != nil || e.Message == "" {
				e.Message = string(l.Error)
			}
		}
		return then(l.Result, e)
	}
	if t.active && t.turn == "" && p.ThreadID == t.thread { // 前のターンのものかもしれないので、決まってから読む
		t.held = append(t.held, slices.Clone(line))
		return nil, nil
	}
	if l.Method == "account/rateLimits/updated" { // 契約全体の知らせで、会話の進みとは関係しない
		if ws := codexQuota(line); len(ws) > 0 {
			return []TalkEvent{{Quota: ws}}, nil
		}
		return nil, nil
	}
	if len(l.ID) > 0 {
		id, by := "codex-"+strings.Trim(string(l.ID), `"`), p.TurnID+" "+p.ItemID
		again := p.TurnID != "" && t.seen[id][by]
		if t.seen[id] == nil {
			t.seen[id] = map[string]bool{}
		}
		t.seen[id][by] = true
		if _, waiting := t.asks[id]; waiting || again {
			return nil, nil // 同じ要求の再送。返事をすると、利用者の答えより先に届く
		}
	}
	// どの会話のものでも、発言を渡していない間の応答や、道具の要求には、答えも断りも渡さない。
	if !t.active && (l.Method == "turn/started" || len(l.ID) > 0 && (strings.HasPrefix(l.Method, "item/") || l.Method == "execCommandApproval" || l.Method == "applyPatchApproval")) {
		if t.turns[cmp.Or(p.TurnID, p.Turn.ID)] {
			return nil, nil // もう終わったターンのものの再送
		}
		return []TalkEvent{{Early: true}}, nil
	}
	old := p.TurnID != "" && p.TurnID != t.turn
	if len(l.ID) > 0 && old && p.ThreadID == t.thread {
		return nil, nil // 番号は使い回されることがある。断ると、同じ番号のいまの質問への返事になる
	}
	if len(l.ID) > 0 { // ハーネスからの要求。答えないと待ち続けるので、必ず返す
		// 尋ねると実行枠を返すので、いまの応答からの質問だけを受け付ける。
		if l.Method == "item/tool/requestUserInput" && p.ThreadID == t.thread && p.TurnID == t.turn {
			ask := &Ask{ID: "codex-" + strings.Trim(string(l.ID), `"`)}
			for _, q := range p.Questions {
				if q.IsSecret || q.ID == "" || q.Question == "" {
					ask = nil // 秘密は記録に残るので尋ねさせない
					break
				}
				ask.Questions = append(ask.Questions, Question{Key: q.ID, Text: q.Question, Options: orNone(q.Options)})
			}
			if ask != nil && len(ask.Questions) > 0 {
				t.asks[ask.ID] = slices.Clone(l.ID)
				return []TalkEvent{{Ask: ask}}, nil
			}
		}
		switch l.Method {
		case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
			return nil, t.put(object{"id": l.ID, "result": object{"decision": "decline"}})
		}
		return nil, t.put(object{"id": l.ID, "error": object{"code": -32601, "message": "unsupported"}})
	}
	if p.ThreadID != t.thread {
		return nil, nil
	}
	mine := t.active && !old
	switch l.Method {
	case "thread/tokenUsage/updated":
		if old && (!t.active && t.turn != "" || t.prev != "" && p.TurnID != t.prev) {
			return nil, nil // いまの基準を決められるのは、1 つ前のターンか、再開の直後に届く前回までの累計だけ
		}
		total := p.TokenUsage.Total
		if old && t.base.under(total) { // いまのターンの累計より後に届いても、基準にする
			t.base = &total
		}
		if t.total.under(total) {
			t.total = &total
		}
	case "error":
		if mine && p.Error != nil {
			t.failure = p.Error.Message // 再接続の途中経過も届くので、これだけでは失敗にしない
		}
	case "item/completed":
		if mine && p.Item.Type == "agentMessage" && p.Item.Text != "" {
			t.text = p.Item.Text
		}
	case "serverRequest/resolved":
		id := "codex-" + strings.Trim(string(p.RequestID), `"`)
		if _, ok := t.asks[id]; ok {
			if len(t.seen[id]) > 1 { // ターンは書かれていない。前に同じ番号を使った要求のものかもしれない
				return []TalkEvent{{Doubted: id}}, nil
			}
			delete(t.asks, id)
			return []TalkEvent{{Unasked: id}}, nil
		}
	case "turn/completed":
		if !t.active || p.Turn.ID != t.turn {
			return nil, nil
		}
		t.active = false
		clear(t.asks)
		for _, i := range p.Turn.Items {
			if t.text == "" && i.Type == "agentMessage" {
				t.text = i.Text
			}
		}
		// 出力に費用は載らないので、未計測のまま返す。
		o := &Outcome{Text: t.text, SessionID: t.thread, ModelActual: t.model}
		if t.base != nil && t.total != nil && *t.total != *t.base {
			n, b := t.total, t.base
			o.Usage = &Usage{InputTokens: (n.Input - n.Cached - n.CacheWrite) - (b.Input - b.Cached - b.CacheWrite),
				CacheReadTokens: n.Cached - b.Cached, CacheWriteTokens: n.CacheWrite - b.CacheWrite, OutputTokens: n.Output - b.Output}
		}
		if t.base != nil && t.total != nil && *t.total == *t.base {
			t.total = nil // 失敗や中断でも、このターンが使った量は分からない。届くまで、次の基準は決められない
		}
		if p.Turn.Status != "completed" {
			if p.Turn.Error != nil {
				t.failure = p.Turn.Error.Message
			}
			o.Error = classify(0, cmp.Or(t.failure, p.Turn.Status), time.Now())
			return []TalkEvent{{Done: o}}, nil
		}
		out, err := codexOutput(t.req.Schema, t.text)
		if err != nil {
			out = nil
		}
		o.settle(t.req.Schema, out)
		return []TalkEvent{{Done: o}}, nil
	}
	return nil, nil
}

// ---- 試験用の代役 ----

type demoTalk struct {
	pipe
	model string
}

func (t *demoTalk) Open() (bool, error) { return true, nil }

func (t *demoTalk) Send(_ string, task json.RawMessage) error { return t.put(object{"say": task}) }

func (t *demoTalk) Answer(id string, answers map[string]string) error {
	return t.put(object{"answer": answers, "id": id})
}

func (t *demoTalk) Line(line []byte) ([]TalkEvent, error) {
	var l struct {
		Session string          `json:"session"`
		Error   *Failure        `json:"error"`
		Ask     *Ask            `json:"ask"`
		Output  json.RawMessage `json:"output"`
	}
	if json.Unmarshal(line, &l) != nil {
		return nil, nil
	}
	switch {
	case l.Error != nil:
		return []TalkEvent{{Done: &Outcome{Error: l.Error}}}, nil
	case l.Session != "":
		return []TalkEvent{{Kept: true}}, nil
	case l.Ask != nil:
		return []TalkEvent{{Ask: l.Ask}}, nil
	case len(l.Output) > 0:
		return []TalkEvent{{Done: &Outcome{Output: l.Output, ModelActual: t.model}}}, nil
	}
	return nil, nil
}
