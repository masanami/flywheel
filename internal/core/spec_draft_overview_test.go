package core

import (
	"context"
	"testing"
)

// 状況の一覧の下書きづくりの行: 終わりを記録済みで取り込み待ちの実行は実行中と分け、分類済でない課題の行は分類済へ戻るまで進まないと分かる。
func TestGetOverview_SpecDraftEndRecordedAndDeferred(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		draft        SpecDraftState
		runState     string
		runEnded     bool
		status       Status
		wantEnded    bool
		wantDeferred bool
	}{
		"実行中":           {SpecDraftStateRunning, "running", false, StatusClassified, false, false},
		"待ち":            {SpecDraftStateRunning, "waiting", false, StatusClassified, false, false},
		"成功を記録済み":       {SpecDraftStateRunning, "succeeded", false, StatusClassified, true, false},
		"失敗を記録済み":       {SpecDraftStateRunning, "failed", false, StatusClassified, true, false},
		"取り消しを記録済み":     {SpecDraftStateRunning, "cancelled", false, StatusClassified, true, false},
		"終わった記録の実行":     {SpecDraftStateRunning, "succeeded", true, StatusClassified, false, false},
		"実行待ちの記録の残った実行": {SpecDraftStatePending, "succeeded", false, StatusClassified, false, false},
		"分類済でない・実行中":    {SpecDraftStateRunning, "running", false, StatusAwaitingHuman, false, true},
		"分類済でない・取り込み待ち": {SpecDraftStateRunning, "succeeded", false, StatusAwaitingHuman, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSEFixture(t, c.draft)
			f.openSpecRun(t, "ext-1")
			f.insertRow(t, `UPDATE contract_run SET state = ? WHERE challenge_id = ?`, c.runState, f.cid)
			if c.runEnded {
				f.insertRow(t, `UPDATE contract_run SET ended_at = observed_at WHERE challenge_id = ?`, f.cid)
			}
			f.insertRow(t, `UPDATE challenge SET status = ? WHERE id = ?`, string(c.status), f.cid)
			ov, err := f.s.GetOverviewFor(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(ov.SpecDrafts) != 1 {
				t.Fatalf("SpecDrafts = %+v, want 1", ov.SpecDrafts)
			}
			if d := ov.SpecDrafts[0]; d.EndRecorded != c.wantEnded || d.Deferred != c.wantDeferred {
				t.Errorf("SpecDrafts[0] = %+v, want EndRecorded=%v Deferred=%v", d, c.wantEnded, c.wantDeferred)
			}
		})
	}
}
