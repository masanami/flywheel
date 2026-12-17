package cli

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
)

// AC-70e14f60: 書き足した後のスーパーバイザーの指示文（sv.md）が、禁止語の照合を通る。足した節（続ける待ち）が入った本文で確かめる。
func TestSVPrompt_ReviewContinueSectionPassesTheForbiddenTermCheck(t *testing.T) {
	t.Parallel()
	body, err := invoker.Instructions(core.JudgmentSV)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "## レビュー対応の続ける待ち・品質検査の待ちに答えるとき") {
		t.Fatal("sv.md lacks the section for the review-continue wait")
	}
	if hits := invoker.FindForbiddenTerms(body, invoker.ForbiddenTerms(realForbiddenSources())); len(hits) != 0 {
		t.Errorf("sv.md contains forbidden term(s): %v", hits)
	}
}
