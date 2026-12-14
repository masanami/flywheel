package workflow

// マージを許した AI のステップ（allow_pr_merge: true の llm）へ入る遷移の検査。
//
// 規則: そのステップへ入る遷移は、値が $steps.<id>.base_kind の select の integration の分岐からしか来られない。
// ほかの遷移（default の分岐・ゲート・ほかのステップ）が 1 本でもあれば誤りにする。境界は厳しく倒す:
//   - 入る遷移が 1 本も無い段に書いたら誤り。フローの最初の段は、実行を始めるだけで入る（遷移なしで入る）ので、戻る遷移があっても誤り
//   - <id> はどのステップでもよく、段の種類は問わない。select の value の形（$steps.<id>.base_kind）と、分岐のキーが
//     integration かだけを見る
//   - 同じ select の integration と default の両方が同じ段へ向けば、default からも入るので誤り
//
// allow_pr_merge が偽・無しの段には当てない。ワークスペースの定義に allow_pr_merge を書くこと自体を誤りにする規則
// （internal/flow）は別に残る。この規則が新しく落とすのは、allow_pr_merge: true を書いたシステムの形の定義（試験の定義を含む）。
func (v *validator) mergeEntryRules(g *graph) {
	for _, s := range v.wf.Steps {
		if s.Kind != "llm" || !s.AllowPRMerge {
			continue
		}
		if v.skipped[s.ID] {
			// 上書きの付け替えで到達できなくなったステップ（誤りにしない。reachability と同じ扱い）。入る遷移が無いのは付け替えの結果。
			continue
		}
		if s.ID == g.entry {
			// 最初の段は、実行を始めるだけで（遷移なしで）入るので、ほかの分岐から戻る遷移があっても宛先の確かめを通らない。
			v.errf(s.Line, "steps.%s: allow_pr_merge: true on the first step %q, which the run enters with no transition; a step that may merge the pull request must be entered only from the integration branch of a select on $steps.<id>.base_kind", s.ID, s.ID)
			continue
		}
		in := g.incoming(s.ID)
		if len(in) == 0 {
			v.errf(s.Line, "steps.%s: allow_pr_merge: true, but no transition enters the step %q; a step that may merge the pull request must be entered only from the integration branch of a select on $steps.<id>.base_kind", s.ID, s.ID)
			continue
		}
		for _, e := range in {
			if isIntegrationBranch(v.wf.Step(e.from), e) {
				continue
			}
			v.errf(e.t.Line, "steps.%s.on.%s: the transition into %q (allow_pr_merge: true) leaves step %q by %q, which is not the integration branch of a select on $steps.<id>.base_kind; a step that may merge the pull request must be entered only from that branch, or a pull request to the default branch could be merged without a person", e.from, e.outcome, s.ID, e.from, e.outcome)
		}
	}
}

// isIntegrationBranch は、辺 e が from（select）の integration の分岐か。select の value は $steps.<id>.base_kind の形で、
// <id> と段の種類は問わない。分岐の書き方は、ステップへの遷移（`integration: merge`）と goto（`integration: { goto: merge }`）の
// どちらでもよい（見るのは値の形と分岐のキーだけ）。ゲート・retry への遷移は、ステップへ入る遷移ではないので当てない。
func isIntegrationBranch(from *Step, e edge) bool {
	if from == nil || from.Kind != "select" || e.outcome != "integration" || (e.t.Kind != TStep && e.t.Kind != TGoto) {
		return false
	}
	r := from.Value
	return r != nil && r.Kind == RefSteps && len(r.Path) == 1 && r.Path[0] == "base_kind"
}
