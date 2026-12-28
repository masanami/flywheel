package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/view"
)

// auto は未回答の自動提案。
func (s state) auto() (out []domain.Decision) {
	for _, d := range s.Decisions {
		if d.Status == domain.Open && d.Origin == domain.OriginSV {
			out = append(out, d)
		}
	}
	return
}

func (s state) activity(request, kind string) (out []view.Run) {
	for _, r := range s.Activities {
		if r.RequestID == request && r.Kind == kind {
			out = append(out, r)
		}
	}
	return
}

func (s state) assessed(id string) bool {
	return slices.ContainsFunc(s.activity(id, domain.KindAssess), func(r view.Run) bool { return r.Status == domain.Done })
}

func (s state) told(kind string) (out []string) {
	for _, e := range s.Events {
		if e.Kind == kind {
			out = append(out, e.Text)
		}
	}
	return
}

// big は、課題が終わった後に、確かめられない条件が残って次の課題が挙がる依頼。
func big(extra h) h {
	b := h{"plan": true, "scope": "issue", "title": "正しい依頼が拒否される問題をなくす"}
	for k, v := range extra {
		b[k] = v
	}
	return fix(b)
}

// 休止で止まるのは新しい自動提案だけ。設定は再起動の後も残り、再開すると保留した候補が出る。
func TestPauseStopsOnlyAutoProposals(t *testing.T) {
	t.Parallel()
	a := start(t)
	if p := a.state().Proposals; p.Paused || p.Limit != 5 || p.Open != 0 || len(p.Held) != 0 {
		t.Fatalf("初期の設定 = %+v", p)
	}
	a.do(h{"action": "proposals", "paused": true})
	r := a.do(big(nil))
	s := a.until("保留", func(s state) bool { return len(s.Proposals.Held) == 1 })
	q := s.request(r.RequestID)
	if s.Issues[0].Status != domain.Done || len(q.Conditions) != 2 || q.Conditions[0].Status != "met" { // 開発と達成の確認は進む
		t.Errorf("休止中の仕事 = %+v %+v", s.Issues, q)
	}
	if s.open(domain.AskProposal) != nil || !strings.Contains(s.Proposals.Held[0].Wait, "休止") {
		t.Errorf("休止中 = %+v", s.Proposals)
	}
	// 必須の判断は届き、答えると進む。
	ask := a.do(fix(h{"body": "[[質問]]"}))
	s = a.until("必須の判断", func(s state) bool { return s.open(domain.AskQuestion) != nil })
	a.do(h{"action": "answer", "id": s.open(domain.AskQuestion).ID, "answer": "approve"})
	a.done(ask.IssueID)
	// 後で直す候補は残り、採れる。
	later := a.do(fix(h{"body": "[[後で直す]]"}))
	s = a.done(later.IssueID)
	if len(s.kept()) == 0 {
		t.Fatal("後で直す候補が残らない")
	}
	took := a.do(h{"action": "answer", "id": s.kept()[0].ID, "answer": "approve"})
	a.done(took.IssueID)

	a.kill()
	a.serve()
	time.Sleep(time.Second)
	if s = a.state(); !s.Proposals.Paused || !s.Settings.Auto().Paused || len(s.auto()) != 0 || len(s.Proposals.Held) == 0 {
		t.Fatalf("再起動の後 = %+v", s.Proposals)
	}
	// 頼んだ提案は休止中でも届き、件数に入らない。保留した同じ候補は、もう出さない。
	a.do(h{"action": "propose", "id": r.RequestID})
	s = a.until("頼んだ提案", func(s state) bool { return s.open(domain.AskProposal) != nil })
	if d := s.open(domain.AskProposal); d.Origin != domain.OriginUser || s.Proposals.Open != 0 || slices.ContainsFunc(s.Proposals.Held, func(x view.Held) bool { return x.RequestID == r.RequestID }) {
		t.Errorf("頼んだ提案 = %+v %+v", d, s.Proposals)
	}

	other := a.do(big(h{"title": "別の要求"}))
	a.until("別の候補の保留", func(s state) bool {
		return slices.ContainsFunc(s.Proposals.Held, func(x view.Held) bool { return x.RequestID == other.RequestID })
	})
	a.do(h{"action": "proposals", "paused": false})
	s = a.until("再開の後の提案", func(s state) bool {
		return slices.ContainsFunc(s.auto(), func(d domain.Decision) bool { return d.RequestID == other.RequestID })
	})
	for _, k := range []string{"proposals.paused", "proposals.resumed"} {
		if len(s.told(k)) != 1 {
			t.Errorf("記録 %s = %v", k, s.told(k))
		}
	}
}

// 完了が重なっても上限を超えず、上限を下げても未回答は残る。空きは優先度の順に、確かめ直してから使う。
func TestProposalLimitHoldsAcrossRequests(t *testing.T) {
	t.Parallel()
	a := start(t)
	most := 5
	watch := func(what string, ok func(state) bool) state {
		t.Helper()
		return a.until(what, func(s state) bool {
			if n := len(s.auto()); n > most || n != s.Proposals.Open {
				t.Fatalf("%s: 未回答の自動提案 %d 件（数えた数 %d、上限 %d）", what, n, s.Proposals.Open, most)
			}
			seen := map[string]bool{}
			for _, d := range s.auto() {
				if k := d.RequestID + d.Proposal.Title; seen[k] {
					t.Fatalf("%s: 同じ提案を二重に出した: %s", what, d.Proposal.Title)
				} else {
					seen[k] = true
				}
			}
			return ok(s)
		})
	}
	var ids []string
	for n := range 4 {
		ids = append(ids, a.do(big(h{"title": fmt.Sprint("要求 ", n), "body": "10 以上を許可し、9 は拒否する。[[提案を多く]]"})).RequestID)
	}
	s := watch("全部の照合", func(s state) bool { return !slices.ContainsFunc(ids, func(id string) bool { return !s.assessed(id) }) })
	if len(s.auto()) != 5 || len(s.Proposals.Held) != 7 { // 5 件挙げても、1 回に 3 件まで
		t.Fatalf("未回答 %d 保留 %+v", len(s.auto()), s.Proposals.Held)
	}
	a.do(h{"action": "proposals", "limit": 2})
	time.Sleep(700 * time.Millisecond)
	if s = a.state(); len(s.auto()) != 5 || s.Proposals.Limit != 2 {
		t.Fatalf("上限を下げた後 = %+v", s.Proposals)
	}
	for _, d := range s.auto()[:3] {
		a.do(h{"action": "answer", "id": d.ID, "answer": "reject"})
	}
	time.Sleep(700 * time.Millisecond)
	if s = a.state(); len(s.auto()) != 2 || len(s.Proposals.Held) != 7 {
		t.Fatalf("上限に達したまま増えた = %+v", s.Proposals)
	}
	// 保留の残る要求のうち、いちばん後に挙がったものを優先にする。
	last := s.Proposals.Held[0]
	for _, x := range s.Proposals.Held {
		if x.At > last.At {
			last = x
		}
	}
	most = 2
	a.do(h{"action": "priority", "id": last.RequestID, "priority": 2})
	before := len(s.activity(last.RequestID, domain.KindReconsider))
	had := map[string]bool{}
	for _, d := range s.auto() {
		had[d.ID] = true
	}
	a.do(h{"action": "answer", "id": s.auto()[0].ID, "answer": "reject"})
	a.kill() // 空いた直後に落ちても、続きから進む
	a.serve()
	s = watch("空きの後の提案", func(s state) bool { return len(s.auto()) == 2 })
	i := slices.IndexFunc(s.auto(), func(d domain.Decision) bool { return !had[d.ID] })
	if i < 0 || s.auto()[i].RequestID != last.RequestID || len(s.activity(last.RequestID, domain.KindReconsider)) <= before {
		t.Errorf("優先の要求から出ていない: %+v", s.auto())
	}
	if len(s.Proposals.Held) != 6 {
		t.Errorf("残りの保留 = %d", len(s.Proposals.Held))
	}
	// 見送った提案を、保留の側から出し直さない。
	most = 50
	a.do(h{"action": "proposals", "limit": 50})
	s = watch("全部を尋ねる", func(s state) bool { return len(s.Proposals.Held) == 0 })
	titles := map[string]int{}
	for _, d := range s.Decisions {
		if d.Proposal != nil {
			titles[d.RequestID+d.Proposal.Title]++
		}
	}
	for k, n := range titles {
		if n != 1 {
			t.Errorf("%s を %d 度尋ねた", k, n)
		}
	}
	if len(titles) != 12 {
		t.Errorf("尋ねた提案 = %d", len(titles))
	}
}

// 確かめ直して要らないと分かった候補は出さず、理由を残す。
func TestHeldProposalResolvedMeanwhile(t *testing.T) {
	t.Parallel()
	a := start(t)
	a.do(h{"action": "proposals", "paused": true})
	r := a.do(big(h{"body": "10 以上を許可し、9 は拒否する。[[保留中に解決]]"}))
	a.until("保留", func(s state) bool { return len(s.Proposals.Held) == 1 })
	a.do(h{"action": "proposals", "paused": false})
	s := a.until("確かめ直し", func(s state) bool {
		return slices.ContainsFunc(s.activity(r.RequestID, domain.KindReconsider), func(x view.Run) bool { return x.Status == domain.Done })
	})
	run := s.activity(r.RequestID, domain.KindReconsider)[0]
	if len(s.Proposals.Held) != 0 || s.open(domain.AskProposal) != nil || !strings.Contains(run.Summary, "すでに解決") || len(s.told("proposal.dropped")) != 1 {
		t.Errorf("解決した候補 = %+v %q", s.Proposals, run.Summary)
	}
	if run.Base != s.Issues[0].Revision { // 元の枝の現在の版に、未反映の成果を合わせて読む
		t.Errorf("読んだ版 = %s（成果 %s）", run.Base, s.Issues[0].Revision)
	}
}

// 解決済み、重複、観察で足りる案は出さない。根拠の足りない案は、未確認と示して勧めない。
func TestProposalStanding(t *testing.T) {
	t.Parallel()
	a := start(t)
	for mark, why := range map[string]string{"解決済み": "すでに解決", "重複": "確認済みの範囲と重なり", "観察で足りる": "観察で足り"} {
		r := a.do(big(h{"title": mark, "body": "[[" + mark + "]]"}))
		s := a.until(mark+" の照合", func(s state) bool { return s.assessed(r.RequestID) })
		if run := s.activity(r.RequestID, domain.KindAssess)[0]; !strings.Contains(run.Summary, why) {
			t.Errorf("%s の理由 = %q", mark, run.Summary)
		}
		if len(s.auto()) != 0 || len(s.Proposals.Held) != 0 {
			t.Errorf("%s を提案した", mark)
		}
	}
	a.do(big(h{"title": "根拠不足", "body": "[[根拠不足]]"}))
	s := a.until("提案", func(s state) bool { return len(s.auto()) == 1 })
	if d := s.auto()[0]; d.Recommend != "" || d.Proposal.Standing != domain.StandingUnknown || d.Proposal.Unconfirmed == "" || !strings.Contains(d.Reason, "確かめられていない") {
		t.Errorf("根拠の足りない提案 = %+v %+v", d, d.Proposal)
	}
	a.do(big(h{"title": "要る"}))
	s = a.until("要る提案", func(s state) bool { return len(s.auto()) == 2 })
	d := s.auto()[1]
	if d.Recommend != "approve" || d.Proposal.Reason == "" || d.Reason != d.Proposal.Reason || d.Proposal.Skip == "" || !strings.Contains(d.Options[1].Effect, d.Proposal.Skip) || d.Proposal.Checked == "" {
		t.Errorf("要る提案 = %+v %+v", d, d.Proposal)
	}
}

// 任せた範囲の中の追加の課題は、休止中でもこれまでどおり 1 回 3 件まで加わり、追加の上限も変わらない。超えた分は提案になる。
func TestDelegatedAdditionsIgnorePause(t *testing.T) {
	t.Parallel()
	a, _ := harness(t, []h{}, []h{})
	put := hooks(t, a)
	round := func(n int) h {
		var next []h
		for k := range 5 {
			next = append(next, h{"title": fmt.Sprintf("追加 %d-%d", n, k), "body": "内容", "acceptance": "", "size": "S", "why": "残っている"})
		}
		return h{"summary": "", "conditions": []h{{"text": "全部", "status": "unmet", "basis": ""}}, "next": next}
	}
	put("unconfirmed.json", []string{"まだ残る"})
	put("advice.json", round(1))
	a.do(h{"action": "proposals", "paused": true, "limit": 1})
	r := a.do(fix(h{"scope": "request"}))
	a.until("1 回目の追加", func(s state) bool { return s.request(r.RequestID).Added == 3 })
	put("advice.json", round(2))
	s := a.until("追加の上限", func(s state) bool { return len(s.Proposals.Held) > 0 })
	if q := s.request(r.RequestID); q.Added != domain.MaxAdded || len(s.Issues) != 1+domain.MaxAdded || len(s.Proposals.Held) != 6-domain.MaxAdded || len(s.auto()) != 0 {
		t.Errorf("追加 %d 課題 %d 保留 %d 提案 %d", q.Added, len(s.Issues), len(s.Proposals.Held), len(s.auto()))
	}
}

// hooks は、代役のふるまいを変える指定を、実行ファイルの隣に置く。
func hooks(t *testing.T, a *app) func(name string, v any) {
	return func(name string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(filepath.Dir(a.args[1]), name), b, 0o600))
	}
}

// 前の版の記録を開いても、未回答の提案は残り、出どころを区別して数える。
func TestOldProposalsSurviveUpgrade(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(big(nil))
	s := a.until("提案", func(s state) bool { return len(s.auto()) == 1 })
	asked := a.do(fix(h{"title": "頼む側"}))
	a.done(asked.IssueID)
	a.do(h{"action": "propose", "id": asked.RequestID})
	a.until("頼んだ提案", func(s state) bool {
		return len(s.activity(asked.RequestID, domain.KindPropose)) == 1 && s.Proposals.Open == 1 && len(openOf(s)) == 2
	})
	a.kill()
	st, err := store.Open(filepath.Join(a.dir, "flywheel.db"), false)
	must(t, err)
	must(t, st.Write(func(tx *store.Tx) error { // 設定と出どころを残していなかった頃の形に戻す
		set, err := tx.Settings()
		if err != nil {
			return err
		}
		set.AutoProposals = nil
		if err := tx.SetSettings(set); err != nil {
			return err
		}
		ds, err := store.List[domain.Decision](tx)
		if err != nil {
			return err
		}
		for _, d := range ds {
			if d.Proposal != nil {
				d.Origin, d.Proposal = "", &domain.Proposal{Title: d.Proposal.Title, Body: d.Proposal.Body, Acceptance: d.Proposal.Acceptance, Size: d.Proposal.Size, Why: d.Proposal.Why}
			}
			if err := store.Update(tx, &d); err != nil {
				return err
			}
		}
		return nil
	}))
	must(t, st.Close())
	a.serve()
	s = a.state()
	if len(openOf(s)) != 2 || len(s.auto()) != 1 || s.auto()[0].RequestID != r.RequestID || s.Proposals.Open != 1 || s.Proposals.Limit != 5 || s.Proposals.Paused {
		t.Fatalf("前の記録 = %+v %+v", s.Proposals, openOf(s))
	}
	a.do(h{"action": "proposals", "limit": 1})
	a.do(big(h{"title": "次の要求"}))
	s = a.until("保留", func(s state) bool { return len(s.Proposals.Held) == 1 })
	if len(openOf(s)) != 2 {
		t.Errorf("前からの未回答が変わった: %+v", openOf(s))
	}
	got := a.do(h{"action": "answer", "id": s.auto()[0].ID, "answer": "approve"})
	a.until("前の提案の着手と、空いた分の提案", func(s state) bool {
		return s.issue(got.IssueID).Status == domain.Done && len(s.auto()) == 1 && len(s.Proposals.Held) <= 1
	})
}

func openOf(s state) (out []domain.Decision) {
	for _, d := range s.Decisions {
		if d.Status == domain.Open && d.Kind == domain.AskProposal {
			out = append(out, d)
		}
	}
	return
}

// SV への依頼には、ほかの課題と出荷検証が、どの版で何を確かめたかが入る。確かめ直しでは、いまの版と、保留の間に終わった仕事も入る。
func TestAdviceKnowsWhatIsVerified(t *testing.T) {
	t.Parallel()
	a, calls := harness(t, []h{}, []h{})
	put := hooks(t, a)
	idea := func(title, standing string) h {
		return h{"title": title, "body": title + "の内容", "acceptance": "結果が残る", "size": "S", "why": "残っている", "standing": standing, "checked": "版 X で確認済み", "reason": title + "の理由", "skip": title + "を見送った影響", "need": "normal"}
	}
	last := func() string {
		c := calls("other")
		return c[len(c)-1].Prompt
	}
	short := func(v string) string { return v[:8] }
	has := func(what, text string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(text, p) {
				t.Errorf("%s に「%s」が無い", what, p)
			}
		}
	}
	first := a.do(fix(h{"title": "先に確かめた仕事"}))
	one := a.done(first.IssueID).issue(first.IssueID)
	a.do(h{"action": "candidate"})
	c := a.until("出荷検証", func(s state) bool { return s.Candidates[0].Status == "passed" }).Candidates[0]

	put("unconfirmed.json", []string{"本番の量で確かめていない"})
	put("advice.json", h{"summary": "照合した", "conditions": []h{{"text": "本番", "status": "unknown", "basis": "記録が無い"}},
		"next": []h{idea("直した境界", "resolved"), idea("境界の再検証", "duplicate"), idea("本番の様子見", "observe"), idea("量の検証", "unknown"), idea("保留する仕事", "needed")}})
	a.do(h{"action": "proposals", "limit": 1})
	r := a.do(fix(h{"title": "後の仕事"}))
	s := a.until("照合", func(s state) bool { return s.assessed(r.RequestID) })
	has("照合の依頼", last(), "確認済みの範囲", "先に確かめた仕事", "対象の版 "+short(one.Revision), "受入テストで確かめた範囲: 9、10、11", "出荷検証", "対象の版 "+short(c.Revision), "合格", "元の枝に未反映", "standing")
	if len(s.auto()) != 1 || s.auto()[0].Proposal.Title != "量の検証" || s.auto()[0].Recommend != "" || len(s.Proposals.Held) != 1 || s.Proposals.Held[0].Title != "保留する仕事" {
		t.Fatalf("提案 = %+v 保留 = %+v", s.auto(), s.Proposals.Held)
	}
	has("照合の結果", s.activity(r.RequestID, domain.KindAssess)[0].Summary, "直した境界", "境界の再検証", "本番の様子見")

	// 確かめ直しの答えを待つ間に別の課題が終わったら、その答えは使わない。
	must(t, os.Remove(filepath.Join(filepath.Dir(a.args[1]), "unconfirmed.json")))
	put("advice.json", h{"summary": "要る", "conditions": []h{}, "next": []h{idea("保留する仕事", "needed")}})
	put("hold", "")
	a.do(h{"action": "answer", "id": s.auto()[0].ID, "answer": "reject"})
	a.until("確かめ直しの依頼", func(state) bool { return strings.Contains(last(), "確かめ直す候補") })
	has("確かめ直しの依頼", last(), "保留する仕事", "元の枝 main の現在の版: "+git(t, a.repo, "rev-parse", "main"), "先に確かめた仕事")
	middle := a.do(fix(h{"title": "間に終わった仕事"}))
	a.done(middle.IssueID)
	must(t, os.Remove(filepath.Join(filepath.Dir(a.args[1]), "hold")))
	put("advice.json", h{"summary": "もう要らない", "conditions": []h{}, "next": []h{}})
	s = a.until("いまの記録での確かめ直し", func(s state) bool { return len(s.Proposals.Held) == 0 })
	has("やり直した依頼", last(), "間に終わった仕事", "保留する仕事")
	if n := len(s.activity(r.RequestID, domain.KindReconsider)); n != 2 || len(s.auto()) != 0 || !slices.Contains(s.told("proposal.dropped"), "保留する仕事") {
		t.Errorf("確かめ直し %d 回 提案 %+v", n, s.auto())
	}
}

// 確かめ直しの最中に休止したら、その答えでは尋ねず、保留に戻す。再起動を挟んでも、再開の後に 1 度だけ尋ねる。
func TestPauseWhileReconsidering(t *testing.T) {
	t.Parallel()
	a, calls := harness(t, []h{}, []h{})
	put := hooks(t, a)
	put("unconfirmed.json", []string{"残る"})
	put("advice.json", h{"summary": "", "conditions": []h{}, "next": []h{{"title": "候補", "body": "内容", "acceptance": "", "size": "S", "why": "残る", "standing": "needed"}}})
	a.do(h{"action": "proposals", "paused": true})
	r := a.do(fix(nil))
	a.until("保留", func(s state) bool { return len(s.Proposals.Held) == 1 })
	put("hold", "")
	a.do(h{"action": "proposals", "paused": false})
	a.until("確かめ直しの依頼", func(state) bool {
		c := calls("other")
		return strings.Contains(c[len(c)-1].Prompt, "確かめ直す候補")
	})
	a.do(h{"action": "proposals", "paused": true})
	a.kill()
	a.serve()
	must(t, os.Remove(filepath.Join(filepath.Dir(a.args[1]), "hold")))
	s := a.until("確かめ直しの終わり", func(s state) bool {
		runs := s.activity(r.RequestID, domain.KindReconsider)
		return len(runs) == 1 && runs[0].Status == domain.Done
	})
	if len(s.auto()) != 0 || len(s.Proposals.Held) != 1 {
		t.Fatalf("休止中 = %+v %+v", s.auto(), s.Proposals.Held)
	}
	a.do(h{"action": "proposals", "paused": false})
	a.until("提案", func(s state) bool { return len(s.auto()) == 1 && len(s.Proposals.Held) == 0 })
	time.Sleep(time.Second)
	if s = a.state(); len(openOf(s)) != 1 || len(s.Decisions) != 1 {
		t.Errorf("提案 = %+v", s.Decisions)
	}
}

// 追加の課題を任せた要求でも、振り返りから挙がった案は、保留を経ても尋ねるまで始めない。
// 頼まれた提案と確かめ直しが重なっても、候補を失わず、二重にも尋ねない。見送った案は、もう一度挙がっても始めない。
func TestHeldRetrospectIsAskedNotStarted(t *testing.T) {
	t.Parallel()
	a, calls := harness(t, []h{}, []h{})
	put := hooks(t, a)
	advice := func(titles ...string) h {
		next := []h{}
		for _, x := range titles {
			next = append(next, h{"title": x, "body": "内容", "acceptance": "", "size": "S", "why": "残る", "standing": "needed"})
		}
		return h{"summary": "", "conditions": []h{{"text": "本番", "status": "unknown", "basis": ""}}, "next": next}
	}
	put("unconfirmed.json", []string{"残る"})
	put("advice.json", advice())
	r := a.do(fix(h{"scope": "request"}))
	a.until("照合", func(s state) bool { return s.assessed(r.RequestID) })
	a.do(h{"action": "proposals", "paused": true})
	put("advice.json", advice("甲", "乙"))
	a.do(h{"action": "retrospect", "id": r.RequestID})
	a.until("保留", func(s state) bool { return len(s.Proposals.Held) == 2 })
	put("hold", "")
	a.do(h{"action": "proposals", "paused": false})
	last := func(what string) bool { c := calls("other"); return strings.Contains(c[len(c)-1].Prompt, what) }
	a.until("確かめ直しの依頼", func(state) bool { return last("確かめ直す候補") })
	a.do(h{"action": "propose", "id": r.RequestID})
	a.until("提案の依頼", func(state) bool { return last("次に取り組む課題の案") })
	// 代役は同じ合図で両方の答えを返すので、確かめ直しの側だけを、答えを受け取る前に止めておくことはできない。
	// どちらが先に届いても、課題は増えず、2 件とも 1 度ずつ尋ねる。
	must(t, os.Remove(filepath.Join(filepath.Dir(a.args[1]), "hold")))
	s := a.until("両方の答え", func(s state) bool {
		return !slices.ContainsFunc(s.Activities, func(x view.Run) bool { return x.Run.Active() }) && len(s.Proposals.Held) == 0
	})
	if len(s.Issues) != 1 || s.request(r.RequestID).Added != 0 || len(openOf(s)) != 2 || len(s.told("proposal.dropped")) != 0 {
		t.Fatalf("課題 = %+v 提案 = %+v", s.Issues, openOf(s))
	}
	for _, d := range openOf(s) {
		a.do(h{"action": "answer", "id": d.ID, "answer": "reject"})
	}
	put("advice.json", advice("甲", "丙"))
	a.do(h{"action": "retrospect", "id": r.RequestID})
	a.until("新しい案だけの提案", func(s state) bool { return len(openOf(s)) == 1 && openOf(s)[0].Proposal.Title == "丙" })
	time.Sleep(time.Second)
	if s = a.state(); len(s.Issues) != 1 {
		t.Errorf("聞かずに始めた課題 = %+v", s.Issues)
	}
}

// 追加の課題を任せていても、SV に頼んだ後で除外事項を加えたら、その答えからは始めずに尋ねる。照合でも確かめ直しでも同じ。
// 保留した候補は、確かめ直しを始める前に除外事項を加えたときも尋ねる。
func TestExclusionAddedWhileAsking(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"照合の間", "確かめ直しの前", "確かめ直しの間"} {
		t.Run(when, func(t *testing.T) {
			kind := domain.KindReconsider
			if when == "照合の間" {
				kind = domain.KindAssess
			}
			exclude := h{"action": "scope", "scope": "request", "exclusions": "「候補」は本人が採用するまで課題にしない"}
			t.Parallel()
			a, calls := harness(t, []h{}, []h{})
			put := hooks(t, a)
			put("unconfirmed.json", []string{"残る"})
			put("advice.json", h{"summary": "", "conditions": []h{{"text": "本番", "status": "unknown", "basis": ""}},
				"next": []h{{"title": "候補", "body": "内容", "acceptance": "", "size": "S", "why": "残る", "standing": "needed"}}})
			var r result
			if kind == domain.KindReconsider {
				a.do(h{"action": "proposals", "paused": true})
				r = a.do(fix(h{"scope": "issue"}))
				a.until("保留", func(s state) bool { return len(s.Proposals.Held) == 1 })
				exclude["id"] = r.RequestID
				if when == "確かめ直しの前" {
					a.do(exclude)
				} else {
					a.do(h{"action": "scope", "id": r.RequestID, "scope": "request"})
				}
				put("hold", "")
				a.do(h{"action": "proposals", "paused": false})
			} else {
				put("hold", "")
				r = a.do(fix(h{"scope": "request"}))
			}
			a.until("SV への依頼", func(s state) bool {
				seen := calls("other") // 読むたびに増えるので、1 回だけ読む
				return len(s.activity(r.RequestID, kind)) == 1 && len(seen) > 0 &&
					(kind == domain.KindAssess || strings.Contains(seen[len(seen)-1].Prompt, "確かめ直す候補"))
			})
			if exclude["id"] = r.RequestID; when != "確かめ直しの前" {
				a.do(exclude)
			}
			must(t, os.Remove(filepath.Join(filepath.Dir(a.args[1]), "hold")))
			a.until("提案", func(s state) bool { return len(s.auto()) == 1 })
			time.Sleep(time.Second)
			if s := a.state(); len(s.Issues) != 1 || s.request(r.RequestID).Added != 0 || len(openOf(s)) != 1 {
				t.Errorf("課題 = %+v 提案 = %+v", s.Issues, openOf(s))
			}
		})
	}
}

// 聞かずに加えた課題の実行が枠を待つ間に除外事項を書いたら、始めずに未着手へ戻して尋ねる。止めて直してから再開しても同じ。認めれば最後まで進む。
func TestExclusionAddedWhileQueued(t *testing.T) {
	t.Parallel()
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			t.Parallel()
			a, _ := harness(t, []h{}, []h{})
			put := hooks(t, a)
			a.do(h{"action": "slots", "slots": h{"ai": 2}})
			other := hold(t, a, "ai", resource.Holder{Holder: "ws R-1 開発", Owner: "another", Run: "R-1", Role: domain.RoleDevelop}) // 先頭の枠
			put("unconfirmed.json", []string{"残る"})
			put("advice.json", h{"summary": "", "conditions": []h{{"text": "本番", "status": "unknown", "basis": ""}},
				"next": []h{{"title": "追加調査", "body": "内容", "acceptance": "", "size": "S", "why": "残る", "standing": "needed"}}})
			put("hold", "")
			r := a.do(fix(h{"scope": "request"}))
			a.until("照合の依頼", func(s state) bool {
				x := s.activity(r.RequestID, domain.KindAssess)
				return len(x) == 1 && len(x[0].Active) > 0
			})
			a.do(h{"action": "slots", "slots": h{"ai": 1}}) // 照合が終わると、空きが無い
			must(t, os.Remove(filepath.Join(filepath.Dir(a.args[1]), "hold")))
			added := func(s state) *domain.Issue {
				for _, i := range s.Issues {
					if i.Title == "追加調査" {
						return &i
					}
				}
				return nil
			}
			s := a.until("枠待ちの追加の課題", func(s state) bool {
				i := added(s)
				return i != nil && len(s.runs(i.ID)) == 1 && len(s.runs(i.ID)[0].Waits) >= 2
			})
			id := added(s).ID
			if stop {
				a.do(h{"action": "pause", "id": r.RequestID})
			}
			a.do(h{"action": "scope", "id": r.RequestID, "exclusions": "追加調査は本人が確認するまで着手しない"})
			if stop {
				a.do(h{"action": "resume", "id": r.RequestID})
			}
			s = a.until("着手の確認", func(s state) bool { return s.open(domain.AskStart) != nil })
			must(t, other.Close())
			time.Sleep(time.Second)
			s = a.state()
			if i := s.issue(id); i.Status != domain.Todo || i.StartedAt != 0 || len(s.runs(id)) != 1 || s.runs(id)[0].Status != domain.Cancelled || !strings.Contains(s.open(domain.AskStart).Why, "追加調査は本人が確認するまで") {
				t.Fatalf("課題 = %+v 実行 = %+v 判断 = %+v", i, s.runs(id), s.open(domain.AskStart))
			}
			put("advice.json", h{"summary": "", "conditions": []h{{"text": "本番", "status": "unknown", "basis": ""}}, "next": []h{}})
			a.do(h{"action": "answer", "id": s.open(domain.AskStart).ID, "answer": "approve"})
			a.done(id)
		})
	}
}

// 最初から除外事項を書いて任せた要求では、追加の課題も任せていても、最初の照合の案から尋ねる。採用すれば課題になる。
func TestExclusionsFromStart(t *testing.T) {
	t.Parallel()
	a, _ := harness(t, []h{}, []h{})
	put := hooks(t, a)
	put("unconfirmed.json", []string{"残る"})
	put("advice.json", h{"summary": "", "conditions": []h{{"text": "本番", "status": "unknown", "basis": ""}},
		"next": []h{{"title": "追加調査", "body": "内容", "acceptance": "", "size": "S", "why": "残る", "standing": "needed"}}})
	r := a.do(fix(h{"scope": "request", "exclusions": "追加調査は本人が採用するまで課題にしない"}))
	a.until("提案", func(s state) bool { return len(s.auto()) == 1 })
	time.Sleep(time.Second)
	s := a.state()
	if len(s.Issues) != 1 || s.request(r.RequestID).Added != 0 || len(openOf(s)) != 1 {
		t.Fatalf("課題 = %+v 提案 = %+v", s.Issues, openOf(s))
	}
	put("advice.json", h{"summary": "", "conditions": []h{{"text": "本番", "status": "unknown", "basis": ""}}, "next": []h{}})
	a.do(h{"action": "answer", "id": s.auto()[0].ID, "answer": "approve"})
	a.until("採用した課題", func(s state) bool { return len(s.Issues) == 2 })
}

// 確かめ直しで、候補がすでに尋ねている提案の題名に変わり、要らないと答えられても、元の候補を保留に残す。ほかの候補は進む。
func TestReconsideredIntoExistingWork(t *testing.T) {
	t.Parallel()
	a, _ := harness(t, []h{}, []h{})
	put := hooks(t, a)
	idea := func(n int, title, standing string) h {
		return h{"candidate": n, "title": title, "body": title + "の内容", "acceptance": "", "size": "S", "why": "残る", "standing": standing}
	}
	advice := func(next ...h) {
		put("advice.json", h{"summary": "", "conditions": []h{{"text": "本番", "status": "unknown", "basis": ""}}, "next": append([]h{}, next...)})
	}
	put("unconfirmed.json", []string{"残る"})
	advice()
	r := a.do(fix(nil))
	a.until("照合", func(s state) bool { return s.assessed(r.RequestID) })
	advice(idea(0, "既存", "needed"))
	a.do(h{"action": "propose", "id": r.RequestID})
	a.until("頼んだ提案", func(s state) bool { return len(openOf(s)) == 1 })
	a.do(h{"action": "proposals", "paused": true})
	advice(idea(0, "甲", "needed"), idea(0, "乙", "needed"))
	a.do(h{"action": "retrospect", "id": r.RequestID})
	a.until("保留", func(s state) bool { return len(s.Proposals.Held) == 2 })
	advice(idea(1, "既存", "resolved"), idea(2, "乙", "needed"))
	a.do(h{"action": "proposals", "paused": false})
	a.until("乙の提案", func(s state) bool { return len(s.auto()) == 1 && s.auto()[0].Proposal.Title == "乙" })
	time.Sleep(time.Second)
	s := a.state()
	if held := s.request(r.RequestID).Held; len(held) != 1 || held[0].Title != "甲" || held[0].Body != "甲の内容" || len(s.told("proposal.dropped")) != 0 || len(openOf(s)) != 2 {
		t.Errorf("保留 = %+v 提案 = %+v 中止 = %v", held, openOf(s), s.told("proposal.dropped"))
	}
}

// 契約枠は、知らされるまで未取得のままにし、値を作らない。知らされたら、利用率・リセット・計測時点を示す。
func TestQuotaIsShownOnlyWhenReported(t *testing.T) {
	t.Parallel()
	bin, args := stubs(t)
	a := start(t, args...)
	type quota struct {
		Harness, Status, How string
		Windows              []struct {
			Name     string
			Used     *float64
			ResetsAt *time.Time
			At       time.Time
			Stale    string
		}
	}
	read := func() map[string]quota {
		var v struct{ Quotas []quota }
		_, b := a.call("GET", "/api/state", nil, nil)
		must(t, json.Unmarshal(b, &v))
		out := map[string]quota{}
		for _, q := range v.Quotas {
			out[q.Harness] = q
		}
		return out
	}
	for _, n := range []string{"claude", "codex"} {
		if q, ok := read()[n]; !ok || q.Status != "none" || len(q.Windows) != 0 || !strings.Contains(q.How, "取得できません") {
			t.Fatalf("計測の前の %s = %+v", n, q)
		}
	}
	a.talk(h{"text": "使用量だけでは推定しない"})
	if q := read()["claude"]; q.Status != "none" {
		t.Errorf("知らせが無いのに値がある: %+v", q)
	}
	resets := time.Now().Add(3 * time.Hour).Unix()
	b, err := json.Marshal(h{"status": "allowed", "rateLimitType": "five_hour", "unifiedWindows": h{"five_hour": h{"utilization": 0.25, "resetsAt": resets}, "seven_day": h{"resetsAt": resets}}})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(bin, "quota.json"), b, 0o600))
	a.talk(h{"text": "続き"})
	q := read()["claude"]
	if q.Status != "fresh" || len(q.Windows) != 2 || *q.Windows[0].Used != 25 || q.Windows[0].ResetsAt.Unix() != resets || time.Since(q.Windows[0].At) > time.Minute || q.Windows[1].Used != nil {
		t.Errorf("計測の後 = %+v", q)
	}
	if q := read()["codex"]; q.Status != "none" {
		t.Errorf("別のハーネスの値にした: %+v", q)
	}
	// 数値として読めない利用率では、前の値と計測時点を保ち、ほかの枠だけを新しくする。数値の 0 は 0% として受け取る。
	for _, x := range []struct {
		rate any
		want float64
	}{{"不明", 25}, {0, 0}} {
		b, err := json.Marshal(h{"rateLimitType": "five_hour", "utilization": x.rate, "resetsAt": resets, "unifiedWindows": h{"five_hour": h{"utilization": x.rate, "resetsAt": resets}, "seven_day": h{"utilization": 0.5}}})
		must(t, err)
		must(t, os.WriteFile(filepath.Join(bin, "quota.json"), b, 0o600))
		a.talk(h{"text": fmt.Sprint("利用率 ", x.rate)})
		now := read()["claude"]
		if w := now.Windows; len(w) != 2 || w[0].Used == nil || *w[0].Used != x.want || w[0].At.Equal(q.Windows[0].At) != (x.want == 25) || w[1].Used == nil || *w[1].Used != 50 {
			t.Errorf("利用率 %v の後 = %+v", x.rate, now)
		}
	}
}
