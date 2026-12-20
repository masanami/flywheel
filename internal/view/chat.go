package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは画面の対話の欄の JSON の形を持つ（docs/features/core-redesign-s4d.md S4d-1「API」・
// docs/features/chat-session.md「画面・API設計」）。対話の欄の口の入出力と、課題の詳細の紐づいた会話が、ここの型を共有する。

// ChatState は欄の全体の状態。返事が進行中なら replying、そうでなければ idle。
const (
	ChatStateIdle     = "idle"
	ChatStateReplying = "replying"
)

// ChatViewing は発言を送ったときに欄が見せていたもの。見ていなかった項目は null。
type ChatViewing struct {
	ChallengeID *string `json:"challenge_id"`
	TaskID      *string `json:"task_id"`
	Title       *string `json:"title"`
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ChatActivity は返事の道具の一覧の要素 1 つ。id は道具の使用の識別（過去の行から読み替えた要素では空）、
// state は running・ok・error。
type ChatActivity struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Target string `json:"target"`
	Tool   string `json:"tool"`
}

// ChatQuestionOption は問いの選択肢 1 つ。
type ChatQuestionOption struct {
	Description string `json:"description"`
	Label       string `json:"label"`
}

// ChatQuestion は問い 1 つ。
type ChatQuestion struct {
	MultiSelect bool                 `json:"multi_select"`
	Options     []ChatQuestionOption `json:"options"`
	Question    string               `json:"question"`
}

// ChatPromptAnswer は確認の答えの結果。許可の確認は decision（allow・deny）と message（添えた文。無ければ null）を
// 持ち answers は null、問いは answers（問いの文ごとの答えの文）を持ち decision と message は null。
type ChatPromptAnswer struct {
	Answers  map[string]string `json:"answers" ts:"nullable"`
	Decision *string           `json:"decision"`
	Message  *string           `json:"message"`
}

// ChatPromptPosition は問いが返事のどこで出たか。body_chars は問いより前に出た返事の本文の文字数（Unicode の
// コードポイントの数。区切りの空行を含む）、activity_count は問いより前に使い始めた道具の数（状態は問わない）。
type ChatPromptPosition struct {
	ActivityCount int `json:"activity_count"`
	BodyChars     int `json:"body_chars"`
}

// ChatPrompt は返事の中の確認（許可の確認と問い）1 つ。target は許可の確認だけが持つ対象の全文（切らない。問いでは
// null）。questions は問いだけが持つ（許可の確認では []）。answer は答えていなければ null。position は問いが返事の
// どこで出たか（許可の確認・返事の合間に断った確認・位置を持たない前の版の行では null）。
type ChatPrompt struct {
	Answer     *ChatPromptAnswer   `json:"answer"`
	AnsweredAt *string             `json:"answered_at"`
	CreatedAt  string              `json:"created_at"`
	ID         int64               `json:"id"`
	Kind       string              `json:"kind"`
	Position   *ChatPromptPosition `json:"position"`
	Questions  []ChatQuestion      `json:"questions"`
	State      string              `json:"state"`
	Target     *string             `json:"target"`
	Tool       string              `json:"tool"`
}

// ChatPromptAnswerRequest は `POST …/chat/prompts/{id}/answer` の入力。許可の確認は decision と、断るときの任意の
// message。問いは answers。
type ChatPromptAnswerRequest struct {
	Answers  map[string]string `json:"answers,omitempty"`
	Decision string            `json:"decision,omitempty"`
	Message  string            `json:"message,omitempty"`
}

// ChatSessionChallenge は会話に紐づいた課題。
type ChatSessionChallenge struct {
	ChallengeID string `json:"challenge_id"`
	Status      string `json:"status"`
	Title       string `json:"title"`
}

// ChatSessionSummary は `GET …/chat/sessions` の要素。id は会話の識別、closed_at は開いている会話では null。
type ChatSessionSummary struct {
	Challenges          []ChatSessionChallenge `json:"challenges"`
	ClosedAt            *string                `json:"closed_at"`
	CostUnknown         bool                   `json:"cost_unknown,omitempty"`
	CostUSD             float64                `json:"cost_usd"`
	Engine              string                 `json:"engine,omitempty"`
	FirstMessage        string                 `json:"first_message"`
	ID                  string                 `json:"id"`
	LastMessageAt       *string                `json:"last_message_at"`
	Name                string                 `json:"name"`
	Open                bool                   `json:"open"`
	StartedAt           string                 `json:"started_at"`
	TranscriptAvailable bool                   `json:"transcript_available"`
}

// ChatSessionsResponse は `GET …/chat/sessions` の本文（新しい順。無ければ []）。
type ChatSessionsResponse struct {
	Sessions []ChatSessionSummary `json:"sessions"`
}

// ChallengeChatSession は課題の詳細の、紐づいた会話 1 つ。cost_usd はこの課題に数えた額。
type ChallengeChatSession struct {
	CostUSD      float64 `json:"cost_usd"`
	FirstMessage string  `json:"first_message"`
	ID           string  `json:"id"`
	StartedAt    string  `json:"started_at"`
}

// ChatTranscriptEntry は全文の項目 1 つ。kind は owner・assistant・tool_use・tool_result。tool は道具の使用と結果
// だけが持つ（ほかは null）。at は時刻が分からなければ null。
type ChatTranscriptEntry struct {
	At        *string `json:"at"`
	Kind      string  `json:"kind"`
	Text      string  `json:"text"`
	Tool      *string `json:"tool"`
	Truncated bool    `json:"truncated"`
}

// ChatTranscriptResponse は `GET …/chat/sessions/{id}/transcript` の本文。
type ChatTranscriptResponse struct {
	Entries []ChatTranscriptEntry `json:"entries"`
}

// ChatMessage は会話の発言 1 つ。viewing は見ていたものが無ければ null。delivery はオーナーの発言がどう読まれたか
// （返事を始めた発言と返事の行は空。steered・next・dropped・unknown は追加の指示）。
type ChatMessage struct {
	Activity  []ChatActivity `json:"activity"`
	Body      string         `json:"body"`
	CostUSD   float64        `json:"cost_usd"`
	CreatedAt string         `json:"created_at"`
	Delivery  string         `json:"delivery"`
	ID        int64          `json:"id"`
	// Kind は発言の種類。普通の発言と返事は空、圧縮（/compact）の 2 行は compact。
	Kind    string       `json:"kind"`
	Prompts []ChatPrompt `json:"prompts"`
	Role    string       `json:"role"`
	State   string       `json:"state"`
	Viewing *ChatViewing `json:"viewing"`
}

// ChatResponse は `GET …/chat` の成功の形。会話が無ければ session_id・started_at は null で、messages は空。
// cost_usd は会話の費用の合計。additions は、まだ読まれていない追加の指示（送った順。無ければ []）。
type ChatResponse struct {
	Additions   []ChatAddition `json:"additions"`
	CostUnknown bool           `json:"cost_unknown,omitempty"`
	CostUSD     float64        `json:"cost_usd"`

	Engine   string        `json:"engine,omitempty"`
	Messages []ChatMessage `json:"messages"`
	// RateLimits は、残してある 5 時間の枠と週の枠（実行エンジンごと。無ければ []）。会話が無いときも返す。
	RateLimits []ChatRateLimit `json:"rate_limits"`
	SessionID  *string         `json:"session_id"`
	Settings   *ChatSettings   `json:"settings,omitempty"`
	StartedAt  *string         `json:"started_at"`
	State      string          `json:"state"`
	Usage      *ChatUsage      `json:"usage,omitempty"`
}

// ChatPostViewing は `POST …/chat/messages` の入力の viewing（欄が見せていた課題とタスク。題名は core が読む）。
type ChatPostViewing struct {
	ChallengeID string `json:"challenge_id,omitempty"`
	TaskID      string `json:"task_id,omitempty"`
}

// ChatPostRequest は `POST …/chat/messages` の入力。viewing は見ていたものが無ければ省く。
type ChatPostRequest struct {
	Settings *ChatSettings    `json:"settings,omitempty"`
	Text     string           `json:"text"`
	Viewing  *ChatPostViewing `json:"viewing,omitempty"`
}

// ChatPostResponse は `POST …/chat/messages` の成功の形。返事を始めた発言なら id（受けたオーナーの発言の ID）、
// 返事が進行中の間に送って追加の指示として受けたなら addition_id（ChatAddition.ID。id は 0）。
type ChatPostResponse struct {
	AdditionID *int64 `json:"addition_id,omitempty"`
	ID         int64  `json:"id"`
}

// ChatCompactRequest は `POST …/chat/compact` の入力。instructions は残してほしいこと（任意。前後の空白は除く）。
type ChatCompactRequest struct {
	Instructions string `json:"instructions"`
}

// ChatCompactResponse は `POST …/chat/compact` の成功の形。id は圧縮の結果の行の ID（進みは `GET …/chat` で読む）。
type ChatCompactResponse struct {
	ID int64 `json:"id"`
}

// ChatAddition は、返事が進行中の間に送って、まだ読まれていない追加の指示 1 つ。state は queued（flywheel が
// 持っている。取り消せる）・sent（実行エンジンへ渡した。取り消せない）。
type ChatAddition struct {
	Body      string       `json:"body"`
	CreatedAt string       `json:"created_at"`
	ID        int64        `json:"id"`
	State     string       `json:"state"`
	Viewing   *ChatViewing `json:"viewing"`
}

// FromChat は読んだ会話と、残してある枠の値（limits）を ChatResponse へ変換する。
func FromChat(c *core.Chat, limits []core.ChatRateLimit) ChatResponse {
	out := ChatResponse{Additions: make([]ChatAddition, 0, len(c.Additions)), CostUSD: c.CostUSD, Messages: make([]ChatMessage, 0, len(c.Messages)), RateLimits: fromChatRateLimits(limits), State: ChatStateIdle}
	for _, a := range c.Additions {
		v := ChatAddition{Body: a.Body, CreatedAt: FormatTimestamp(a.CreatedAt), ID: a.ID, State: string(a.State)}
		if a.Viewing != nil {
			v.Viewing = &ChatViewing{ChallengeID: nullable(a.Viewing.ChallengeID), TaskID: nullable(a.Viewing.TaskID), Title: nullable(a.Viewing.Title)}
		}
		out.Additions = append(out.Additions, v)
	}
	if c.Replying {
		out.State = ChatStateReplying
	}
	if c.Session != nil {
		out.Engine = c.Session.Engine
		out.CostUnknown = c.Session.CostUnknown
		id, at := c.Session.EngineSession, FormatTimestamp(c.Session.StartedAt)
		out.SessionID, out.StartedAt = &id, &at
		if c.Session.Settings != (core.ChatSettings{}) {
			out.Settings = &ChatSettings{Model: c.Session.Settings.Model, Effort: c.Session.Settings.Effort}
		}
		if u := c.Session.Usage; u != nil {
			out.Usage = fromChatSessionUsage(u)
		}
	}
	for _, m := range c.Messages {
		out.Messages = append(out.Messages, FromChatMessage(m))
	}
	return out
}

// FromChatMessage は会話の取得と待ちを知らせたときの応答に共通の発言を返す。
func FromChatMessage(m core.ChatMessage) ChatMessage {
	vm := ChatMessage{
		Activity: make([]ChatActivity, 0, len(m.Activity)), Body: m.Body, CostUSD: m.CostUSD,
		CreatedAt: FormatTimestamp(m.CreatedAt), Delivery: string(m.Delivery), ID: m.ID, Kind: string(m.Kind), Prompts: fromChatPrompts(m.Prompts), Role: string(m.Role), State: string(m.State),
	}
	for _, a := range m.Activity {
		vm.Activity = append(vm.Activity, ChatActivity{ID: a.ID, State: string(a.State), Target: a.Target, Tool: a.Tool})
	}
	if m.Viewing != nil {
		vm.Viewing = &ChatViewing{ChallengeID: nullable(m.Viewing.ChallengeID), TaskID: nullable(m.Viewing.TaskID), Title: nullable(m.Viewing.Title)}
	}
	return vm
}

// ToCore は入力を core の答えへ変換する（形の検査は core が行う）。
func (r ChatPromptAnswerRequest) ToCore() core.ChatPromptAnswer {
	return core.ChatPromptAnswer{Answers: r.Answers, Decision: core.ChatDecision(r.Decision), Message: r.Message}
}

func fromChatPrompts(ps []core.ChatPrompt) []ChatPrompt {
	out := make([]ChatPrompt, 0, len(ps))
	for _, p := range ps {
		v := ChatPrompt{
			CreatedAt: FormatTimestamp(p.CreatedAt), ID: p.ID, Kind: string(p.Kind),
			Questions: make([]ChatQuestion, 0, len(p.Questions)), State: string(p.State), Tool: p.Tool,
		}
		if p.Kind == core.ChatPromptPermission {
			target := p.Target
			v.Target = &target
		}
		if p.Position != nil {
			v.Position = &ChatPromptPosition{ActivityCount: p.Position.ActivityCount, BodyChars: p.Position.BodyChars}
		}
		for _, q := range p.Questions {
			options := make([]ChatQuestionOption, 0, len(q.Options))
			for _, o := range q.Options {
				options = append(options, ChatQuestionOption{Description: o.Description, Label: o.Label})
			}
			v.Questions = append(v.Questions, ChatQuestion{MultiSelect: q.MultiSelect, Options: options, Question: q.Question})
		}
		if p.Answer != nil {
			v.Answer = &ChatPromptAnswer{Answers: p.Answer.Answers, Decision: nullable(string(p.Answer.Decision)), Message: nullable(p.Answer.Message)}
		}
		if p.AnsweredAt != nil {
			at := FormatTimestamp(*p.AnsweredAt)
			v.AnsweredAt = &at
		}
		out = append(out, v)
	}
	return out
}

// FromChatSessions は会話の一覧を ChatSessionsResponse へ変換する。
func FromChatSessions(sessions []core.ChatSessionSummary) ChatSessionsResponse {
	out := ChatSessionsResponse{Sessions: make([]ChatSessionSummary, 0, len(sessions))}
	for _, s := range sessions {
		v := ChatSessionSummary{Engine: s.Engine, CostUnknown: s.CostUnknown,
			Challenges: make([]ChatSessionChallenge, 0, len(s.Challenges)), CostUSD: s.CostUSD, FirstMessage: s.FirstMessage,
			ID: s.EngineSession, Name: s.Name, Open: s.Open, StartedAt: FormatTimestamp(s.StartedAt), TranscriptAvailable: s.TranscriptAvailable,
		}
		if s.ClosedAt != nil {
			at := FormatTimestamp(*s.ClosedAt)
			v.ClosedAt = &at
		}
		if s.LastMessageAt != nil {
			at := FormatTimestamp(*s.LastMessageAt)
			v.LastMessageAt = &at
		}
		for _, c := range s.Challenges {
			v.Challenges = append(v.Challenges, ChatSessionChallenge{ChallengeID: c.ChallengeID, Status: string(c.Status), Title: c.Title})
		}
		out.Sessions = append(out.Sessions, v)
	}
	return out
}

func fromChallengeChatSessions(sessions []core.ChallengeChatSession) []ChallengeChatSession {
	out := make([]ChallengeChatSession, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, ChallengeChatSession{CostUSD: s.CostUSD, FirstMessage: s.FirstMessage, ID: s.EngineSession, StartedAt: FormatTimestamp(s.StartedAt)})
	}
	return out
}

// FromChatTranscript は全文の項目の並びを ChatTranscriptResponse へ変換する。
func FromChatTranscript(entries []core.ChatTranscriptEntry) ChatTranscriptResponse {
	out := ChatTranscriptResponse{Entries: make([]ChatTranscriptEntry, 0, len(entries))}
	for _, e := range entries {
		v := ChatTranscriptEntry{Kind: string(e.Kind), Text: e.Text, Tool: nullable(e.Tool), Truncated: e.Truncated}
		if !e.At.IsZero() {
			at := FormatTimestamp(e.At)
			v.At = &at
		}
		out.Entries = append(out.Entries, v)
	}
	return out
}

// ChatWaitingRequest は POST …/chat/waiting の入力。取得できなかった場合だけ waiting は null。
type ChatWaitingRequest struct {
	Returned bool              `json:"returned,omitempty"`
	Waiting  []ChatWaitingItem `json:"waiting" ts:"nullable"`
}

// ChatWaitingItem は画面が人の判断待ちと判定した 1 件。
type ChatWaitingItem struct {
	ChallengeID    *string `json:"challenge_id"`
	ChallengeTitle *string `json:"challenge_title"`
	Key            string  `json:"key"`
	KindLabel      string  `json:"kind_label"`
}
