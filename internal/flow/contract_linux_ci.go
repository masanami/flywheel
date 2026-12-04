package flow

import (
	"encoding/json"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// linuxCIStepID は、Linux の CI を回すステップの id（組み込みのフローと、それと同じ形のワークスペースの定義が使う名前。#1536）。
const linuxCIStepID = "linux-ci"

// contractLinuxCI は契約の linux_ci: Linux の CI のステップの出力（scripts/linux-ci.sh の出力。型は schemas/linux-ci.json）のうち、
// 完了の確かめとマージの了承の前の確かめに要る欄。自己申告ではなく、ステップが記録した値をそのまま写す。
// Outcome は not_needed | disabled | skipped_no_ci | passed | failed | failed_no_log | unverified、CommitSHA は Linux の CI を回す対象にした PR の先頭、
// RunURL・Conclusion は回した run の URL と結論（起動していないときは空）、Attempt はそのステップの実行の回数（記録の attempt）。
type contractLinuxCI struct {
	Attempt    int    `json:"attempt"`
	CommitSHA  string `json:"commit_sha"`
	Conclusion string `json:"conclusion"`
	Detail     string `json:"detail"`
	Needed     bool   `json:"needed"`
	Outcome    string `json:"outcome"`
	RunURL     string `json:"run_url"`
	Workflow   string `json:"workflow"`
	// WorkflowChanged は PR が .github/workflows/ を変えているか（起動した run は、宛先でなく PR が変えたワークフローの定義で走る）。
	WorkflowChanged bool `json:"workflow_changed"`
	// DeclarationChanged は PR が宣言 .claude-harness/linux-ci.json を変えているか（判定は宛先の版の宣言で行う。PR が入ると以後の規則が変わる）。
	DeclarationChanged bool `json:"declaration_changed"`
}

// linuxCIOf は単位 main の全ラウンドから、Linux の CI のステップが最後に終わった実行を探し、その出力を契約の形へ写す。
// 最後の実行の出力が読めない（出力が無い・outcome か commit_sha が空でない文字列でない）ときは、前の実行へ遡らず nil
// （古い版の結果を、最後の版の結果として出さない）。実行がまだ終わっていなければ、その実行は数えない。見つからなければ nil。
func linuxCIOf(st *runstate.State) *contractLinuxCI {
	u := st.Unit(mainUnit)
	if u == nil {
		return nil
	}
	var last *runstate.StepExecution
	for _, r := range u.Rounds {
		for _, x := range r.Steps {
			if x.Step == linuxCIStepID && x.FinishedAt != "" && (last == nil || x.Seq > last.Seq) {
				last = x
			}
		}
	}
	if last == nil || len(last.Output) == 0 {
		return nil
	}
	return decodeLinuxCI(last)
}

func decodeLinuxCI(x *runstate.StepExecution) *contractLinuxCI {
	var o struct {
		Outcome    *string `json:"outcome"`
		CommitSHA  *string `json:"commit_sha"`
		Needed     bool    `json:"needed"`
		RunURL     string  `json:"run_url"`
		Conclusion string  `json:"conclusion"`
		Workflow   string  `json:"workflow"`
		Detail     string  `json:"detail"`
		WFChanged  bool    `json:"workflow_changed"`
		DeclChange bool    `json:"declaration_changed"`
	}
	if json.Unmarshal(x.Output, &o) != nil || o.Outcome == nil || o.CommitSHA == nil || *o.Outcome == "" || *o.CommitSHA == "" {
		return nil
	}
	return &contractLinuxCI{Attempt: x.Attempt, CommitSHA: *o.CommitSHA, Conclusion: o.Conclusion, Detail: o.Detail,
		Needed: o.Needed, Outcome: *o.Outcome, RunURL: o.RunURL, Workflow: o.Workflow, WorkflowChanged: o.WFChanged, DeclarationChanged: o.DeclChange}
}
