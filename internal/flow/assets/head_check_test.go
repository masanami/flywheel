package assets_test

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// ticket の 6 本のフロー。レビュー待ちの間に head が品質ゲートを通らずに動いたとき（人が PR のブランチへ push した・
// 統合の取り込みの push）、完了の検証の差し戻しの respond が変更なしで返したあとに、品質ゲートを回し直す道（head-check）を、
// 6 本に同じ形で持つ。
var ticketFlows = []string{
	"ticket", "ticket-codex", "ticket-codex-claude-review",
	"ticket-light", "ticket-light-codex", "ticket-light-codex-claude-review",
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
// land → land-sync（current）→ land-push → レビュー待ちのまま変えない（land-push の後に quality などを足さない）。
// 取り込みで中身が変わった（synced）ときの品質ゲートは land-sync の synced の行き先で通す（sync_quality_test.go）。
func TestTicketFlowsCheckTheHeadBeforeReturningToReview(t *testing.T) {
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		if got := target(t, wf, "respond", "no_change"); got != "head-check" {
			t.Errorf("%s: respond.no_change goes to %s, want head-check", id, got)
		}
		// 変えないもの: respond が push したときは quality へ。取り込みの push は、pushed も unchanged も、取り込みの説明
		// （detail）を添えてレビュー待ちへ戻る。
		if got := target(t, wf, "respond", "pushed"); got != "quality" {
			t.Errorf("%s: respond.pushed goes to %s, want quality", id, got)
		}
		for _, outcome := range []string{"pushed", "unchanged"} {
			tr := wf.Step("land-push").OnFor(outcome)
			if tr == nil || tr.Kind != workflow.TGate || tr.Target != "review" || tr.Detail == nil || tr.Detail.Raw != "$steps.land-push.detail" {
				t.Errorf("%s: land-push.%s = %+v, want the review gate with the land-push detail", id, outcome, tr)
			}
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
