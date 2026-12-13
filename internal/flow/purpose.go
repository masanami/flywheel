package flow

// フローの用途と対象の AI（flow list・flow show の purpose・engine）。画面と API がフローの名前や本数を持たないで済むように、
// 組み込みの名前から用途を決める表はこのファイルだけに置く。名前が変わるときもここだけを直す。

import "github.com/masanami/flywheel/internal/flow/workflow"

// フローの用途（purpose の値）。
const (
	// PurposeImplement はタスクを実装するフロー。
	PurposeImplement = "implement"
	// PurposePromote は既定ブランチへ入れるフロー。
	PurposePromote = "promote"
	// PurposeSpecDraft は仕様の下書きを作るフロー。
	PurposeSpecDraft = "spec_draft"
)

// builtinPurposes は組み込みのフローの名前 → 用途。ワークスペースの定義は、系統の名前（複製の元をたどった組み込みの名前）で引く。
var builtinPurposes = map[string]string{
	"ticket":                           PurposeImplement,
	"ticket-codex":                     PurposeImplement,
	"ticket-codex-claude-review":       PurposeImplement,
	"ticket-light":                     PurposeImplement,
	"ticket-light-codex":               PurposeImplement,
	"ticket-light-codex-claude-review": PurposeImplement,
	"ticket-v2":                        PurposeImplement,
	"ticket-minimal":                   PurposeImplement,
	"ticket-light-v2":                  PurposeImplement,
	"reflect":                          PurposePromote,
	"reflect-codex":                    PurposePromote,
	SpecDraftFlow:                      PurposeSpecDraft,
	SpecDraftCodexFlow:                 PurposeSpecDraft,
	SpecDraftV2Flow:                    PurposeSpecDraft,
}

// purposeOf は系統の名前から用途を返す。表に無い系統（組み込みを元にしない定義）は nil。
func purposeOf(lineage string) *string {
	p, ok := builtinPurposes[lineage]
	if !ok {
		return nil
	}
	return &p
}

// engineOf は定義の対象の AI。llm ステップの AI のうち、多いほう（同数なら最初の llm ステップのもの）。
// llm ステップが無い・定義を読めないときは nil。
func engineOf(wf *workflow.Workflow) *string {
	if wf == nil {
		return nil
	}
	counts := map[string]int{}
	first := ""
	for _, s := range wf.Steps {
		if s.Kind != "llm" {
			continue
		}
		p := s.Provider()
		if first == "" {
			first = p
		}
		counts[p]++
	}
	if first == "" {
		return nil
	}
	best := first
	for p, n := range counts {
		if n > counts[best] {
			best = p
		}
	}
	return &best
}
