package invoker

// このファイルは、会話の単位の実行の標準入出力の形（stream-json・control_request・control_response）を持つ。
// 形は実物の写し（testdata の chat_host_*）に合わせる。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

const (
	chatQuestionTool = "AskUserQuestion"
	// chatDefaultDenyMessage は、断るときに添える文が無い場合の文（実行エンジンは断りの文を求める）。
	chatDefaultDenyMessage = "オーナーがこの操作を断りました。"
)

// conversationLine は stream-json の 1 行から、読むものだけを取り出す。
type conversationLine struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	// CompactResult・CompactError は、圧縮の結果を知らせる状態の行（system / status）が持つ。
	CompactResult string `json:"compact_result"`
	CompactError  string `json:"compact_error"`
	// ParentToolUseID は、サブエージェントの中の行で非 null になる。
	ParentToolUseID *string `json:"parent_tool_use_id"`
	// UUID・IsReplay は、標準入力から受けた発言を読んだときに返す行（--replay-user-messages）が持つ。
	UUID     string `json:"uuid"`
	IsReplay bool   `json:"isReplay"`
	Message  struct {
		// Content は塊の配列か、文字列（文字列の行からは何も読まない）。
		Content json.RawMessage `json:"content"`
		Model   string          `json:"model"`
		Usage   *chatInputUsage `json:"usage"`
	} `json:"message"`
	ModelUsage map[string]struct {
		ContextWindow int64 `json:"contextWindow"`
	} `json:"modelUsage"`
	ControlResponse controlResponse `json:"response"`

	// 終わりの行（type: result）。
	IsError      bool     `json:"is_error"`
	Result       string   `json:"result"`
	Errors       []string `json:"errors"`
	TotalCostUSD *float64 `json:"total_cost_usd"`

	// 制御の行（type: control_request・control_cancel_request）。
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype                 string          `json:"subtype"`
		ToolName                string          `json:"tool_name"`
		Input                   json.RawMessage `json:"input"`
		RequiresUserInteraction bool            `json:"requires_user_interaction"`
	} `json:"request"`
}

// contentBlock は発言の中身の塊 1 つ。
type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	// Content は道具の結果の中身（全文の読み取りだけが使う。途中の分へは渡さない）。
	Content json.RawMessage `json:"content"`
}

func contentBlocks(raw json.RawMessage) []contentBlock {
	var out []contentBlock
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

// pendingRequest は答えを待っている確認の要求。input は受けた道具の入力のままで、許すときはそのまま返す。
type pendingRequest struct {
	kind  core.ChatPromptKind
	input json.RawMessage
}

// conversationStream はプロセス 1 つの出力を読み、途中の分を順に呼び出し元へ渡す。1 つの goroutine だけが使う。
type conversationStream struct {
	c      *conversation
	ev     core.ChatConversationEvents
	resume bool
	stderr *syncBuffer

	started bool
	// ended は、返事の終わりを 1 回でも渡したか。
	ended bool
	// tools は渡した道具の使い始めのうち、結果をまだ渡していないもの。
	tools map[string]bool
	usage *core.ChatUsage
	// compact は、頼んだ圧縮の終わりの行までに読んだ、完了と失敗の見分けの材料。圧縮を頼んでいない間は使わない。
	compact compactProgress
}

// read は管が終わるまで 1 行ずつ読む。JSON でない行は読み飛ばす。
func (s *conversationStream) read(br *bufio.Reader) {
	for {
		raw, readErr := br.ReadBytes('\n')
		if line := bytes.TrimSpace(raw); len(line) > 0 {
			// 発言の後の最初の行は、途中の分にならない行でも知らせる（発言が読まれたしるし）。
			if s.c.heardArmed.CompareAndSwap(true, false) && s.ev.OutputAfterSend != nil {
				s.ev.OutputAfterSend()
			}
			var l conversationLine
			if json.Unmarshal(line, &l) == nil {
				s.handle(l, string(line))
			}
		}
		if readErr != nil {
			return
		}
	}
}

func (s *conversationStream) handle(l conversationLine, raw string) {
	if s.c.compacting.Load() && s.handleDuringCompact(l, raw) {
		return
	}
	switch l.Type {
	case "system":
		if l.Subtype == "compact_boundary" {
			s.usage = nil
		}
		if l.Subtype == "init" && !s.started {
			s.started = true
			if s.ev.Started != nil {
				s.ev.Started()
			}
		}
	case "assistant":
		if l.ParentToolUseID == nil {
			if l.Message.Model != "" && l.Message.Model != "<synthetic>" {
				s.usage = &core.ChatUsage{Model: l.Message.Model, MeasuredAt: time.Now()}
				if tokens, ok := l.Message.Usage.inputTokens(); ok {
					s.usage.InputTokens = tokens
					// -1 marks an input count known but the window not yet received.
					s.usage.ContextWindow = -1
				}
			}
			s.assistant(contentBlocks(l.Message.Content))
		}
	case "user":
		if l.ParentToolUseID == nil {
			if l.IsReplay {
				s.replayed(l.UUID)
				return
			}
			s.toolResults(contentBlocks(l.Message.Content))
		}
	case "control_response":
		s.c.receiveControl(l.ControlResponse)
	case "control_request":
		s.control(l)
	case "control_cancel_request":
		// 答えを待っていない確認（知らない識別・答え済み）の取り下げは、呼び出し元へ渡さない。
		if s.c.dropRequest(l.RequestID) && s.ev.PromptCancelled != nil {
			s.ev.PromptCancelled(l.RequestID)
		}
	case "result":
		end := s.classify(l, raw)
		if end.State != core.ChatStateDone && s.c.hasAdditions() {
			// Claude Code は、読んでいない追加の指示を、返事の後に次の返事として読む。失敗で終わった返事の後に
			// 意図しない次の返事を始めないよう、プロセスを止める（会話は次の発言で続きから起動する）。
			_ = s.c.kill()
		}
		if s.usage != nil {
			if s.usage.ContextWindow == -1 {
				s.usage.ContextWindow = l.ModelUsage[s.usage.Model].ContextWindow
			}
			if s.usage.ContextWindow < 0 {
				s.usage.ContextWindow = 0
			}
			s.usage.Effort = s.c.actualEffort()
			end.Usage = s.usage
			s.usage = nil
		}
		s.replyEnded(end)
	}
}

// compactProgress は、圧縮を頼んでから終わりの行までに読んだもの。
type compactProgress struct {
	// boundary は圧縮の完了のしるし（system / compact_boundary）が届いたか。
	boundary bool
	// result・errorText は状態の行の compact_result と compact_error（無ければ空）。
	result    string
	errorText string
	// stdout は <local-command-stdout> の中の文（札を外したもの）。
	stdout string
}

// compactReasonLimit は圧縮の失敗の理由の長さの上限（コードポイント）。
const compactReasonLimit = 1000

// handleDuringCompact は、圧縮を頼んだ後の行を読む。要約の文・コマンドの出力・道具の行は、返事の本文や道具の一覧
// として渡さないので、読んだ行を true で消費する。確認の要求・取り下げ・制御の応答は、ふだんの読み方に任せる
// （false）。圧縮の終わりの行（type: result）は圧縮の終わりとして渡す。
func (s *conversationStream) handleDuringCompact(l conversationLine, raw string) bool {
	switch l.Type {
	case "system":
		switch l.Subtype {
		case "compact_boundary":
			s.compact.boundary = true
		case "status":
			if l.CompactResult != "" {
				s.compact.result, s.compact.errorText = l.CompactResult, l.CompactError
			}
		case "init":
			return false // 会話の始まりの行は、ふだんどおり読む。
		}
		return true
	case "assistant":
		return true // 圧縮の失敗の文（実行エンジンが差し込む文）も、返事の本文や道具の一覧にしない。
	case "user":
		if l.ParentToolUseID != nil {
			return true
		}
		if text := localCommandStdout(l.Message.Content); text != "" {
			s.compact.stdout = text
		}
		return true
	case "result":
		s.compactEnded(l, raw)
		return true
	}
	return false
}

// compactEnded は圧縮の終わりの行から終わり方を決めて渡す。完了は、完了のしるしが届き、状態の行が失敗を知らせて
// おらず、終わりの行が誤りでない成功のときだけ。終わりの行が成功の形でも、しるしが無ければ失敗にする。利用上限と
// 会話が無いことは、返事と同じ見分け方（classify）で決める。
func (s *conversationStream) compactEnded(l conversationLine, raw string) {
	reason := firstNonEmpty(s.compact.errorText, l.Result, strings.Join(l.Errors, "\n"), s.compact.stdout)
	end := s.classify(l, raw)
	switch end.State {
	case core.ChatStateSessionLost:
	case core.ChatStateDone:
		if s.compact.boundary && (s.compact.result == "" || s.compact.result == "success") {
			end.ErrorSummary = ""
		} else if core.IsRateLimited(s.compact.errorText) {
			end.State, end.ErrorSummary = core.ChatStateRateLimited, cutRunes(reason, compactReasonLimit)
		} else {
			end.State, end.ErrorSummary = core.ChatStateFailed, cutRunes(reason, compactReasonLimit)
		}
	default:
		end.ErrorSummary = cutRunes(reason, compactReasonLimit)
	}
	if end.State != core.ChatStateDone && s.c.hasAdditions() {
		_ = s.c.kill() // 返事の終わりと同じ。読んでいない追加の指示から、意図しない次の返事を始めさせない。
	}
	s.usage = nil
	s.compact = compactProgress{}
	s.replyEnded(end)
}

// localCommandStdout は、利用者の行の中身が <local-command-stdout>…</local-command-stdout> だけなら、札を外した
// 中の文を返す。そうでなければ空。
func localCommandStdout(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) != nil {
		return ""
	}
	inner, ok := strings.CutPrefix(strings.TrimSpace(text), localCommandStdoutOpen)
	if !ok {
		return ""
	}
	inner, ok = strings.CutSuffix(inner, localCommandStdoutClose)
	if !ok {
		return ""
	}
	return strings.TrimSpace(inner)
}

const (
	localCommandStdoutOpen  = "<local-command-stdout>"
	localCommandStdoutClose = "</local-command-stdout>"
)

// cutRunes は s を n 文字（コードポイント）までにする。
func cutRunes(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

// replayed は、標準入力から受けた発言を読んだ行を扱う。Steer で渡した追加の指示なら、進行中の返事の途中で
// 読んだか、前の返事の後に次の返事として読んだ（その返事が始まった）かを知らせる。ほかの発言は何もしない。
func (s *conversationStream) replayed(ref string) {
	if ref == "" || !s.c.additionRead(ref) {
		return
	}
	intoReply := s.c.awaiting.Load()
	if !intoReply {
		// 次の返事が始まった。その返事の終わりを渡すまで、返事の途中として扱う。
		s.c.awaiting.Store(true)
	}
	if s.ev.AdditionRead != nil {
		s.ev.AdditionRead(ref, intoReply)
	}
}

func (s *conversationStream) assistant(blocks []contentBlock) {
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) != "" && s.ev.Speech != nil {
				s.ev.Speech(b.Text)
			}
		case "tool_use":
			if b.ID == "" || b.Name == "" || s.tools[b.ID] {
				continue
			}
			s.tools[b.ID] = true
			if s.ev.ToolStarted != nil {
				s.ev.ToolStarted(core.ChatToolUse{ID: b.ID, Tool: b.Name, Target: toolTargetLine(b.Name, b.Input)})
			}
		}
	}
}

func (s *conversationStream) toolResults(blocks []contentBlock) {
	for _, b := range blocks {
		if b.Type != "tool_result" || !s.tools[b.ToolUseID] {
			continue
		}
		delete(s.tools, b.ToolUseID)
		if s.ev.ToolFinished != nil {
			s.ev.ToolFinished(b.ToolUseID, !b.IsError)
		}
	}
}

// control は実行エンジンからの要求を扱う。サブエージェントの中の道具の確認も、オーナーが答えるので渡す。
func (s *conversationStream) control(l conversationLine) {
	if l.RequestID == "" {
		return
	}
	if l.Request.Subtype != "can_use_tool" || l.Request.ToolName == "" {
		// 答えないと実行エンジンが待ち続けるので、扱えないと返す。
		line, err := jsonLine(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "error", "request_id": l.RequestID, "error": "unsupported control request",
		}})
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), chatReplyWriteTimeout)
		defer cancel()
		_ = s.c.write(ctx, line)
		return
	}
	req := promptRequest(l)
	s.c.addPending(req.RequestID, pendingRequest{kind: req.Kind, input: l.Request.Input})
	if s.ev.Prompt != nil {
		s.ev.Prompt(req)
	}
}

// promptRequest は確認の行を core の形にする。AskUserQuestion で requires_user_interaction が真のものは問い、
// ほかは許可の確認。問いの中身が読めない場合も、オーナーが断れるように許可の確認にする。
func promptRequest(l conversationLine) core.ChatPromptRequest {
	req := core.ChatPromptRequest{RequestID: l.RequestID, Kind: core.ChatPromptPermission, Tool: l.Request.ToolName}
	if l.Request.ToolName == chatQuestionTool && l.Request.RequiresUserInteraction {
		if qs := promptQuestions(l.Request.Input); len(qs) > 0 {
			req.Kind, req.Questions = core.ChatPromptQuestion, qs
			return req
		}
	}
	req.Target = promptTarget(l.Request.ToolName, l.Request.Input)
	return req
}

func promptQuestions(input json.RawMessage) []core.ChatQuestion {
	var in struct {
		Questions []struct {
			Question string `json:"question"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
			MultiSelect bool `json:"multiSelect"`
		} `json:"questions"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var out []core.ChatQuestion
	for _, q := range in.Questions {
		if q.Question == "" {
			return nil
		}
		cq := core.ChatQuestion{Question: q.Question, Options: []core.ChatQuestionOption{}, MultiSelect: q.MultiSelect}
		for _, o := range q.Options {
			cq.Options = append(cq.Options, core.ChatQuestionOption{Label: o.Label, Description: o.Description})
		}
		out = append(out, cq)
	}
	return out
}

// promptTarget は許可の確認の対象の全文。Bash はコマンドの全文、ほか（コマンドが読めない Bash を含む）は道具の
// 入力の JSON。オーナーが何を許すかを見て決めるので、切らない。Bash の入力に command と description のほかの
// 項目（裏で実行する・サンドボックスを外すなどの指定）があれば、コマンドの全文の後に、空行を挟んで「指定: 」と
// それらの項目だけの JSON を続ける（「許可する」は入力の全体を許すので、見えない指定を残さない）。
func promptTarget(tool string, input json.RawMessage) string {
	if tool == "Bash" {
		if cmd, ok := inputString(input, "command"); ok {
			if extra := bashExtraInput(input); extra != "" {
				return cmd + "\n\n" + bashExtraLabel + extra
			}
			return cmd
		}
	}
	return compactJSON(input)
}

// bashExtraLabel は、確認の対象の中で、コマンドのほかの指定の JSON の前に置く見出し。
const bashExtraLabel = "指定: "

// bashExtraInput は Bash の入力から command と description を除いた項目だけの JSON（キーの辞書順）。ほかの項目が
// 無ければ空。名前はちょうど一致で比べる（大文字と小文字の違うキーは、ほかの項目として見せる）。
func bashExtraInput(input json.RawMessage) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	delete(m, "command")
	delete(m, "description")
	if len(m) == 0 {
		return ""
	}
	// 入力の JSON の見せ方（compactJSON）と同じく、<・>・& を書き換えない。
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(m) != nil {
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// inputString は道具の入力から、名前が key とちょうど一致する文字列の値を返す。構造体へ読むと大文字と小文字の
// 違うキーも一致し、実行される値と違う値を見せうるので、map で読む。
func inputString(input json.RawMessage, key string) (string, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return "", false
	}
	var v string
	if raw, ok := m[key]; !ok || json.Unmarshal(raw, &v) != nil || v == "" {
		return "", false
	}
	return v, true
}

func compactJSON(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}

// toolTargetKeys は道具の一覧の対象の 1 行にする入力の項目。ここに無い道具の対象は空。
var toolTargetKeys = map[string]string{
	"Bash": "command",
	"Read": "file_path", "Write": "file_path", "Edit": "file_path", "MultiEdit": "file_path",
	"NotebookRead": "notebook_path", "NotebookEdit": "notebook_path",
	"Grep": "pattern", "Glob": "pattern", "WebSearch": "query", "ToolSearch": "query",
	"Skill": "skill",
	"Task":  "description", "Agent": "description",
}

var lineBreaks = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// toolTargetLine は道具の一覧の対象の 1 行（長さの切り詰めは core が行う）。
func toolTargetLine(tool string, input json.RawMessage) string {
	key, ok := toolTargetKeys[tool]
	if !ok {
		return ""
	}
	v, _ := inputString(input, key)
	return lineBreaks.Replace(v)
}

// classify は返事の終わりの行から終わり方を決める。判別には subtype と is_error を使い、自由記述は、続きの会話が
// 無いことの見分けと枠超過の判定（core.IsRateLimited へそのまま渡す）にだけ使う。ターン数の上限は指定しないので、
// limit にはしない。費用は実行エンジンが返した累計をそのまま渡す。
func (s *conversationStream) classify(l conversationLine, raw string) core.ChatReplyEnd {
	end := core.ChatReplyEnd{State: core.ChatStateDone, CostTotalUSD: l.TotalCostUSD}
	if !l.IsError && l.Subtype == "success" {
		return end
	}
	summary := firstNonEmpty(l.Result, strings.Join(l.Errors, "\n"), s.stderr.String(), l.Subtype, "invoker: the chat reply failed")
	switch {
	case s.sessionLost(raw):
		end.State, end.ErrorSummary = core.ChatStateSessionLost, sessionLostMarker
	case core.IsRateLimited(l.Result) || core.IsRateLimited(s.stderr.String()):
		end.State, end.ErrorSummary = core.ChatStateRateLimited, summary
	default:
		end.State, end.ErrorSummary = core.ChatStateFailed, summary
	}
	return end
}

// sessionLost は、続きの起動で会話が始まらないまま、会話が無い旨が text に出たかを返す。
func (s *conversationStream) sessionLost(text string) bool {
	return s.resume && !s.started && strings.Contains(text, sessionLostMarker)
}

func (s *conversationStream) replyEnded(end core.ChatReplyEnd) {
	s.ended = true
	s.c.awaiting.Store(false)
	s.c.compacting.Store(false)
	// プロセスは返事をまたいで動くので、終わった返事の標準エラーを、後の返事の判定に使わない。
	s.stderr.Reset()
	if s.ev.ReplyEnded != nil {
		s.ev.ReplyEnded(end)
	}
}

// exit はプロセスの終わりを渡す。終わりの行が無いまま、会話が無いことか枠超過が標準エラーにだけ出て終わった
// 場合は、先に返事の終わりを渡す（プロセスの終わりだけでは、呼び出し元が見分けられない）。
func (s *conversationStream) exit(waitErr error, stderr string) {
	if waitErr != nil && (!s.ended || s.c.awaiting.Load()) {
		switch {
		case s.sessionLost(stderr):
			s.replyEnded(core.ChatReplyEnd{State: core.ChatStateSessionLost, ErrorSummary: sessionLostMarker})
		case core.IsRateLimited(stderr):
			s.replyEnded(core.ChatReplyEnd{State: core.ChatStateRateLimited, ErrorSummary: s.exitSummary(stderr)})
		}
	}
	if s.c.compacting.Load() && (!s.ended || s.c.awaiting.Load()) {
		// 圧縮の終わりの行が届かないままプロセスが終わった。失敗として渡す（理由は、その終わり方）。
		s.compact = compactProgress{}
		s.replyEnded(core.ChatReplyEnd{State: core.ChatStateFailed, ErrorSummary: cutRunes(compactExitReason(waitErr, stderr), compactReasonLimit)})
	}
	var exit core.ChatExit
	if waitErr != nil {
		exit.ErrorSummary = firstNonEmpty(stderr, waitErr.Error())
	}
	if s.ev.Exited != nil {
		s.ev.Exited(exit)
	}
}

// exitSummary は、プロセスの終わりで返事の終わりを渡すときの理由。圧縮の間は 1,000 文字までに切る。
func (s *conversationStream) exitSummary(text string) string {
	if s.c.compacting.Load() {
		return cutRunes(text, compactReasonLimit)
	}
	return text
}

// compactExitReason は、圧縮の途中でプロセスが終わったときの理由の文。
func compactExitReason(waitErr error, stderr string) string {
	const base = "実行エンジンが途中で終わりました"
	switch detail := firstNonEmpty(stderr, errString(waitErr)); detail {
	case "":
		return base
	default:
		return base + "（" + detail + "）"
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// compactLine は圧縮を頼む行。文は /compact か /compact <残してほしいこと> だけ（chatCompactText）。
func compactLine(keep string) ([]byte, error) {
	return jsonLine(map[string]any{"type": "user", "message": map[string]any{
		"role": "user", "content": chatCompactText(keep),
	}})
}

// jsonLine は v を標準入力へ送る 1 行にする。
func jsonLine(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// utteranceLine は発言を送る行。
func utteranceLine(u core.ChatUtterance) ([]byte, error) {
	return jsonLine(map[string]any{"type": "user", "message": map[string]any{
		"role": "user", "content": chatUtteranceText(u.Text, u.Viewing, u.FlywheelTexts),
	}})
}

// answerLine は確認への答えを送る行。許す答えは、受けた入力をそのまま（問いは answers を足して）返し、その 1 回
// だけを許す。許可の書き足し（updatedPermissions）は組み立てない。断る答えは、どちらの種類の確認にも返せる。
func answerLine(requestID string, req pendingRequest, a core.ChatPromptAnswer) ([]byte, error) {
	var response map[string]any
	switch {
	case a.Decision == core.ChatDecisionDeny && a.Answers == nil:
		message := a.Message
		if message == "" {
			message = chatDefaultDenyMessage
		}
		response = map[string]any{"behavior": "deny", "message": message}
	case a.Decision == core.ChatDecisionAllow && a.Answers == nil && req.kind == core.ChatPromptPermission:
		response = map[string]any{"behavior": "allow", "updatedInput": req.input}
	case a.Decision == "" && len(a.Answers) > 0 && req.kind == core.ChatPromptQuestion:
		var input map[string]any
		dec := json.NewDecoder(bytes.NewReader(req.input))
		dec.UseNumber()
		if err := dec.Decode(&input); err != nil || input == nil {
			return nil, errors.New("invoker: the question input is not a JSON object")
		}
		input["answers"] = a.Answers
		response = map[string]any{"behavior": "allow", "updatedInput": input}
	default:
		return nil, fmt.Errorf("invoker: the answer does not fit the %s prompt", req.kind)
	}
	return jsonLine(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": requestID, "response": response,
	}})
}
