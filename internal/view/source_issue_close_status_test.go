package view_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

// AC-92b5897c・AC-aa696df3: 取り込んだ Issue のクローズが止まると、状況の応答（画面と同じ JSON）の failed_issue_closures に、
// 課題・題名・Issue の URL・リポジトリ・最後の理由が、flywheel が作った Issue の失敗と同じキーで載る。
func TestStatusResponse_CarriesFailedSourceIssueClose(t *testing.T) {
	ws := t.TempDir()
	if _, err := core.Init(ws); err != nil {
		t.Fatal(err)
	}
	coretest.InsertChallenge(t, ws, "取り込んだ課題")
	coretest.InsertSourceBinding(t, ws, 1, "src", "o/r#5", "https://github.com/o/r/issues/5", "fp", "open", "in_policy", "2026-12-01T00:00:00.000Z")
	coretest.Exec(t, ws, `INSERT INTO source_issue_close(challenge_id,external_key,marker,close_state,close_failures,close_error) VALUES(1,'o/r#5','m','commented',3,'Issue クローズに失敗: 権限がありません')`)
	s, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ov, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(view.FromOverview(ov))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		F []map[string]any `json:"failed_issue_closures"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.F) != 1 {
		t.Fatalf("failed_issue_closures = %v", m.F)
	}
	f := m.F[0]
	if f["target"] != "C-1" || f["title"] != "取り込んだ課題" || f["url"] != "https://github.com/o/r/issues/5" || f["repo"] != "o/r" || f["close_error"] != "Issue クローズに失敗: 権限がありません" || f["close_failures"] != float64(3) {
		t.Fatalf("failure = %v", f)
	}
}
