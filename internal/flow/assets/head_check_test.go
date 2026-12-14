package assets_test

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// Codex 主体の 4 本のフロー（引退した ticket・ticket-light の写しの形を保つもの。flywheel#1867）。レビュー待ちの間に head が
// 品質ゲートを通らずに動いたとき（人が PR のブランチへ push した・統合の取り込みの push）、完了の検証の差し戻しの respond が
// 変更なしで返したあとに、品質ゲートを回し直す道（head-check）を、4 本に同じ形で持つ。
var ticketFlows = []string{
	"ticket-codex", "ticket-codex-claude-review",
	"ticket-light-codex", "ticket-light-codex-claude-review",
}

func target(t *testing.T, wf *workflow.Workflow, step, outcome string) string {
	t.Helper()
	s := wf.Step(step)
	if s == nil {
		t.Fatalf("%s has no step %s", wf.ID, step)
	}
	tr := s.OnFor(outcome)
	if tr == nil {
		t.Fatalf("%s: step %s has no transition for %s", wf.ID, step, outcome)
	}
	if tr.Kind != workflow.TStep {
		t.Fatalf("%s: step %s on %s is %s, want a plain step transition", wf.ID, step, outcome, tr.Kind)
	}
	return tr.Target
}

// respond が変更なしで返したときは、レビュー待ちへ直接戻らず head-check を通る。
// land の goto の interrupted の印（入れ終えるかレビュー待ちへ戻るまで、runner が落ちたら失敗で終える）が効く区間は、
// land → land-sync（current）→ land-push（→ land-ci）→ レビュー待ちのまま変えない（land-push の後に quality などを足さない。
// land-ci は CI を起動するだけで、どの結果でもレビュー待ちへ戻る。flywheel#1915）。
// 取り込みで中身が変わった（synced）ときの品質ゲートは land-sync の synced の行き先で通す（sync_quality_test.go）。
func TestTicketFlowsCheckTheHeadBeforeReturningToReview(t *testing.T) {
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		if got := target(t, wf, "respond", "no_change"); got != "head-check" {
			t.Errorf("%s: respond.no_change goes to %s, want head-check", id, got)
		}
		// 変えないもの: respond が push したときは quality へ。取り込みの push は、pushed（land-ci を通る）も unchanged も、
		// 取り込みの説明（detail）を添えてレビュー待ちへ戻る。
		if got := target(t, wf, "respond", "pushed"); got != "quality" {
			t.Errorf("%s: respond.pushed goes to %s, want quality", id, got)
		}
	}
}

// flywheel#1915: ticket 系の 8 本（ticket-v2 と、レビュー待ちから後が ticket-v2 の写しの ticket-minimal を含む）は、取り込みの push（land-push の pushed）の後に land-ci を通る。land-ci は、
// 取り込む前の先頭（land の head_sha）と取り込みの後の先頭（land-push の head_sha）を受け取り、スクリプトの結果でも、予約の結果
// （時間切れ・スクリプトの誤り・型に合わない出力）でも、取り込みの説明を添えてレビュー待ちへ戻る（push まで済んだ実行を失敗で終えない・
// ほかの待ちへ移らない）。land-push の unchanged は、これまでどおりレビュー待ちへ戻る。
func TestTicketFlowsDispatchCIAfterTheLandPushAndAlwaysReturnToReview(t *testing.T) {
	for _, id := range append(append([]string{}, ticketFlows...), "impl-heavy", "impl-minimal") {
		wf := parseEmbedded(t, id)
		if got := target(t, wf, "land-push", "pushed"); got != "land-ci" {
			t.Errorf("%s: land-push.pushed goes to %s, want land-ci", id, got)
		}
		backToReview := func(step, outcome string) {
			tr := wf.Step(step).OnFor(outcome)
			if tr == nil || tr.Kind != workflow.TGate || tr.Target != "review" || tr.Detail == nil || tr.Detail.Raw != "$steps.land-push.detail" {
				t.Errorf("%s: %s.%s = %+v, want the review gate with the land-push detail", id, step, outcome, tr)
			}
		}
		backToReview("land-push", "unchanged")
		ci := wf.Step("land-ci")
		if ci == nil {
			t.Fatalf("%s has no land-ci step", id)
		}
		if ci.Kind != "command" || ci.Run != "land-ci" || ci.Output != "schemas/land-ci.json" || ci.OutcomeField != "outcome" {
			t.Errorf("%s: land-ci = kind %s run %s output %s outcome_field %s", id, ci.Kind, ci.Run, ci.Output, ci.OutcomeField)
		}
		if got := bindingText(ci.With); got != "base=$steps.resolve.base,head=$steps.land-push.head_sha,prev=$steps.land.head_sha" {
			t.Errorf("%s: land-ci with = %s", id, got)
		}
		// land から始まるラウンドの中で走るので、長く待たない。
		if ci.Timeout <= 0 || ci.Timeout.Minutes() > 5 {
			t.Errorf("%s: land-ci timeout = %v, want at most 5m", id, ci.Timeout)
		}
		outcomes := []string{"started", "not_needed", "disabled", "unverified", "step_timeout", "step_error", "invalid_output"}
		if len(ci.On) != len(outcomes) {
			t.Errorf("%s: land-ci has %d outcomes, want %d", id, len(ci.On), len(outcomes))
		}
		for _, outcome := range outcomes {
			backToReview("land-ci", outcome)
		}
	}
}

// head-check は、PR のいまの head と、最後に PR へ出した（品質ゲートの後に push した）head を比べる。
// 同じならレビュー待ちへ戻り（品質ゲートを余計に回さない）、違えば quality へ進む。
func TestHeadCheckStepComparesTheHeadAndRoutesToQualityOnlyWhenMoved(t *testing.T) {
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		s := wf.Step("head-check")
		if s == nil {
			t.Fatalf("%s has no head-check step", id)
		}
		if s.Kind != "command" || s.Run != "head-check" || s.Output != "schemas/head-check.json" || s.OutcomeField != "outcome" {
			t.Errorf("%s: head-check = kind %s run %s output %s outcome_field %s", id, s.Kind, s.Run, s.Output, s.OutcomeField)
		}
		if got := bindingText(s.With); got != "pr=$steps.publish.pr_number,recorded=$steps.publish.head_sha" {
			t.Errorf("%s: head-check with = %s", id, got)
		}
		if got := target(t, wf, "head-check", "current"); got != "review" {
			t.Errorf("%s: head-check.current goes to %s, want review", id, got)
		}
		if got := target(t, wf, "head-check", "moved"); got != "quality" {
			t.Errorf("%s: head-check.moved goes to %s, want quality", id, got)
		}
		// origin・gh へ届かないときは、何も変えていないので、確かめた理由（detail）を添えてレビュー待ちへ戻る（land-sync の unavailable と同じ）。
		if tr := s.OnFor("unavailable"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "review" || tr.Detail == nil || tr.Detail.Raw != "$steps.head-check.detail" {
			t.Errorf("%s: head-check.unavailable = %+v, want the review gate with the head-check detail", id, tr)
		}
		// 失敗で終える遷移は持たない（head が動いたか確かめられないときは、ステップの誤りで止まる。品質の根拠を黙って省かない）。
		for _, e := range s.On {
			if e.T.Kind == workflow.TFail {
				t.Errorf("%s: head-check.%s ends the run as failed", id, e.Outcome)
			}
		}
	}
}

// 品質ゲートを省く上書きを許す 3 本（ticket 系の簡略でないもの）は、head-check の moved の付け替え（quality か publish）も宣言する。
// 簡略なフローは overridable を持たない（今までどおり）。
func TestHeadCheckMovedIsOverridableOnlyWhereQualityIsSkippable(t *testing.T) {
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		var got []string
		for _, d := range wf.Routes {
			if d.Key() == "head-check.moved" {
				got = append(got, strings.Join(d.Candidates, ","))
			}
		}
		want := []string{"quality,publish"}
		if strings.HasPrefix(id, "ticket-light") {
			want = nil
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: head-check.moved candidates = %v, want %v", id, got, want)
		}
	}
}

// flywheel#1922: reflect 系の 2 本のフローも、取り込みの push で先頭が動いたら（land-push の pushed）、新しい先頭の CI を起動する
// ステップ land-ci を通ってから、昇格前の検査へ進む。land-ci は ticket 系と同じスクリプトで、作業ツリーが detached なので、起動する先
// （受けた PR のブランチ）を渡す。どの結果でも、取り込みの説明を添えて昇格前の検査へ進む（実行を失敗にしない）。先頭が動かなかった
// とき（unchanged）は、これまでどおり昇格前の検査へ直接進む。
func TestReflectFlowsDispatchCIAfterTheLandPush(t *testing.T) {
	for _, id := range []string{"merge-to-default", "merge-to-default-codex"} {
		wf := parseEmbedded(t, id)
		if got := target(t, wf, "land-push", "pushed"); got != "land-ci" {
			t.Errorf("%s: land-push.pushed goes to %s, want land-ci", id, got)
		}
		toGate := func(step, outcome string) {
			tr := wf.Step(step).OnFor(outcome)
			if tr == nil || tr.Kind != workflow.TGoto || tr.Target != "promotion-gate" || bindingText(tr.With) != "detail=$steps.land-push.detail" {
				t.Errorf("%s: %s.%s = %s, want promotion-gate with the land-push detail", id, step, outcome, transitionText(tr))
			}
		}
		toGate("land-push", "unchanged")
		ci := wf.Step("land-ci")
		if ci == nil {
			t.Fatalf("%s has no land-ci step", id)
		}
		if ci.Kind != "command" || ci.Run != "land-ci" || ci.Output != "schemas/land-ci.json" || ci.OutcomeField != "outcome" {
			t.Errorf("%s: land-ci = kind %s run %s output %s outcome_field %s", id, ci.Kind, ci.Run, ci.Output, ci.OutcomeField)
		}
		if got := bindingText(ci.With); got != "base=$steps.adopt.base,head=$steps.land-push.head_sha,prev=$steps.land.head_sha,branch=$steps.adopt.branch" {
			t.Errorf("%s: land-ci with = %s", id, got)
		}
		if len(ci.On) != 7 {
			t.Errorf("%s: land-ci has %d outcomes, want 7", id, len(ci.On))
		}
		if ci.Timeout <= 0 || ci.Timeout.Minutes() > 5 {
			t.Errorf("%s: land-ci timeout = %v, want at most 5m", id, ci.Timeout)
		}
		// 予約の結果（時間切れ・誤り・形の違う出力）でも、push まで済んだ実行を失敗で終えず、昇格前の検査へ進む。
		for _, outcome := range []string{"started", "not_needed", "disabled", "unverified", "step_timeout", "step_error", "invalid_output"} {
			toGate("land-ci", outcome)
		}
	}
}
