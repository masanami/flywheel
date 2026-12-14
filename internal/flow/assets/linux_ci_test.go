package assets_test

import (
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// ticket の 6 本のフローは、CI のステップ（ci）の後、レビュー待ちの前に、Linux だけで壊れうる変更の Linux の CI（linux-ci）を通る（#1536）。
// respond・head-check から quality → publish → ci へ戻る道も ci の後に linux-ci を通るので、head が動いたあとも新しい先頭で回る。
func TestTicketFlowsRunLinuxCIAfterCIBeforeReview(t *testing.T) {
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		for _, outcome := range []string{"green", "none", "skipped"} {
			if got := target(t, wf, "ci", outcome); got != "linux-ci" {
				t.Errorf("%s: ci.%s goes to %s, want linux-ci", id, outcome, got)
			}
		}
		// 変えないもの: 落ちた CI は fix へ、待ちきれない CI は ci-pending へ。
		if tr := wf.Step("ci").OnFor("red"); tr == nil || tr.Kind != workflow.TGoto || tr.Target != "fix" {
			t.Errorf("%s: ci.red = %+v, want goto fix", id, tr)
		}
	}
}

// linux-ci は、PR の先頭（publish の head_sha）で Linux の CI を回す command のステップ。起動できない・結果が取れない・
// 当たらないときは止めずにレビュー待ちへ進み、落ちたときだけ失敗ログを fix へ渡す（上限は rework）。
func TestLinuxCIStepRecordsAndRoutes(t *testing.T) {
	for _, id := range ticketFlows {
		wf := parseEmbedded(t, id)
		s := wf.Step("linux-ci")
		if s == nil {
			t.Fatalf("%s has no linux-ci step", id)
		}
		if s.Kind != "command" || s.Run != "linux-ci" || s.Output != "schemas/linux-ci.json" || s.OutcomeField != "outcome" {
			t.Errorf("%s: linux-ci = kind %s run %s output %s outcome_field %s", id, s.Kind, s.Run, s.Output, s.OutcomeField)
		}
		if got := bindingText(s.With); got != "base=$steps.resolve.base,head=$steps.publish.head_sha,pr=$steps.publish.pr_number" &&
			got != "pr=$steps.publish.pr_number,base=$steps.resolve.base,head=$steps.publish.head_sha" {
			t.Errorf("%s: linux-ci with = %s", id, got)
		}
		// CI は 30〜40 分かかる。ステップの時間切れは、スクリプトの待ちの上限（既定 60 分）より長い。
		if s.Timeout.Minutes() < 70 {
			t.Errorf("%s: linux-ci timeout = %v, want longer than the script's wait (60m)", id, s.Timeout)
		}
		for _, outcome := range []string{"not_needed", "disabled", "skipped_no_ci", "passed", "unverified", "failed_no_log"} {
			if got := target(t, wf, "linux-ci", outcome); got != "sync-ci" {
				t.Errorf("%s: linux-ci.%s goes to %s, want sync-ci (flywheel#1995: sync-ci → review)", id, outcome, got)
			}
		}
		tr := s.OnFor("failed")
		if tr == nil || tr.Kind != workflow.TGoto || tr.Target != "fix" || tr.Limit != "rework" {
			t.Errorf("%s: linux-ci.failed = %+v, want goto fix limited by rework", id, tr)
		} else if tr.Exhausted == nil || tr.Exhausted.Kind != workflow.TFail || tr.Exhausted.Reason != "linux_ci_red" {
			t.Errorf("%s: linux-ci.failed exhausted = %+v, want fail linux_ci_red", id, tr.Exhausted)
		}
		// Linux 未確認で実行を失敗にしない（失敗で終えるのは、直し続けても落ちるときの exhausted だけ）。
		for _, e := range s.On {
			if e.T.Kind == workflow.TFail && e.Outcome != "failed" {
				t.Errorf("%s: linux-ci.%s ends the run as failed", id, e.Outcome)
			}
		}
	}
}
