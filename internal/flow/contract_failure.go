package flow

import (
	"encoding/json"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// contractFailure は、失敗で終わった run の理由の詳細（任意の欄。契約の版は上げない。読む側は無くても読める）。
// Reason は run の失敗の識別（sync_conflict など）。StepSummary は、直す AI（sync-resolve・land-sync-resolve・promotion-fix）が
// failure を返したときの要約（直せなかった理由）。OutputTail は、最後に落ちた昇格前の検査か Linux の CI の出力の末尾。
type contractFailure struct {
	OutputTail  string `json:"output_tail,omitempty"`
	Reason      string `json:"reason"`
	StepSummary string `json:"step_summary,omitempty"`
}

// failureResolveSteps は、failure を返しうる直す AI のステップ。
var failureResolveSteps = map[string]bool{"sync-resolve": true, "land-sync-resolve": true, "promotion-fix": true}

// failureOf は失敗で終わった run の理由を返す。失敗で終わっていない・理由が空なら nil。
func failureOf(st *runstate.State) *contractFailure {
	if st.Status != runstate.StatusFailed || st.Reason == "" {
		return nil
	}
	f := &contractFailure{Reason: st.Reason}
	u := st.Unit(mainUnit)
	if u == nil {
		return f
	}
	var lastFix, lastCheck *runstate.StepExecution
	for _, r := range u.Rounds {
		for _, x := range r.Steps {
			if x.FinishedAt == "" || len(x.Output) == 0 {
				continue
			}
			switch {
			case failureResolveSteps[x.Step]:
				if lastFix == nil || x.Seq > lastFix.Seq {
					lastFix = x
				}
			case x.Step == promotionGateStepID || x.Step == linuxCIStepID:
				if lastCheck == nil || x.Seq > lastCheck.Seq {
					lastCheck = x
				}
			}
		}
	}
	if lastFix != nil {
		var o struct {
			Outcome string `json:"outcome"`
			Summary string `json:"summary"`
		}
		if json.Unmarshal(lastFix.Output, &o) == nil && o.Outcome == "failure" {
			f.StepSummary = o.Summary
		}
	}
	if lastCheck != nil {
		var o struct {
			FailureExcerpt    string `json:"failure_excerpt"`
			FailureLogExcerpt string `json:"failure_log_excerpt"`
		}
		if json.Unmarshal(lastCheck.Output, &o) == nil {
			f.OutputTail = o.FailureExcerpt + o.FailureLogExcerpt
		}
	}
	return f
}
