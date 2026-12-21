package view

import (
	"github.com/masanami/flywheel/internal/core"
)

// OperationQuestionOption は操作の問いの選択肢 1 つ（id は `flywheel answer <OP-ID> --option <id>` に渡す識別）。
type OperationQuestionOption struct {
	Effect string `json:"effect"`
	ID     string `json:"id"`
	Label  string `json:"label"`
}

// OperationQuestionAnswer は操作の問いへの回答の記録。
type OperationQuestionAnswer struct {
	AnsweredAt   string  `json:"answered_at"`
	AnsweredBy   string  `json:"answered_by"`
	Channel      string  `json:"channel"`
	Option       string  `json:"option"`
	RelayQuote   *string `json:"relay_quote"`
	RelaySession *string `json:"relay_session"`
	Text         string  `json:"text"`
	Verification string  `json:"verification"`
}

// OperationQuestion は反映の操作に付く問い 1 件（完了の課題の、承認済みの反映の操作に結び付いた上げる依頼が、検査の失敗の待ちに居るとき）。
// answer_command は、回答を待っているときだけ出す答えるコマンドの雛形（<選択肢> に options の id を入れる）。
type OperationQuestion struct {
	Answer          *OperationQuestionAnswer  `json:"answer"`
	AnswerCommand   string                    `json:"answer_command,omitempty"`
	ChallengeID     string                    `json:"challenge_id"`
	ChallengeTitle  string                    `json:"challenge_title"`
	ClosedAt        *string                   `json:"closed_at"`
	ClosedReason    string                    `json:"closed_reason,omitempty"`
	HandedAt        *string                   `json:"handed_at"`
	ID              int64                     `json:"id"`
	NoteUndelivered bool                      `json:"note_undelivered"`
	OperationID     string                    `json:"operation_id"`
	Options         []OperationQuestionOption `json:"options"`
	RaisedAt        string                    `json:"raised_at"`
	Reason          string                    `json:"reason"`
}

// OperationQuestionAnswerCommand は操作の問いに答えるコマンドの雛形。
func OperationQuestionAnswerCommand(operationID string) string {
	return "flywheel answer " + operationID + " --option <選択肢> [--answer <文>]"
}

// FromOperationQuestions は操作の問いの一覧を変換する（無ければ空のスライス）。
func FromOperationQuestions(qs []core.OperationQuestion) []OperationQuestion {
	out := make([]OperationQuestion, 0, len(qs))
	for _, q := range qs {
		opts := make([]OperationQuestionOption, 0, len(q.Options))
		for _, o := range q.Options {
			opts = append(opts, OperationQuestionOption{Effect: o.Effect, ID: o.ID, Label: o.Label})
		}
		v := OperationQuestion{
			ChallengeID: q.ChallengeID, ChallengeTitle: q.ChallengeTitle, ClosedAt: ts(q.ClosedAt), ClosedReason: q.ClosedReason,
			HandedAt: ts(q.HandedAt), ID: q.ID, NoteUndelivered: q.NoteUndelivered, OperationID: q.OperationID, Options: opts,
			RaisedAt: FormatTimestamp(q.RaisedAt), Reason: q.Reason,
		}
		if a := q.Answer; a != nil {
			v.Answer = &OperationQuestionAnswer{AnsweredAt: FormatTimestamp(a.AnsweredAt), AnsweredBy: a.AnsweredBy, Channel: a.Channel, Option: a.Option,
				RelayQuote: a.RelayQuote, RelaySession: a.RelaySession, Text: a.Text, Verification: a.Verification}
		}
		if q.Waiting() {
			v.AnswerCommand = OperationQuestionAnswerCommand(q.OperationID)
		}
		out = append(out, v)
	}
	return out
}

// OperationAnswerResponse は `flywheel answer <OP-ID> --option …` の成功の形。delivery_error は、回答は記録したが上げる依頼への送りに
// 失敗したときの理由（回答は残り、次の反映の段が送り直す。送れたときと、次の段で送るときは空）。
type OperationAnswerResponse struct {
	DeliveryError string            `json:"delivery_error,omitempty"`
	Question      OperationQuestion `json:"question"`
}
