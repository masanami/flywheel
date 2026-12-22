package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/view"
)

// operationQuestionStateWord は問いの状態の語（show の表示用）。
func operationQuestionStateWord(q core.OperationQuestion) string {
	switch {
	case q.Waiting():
		return "回答待ち"
	case q.Open():
		return "回答済み（上げる依頼へ送る前）"
	case q.HandedAt != nil:
		return "回答を送信済み"
	}
	return "閉じた（" + q.ClosedReason + "）"
}

// writeOperationQuestion は問い 1 件を b へ書く（indent は行頭）。理由・選択肢（識別・表示名・選ぶと何が起きるか）・回答を出す。
func writeOperationQuestion(b *strings.Builder, q core.OperationQuestion, indent string) {
	fmt.Fprintf(b, "%s%s\t%s\n", indent, q.OperationID, operationQuestionStateWord(q))
	fmt.Fprintf(b, "%s  理由:\n%s", indent, indentLines(escapeControlKeepLines(q.Reason), indent+"    "))
	fmt.Fprintf(b, "%s  選択肢:\n", indent)
	for _, o := range q.Options {
		fmt.Fprintf(b, "%s    %s: %s\n", indent, escapeControl(o.ID), escapeControl(o.Label))
		if o.Effect != "" {
			b.WriteString(indentLines(escapeControlKeepLines(o.Effect), indent+"      "))
		}
	}
	if a := q.Answer; a != nil {
		fmt.Fprintf(b, "%s  回答: %s（%s）\n", indent, escapeControl(a.Option), escapeControl(a.AnsweredBy))
		if a.Text != "" {
			b.WriteString(indentLines("添え書き: "+escapeControlKeepLines(a.Text), indent+"    "))
		}
	}
	if q.NoteUndelivered {
		fmt.Fprintf(b, "%s  添え書きは上げるフローのどのステップにも届きませんでした\n", indent)
	}
	if q.Waiting() {
		fmt.Fprintf(b, "%s  答えるコマンド: %s\n", indent, view.OperationQuestionAnswerCommand(q.OperationID))
	}
}

// writeOperationQuestions は show の「操作の問い」の節。無ければ何も書かない。
func writeOperationQuestions(b *strings.Builder, qs []core.OperationQuestion) {
	if len(qs) == 0 {
		return
	}
	fmt.Fprintf(b, "操作の問い:    %d 件\n", len(qs))
	for _, q := range qs {
		writeOperationQuestion(b, q, "  ")
	}
}

// operationAnswerSummaryText は答える前に /dev/tty へ表示する要約。
func operationAnswerSummaryText(p *core.OperationAnswerPreview, text string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "操作 ID:  %s\n", p.OperationID)
	fmt.Fprintf(&b, "課題:     %s %s\n", p.ChallengeID, escapeControl(p.ChallengeTitle))
	fmt.Fprintf(&b, "理由:\n%s", indentLines(escapeControlKeepLines(p.Reason), "  "))
	fmt.Fprintf(&b, "回答:     %s（%s）\n", escapeControl(p.Option.ID), escapeControl(p.Option.Label))
	if p.Option.Effect != "" {
		fmt.Fprintf(&b, "  %s\n", escapeControlKeepLines(p.Option.Effect))
	}
	if strings.TrimSpace(text) != "" {
		fmt.Fprintf(&b, "添え書き: %s\n", escapeControlKeepLines(text))
	}
	return b.String()
}

// runOperationAnswer は `flywheel answer <OP-ID> --option <識別> [--answer <文>]` の実装。承認済みの反映の操作に付いた問い
// （上げる依頼が検査の失敗の待ちに居る）へ答える。本人確認と --relayed の決まりは保留への回答と同じ。回答を記録した後、
// 反映の段を 1 回回して上げる依頼へ返す（失敗しても回答は残り、次の反映の段が送り直す）。
func runOperationAnswer(a Args, id string) (any, error) {
	option := a.Values["option"] // 無い・空の --option は、問いがあれば core が「知らない選択肢」として断る（問いが無い操作は not_found）
	if a.Bools["replan"] || a.Values["hold"] != "" || len(a.Multi["choice"])+len(a.Multi["text"]) > 0 {
		return nil, NewError(CodeUsageError, "操作の問いへの回答には --replan・--hold・--choice・--text は指定できません")
	}
	text := a.Values["answer"]
	if option == core.OperationQuestionRetry && strings.TrimSpace(text) == "" {
		return nil, NewError(CodeUsageError, "「回答を付けて上げ直す」（--option retry）には --answer で回答の文が必要です。回答の文は直す AI に渡ります")
	}
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	preview, err := a.Store.PrepareOperationAnswer(ctx, id, option)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	att, err := core.Verify(channelFor(a), verifier, operationAnswerSummaryText(preview, text), id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	ws := a.Store.Workspace()
	decl, err := core.LoadAgentDeclaration(ws)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	conn, err := core.LoadConnectorsDeclaration(ws)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	res, err := a.Store.ExecuteOperationAnswer(ctx, core.OperationAnswerRequest{OperationID: id, Option: option, Text: text, QuestionID: preview.QuestionID}, att, core.ReleaseExecOptions{
		Checks:     newCheckSource(a.lookPath()),
		Compare:    newCompareSource(a.lookPath()),
		Connectors: conn,
		Agent:      decl,
		Contract:   invoker.NewLauncherWithLookPath(a.LookPath),
		Trigger:    core.ReleaseExecTriggerOpExec,
	})
	if err != nil {
		return nil, mapCoreErr(err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s の問いに「%s」と答えました。\n", res.Question.OperationID, escapeControl(option))
	switch {
	case res.DeliveryError != "":
		fmt.Fprintf(&b, "上げる依頼への送りに失敗しました（回答は残り、次の反映の段が送り直します）: %s\n", escapeControl(res.DeliveryError))
	case res.Question.Open():
		b.WriteString("上げる依頼への送りは、次の反映の段で行います。\n")
	}
	return textOutput{json: view.OperationAnswerResponse{
		DeliveryError: res.DeliveryError,
		Question:      view.FromOperationQuestions([]core.OperationQuestion{res.Question})[0],
	}, text: b.String()}, nil
}
