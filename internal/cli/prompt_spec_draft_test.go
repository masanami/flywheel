package cli

import (
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/flow"
	"github.com/masanami/flywheel/internal/invoker"
)

// 全部の実装が入った後の一覧に、下書きづくりで足した閉集合の値・宣言のキー・作業ログの種類を足しても、
// 計画を作る判断点の指示文は禁止語の検査を通る。出力の型の項目の名前 spec_draft は指示文に書いてよい。
func TestJ2PromptPassesForbiddenTermsAfterAllOfSpecDrafting(t *testing.T) {
	body, err := invoker.Instructions(core.JudgmentJ2)
	if err != nil {
		t.Fatal(err)
	}
	terms := invoker.ForbiddenTerms(realForbiddenSources())
	added := []string{
		string(core.J2VerdictNeedsSpec), "spec", flow.SpecDraftFlow, "spec_draft_budget_usd",
		core.ActivityActionSpecDraftRequested, core.ActivityActionSpecDraftDone, core.ActivityActionSpecDraftSkipped,
		"answer", "proceed", "retry", "skip",
	}
	for _, v := range core.SpecDraftHoldReasonValues {
		added = append(added, string(v))
	}
	if hits := invoker.FindForbiddenTerms(body, append(terms, added...)); len(hits) != 0 {
		t.Errorf("j2.md contains forbidden term(s): %v", hits)
	}
}
