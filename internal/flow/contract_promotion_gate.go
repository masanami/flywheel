package flow

import (
	"encoding/json"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// promotionGateStepID は、昇格前の検査を回すステップの id（組み込みの reflect と、それと同じ形のワークスペースの定義が使う名前）。
const promotionGateStepID = "promotion-gate"

// contractPromotionGate は契約の promotion_gate: 昇格前の検査のステップの出力（scripts/promotion-gate.sh の出力。型は
// schemas/promotion-gate.json）のうち、完了の確かめに要る欄。Result は pass | fail、CommitSHA は検査したコミット（出力の verified_ref。
// 検査をせずに通したときは空）、Detail は出力の message、Attempt はそのステップの実行の回数。
type contractPromotionGate struct {
	Attempt   int    `json:"attempt"`
	CommitSHA string `json:"commit_sha"`
	Detail    string `json:"detail"`
	Result    string `json:"result"`
}

// promotionGateOf は単位 main の全ラウンドから、昇格前の検査のステップが最後に終わった実行を探し、その出力を契約の形へ写す。
// 最後の実行の出力が読めない（出力が無い・result が空でない文字列でない・verified_ref が文字列でない）ときは、前の実行へ遡らず nil。
func promotionGateOf(st *runstate.State) *contractPromotionGate {
	u := st.Unit(mainUnit)
	if u == nil {
		return nil
	}
	var last *runstate.StepExecution
	for _, r := range u.Rounds {
		for _, x := range r.Steps {
			if x.Step == promotionGateStepID && x.FinishedAt != "" && (last == nil || x.Seq > last.Seq) {
				last = x
			}
		}
	}
	if last == nil || len(last.Output) == 0 {
		return nil
	}
	var o struct {
		Result      string  `json:"result"`
		VerifiedRef *string `json:"verified_ref"`
		Message     string  `json:"message"`
	}
	if json.Unmarshal(last.Output, &o) != nil || o.Result == "" || o.VerifiedRef == nil {
		return nil
	}
	return &contractPromotionGate{Attempt: last.Attempt, CommitSHA: *o.VerifiedRef, Detail: o.Message, Result: o.Result}
}
