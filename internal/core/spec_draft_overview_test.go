package core

import (
	"context"
	"testing"
)

// 状況の一覧の下書きづくりの行: 終わりを記録済みで取り込み待ちの実行は実行中と分け、分類済でない課題の行は分類済へ戻るまで進まないと分かる。
func TestGetOverview_SpecDraftEndRecordedAndDeferred(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		state        string
		status       Status
		wantEnded    bool
		wantDeferred bool
	}{
		"実行中":           {"running", StatusClassified, false, false},
		"終わりを記録済み":      {"succeeded", StatusClassified, true, false},
		"分類済でない・取り込み待ち": {"failed", StatusAwaitingHuman, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSEFixture(t, SpecDraftStateRunning)
			f.openSpecRun(t, "ext-1")
			f.insertRow(t, `UPDATE contract_run SET state = ? WHERE challenge_id = ?`, c.state, f.cid)
			f.insertRow(t, `UPDATE challenge SET status = ? WHERE id = ?`, string(c.status), f.cid)
			ov, err := f.s.GetOverview(context.Background())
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
