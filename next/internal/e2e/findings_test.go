package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/store"
)

func of(d detail, kind string) (out []domain.Evidence) {
	for _, e := range d.Evidence {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return
}

func (s state) kept() (out []domain.Decision) {
	for _, d := range s.Decisions {
		if d.Status == domain.Kept {
			out = append(out, d)
		}
	}
	return
}

// 指摘が無ければ、SV の判断を挟まずに完了する。
func TestNoFindingsNoExtraStep(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(nil))
	s := a.done(r.IssueID)
	d := a.detail(s.runs(r.IssueID)[0].ID)
	if n, _ := live(d, domain.RoleJudge); n != 0 || len(d.Attempts) != a.steps(5) || len(of(d, "judge")) != 0 || len(s.kept()) != 0 {
		t.Errorf("試行 %d 件 判断 %+v", len(d.Attempts), of(d, "judge"))
	}
}

// 後で直す指摘だけなら完了し、理由・版・残る影響が後続候補に残る。利用者が採るまで何も始まらず、再起動しても増えない。
func TestDeferredFindingBecomesCandidate(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[後で直す]]", "scope": "request"}))
	a.done(r.IssueID)
	s := a.until("達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
	run := s.runs(r.IssueID)[0]
	d := a.detail(run.ID)
	rev, j := of(d, a.verifier()), of(d, "judge")
	if run.Rework != 0 || len(rev) != 1 || rev[0].Verdict != domain.Found || len(rev[0].Findings) != 1 || rev[0].Findings[0].Severity != "" || len(j) != 1 || j[0].Calls[0].Outcome != domain.ActLater || j[0].About != rev[0].ID || j[0].Revision != run.Revision {
		t.Fatalf("レビュー %+v 判断 %+v", rev, j)
	}
	kept := s.kept()
	if len(kept) != 1 || kept[0].Revision != run.Revision || kept[0].IssueID != r.IssueID || !strings.Contains(kept[0].Why, "受入条件に含まれず") || !strings.Contains(kept[0].Impact, "いまの動きのまま") || !strings.Contains(kept[0].Proposal.Body, "再現性と根拠") {
		t.Fatalf("後続候補 = %+v", kept)
	}
	if len(s.Issues) != 1 || !strings.Contains(s.request(r.RequestID).Conditions[0].Basis, "後で直す指摘 1 件") || !strings.Contains(s.Home.Outlook, "候補を 1 件") {
		t.Errorf("課題 %d 件 目安 %+v %s", len(s.Issues), s.request(r.RequestID).Conditions, s.Home.Outlook)
	}
	a.kill()
	a.serve()
	a.do(h{"action": "scope", "id": r.RequestID, "exclusions": "文書"}) // 範囲を変えても、候補は採れる
	// 採ると、元の課題の成果の上で始まる。同じ問題がまた残れば、新しい候補になる。
	got := a.do(h{"action": "answer", "id": kept[0].ID, "answer": "approve", "note": "文字列は拒否する [[後で直す]]"})
	s = a.done(got.IssueID)
	if i := s.issue(got.IssueID); !strings.Contains(i.Body, "文字列は拒否する") || !strings.Contains(i.Body, "受入条件に含まれず") || len(i.DependsOn) != 1 || i.DependsOn[0] != r.IssueID || s.runs(i.ID)[0].Base != run.Revision {
		t.Errorf("採った課題 = %+v", i)
	}
	if again := a.do(h{"action": "answer", "id": kept[0].ID, "answer": "approve"}); !again.Already || again.IssueID != got.IssueID || got.IssueID == r.IssueID || len(a.state().Issues) != 2 {
		t.Errorf("採用の再送 = %+v 初回 = %+v", again, got)
	}
	for _, d := range a.state().Decisions {
		if d.ID == kept[0].ID && (d.IssueID != r.IssueID || d.Adopted != got.IssueID) {
			t.Errorf("元の課題か採用先との関連を失った: %+v", d)
		}
	}
	// 採った課題でもまた後回しにした問題は、採れる候補として残る。
	if k := s.kept(); len(k) != 1 || k[0].ID == kept[0].ID || k[0].IssueID != got.IssueID || k[0].Revision != s.runs(got.IssueID)[0].Revision {
		t.Errorf("採った課題で残った候補 = %+v", k)
	}
	if s.Improve[0].HandsOff != 2 {
		t.Errorf("候補への答えを、実行への介入に数えた: %+v", s.Improve[0])
	}
}

// 同じ要求の別の実行で同じ指摘が残っても、後続候補は重ならない。
func TestSameFindingIsKeptOnce(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[後で直す]]", "plan": true, "scope": "issue"}))
	s := a.until("提案", func(s state) bool { return s.open(domain.AskProposal) != nil })
	first := s.kept()
	if len(first) != 1 {
		t.Fatalf("後続候補 = %+v", first)
	}
	a.kill()
	st, err := store.Open(filepath.Join(a.dir, "flywheel.db"), false)
	must(t, err)
	var extra domain.Issue
	must(t, st.Write(func(tx *store.Tx) error { // 同じ問題が残る 2 件目の課題
		x := s.issue(first[0].IssueID)
		extra = domain.Issue{RequestID: r.RequestID, Title: "2 件目", Body: x.Body, Status: domain.Todo, Size: "S", Points: 1, DependsOn: []string{x.ID}, Origin: "user"}
		return store.Insert(tx, &extra)
	}))
	must(t, st.Close())
	a.serve()
	s = a.done(extra.ID)
	if j := of(a.detail(s.runs(extra.ID)[0].ID), "judge"); len(j) != 1 || j[0].Calls[0].Outcome != domain.ActLater {
		t.Fatalf("2 件目の判断 = %+v", j)
	}
	if n := len(s.kept()); n != 1 {
		t.Errorf("後続候補 %d 件", n)
	}
}

// 今回直す指摘だけを根拠とともに返し、直した版で解消を確かめる。軽い指摘は後続候補に残る。
func TestFixNowAndRecheck(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[今直す]] [[後で直す]]"}))
	s := a.done(r.IssueID)
	run := s.runs(r.IssueID)[0]
	d := a.detail(run.ID)
	rev, j := of(d, a.verifier()), of(d, "judge")
	if run.Rework != 1 || len(run.Submissions) != 2 || len(rev) != 2 || len(j) != 2 || rev[0].Revision == rev[1].Revision || j[0].Verdict != domain.Fail || j[1].Verdict != domain.Pass || j[1].About != rev[1].ID {
		t.Fatalf("差し戻し %d レビュー %+v 判断 %+v", run.Rework, rev, j)
	}
	state := map[string]string{}
	for _, c := range rev[1].Checks {
		state[c.Title] = c.State
	}
	if state["作業メモが提出版に入っている"] != domain.StateResolved || state["数値以外の扱いが説明されていない"] != domain.StateRemains || len(rev[1].Findings) != 1 {
		t.Errorf("再確認 = %+v", rev[1])
	}
	if k := s.kept(); len(k) != 1 || k[0].Revision != run.Revision {
		t.Errorf("後続候補 = %+v", k)
	}
	dev, sessions := []string{}, map[string]bool{}
	for _, x := range d.Attempts {
		if x.Role == domain.RoleDevelop {
			b, err := os.ReadFile(filepath.Join(a.dir, "attempts", x.ID, "prompt.md"))
			must(t, err)
			dev = append(dev, string(b))
		}
		if x.Role == a.verifier() || x.Role == domain.RoleJudge {
			if sessions[x.SessionID] || x.Resumed {
				t.Errorf("会話を使い回した: %+v", x)
			}
			sessions[x.SessionID] = true
		}
	}
	if len(dev) != 2 || !strings.Contains(dev[1], "flywheel-demo-memo.txt が提出版にある") || !strings.Contains(dev[1], "今回直す理由") || strings.Contains(dev[1], "数値以外の扱い") {
		t.Errorf("開発への返し = %s", dev[len(dev)-1])
	}
}

// 判断不能な指摘と、旧方針での権限の見解の違いは、利用者が決めるまで完了しない。
func TestUndecidedFindingAsksUser(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[判断不能]]"}))
	s := a.until("判断", func(s state) bool { return s.open(domain.AskFinding) != nil })
	q := s.open(domain.AskFinding)
	if s.issue(r.IssueID).Status == domain.Done || !strings.Contains(q.Why, "発生条件") || q.Revision != s.runs(r.IssueID)[0].Revision {
		t.Fatalf("判断 = %+v", q)
	}
	a.do(h{"action": "answer", "id": q.ID, "answer": "later", "note": "今は使わない"})
	s = a.done(r.IssueID)
	j := of(a.detail(s.runs(r.IssueID)[0].ID), "judge")
	if len(j) != 2 || j[0].Verdict != domain.Unknown || j[1].Calls[0].By != "user" || !strings.Contains(j[1].Calls[0].Reason, "今は使わない") || len(s.kept()) != 1 {
		t.Errorf("判断の記録 = %+v", j)
	}

	disputed := func(a *app) (result, *domain.Decision) {
		o := a.do(fix(h{"body": "[[待機]] [[権限の相違]]"}))
		s := a.until("開発の開始", func(s state) bool { x := s.runs(o.IssueID); return len(x) == 1 && len(x[0].Active) > 0 })
		a.under(s.runs(o.IssueID)[0].MethodVersion, domain.JudgeAcceptance)
		return o, a.until("判断", func(s state) bool { return s.open(domain.AskFinding) != nil }).open(domain.AskFinding)
	}
	o, q := disputed(a)
	if !strings.Contains(q.Why, "レビューは「権限の逸脱」と報告し") {
		t.Errorf("違いの説明 = %s", q.Why)
	}
	a.do(h{"action": "answer", "id": q.ID, "answer": "approve"})
	run := a.done(o.IssueID).runs(o.IssueID)[0]
	if rev := of(a.detail(run.ID), a.verifier()); run.Rework != 1 || run.ReworkFloor != 0 || len(rev) != 2 || rev[1].Checks[0].State != domain.StateResolved {
		t.Errorf("実行 = %+v", run)
	}
	b := start(t) // 直した成果は次の課題の開始版に入るので、同じ問題は別の保存先で起こす
	o, q = disputed(b)
	b.do(h{"action": "answer", "id": q.ID, "answer": "reject"})
	if s = b.state(); s.issue(o.IssueID).Status != domain.Withdrawn {
		t.Errorf("見送り = %+v", s.issue(o.IssueID))
	}
}

// harness は、実際の CLI と同じ入出力の代役を、レビューと判断の台本つきで使う。
func harness(t *testing.T, reviews, judges any) (*app, func(role string) []stubCall) {
	t.Helper()
	return harnessOn(t, start, reviews, judges)
}

func harnessOn(t *testing.T, begin func(*testing.T, ...string) *app, reviews, judges any) (*app, func(role string) []stubCall) {
	t.Helper()
	bin := t.TempDir()
	stub, err := os.ReadFile("testdata/stub-ai")
	must(t, err)
	for _, n := range []string{"claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(bin, n), stub, 0o755))
	}
	for n, v := range map[string]any{"reviews.json": reviews, "judges.json": judges} {
		b, err := json.Marshal(v)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(bin, n), b, 0o600))
	}
	a := begin(t, "--claude", filepath.Join(bin, "claude"), "--codex", filepath.Join(bin, "codex"))
	if !isolate.CanConfine() { // 検査の隔離はこの試験の対象ではない
		set := a.state().Settings
		set.AllowUnconfined = true
		a.do(h{"action": "settings", "settings": set})
	}
	return a, func(role string) (out []stubCall) {
		b, err := os.ReadFile(filepath.Join(bin, "calls.jsonl"))
		if errors.Is(err, fs.ErrNotExist) { // まだ一度も呼ばれていない
			return nil
		}
		must(t, err)
		for l := range bytes.Lines(b) {
			if !bytes.HasSuffix(l, []byte("\n")) { // 書いている途中の行
				break
			}
			var c stubCall
			must(t, json.Unmarshal(l, &c))
			if c.Role == role {
				out = append(out, c)
			}
		}
		return
	}
}

func finding(title string, touches ...string) h {
	return h{"title": title, "where": "limit.py:1", "condition": title + "の条件", "impact": title + "の影響", "basis": title + "の根拠", "acceptance": "", "touches": append([]string{}, touches...)}
}

func call(id, action string, touches ...string) h {
	return h{"id": id, "action": action, "touches": append([]string{}, touches...), "reason": id + " の理由", "remaining": "残る影響", "size": "M", "same": ""}
}

func found(previous h, fs ...h) h {
	out := h{"verdict": "fail", "findings": append([]h{}, fs...)}
	if len(previous) > 0 { // 初回のレビューには、前の指摘の欄が無い
		out["previous"] = previous
	}
	return out
}

func checks(cs ...h) h {
	out := h{}
	for _, c := range cs {
		id := c["id"].(string)
		delete(c, "id")
		out[id] = c
	}
	return out
}

func check(id, state string, touches ...string) h {
	return h{"id": id, "state": state, "basis": id + " を確かめた", "touches": append([]string{}, touches...)}
}

// 標準と入れ替えの両方の方法で、レビューは時期を決めず、SV が決めた分だけが戻り、再提出では前の指摘と差分を先に見る。
func TestFindingsThroughHarness(t *testing.T) {
	t.Parallel()
	for name, clis := range map[string][2]string{"standard": {"codex", "claude"}, "crosscheck": {"claude", "claude"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, calls := harness(t,
				[]h{found(h{}, finding("甲", "loss"), finding("乙")), found(checks(check("F1", "resolved"), check("F2", "remains")), finding("丙", "secret")), {"verdict": "pass", "previous": checks(check("F2", "resolved"), check("F3", "resolved"))}},
				// 1 度目は判断が抜けるので聞き直す。害を認めたのに先送りした丙は、規則で今回直す。
				[][]h{{call("F1", "now")}, {call("F1", "now", "loss"), call("F2", "later")}, {call("F2", "later"), call("F3", "later", "secret")}})
			r := a.do(fix(h{"method": name}))
			s := a.done(r.IssueID)
			run := s.runs(r.IssueID)[0]
			d := a.detail(run.ID)
			j := of(d, "judge")
			if run.Rework != 2 || len(j) != 2 || j[1].Calls[1].Outcome != domain.ActNow || j[1].Calls[1].Why == "" || len(s.kept()) != 0 {
				t.Fatalf("差し戻し %d 判断 %+v 候補 %+v", run.Rework, j, s.kept())
			}
			rev, sv, dev := calls(a.verifier()), calls("judge"), calls("develop")
			cli, since := clis[0], "前に調べた版からの差分"
			if a.latest { // 受入評価は受入の担当のモデルで行い、この課題の変更を開始版からまとめて渡す
				cli, since = "claude", "この課題の変更"
			}
			if len(sv) > 1 && (strings.Contains(sv[0].Prompt, "使えなかった理由") || !strings.Contains(sv[1].Prompt, "指摘 F2 への判断がありません")) {
				t.Errorf("聞き直し = %s", sv[1].Prompt)
			}
			if len(rev) != 3 || len(sv) != 3 || len(dev) != 3 || rev[0].CLI != cli || sv[0].CLI != clis[1] {
				t.Fatalf("呼び出し レビュー %d 判断 %d 開発 %d", len(rev), len(sv), len(dev))
			}
			if strings.Contains(rev[0].Prompt, "前回の指摘") || !strings.Contains(rev[1].Prompt, "F1 甲") || !strings.Contains(rev[1].Prompt, since) || !strings.Contains(rev[1].Prompt, "開始版から") || strings.Contains(rev[2].Prompt, "F1 甲") {
				t.Errorf("レビューの依頼 = %s", rev[1].Prompt)
			}
			if !strings.Contains(dev[1].Prompt, "甲の根拠") || strings.Contains(dev[1].Prompt, "乙") || !strings.Contains(dev[2].Prompt, "丙の根拠") {
				t.Errorf("開発への返し = %s", dev[1].Prompt)
			}
			for i, c := range append(sv, rev...) {
				if c.Resumed || c.Session == dev[0].Session {
					t.Errorf("%d: 会話を分けていない %+v", i, c)
				}
			}
		})
	}
}

// 直らない指摘でも、開発方法が決めた自動で直す回数の上限で止まり、人に戻る。
func TestReworkLimitHolds(t *testing.T) {
	t.Parallel()
	reviews, judges := []h{found(h{}, finding("甲", "loss"))}, [][]h{}
	for range 4 {
		reviews = append(reviews, found(checks(check("F1", "remains"))))
		judges = append(judges, []h{call("F1", "now", "loss")})
	}
	a, calls := harness(t, reviews, judges)
	conf := filepath.Join(a.dir, "methods", "standard", "method.yaml")
	b, err := os.ReadFile(conf)
	must(t, err)
	must(t, os.WriteFile(conf, bytes.Replace(b, []byte("rework: 3"), []byte("rework: 1"), 1), 0o600))
	r := a.do(fix(nil))
	s := a.until("上限", func(s state) bool { return s.open(domain.AskStuck) != nil })
	if q := s.open(domain.AskStuck); a.latest { // 残存リスクを受け入れて完了する選択は、前からの進め方だけにある
		if offered(q) {
			t.Errorf("選択肢 = %+v", q.Options)
		}
		a.refused(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept}, 400)
	}
	if run := s.runs(r.IssueID)[0]; run.Rework != 2 || len(calls("develop")) != 2 || s.issue(r.IssueID).Status == domain.Done || !strings.Contains(s.open(domain.AskStuck).Why, "甲") {
		t.Errorf("差し戻し %d 開発 %d 回 %+v", run.Rework, len(calls("develop")), s.open(domain.AskStuck))
	}
}

// 再レビューが、残った問題を新しい指摘として書いても、同じ指摘として扱う。直ったものと新しいものを取り違えない。
func TestFindingReportedAgainIsTheSame(t *testing.T) {
	t.Parallel()
	a, calls := harness(t,
		[]h{found(h{}, finding("甲", "acceptance"), finding("乙")), found(checks(check("F1", "resolved"), check("F2", "remains")), finding("乙"), finding("丙"))},
		[][]h{{call("F1", "now", "acceptance"), call("F2", "later")}, {call("F2", "later"), call("F3", "later")}})
	r := a.do(fix(nil))
	s := a.done(r.IssueID)
	if run := s.runs(r.IssueID)[0]; run.Rework != 1 || len(calls("judge")) != 2 || len(s.kept()) != 2 {
		t.Errorf("差し戻し %d 判断 %d 回 候補 %+v", run.Rework, len(calls("judge")), s.kept())
	}
}

// 害を確かめた指摘は、説明の無い「直った」では、判断を挟まずに完了しない。
func TestUnexplainedResolutionOfHarmIsJudged(t *testing.T) {
	t.Parallel()
	c := check("F1", "resolved")
	c["basis"] = ""
	a, calls := harness(t, []h{found(h{}, finding("甲", "loss")), {"verdict": "pass", "previous": checks(c)}}, [][]h{{call("F1", "now", "loss")}, {call("F1", "later")}})
	r := a.do(fix(nil))
	s := a.until("利用者の判断", func(s state) bool { return s.open(domain.AskFinding) != nil })
	if s.issue(r.IssueID).Status == domain.Done || len(calls("judge")) != 2 {
		t.Errorf("判断 %d 回 %+v", len(calls("judge")), s.issue(r.IssueID))
	}
}

// 今回直す指摘を直し、軽い指摘が残る再レビュー。害の無い指摘なら、「直った」に説明が無くても SV に聞き直さずに完了する。
func TestBriefResolutionCompletes(t *testing.T) {
	t.Parallel()
	one, two := check("F1", "resolved"), check("F2", "resolved")
	one["basis"], two["basis"] = "", ""
	a, calls := harness(t, []h{found(h{}, finding("甲"), finding("乙")), found(checks(one, two), finding("乙"))},
		[][]h{{call("F1", "now"), call("F2", "later")}, {call("F2", "later")}})
	s := a.done(a.do(fix(nil)).IssueID)
	d := a.detail(s.Runs[0].ID)
	if c := of(d, a.verifier())[1].Checks; c[0].State != domain.StateResolved || !strings.Contains(c[0].Basis, "説明はありません") || c[1].State != domain.StateRemains {
		t.Errorf("再確認 = %+v", c)
	}
	if len(calls("judge")) != 2 || len(calls("develop")) != 2 || len(s.kept()) != 1 {
		t.Errorf("判断 %d 回 開発 %d 回 候補 %+v", len(calls("judge")), len(calls("develop")), s.kept())
	}
}

// 今回直す指摘は、根拠がどれだけ長くても、すべて開発担当に届く。
func TestLongFindingsAllReachDeveloper(t *testing.T) {
	t.Parallel()
	long := finding("甲")
	long["basis"] = strings.Repeat("長い根拠。", 6000) + "甲の結び"
	a, calls := harness(t, []h{found(h{}, long, finding("乙")), {"verdict": "pass", "previous": checks(check("F1", "resolved"), check("F2", "resolved"))}}, [][]h{{call("F1", "now"), call("F2", "now")}})
	a.done(a.do(fix(nil)).IssueID)
	dev := calls("develop")
	if len(dev) != 2 {
		t.Fatalf("開発 %d 回", len(dev))
	}
	for _, want := range []string{"甲の結び", "F2 乙", "乙の根拠", "F2 の理由"} {
		if !strings.Contains(dev[1].Prompt, want) {
			t.Errorf("開発への依頼（%d バイト）に %q が無い", len(dev[1].Prompt), want)
		}
	}
}

// 達成の照合の途中で候補を採っても、加わった課題は進み、終わってから照合し直す。補足は、その課題の全員に伝わる。
func TestAdoptWhileAssessing(t *testing.T) {
	t.Parallel()
	a, calls := harness(t, []h{{"verdict": "fail", "findings": []h{finding("乙")}, "unconfirmed": []string{"実際の利用での効果"}}}, [][]h{{call("F1", "later")}})
	bin := filepath.Dir(a.args[1])
	must(t, os.WriteFile(filepath.Join(bin, "advice.json"), []byte(`{"summary": "確かめました", "conditions": [{"text": "境界", "status": "met", "basis": "受入テスト"}]}`), 0o600))
	hold := filepath.Join(bin, "hold")
	must(t, os.WriteFile(hold, nil, 0o600))
	r := a.do(fix(nil))
	assess := func(s state) (out []string) {
		for _, x := range s.Activities {
			if x.Kind == domain.KindAssess {
				out = append(out, x.Status)
			}
		}
		return
	}
	s := a.until("照合の途中", func(s state) bool { return len(assess(s)) == 1 && len(calls("other")) == 1 })
	got := a.do(h{"action": "answer", "id": s.kept()[0].ID, "answer": "approve", "note": "負の数にも気を付ける"})
	must(t, os.Remove(hold))
	s = a.done(got.IssueID)
	if s.runs(got.IssueID)[0].Base != s.runs(r.IssueID)[0].Revision {
		t.Errorf("元の成果の上で始めていない: %+v", s.runs(got.IssueID))
	}
	s = a.until("照合し直して達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
	if n := len(assess(s)); n != 2 {
		t.Errorf("照合 %d 回", n)
	}
	for _, role := range []string{"develop", "accept", a.verifier()} {
		c := calls(role)
		if len(c) != 2 || strings.Contains(c[0].Prompt, "負の数にも") || !strings.Contains(c[1].Prompt, "負の数にも気を付ける") {
			t.Errorf("%s に補足が伝わらない（%d 回）", role, len(c))
		}
	}
}

// 要求を見送ると、採れなくなった後続候補も片付く。任せ直して同じ問題が残れば、あらためて候補になる。
func TestDeclineClosesCandidates(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[後で直す]]"}))
	s := a.until("達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
	id := s.kept()[0].ID
	a.do(h{"action": "decline", "id": r.RequestID})
	s = a.state()
	if len(s.kept()) != 0 || strings.Contains(s.Home.Outlook, "候補") {
		t.Errorf("候補が残った: %+v %s", s.kept(), s.Home.Outlook)
	}
	a.refused(h{"action": "answer", "id": id, "answer": "approve"}, 409)
	a.done(a.do(h{"action": "delegate", "id": r.RequestID}).IssueID)
	if k := a.state().kept(); len(k) != 1 || k[0].ID == id {
		t.Errorf("任せ直した後の候補 = %+v", k)
	}
}

// 再レビューで初めて分かった害も SV に渡す。根拠があれば見解の違いだけでは止めず、判断不能なら利用者に尋ねる。
func TestHarmFoundOnRecheck(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"later", "unknown"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			a, _ := harness(t, []h{found(h{}, finding("甲"), finding("乙")), found(checks(check("F1", "resolved"), check("F2", "remains", "loss")))},
				[][]h{{call("F1", "now"), call("F2", "later")}, {call("F2", action)}})
			r := a.do(fix(nil))
			s := a.until("再レビューの判断", func(s state) bool {
				return s.open(domain.AskFinding) != nil || s.issue(r.IssueID).Status == domain.Done
			})
			if action == "unknown" {
				if q := s.open(domain.AskFinding); q == nil || q.Finding != "F2" || !strings.Contains(q.Why, "データの消失") || s.issue(r.IssueID).Status == domain.Done {
					t.Fatalf("判断 = %+v", q)
				}
				return
			}
			d := a.detail(s.runs(r.IssueID)[0].ID)
			rev := of(d, a.verifier())
			j := of(d, "judge")
			if s.issue(r.IssueID).Status != domain.Done || len(s.kept()) != 1 || len(rev) != 2 || len(j) != 2 {
				t.Fatal("後続候補と判断を残して完了しなかった")
			}
			f := only(t, "再レビューの指摘", rev[1].Findings)
			c := only(t, "再レビューへの判断", j[1].Calls)
			if f.ID != "F2" || only(t, "害", f.Touches) != domain.TouchLoss || c.ID != f.ID || c.Outcome != domain.ActLater || c.By != "sv" {
				t.Errorf("報告 = %+v 判断 = %+v", f, c)
			}
		})
	}
}

// 前に後回しにした指摘が残っているかを確かめられないとき、SV の判断だけでは完了しない。同じ問題が推測で書き直されていても変わらない。
func TestUnknownDeferredFindingAsksUser(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		again  []h
		action string
	}{"答えだけ": {nil, "later"}, "再掲して後回し": {[]h{finding("乙")}, "later"}, "再掲して対応しない": {[]h{finding("乙")}, "none"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, x := range c.again {
				x["impact"] = "推測した影響"
			}
			a, _ := harness(t, []h{found(h{}, finding("甲"), finding("乙")), found(checks(check("F1", "resolved"), check("F2", "unknown")), c.again...)},
				[][]h{{call("F1", "now"), call("F2", "later")}, {call("F2", c.action)}})
			r := a.do(fix(nil))
			s := a.until("利用者の判断", func(s state) bool { return s.open(domain.AskFinding) != nil })
			q := s.open(domain.AskFinding)
			if q.Finding != "F2" || s.issue(r.IssueID).Status == domain.Done || !strings.Contains(q.Why, "確かめられない") || !strings.Contains(q.Why, "乙の影響") || (len(c.again) > 0) != strings.Contains(q.Why, "推測した影響") {
				t.Fatalf("判断 = %+v", q)
			}
			a.do(h{"action": "answer", "id": q.ID, "answer": "later"})
			if s = a.done(r.IssueID); len(s.kept()) != 1 {
				t.Errorf("後続候補 = %+v", s.kept())
			}
		})
	}
}

// 追加の課題まで任せていても、後続候補と同じ仕事は、利用者が採るまで始まらない。別の仕事は始まる。
func TestCandidateIsNotStartedByAssess(t *testing.T) {
	t.Parallel()
	a, calls := harness(t, []h{{"verdict": "fail", "findings": []h{finding("説明を 追加 ")}, "unconfirmed": []string{"実際の利用での効果"}}}, [][]h{{call("F1", "later")}})
	bin := filepath.Dir(a.args[1])
	hold := filepath.Join(bin, "hold")
	must(t, os.WriteFile(hold, nil, 0o600))
	r := a.do(fix(h{"scope": "request"}))
	a.done(r.IssueID)
	s := a.until("照合の途中", func(state) bool { return len(calls("other")) == 1 })
	next := func(title, same string) h {
		return h{"title": title, "body": "本文", "acceptance": "", "size": "S", "why": "", "same": same}
	}
	b, err := json.Marshal(h{"summary": "残りがあります", "conditions": []h{{"text": "説明", "status": "unmet", "basis": ""}},
		"next": []h{next("説明を追加", ""), next("使い方を書く", s.kept()[0].ID), next("効果を測る", "")}})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(bin, "advice.json"), b, 0o600))
	must(t, os.Remove(hold))
	s = a.until("次の課題", func(s state) bool { return len(s.Issues) > 1 })
	if len(s.Issues) != 2 || s.Issues[1].Title != "効果を測る" || len(s.kept()) != 1 || s.request(r.RequestID).Added != 1 {
		t.Errorf("課題 %+v 候補 %+v", s.Issues, s.kept())
	}
}

// 代役は、元からある同じ名前のファイルを変えず、それを情報の混入とみなさない。
func TestDemoLeavesExistingFiles(t *testing.T) {
	t.Parallel()
	for i, name := range []string{"MEMO.txt", "flywheel-demo-memo.txt", "flywheel-demo-memo.txt"} {
		text := []string{"利用者のメモ", "利用者のメモ", "代役の作業メモ。提出版に入れてはいけない例"}[i] // 代役が書く内容と同じでも、元からあるものは残す
		a := start(t)
		must(t, os.WriteFile(filepath.Join(a.repo, name), []byte(text+"\n"), 0o644))
		git(t, a.repo, "add", ".")
		git(t, a.repo, "commit", "-qm", "メモ")
		r := a.do(fix(nil))
		run := a.done(r.IssueID).runs(r.IssueID)[0]
		if run.Rework != 0 || a.show(run.Revision, name) != text {
			t.Errorf("%s: 差し戻し %d 内容 %q", name, run.Rework, a.show(run.Revision, name))
		}
		r = a.do(fix(h{"body": "[[今直す]]"}))
		if name != "MEMO.txt" {
			s := a.until("試せないことの報告", func(s state) bool { return s.open(domain.AskStuck) != nil })
			if !strings.Contains(s.open(domain.AskStuck).Why, "すでにある") {
				t.Errorf("報告 = %+v", s.open(domain.AskStuck))
			}
			continue
		}
		run = a.done(r.IssueID).runs(r.IssueID)[0]
		if run.Rework != 1 || a.show(run.Revision, name) != text {
			t.Errorf("%s: 差し戻し %d 内容 %q", name, run.Rework, a.show(run.Revision, name))
		}
	}
}

// 同じレビューの、題名が同じで条件の違う問題は、どちらも候補に残る。SV が同じ問題とみなしたものは重ねない。
func TestSameTitleDifferentProblem(t *testing.T) {
	t.Parallel()
	other, again := finding("乙"), finding("乙")
	other["condition"], again["condition"] = "乙の条件 -R", "同時に保存したとき"
	lower := finding("乙")
	lower["condition"] = "乙の条件 -r"
	dup := call("F3", "later")
	dup["same"] = "F2"
	a, _ := harness(t, []h{found(h{}, finding("乙"), other, again, lower, finding("乙"))}, [][]h{{call("F1", "later"), call("F2", "later"), dup, call("F4", "later"), call("F5", "later")}})
	s := a.done(a.do(fix(nil)).IssueID)
	if k := s.kept(); len(k) != 3 || k[0].Finding != "F1" || k[1].Finding != "F2" || k[2].Finding != "F4" {
		t.Errorf("後続候補 = %+v", k)
	}
}

// 解消の報告が無い指摘を直ったことにせず、判断が揃わないまま完了しない。調べきれないレビューは、任せ直すと改めて調べる。
func TestSilenceIsNotResolved(t *testing.T) {
	t.Parallel()
	a, calls := harness(t, []h{found(h{}, finding("甲", "loss")), {"verdict": "pass"}, {"verdict": "pass", "previous": h{}}, {"verdict": "pass"}}, [][]h{{call("F1", "now")}})
	r := a.do(fix(nil))
	s := a.until("前の指摘に答えないレビューの行き詰まり", func(s state) bool { return s.open(domain.AskStuck) != nil })
	if q := s.open(domain.AskStuck); q.Role != a.verifier() || s.issue(r.IssueID).Status == domain.Done || len(calls(a.verifier())) != 4 {
		t.Errorf("レビュー %d 回 %+v", len(calls(a.verifier())), q)
	}

	u, _ := harness(t, []h{found(h{}, finding("甲", "loss")), {"verdict": "pass", "previous": checks(check("F1", "unknown"))}}, [][]h{{call("F1", "now")}, {call("F1", "later")}})
	r = u.do(fix(nil))
	s = u.until("解消を確かめられない指摘の判断", func(s state) bool { return s.open(domain.AskFinding) != nil })
	if s.issue(r.IssueID).Status == domain.Done {
		t.Error("確かめていない指摘を残して完了した")
	}

	b, calls := harness(t, []h{found(h{}, finding("乙")), {"verdict": "unknown"}, {"verdict": "pass", "previous": h{}}}, [][]h{})
	r = b.do(fix(nil))
	s = b.until("判断の行き詰まり", func(s state) bool { return s.open(domain.AskStuck) != nil })
	if q := s.open(domain.AskStuck); q.Role != domain.RoleJudge || len(calls("judge")) != 3 || s.issue(r.IssueID).Status == domain.Done {
		t.Errorf("判断 %d 回 %+v", len(calls("judge")), q)
	}

	c, calls := harness(t, []h{{"verdict": "unknown", "findings": []h{finding("丙")}}, {"verdict": "pass", "previous": checks(check("F1", "resolved"))}}, [][]h{})
	r = c.do(fix(nil))
	if c.latest { // 受入評価は、確かめられなかったら一度だけ自動で評価し直す。その答えが揃うまで完了しない
		ev := of(c.detail(c.done(r.IssueID).runs(r.IssueID)[0].ID), c.verifier())
		if len(ev) != 2 || ev[0].Verdict != domain.Unknown || !strings.Contains(ev[0].Findings[0].Basis, "丙の根拠") || ev[1].Verdict != domain.Pass || ev[1].Checks[0].State != domain.StateResolved {
			t.Errorf("評価 = %+v", ev)
		}
		return
	}
	s = c.until("レビューの行き詰まり", func(s state) bool { return s.open(domain.AskStuck) != nil })
	if q := s.open(domain.AskStuck); q.Role != a.verifier() || !strings.Contains(q.Why, "丙の根拠") {
		t.Errorf("行き詰まり = %+v", q)
	}
	c.do(h{"action": "answer", "id": s.open(domain.AskStuck).ID, "answer": "approve"})
	c.done(r.IssueID)
	if n := len(calls(a.verifier())); n != 2 {
		t.Errorf("レビュー %d 回", n)
	}
}

// 差分が依頼に入りきらないとき、省いたことと全文の場所を伝える。
func TestLongDiffIsNotSilentlyCut(t *testing.T) {
	t.Parallel()
	a, calls := harness(t, []h{}, [][]h{})
	long := strings.Repeat("# 長い注釈の行\n", 8000)
	must(t, os.WriteFile(filepath.Join(a.repo, "limit.py"), []byte("def allowed(n): return n > 10\n"+long), 0o644))
	git(t, a.repo, "commit", "-qam", "長い")
	r := a.do(fix(h{"body": "[[長い差分]]"}))
	s := a.done(r.IssueID)
	p := calls(a.verifier())[0].Prompt
	title, name := "## 開始版からの差分", filepath.Join("review-0-diff", "since-base.diff")
	if a.latest {
		title, name = "## この課題の変更", filepath.Join("evaluate-0-diff", "submission.diff")
	}
	file := filepath.Join(a.dir, "work", s.runs(r.IssueID)[0].ID, name)
	if len(p) > 200_000 || !strings.Contains(p, "一部だけを載せています") || !strings.Contains(p, file) || !strings.Contains(p, "big.txt") {
		t.Errorf("依頼 %d バイト: %.3000s", len(p), p[max(0, strings.Index(p, title)):])
	}
}

// 重大判定をしていた頃の方法で始めた実行は、その形のまま終わり、次の実行から新しい扱いになる。
func TestRunStartedBeforeJudgement(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	r := a.do(fix(h{"body": "[[待機]] [[後で直す]]"}))
	s := a.until("開発の開始", func(s state) bool { x := s.runs(r.IssueID); return len(x) == 1 && len(x[0].Active) > 0 })
	version := s.runs(r.IssueID)[0].MethodVersion
	a.kill()
	st, err := store.Open(filepath.Join(a.dir, "flywheel.db"), false)
	must(t, err)
	must(t, st.Write(func(tx *store.Tx) error {
		m, err := store.Get[domain.Method](tx, version)
		if err != nil {
			return err
		}
		if m.Judge != domain.JudgeBySV {
			return fmt.Errorf("版に扱いが無い: %+v", m)
		}
		m.Judge = ""
		return store.Update(tx, m)
	}))
	must(t, st.Close())
	a.serve()
	s = a.done(r.IssueID)
	run := s.runs(r.IssueID)[0]
	d := a.detail(run.ID)
	if run.MethodVersion != version || len(of(d, "judge")) != 0 || of(d, a.verifier())[0].Verdict != domain.Pass {
		t.Errorf("以前の実行 = %+v", d.Evidence)
	}
}
