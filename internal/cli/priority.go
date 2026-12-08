package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runPriority は `flywheel priority <C-ID> <P0|P1|P2|P3|P4>` の実装（分類した後の課題の優先度を変える。flywheel#1726）。
// ① 要約 → core.Verify → ② 実行。対象・記録の規則は core が持つ。未分類の課題は classify で付ける。
func runPriority(a Args) (any, error) {
	id, to := a.Positional[0], a.Positional[1]
	verifier, err := verifierFor(a)
	if err != nil {
		return nil, err
	}
	preview, err := a.Store.PreparePriorityChange(context.Background(), id, to)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	att, err := core.Verify(channelFor(a), verifier, prioritySummaryText(preview), id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	c, err := a.Store.ChangePriority(context.Background(), core.PriorityChangeRequest{ChallengeID: id, ExpectedVersion: preview.Version, Priority: to}, att)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.ChallengeResponse{Challenge: view.FromChallenge(*c)}, text: challengeText(*c)}, nil
}

// prioritySummaryText は priority が確認前に /dev/tty へ表示する要約。
func prioritySummaryText(p *core.PriorityPreview) string {
	var b strings.Builder
	from := "（なし）"
	if p.Priority != nil {
		from = string(*p.Priority)
	}
	fmt.Fprintf(&b, "課題 ID:  %s\n", p.ChallengeID)
	fmt.Fprintf(&b, "タイトル: %s\n", escapeControl(p.Title))
	fmt.Fprintf(&b, "操作:     優先度を %s から %s へ変える（P4 は AI からは進めない。状態は変えない）\n", from, p.To)
	return b.String()
}
