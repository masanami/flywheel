package cli

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

func statusTextOf(t *testing.T, ws string) string {
	t.Helper()
	code, stdout, stderr := runCLIRaw(t, "status", "--workspace", ws)
	if code != 0 {
		t.Fatalf("status: exit %d: %s", code, stderr)
	}
	return stdout
}

// 下書きづくりが実行待ち・実行中の課題だけが、1 課題 1 行で出る。
func TestRunStatus_ListsPendingAndRunningSpecDrafts(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	for _, title := range []string{"待ちの課題", "実行中の課題", "済みの課題", "取り下げた課題"} {
		runJSON(t, ws, "create", "--title", title)
	}
	for _, id := range []string{"1", "2", "3", "4"} {
		insertSpecDraftRow(t, ws, id)
	}
	coretest.Exec(t, ws, `UPDATE spec_draft SET state = 'running' WHERE challenge_id = 2`)
	coretest.Exec(t, ws, `UPDATE spec_draft SET state = 'done' WHERE challenge_id = 3`)
	coretest.SetChallengeStatus(t, ws, 4, string(core.StatusWithdrawn))
	for _, n := range []int{1, 2} {
		coretest.SetChallengeStatus(t, ws, n, string(core.StatusClassified))
	}

	got := statusTextOf(t, ws)
	want := "下書きづくり:\n  C-1\t実行待ち\t待ちの課題\n  C-2\t実行中\t実行中の課題\n"
	if !strings.Contains(got, want) {
		t.Fatalf("status = %q, want it to contain %q", got, want)
	}
	for _, id := range []string{"C-3\t", "C-4\t"} {
		if strings.Contains(got[strings.Index(got, "下書きづくり:"):], id) {
			t.Errorf("status lists %s under spec drafts: %q", id, got)
		}
	}
}

// 終わりを記録済みで取り込み待ちの実行は「実行中」と出さず、分類済でない課題の行には分類済へ戻ると進むことを添える。
func TestOverviewText_SpecDraftEndRecordedAndDeferred(t *testing.T) {
	t.Parallel()
	ov := &core.Overview{SpecDrafts: []core.OverviewSpecDraft{
		{ChallengeID: "C-1", Title: "a", State: core.SpecDraftStateRunning, EndRecorded: true},
		{ChallengeID: "C-2", Title: "b", State: core.SpecDraftStatePending, Deferred: true},
		{ChallengeID: "C-3", Title: "c", State: core.SpecDraftStateRunning, EndRecorded: true, Deferred: true},
	}}
	got := overviewText(ov)
	want := "下書きづくり:\n  C-1\t終わった（取り込み待ち）\ta\n  C-2\t実行待ち（分類済へ戻ると進む）\tb\n" +
		"  C-3\t終わった（取り込み待ち）（分類済へ戻ると進む）\tc\n"
	if !strings.Contains(got, want) {
		t.Errorf("status = %q, want it to contain %q", got, want)
	}
}

// 下書きづくりだけがあるときは、画面の判定と同じく「いま進められるものはありません」と出す（下書きづくりはオーナーが進めるものではない）。
func TestOverviewText_OnlySpecDraftsIsNothingToDo(t *testing.T) {
	t.Parallel()
	ov := &core.Overview{SpecDrafts: []core.OverviewSpecDraft{{ChallengeID: "C-1", Title: "a", State: core.SpecDraftStateRunning}}}
	got := overviewText(ov)
	for _, want := range []string{"いま進められるものはありません\n", "下書きづくり:\n  C-1\t実行中\ta\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("status = %q, want it to contain %q", got, want)
		}
	}
}

// 下書きづくりが無ければ区画を出さない。
func TestRunStatus_NoSpecDraftSectionWithoutRecords(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	runJSON(t, ws, "create", "--title", "plain")
	if got := statusTextOf(t, ws); strings.Contains(got, "下書きづくり:") {
		t.Errorf("status = %q, want no spec draft section", got)
	}
}

// 各保留には、問いの文の 1 行目を 120 文字まで出す。
func TestOverviewText_HoldQuestionFirstLine(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("あ", 121)
	ov := &core.Overview{
		NeedsHumanChallenges: []core.Challenge{{ID: "C-1", Status: core.StatusAwaitingHuman, Title: "t"}},
		OpenHolds: map[string][]core.OpenHold{"C-1": {
			{HoldID: "H-1", Question: "どちらにする\x1b[31m?\n2 行目"},
			{HoldID: "H-2", Question: long},
		}},
	}
	got := overviewText(ov)
	for _, want := range []string{
		"    H-1\n      問い: どちらにする\\x1b[31m?\n",
		"    H-2\n      問い: " + strings.Repeat("あ", 120) + "…\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("status = %q, want it to contain %q", got, want)
		}
	}
	if strings.Contains(got, "2 行目") {
		t.Errorf("status shows the second line of a question: %q", got)
	}
}
