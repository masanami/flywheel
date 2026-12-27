package view

import (
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
)

// 応答の途中の質問に答えても、答えの前に送った発言が再開に失敗したことを隠さない。
func TestAnswersDoNotHideLostConversation(t *testing.T) {
	said := func(id string, m domain.Message) domain.Message {
		m.ID, m.ConversationID = id, "M-1"
		return m
	}
	ms := []domain.Message{
		said("M-1", domain.Message{Role: "user", Text: "一つ目", Status: "answered"}),
		said("M-2", domain.Message{Role: "user", Text: "二つ目", Status: "failed", Cause: domain.CauseSession, Reason: "再開できない"}),
		said("M-3", domain.Message{Role: "ai", Text: "どちら？"}),
		said("M-4", domain.Message{Role: "user", Text: "甲", Status: "answered", Answer: true}),
		said("M-5", domain.Message{Role: "ai", Text: "応答"}),
	}
	if c := chats(ms); len(c) != 1 || c[0].Broken != "再開できない" {
		t.Errorf("会話 = %+v", c)
	}
	ms = append(ms, said("M-6", domain.Message{Role: "user", Text: "三つ目", Status: "answered"}))
	if c := chats(ms); c[0].Broken != "" {
		t.Errorf("続けられた会話 = %+v", c)
	}
}

// 動き始めた担当と、照合が済んだ処理の古い理由は見せない。
func TestOnlyCurrentWaitsAreShown(t *testing.T) {
	slot := domain.Wait{Role: domain.RoleAccept, Kind: domain.WaitSlot, On: "ai", Text: "枠"}
	unsure := domain.Wait{Role: domain.RoleDevelop, Kind: domain.WaitUnsure, Text: "照合"}
	whole := domain.Wait{Kind: domain.WaitPaused, Text: "停止"}
	run := func(ws ...domain.Wait) domain.Run {
		x := domain.Run{Status: domain.Running}
		x.SetWaits(ws)
		return x
	}
	live := func(role string, unsure bool) domain.Attempt {
		return domain.Attempt{Role: role, Status: domain.AttemptLive, Unsure: unsure}
	}
	for name, c := range map[string]struct {
		run  domain.Run
		as   []domain.Attempt
		want int
	}{
		"待っている":   {run(slot), []domain.Attempt{live(domain.RoleDevelop, false)}, 1},
		"動き始めた":   {run(slot), []domain.Attempt{live(domain.RoleAccept, false)}, 0},
		"照合中":     {run(unsure), []domain.Attempt{live(domain.RoleDevelop, true)}, 1},
		"照合が済んだ":  {run(unsure), nil, 0},
		"実行の全体":   {run(whole), []domain.Attempt{live(domain.RoleDevelop, false)}, 1},
		"待ちが終わった": {domain.Run{Waits: []domain.Wait{slot}}, nil, 0},
	} {
		if got := BuildRun(c.run, c.as, nil).Waits; len(got) != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// 前の版が保存した待つ理由の、別のワークスペースの名前と仕事は渡さない。
func TestOldWaitsDoNotNameOthers(t *testing.T) {
	x := domain.Run{Kind: domain.KindDevelop, Status: domain.Waiting, Wait: "PC 全体の枠 ai（4 本）が空くのを待っています。使用中: ws2 R-3 開発"}
	if got := Build(Records{Runs: []domain.Run{x}}).Runs[0].Wait; got != "PC 全体の枠 ai（4 本）が空くのを待っています" {
		t.Errorf("待つ理由 = %q", got)
	}
}

// 前の版が出した着手の確認の、後に続く課題への影響と食い違う一文は渡さない。ほかの判断の理由と、元の記録は変えない。
func TestOldStartReasonsDoNotDenyFollowers(t *testing.T) {
	old := "依頼のときに、着手前の確認を求められています。この課題だけが待っています。ほかの仕事は続きます。"
	ds := []domain.Decision{{Kind: domain.AskStart, Status: domain.Open, Why: old}, {Kind: domain.AskQuestion, Status: domain.Open, Role: domain.RoleDevelop, Why: old}}
	got := Build(Records{Decisions: ds}).Decisions
	if got[0].Why != "依頼のときに、着手前の確認を求められています。" || got[1].Why != old || ds[0].Why != old {
		t.Errorf("理由 = %q / %q（記録 %q）", got[0].Why, got[1].Why, ds[0].Why)
	}
}
