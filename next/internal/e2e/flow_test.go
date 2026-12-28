package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
)

func fix(extra h) h {
	b := h{"action": "delegate", "title": "10 件ちょうどが拒否される不具合を直して", "body": "10 以上を許可し、9 は拒否する。"}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

func snapshot(t *testing.T, repo string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, "limit.py"))
	must(t, err)
	conf, err := os.ReadFile(filepath.Join(repo, ".git", "config"))
	must(t, err)
	return string(b) + string(conf) + git(t, repo, "status", "--porcelain") + git(t, repo, "for-each-ref")
}

// 依頼 → 並行した開発と受入テスト → 固定した版の受入とレビュー → 完了まで、人の操作なしで進む。
func TestDelegateToDone(t *testing.T) {
	t.Parallel()
	a := start(t)
	before := snapshot(t, a.repo)

	rec := a.do(h{"action": "record", "title": "記録だけ", "body": "まだ始めない"})
	r := a.do(fix(nil))
	s := a.done(r.IssueID)
	i, runs := s.issue(r.IssueID), s.runs(r.IssueID)
	if len(runs) != 1 || runs[0].Status != domain.Done || runs[0].Revision != i.Revision || runs[0].MethodVersion == "" || !runs[0].Mock {
		t.Fatalf("runs = %+v", runs)
	}
	if head := git(t, a.repo, "rev-parse", "main"); runs[0].Base != head || i.Revision == head {
		t.Errorf("開始版 %s 提出版 %s", runs[0].Base, i.Revision)
	}
	if a.show(runs[0].Base, "limit.py") != "def allowed(n): return n > 10" || a.show(i.Revision, "limit.py") != "def allowed(n): return n >= 10" {
		t.Error("控えの開始版・提出版の内容が違う")
	}
	d := a.detail(runs[0].ID)
	verdict := map[string]domain.Evidence{}
	for _, e := range d.Evidence {
		verdict[e.Kind] = e
	}
	if e := verdict["before"]; e.Verdict != "fail" || !strings.Contains(e.Detail, "不合格: allowed(10)") || e.Revision != runs[0].Base {
		t.Errorf("修正前の失敗 = %+v", e)
	}
	if e := verdict["after"]; e.Verdict != "pass" || e.Revision != i.Revision {
		t.Errorf("提出版の受入 = %+v", e)
	}
	if e, model := verdict[a.verifier()], map[bool]string{true: "mock-tester", false: "mock-reviewer"}[a.latest]; e.Verdict != "pass" || e.Revision != i.Revision || e.Model != model {
		t.Errorf("受入評価かレビュー = %+v", e)
	}
	// 受入テストの作成は、開発の終わりを待たずに始まっている。
	var dev, acc domain.Attempt
	for _, x := range d.Attempts {
		switch x.Role {
		case domain.RoleDevelop:
			dev = x
		case domain.RoleAccept:
			acc = x
		}
	}
	if acc.StartedAt >= dev.EndedAt || dev.StartedAt >= acc.EndedAt {
		t.Errorf("並行していない: 開発 %d-%d 受入 %d-%d", dev.StartedAt, dev.EndedAt, acc.StartedAt, acc.EndedAt)
	}
	if dev.Usage != nil || runs[0].Usage.Tokens != nil || runs[0].Usage.Cost != nil || runs[0].Usage.TokensUnknown != 3 {
		t.Errorf("代役の使用量をゼロや実測として出した: %+v", runs[0].Usage)
	}
	a.until("達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
	if got := a.state().request(rec.RequestID); got.Status != domain.Considering || got.Delegation != nil {
		t.Errorf("記録しただけの要求 = %+v", got)
	}
	if after := snapshot(t, a.repo); after != before {
		t.Errorf("元のリポジトリが変わった:\n%s\n---\n%s", before, after)
	}

	// 記録済みの要求を任せる。重ねて任せても課題は増えない。
	first := a.do(h{"action": "delegate", "id": rec.RequestID})
	again := a.do(h{"action": "delegate", "id": rec.RequestID})
	if first.IssueID == "" || again.IssueID != first.IssueID || !again.Already {
		t.Errorf("重ねた委譲: %+v %+v", first, again)
	}
	a.done(first.IssueID)
}

func TestAccessControl(t *testing.T) {
	t.Parallel()
	a := start(t)
	for name, c := range map[string]struct {
		method, path string
		header       map[string]string
		code         int
	}{
		"鍵なしの読み取り":  {"GET", "/api/state", map[string]string{"Authorization": ""}, 401},
		"違う鍵":       {"GET", "/api/state", map[string]string{"Authorization": "Bearer x"}, 401},
		"鍵なしの操作":    {"POST", "/api/action", map[string]string{"Authorization": ""}, 401},
		"別の Host":   {"GET", "/api/state", map[string]string{"Host": "evil.example"}, 403},
		"別の Origin": {"POST", "/api/action", map[string]string{"Origin": "http://evil.example"}, 403},
		"JSON でない":  {"POST", "/api/action", map[string]string{"Content-Type": "text/plain"}, 415},
	} {
		if code, b := a.call(c.method, c.path, h{"action": "record", "title": "x"}, c.header); code != c.code {
			t.Errorf("%s → %d %s", name, code, b)
		}
	}
	a.refused(h{"action": "publish"}, 400)
	a.refused(h{"action": "record", "title": " "}, 400)
	a.refused(h{"action": "delegate", "id": "R-99"}, 404)
	a.refused(fix(h{"dependsOn": "I-99"}), 400)
	if s := a.state(); len(s.Requests) != 0 {
		t.Errorf("断った操作の記録が残った: %+v", s.Requests)
	}
	// 同じ鍵の再送は、1 回だけ効く。
	one, two := a.do(h{"action": "record", "title": "再送", "key": "k1"}), a.do(h{"action": "record", "title": "再送", "key": "k1"})
	if one.ID != two.ID || !two.Already {
		t.Errorf("再送: %+v %+v", one, two)
	}
	a.refused(h{"action": "record", "title": "別の内容", "key": "k1"}, 409)
}

// 判断待ちの課題だけが待ち、独立した課題は先に進む。回答が重なっても 1 度だけ始まる。
func TestDecisionsAndDependencies(t *testing.T) {
	t.Parallel()
	a := start(t)
	asked := a.do(fix(h{"ask": true}))
	next := a.do(fix(h{"title": "続きの課題", "dependsOn": asked.IssueID}))
	free := a.do(fix(h{"title": "独立した課題"}))
	s := a.done(free.IssueID)
	d := s.open(domain.AskStart)
	if d == nil || d.IssueID != asked.IssueID || d.Why == "" || d.Reason == "" || d.Alternative == "" || d.Impact == "" {
		t.Fatalf("判断 = %+v", d)
	}
	if s.issue(asked.IssueID).Status != domain.Todo || s.issue(next.IssueID).Status != domain.Todo || len(s.runs(asked.IssueID)) != 0 {
		t.Fatal("承認の前に始まった")
	}
	a.do(h{"action": "consult", "kind": "decision", "targetId": d.ID, "text": "approve。その方向で始めて"})
	a.until("相談の返事", func(s state) bool { return len(s.Messages) == 2 })
	if s := a.state(); s.open(domain.AskStart) == nil || len(s.runs(asked.IssueID)) != 0 {
		t.Fatal("相談で着手した")
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() { a.call("POST", "/api/action", h{"action": "answer", "id": d.ID, "answer": "approve"}, nil) })
	}
	wg.Wait()
	a.refused(h{"action": "answer", "id": d.ID, "answer": "reject"}, 409)
	s = a.done(next.IssueID)
	if len(s.runs(asked.IssueID)) != 1 || len(s.runs(next.IssueID)) != 1 {
		t.Errorf("二重に始まった")
	}
	first, follow := s.issue(asked.IssueID), s.runs(next.IssueID)[0]
	// 先行課題の成果を含む版から始め、すでに満たしているなら同じ版を検証して引き継ぐ。
	if follow.Base != first.Revision || follow.Revision != first.Revision || len(follow.Evidence) != 3 {
		t.Errorf("先行 %s 開始版 %s 提出版 %s", first.Revision, follow.Base, follow.Revision)
	}

	// 見送りは完了にならず、続く課題も始まらない。
	no := a.do(fix(h{"ask": true}))
	after := a.do(fix(h{"title": "見送りの続き", "dependsOn": no.IssueID}))
	a.do(h{"action": "answer", "id": no.DecisionID, "answer": "reject"})
	s = a.until("待ちの理由", func(s state) bool { return strings.Contains(s.issue(after.IssueID).Wait, "取り下げ") })
	if s.issue(no.IssueID).Status != domain.Withdrawn || s.request(no.RequestID).Status != domain.Declined || s.issue(after.IssueID).Status != domain.Todo {
		t.Errorf("見送り = %+v", s.issue(no.IssueID))
	}
	a.do(h{"action": "undepend", "id": after.IssueID, "dependsOn": no.IssueID})
	a.done(after.IssueID)
}

// 不合格の証拠を返して直し、新しい版を検証し直す。前の版の合否は使わない。
func TestRework(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[手戻り]]"}))
	run := a.done(r.IssueID).runs(r.IssueID)[0]
	d := a.detail(run.ID)
	var after []domain.Evidence
	reviews := 0
	for _, e := range d.Evidence {
		if e.Kind == "after" {
			after = append(after, e)
		}
		if e.Kind == a.verifier() {
			reviews++
		}
	}
	if run.Rework != 1 || len(run.Submissions) != 2 || len(after) != 2 || after[0].Verdict != "fail" || after[1].Verdict != "pass" || after[0].Revision == after[1].Revision || reviews != 1 {
		t.Errorf("差し戻し %d 提出 %d 受入 %+v", run.Rework, len(run.Submissions), after)
	}
	if s := a.state(); s.Improve[0].FirstPass != 0 || s.Improve[0].Rework != 1 || s.Improve[0].HandsOff != 1 {
		t.Errorf("実績 = %+v", s.Improve[0])
	}
}

func live(d detail, role string) (n int, last domain.Attempt) {
	for _, x := range d.Attempts {
		if x.Role == role {
			n, last = n+1, x
		}
	}
	return
}

// 管理側が突然終わっても、動いている処理を引き継ぎ、二重に始めない。
func TestRestartAdoptsRunningWork(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[待機]]"}))
	s := a.until("受入テストの固定", func(s state) bool {
		x := s.runs(r.IssueID)
		return len(x) == 1 && x[0].Suite != nil && len(x[0].Active) == 1
	})
	run := s.runs(r.IssueID)[0].ID
	a.kill()
	time.Sleep(time.Second)
	a.serve()
	s = a.done(r.IssueID)
	d := a.detail(run)
	if n, last := live(d, domain.RoleDevelop); n != 1 || last.Status != domain.AttemptOK || len(s.runs(r.IssueID)) != 1 {
		t.Errorf("開発の試行 %d 件 %+v", n, last)
	}
}

func TestStopAndResume(t *testing.T) {
	t.Parallel()
	a := start(t)
	slow := a.do(fix(h{"body": "[[待機]]"}))
	a.until("開発の開始", func(s state) bool { x := s.runs(slow.IssueID); return len(x) == 1 && len(x[0].Active) > 0 })
	a.do(h{"action": "pause", "id": slow.RequestID})
	other := a.do(fix(nil))
	s := a.done(other.IssueID) // ほかの仕事は続く
	s = a.until("停止", func(s state) bool { return s.runs(slow.IssueID)[0].Status == domain.Paused })
	run := s.runs(slow.IssueID)[0]
	if len(run.Active) != 0 || s.issue(slow.IssueID).Status != domain.Running {
		t.Errorf("停止後 = %+v", run)
	}
	time.Sleep(time.Second)
	if n, last := live(a.detail(run.ID), domain.RoleDevelop); n != 1 || last.Status != domain.AttemptCancelled || last.StopAt == 0 {
		t.Errorf("停止中に始まった: %d %+v", n, last)
	}
	a.do(h{"action": "resume", "id": slow.RequestID})
	a.done(slow.IssueID)

	// 全体の停止中は、新しい仕事も始まらない。
	a.do(h{"action": "pause"})
	held := a.do(fix(nil))
	s = a.until("待ちの理由", func(s state) bool { return strings.Contains(s.issue(held.IssueID).Wait, "停止中") })
	if len(s.runs(held.IssueID)) != 0 {
		t.Error("停止中に始まった")
	}
	a.do(h{"action": "resume"})
	a.done(held.IssueID)
}

// 任せる範囲を変えると、進行中の処理を止めて合わせ直す。保護した場所の変更は、人が認めるまで検証に進まない。
func TestScopeChangeAndProtectedPaths(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[待機]] [[保護]]"}))
	a.until("開発の開始", func(s state) bool { x := s.runs(r.IssueID); return len(x) == 1 && len(x[0].Active) > 0 })
	a.do(h{"action": "scope", "id": r.RequestID, "exclusions": "文書は変えない", "protected": []string{"*.md"}})
	s := a.until("保護した場所の判断", func(s state) bool { return s.open(domain.AskPaths) != nil })
	d := s.open(domain.AskPaths)
	run := s.runs(r.IssueID)[0]
	if d.Delegation != 2 || run.Delegation != 2 || len(d.Paths) != 1 || d.Paths[0] != "LOCKED.md" || s.request(r.RequestID).Delegation.Version != 2 {
		t.Errorf("判断 = %+v", d)
	}
	for _, e := range run.Evidence {
		if e.Kind == "after" || e.Kind == a.verifier() {
			t.Errorf("認める前に検証した: %+v", e)
		}
	}
	// 範囲を変えた後は、前の判断への回答を受けない。
	a.do(h{"action": "scope", "id": r.RequestID, "protected": []string{"*.md", "db/**"}})
	a.refused(h{"action": "answer", "id": d.ID, "answer": "approve"}, 409)
	s = a.until("新しい判断", func(s state) bool { x := s.open(domain.AskPaths); return x != nil && x.ID != d.ID })
	a.do(h{"action": "answer", "id": s.open(domain.AskPaths).ID, "answer": "approve"})
	a.done(r.IssueID)
	a.refused(h{"action": "scope", "id": r.RequestID, "protected": []string{"/etc"}}, 400)
}

func TestQuestionAndTokenLimit(t *testing.T) {
	t.Parallel()
	a := start(t)
	q := a.do(fix(h{"body": "[[質問]]"}))
	s := a.until("問い", func(s state) bool { return s.open(domain.AskQuestion) != nil })
	d := s.open(domain.AskQuestion)
	if len(d.Options) != 3 || d.Recommend != "approve" || d.Alternative == "" {
		t.Errorf("問い = %+v", d)
	}
	a.refused(h{"action": "answer", "id": d.ID, "answer": "option-9"}, 400)
	a.do(h{"action": "answer", "id": d.ID, "answer": "option-2", "note": "ログにも残して"})
	run := a.done(q.IssueID).runs(q.IssueID)[0]
	if run.Rework != 0 || len(run.Guidance) != 1 || !strings.Contains(run.Guidance[0], "拒否として扱う") || !strings.Contains(run.Guidance[0], "ログ") {
		t.Errorf("回答 = %q", run.Guidance)
	}
	// 使用量を測れない処理があると、上限を守れるか分からないので止めて尋ねる。
	l := a.do(fix(h{"tokenLimit": 1000}))
	s = a.until("上限の判断", func(s state) bool { return s.open(domain.AskLimit) != nil })
	if s.issue(l.IssueID).Status == domain.Done || !strings.Contains(s.open(domain.AskLimit).Why, "計測できない") {
		t.Errorf("上限 = %+v", s.open(domain.AskLimit))
	}
	a.do(h{"action": "answer", "id": s.open(domain.AskLimit).ID, "answer": "approve"})
	a.done(l.IssueID)
}

// 提案に答えない間は、課題が終わっても達成を照合しない。画面は、この印と未回答の提案から、回答待ちと分かる。
func TestOpenProposalHoldsAssessment(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[待機]]"}))
	a.do(h{"action": "propose", "id": r.RequestID})
	d := a.until("提案", func(s state) bool { return s.open(domain.AskProposal) != nil }).open(domain.AskProposal)
	a.done(r.IssueID)
	a.until("照合の印", func(s state) bool { return s.request(r.RequestID).Assess })
	time.Sleep(1500 * time.Millisecond)
	s := a.state()
	if q := s.request(r.RequestID); q.Status != domain.Adopted || !q.Assess || s.open(domain.AskProposal) == nil {
		t.Fatalf("回答を待たずに進んだ: %+v", q)
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "reject"})
	a.until("達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
}

// 大きな要求は一部から始め、確かめられない条件を残し、委譲外の次の課題は提案して待つ。
func TestPlanAssessPropose(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"plan": true, "scope": "issue", "title": "正しい依頼が拒否される問題をなくす"}))
	s := a.until("提案", func(s state) bool { return s.open(domain.AskProposal) != nil })
	q := s.request(r.RequestID)
	if q.Status != domain.Adopted || len(q.Conditions) != 2 || q.Conditions[0].Status != "met" || q.Conditions[1].Status != "unknown" {
		t.Fatalf("要求 = %+v", q)
	}
	if len(s.Issues) != 1 || s.Issues[0].Status != domain.Done {
		t.Fatalf("課題 = %+v", s.Issues)
	}
	d := s.open(domain.AskProposal)
	a.do(h{"action": "answer", "id": d.ID, "answer": "reject"})
	time.Sleep(1500 * time.Millisecond)
	if s = a.state(); s.open(domain.AskProposal) != nil || s.request(r.RequestID).Status != domain.Adopted || len(s.Issues) != 1 {
		t.Errorf("見送った提案を繰り返したか、達成にした: %+v", s.request(r.RequestID))
	}
	a.do(h{"action": "propose", "id": r.RequestID})
	s = a.until("頼んだ提案", func(s state) bool { return s.open(domain.AskProposal) != nil })
	got := a.do(h{"action": "answer", "id": s.open(domain.AskProposal).ID, "answer": "approve"})
	s = a.until("採用した課題の着手", func(s state) bool { return len(s.runs(got.IssueID)) == 1 })
	if s.issue(got.IssueID).Origin != "sv" || s.issue(got.IssueID).Points != 3 {
		t.Errorf("採用した課題 = %+v", s.issue(got.IssueID))
	}
	a.done(got.IssueID)

	a.do(h{"action": "retrospect", "id": r.RequestID})
	a.until("振り返り", func(s state) bool {
		for _, x := range s.Activities {
			if x.Kind == domain.KindRetrospect && x.Status == domain.Done && strings.Contains(x.Summary, "決めたこと") {
				return true
			}
		}
		return false
	})

	// 1 件の小さな依頼でも、未確認が残れば達成にしない。追加の課題も任せていれば、聞かずに進める。
	u := a.do(fix(h{"body": "[[未確認]]", "scope": "request"}))
	s = a.until("追加の課題", func(s state) bool { return s.request(u.RequestID).Added > 0 })
	if s.request(u.RequestID).Status == domain.Achieved {
		t.Error("未確認のまま達成にした")
	}
}

// 控えめな設定では、着手のたびに確かめる。戻すと、不要になった判断は消える。
func TestCarefulMode(t *testing.T) {
	t.Parallel()
	a := start(t)
	set := a.state().Settings
	set.Mode = "careful"
	a.do(h{"action": "settings", "settings": set})
	a.refused(h{"action": "settings", "settings": set}, 409) // 古い内容での上書き
	r := a.do(fix(nil))
	time.Sleep(time.Second)
	s := a.state()
	if s.open(domain.AskStart) == nil || len(s.Runs) != 0 {
		t.Fatal("控えめな設定で確かめずに始めた")
	}
	set = s.Settings
	set.Mode = "auto"
	a.do(h{"action": "settings", "settings": set})
	if s = a.done(r.IssueID); s.open(domain.AskStart) != nil || s.Decisions[0].Status != domain.Void {
		t.Errorf("判断 = %+v", s.Decisions)
	}
}

func TestCandidate(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	a.refused(h{"action": "candidate"}, 409)
	one, two := a.do(fix(nil)), a.do(fix(h{"title": "同じ直しを独立に"}))
	a.done(one.IssueID)
	a.done(two.IssueID)
	c := a.do(h{"action": "candidate"})
	if again := a.do(h{"action": "candidate"}); again.ID != c.ID || !again.Already {
		t.Errorf("同じ候補を検査し直した: %+v", again)
	}
	s := a.until("候補の検査", func(s state) bool { return s.Candidates[0].Status != "checking" })
	x := s.Candidates[0]
	if x.Status != "passed" || len(x.Issues) != 2 || x.Published || a.show(x.Revision, "limit.py") != "def allowed(n): return n >= 10" {
		t.Fatalf("候補 = %+v", x)
	}
	if again := a.do(h{"action": "candidate"}); again.ID != c.ID {
		t.Error("合格した同じ候補を検査し直した")
	}
	// 元の枝が進んだら、前の合格を使わずに検査し直す。
	must(t, os.WriteFile(filepath.Join(a.repo, "README.md"), []byte("x\n"), 0o644))
	git(t, a.repo, "add", ".")
	git(t, a.repo, "commit", "-qm", "別の変更")
	a.until("古い候補", func(s state) bool { return s.Candidates[0].Stale != "" })
	n := a.do(h{"action": "candidate"})
	if n.ID == c.ID {
		t.Fatal("古い候補を使い回した")
	}
	s = a.until("新しい候補", func(s state) bool { return s.Candidates[1].Status == "passed" })
	if a.show(s.Candidates[1].Revision, "README.md") != "x" {
		t.Error("進んだ枝の内容が候補にない")
	}
	// 利用者が自分で取り込むと、反映済みになる。
	git(t, a.repo, "fetch", "-q", filepath.Join(a.dir, "mirror.git"), s.Candidates[1].Revision)
	git(t, a.repo, "merge", "-q", "--ff-only", "FETCH_HEAD")
	s = a.until("反映", func(s state) bool { return s.Candidates[1].Published })
	if !s.issue(one.IssueID).Merged {
		t.Error("課題が反映済みにならない")
	}
}

// 参照の資料は開始時の版を写し、元が変わっても、同じ実行の中では同じ版を使う。
func TestReferencesArePinned(t *testing.T) {
	t.Parallel()
	a := start(t)
	ref := filepath.Join(a.root, "handbook")
	must(t, os.MkdirAll(ref, 0o755))
	must(t, os.WriteFile(filepath.Join(ref, "rule.md"), []byte("v1"), 0o644))
	lib := filepath.Join(a.root, "lib")
	newRepo(t, lib)
	set := a.state().Settings
	set.Refs = []domain.RefSource{{Name: "handbook", Path: ref}, {Name: "lib", Path: lib}}
	a.do(h{"action": "settings", "settings": set})
	bad := a.state().Settings
	bad.Refs = []domain.RefSource{{Name: "self", Path: a.repo}}
	a.refused(h{"action": "settings", "settings": bad}, 400)

	r := a.do(fix(h{"body": "[[待機]]"}))
	a.until("参照の固定", func(s state) bool { x := s.runs(r.IssueID); return len(x) == 1 && len(x[0].Refs) == 2 })
	must(t, os.WriteFile(filepath.Join(ref, "rule.md"), []byte("v2"), 0o644))
	s := a.done(r.IssueID)
	run := s.runs(r.IssueID)[0]
	b, err := os.ReadFile(filepath.Join(a.dir, "refs", "handbook", run.Refs[0].Version, "rule.md"))
	must(t, err)
	if string(b) != "v1" || run.Refs[1].Version != git(t, lib, "rev-parse", "HEAD") {
		t.Errorf("参照 = %+v %s", run.Refs, b)
	}
	for _, e := range a.detail(run.ID).Evidence {
		if e.RefsKey != domain.RefsKey(run.Refs) {
			t.Errorf("証拠の参照が違う: %+v", e)
		}
	}
	if !a.latest { // Latest では自動で選んで検証する
		a.do(h{"action": "candidate"})
	}
	a.until("候補", func(s state) bool { return len(s.Candidates) == 1 && s.Candidates[0].Status == "passed" })
	must(t, os.WriteFile(filepath.Join(ref, "rule.md"), []byte("v3"), 0o644))
	if a.latest { // 前の資料での合格は使わず、いまの資料で検証し直す
		s = a.until("検証し直した候補", func(s state) bool { return len(s.Candidates) == 2 && s.Candidates[1].Status == "passed" })
		if old, now := s.Candidates[0], s.Candidates[1]; old.Revision != now.Revision || old.Refs[0].Version == now.Refs[0].Version {
			t.Errorf("候補の参照 = %+v %+v", old.Refs, now.Refs)
		}
		return
	}
	a.until("参照が変わった候補", func(s state) bool { return strings.Contains(s.Candidates[0].Stale, "参照") })
}

// 正常な終了でも、起動した処理は続く。
func TestGracefulStopKeepsWork(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[待機]]"}))
	a.until("開発の開始", func(s state) bool { x := s.runs(r.IssueID); return len(x) == 1 && len(x[0].Active) > 0 })
	must(t, a.cmd.Process.Signal(syscall.SIGTERM))
	must(t, a.cmd.Wait())
	a.cmd = nil
	a.serve()
	s := a.done(r.IssueID)
	if n, _ := live(a.detail(s.runs(r.IssueID)[0].ID), domain.RoleDevelop); n != 1 {
		t.Errorf("開発の試行 %d 件", n)
	}
}

// どの瞬間に落ちても、再起動すれば続きから進み、二重の提出や完了が起きない。
func TestCrashAtAnyMoment(t *testing.T) {
	t.Parallel()
	a := start(t)
	one, two := a.do(fix(h{"body": "[[手戻り]]"})), a.do(fix(nil))
	for _, ms := range []int{40, 120, 260, 420, 90, 330, 600, 200} {
		time.Sleep(time.Duration(ms) * time.Millisecond)
		a.kill()
		a.serve()
	}
	for _, r := range []result{one, two} {
		s := a.done(r.IssueID)
		if x := s.runs(r.IssueID); len(x) != 1 {
			t.Errorf("実行 = %+v", x)
		}
	}
	n := 0
	for _, e := range a.state().Events {
		if e.Kind == "issue.done" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("完了の記録 %d 件", n)
	}
}

// 受入テストだけに誤りがあったとき、開発をやり直さず、同じ提出版のまま独立レビューまで進む。
func TestRetestBlockedSubmission(t *testing.T) {
	t.Parallel()
	a := start(t)
	q := a.do(fix(h{"body": "[[受入の誤り]]"}))
	s := a.until("テストの見直し", func(s state) bool { return s.open(domain.AskStuck) != nil })
	d := s.open(domain.AskStuck)
	run := s.runs(q.IssueID)[0]
	if d.Revision != run.Revision || run.Submitted != 1 || domain.OptionLabel(*d, "retest") == "retest" {
		t.Fatalf("提出版を維持して戻せない: %+v", d)
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "retest", "note": "11 件は許可してください"})
	end := a.done(q.IssueID).runs(q.IssueID)[0]
	if end.Revision != run.Revision || len(end.Submissions) != 1 || end.Suite.Hash == run.Suite.Hash {
		t.Fatalf("提出版とテストの更新先が違う: %+v", end)
	}
	var before, after, review bool
	for _, e := range a.detail(end.ID).Evidence {
		switch e.Kind {
		case domain.EvidenceBefore:
			before = e.Revision == end.Base && e.Suite == end.Suite.Hash && e.Verdict == domain.Fail
		case domain.EvidenceAfter:
			after = e.Revision == end.Revision && e.Suite == end.Suite.Hash && e.Verdict == domain.Pass
		case a.verifier():
			review = e.Revision == end.Revision && e.Verdict == domain.Pass
		}
	}
	if !before || !after || !review {
		t.Fatalf("変更前 %v 提出版 %v 独立レビュー %v", before, after, review)
	}
}
