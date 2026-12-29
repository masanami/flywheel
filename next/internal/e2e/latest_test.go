package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
)

func (a *app) line(title, file, line string, more ...string) result {
	a.t.Helper()
	return a.do(h{"action": "delegate", "title": title, "body": fmt.Sprintf("[[追記 %s=%s]] %s", file, line, strings.Join(more, " "))})
}

func (a *app) content(rev, file string) string { return strings.TrimSpace(a.show(rev, file)) }

func evidenceOf(d detail, kind string) (out []domain.Evidence) {
	for _, e := range d.Evidence {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// 並行して任せた 2 件が、軽量検査の後で Latest に統合され、受入の評価で完了する。元のリポジトリは変わらない。
func TestLatestIntegratesParallelWork(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	before := snapshot(t, a.repo)
	x := a.do(fix(nil))
	y := a.line("メモを加える", "notes/a.txt", "一行目")
	a.done(x.IssueID)
	s := a.done(y.IssueID)

	head := s.Latest.Head
	if head == nil || head.N != 3 || len(s.Latest.Versions) != 3 {
		t.Fatalf("Latest = %+v", s.Latest)
	}
	if a.content(head.Revision, "limit.py") != "def allowed(n): return n >= 10" || a.content(head.Revision, "notes/a.txt") != "一行目" {
		t.Error("最新の版に両方の成果がない")
	}
	for _, id := range []string{x.IssueID, y.IssueID} {
		i, r := s.issue(id), s.runs(id)[0]
		if i.Version == 0 || r.Integrated == nil || i.Revision != r.Integrated.Revision || len(r.Criteria) == 0 {
			t.Errorf("課題 = %+v 実行 = %+v", i, r.Run)
		}
		d := a.detail(r.ID)
		ev := evidenceOf(d, domain.EvidenceEvaluate)
		if len(ev) != 1 || ev[0].Revision != i.Revision || ev[0].Verdict != domain.Pass || len(ev[0].Marks) != len(r.Criteria) || ev[0].Marks[0].Basis == "" {
			t.Errorf("受入の評価 = %+v", ev)
		}
		if len(evidenceOf(d, domain.EvidenceReview)) != 0 {
			t.Error("課題ごとの独立レビューを待った")
		}
	}
	if d := a.detail(s.runs(y.IssueID)[0].ID); d.Run.Suite != nil {
		t.Error("新しいテストを作らない課題に、テストが付いた")
	}
	if snapshot(t, a.repo) != before {
		t.Error("元のリポジトリが変わった")
	}
}

func (a *app) allowLanding(check string) {
	a.t.Helper()
	a.set(func(s *domain.Settings) { s.FullCheck = check })
	a.do(h{"action": "reflect", "answer": "allow"})
}

func (a *app) source(args ...string) string { a.t.Helper(); return git(a.t, a.repo, args...) }

func (a *app) landed(n int) state {
	a.t.Helper()
	return a.until(fmt.Sprintf("版 %d 以降の反映", n), func(s state) bool { return s.Latest.Release.Landed >= n })
}

// 同じ場所を変える 2 件が競合したら、下書きを残して担当が解消し、両方の変更が Latest に残る。
func TestLatestResolvesConflicts(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("片方", "notes/a.txt", "片方の行")
	y := a.line("もう片方", "notes/a.txt", "もう片方の行")
	a.done(x.IssueID)
	s := a.done(y.IssueID)
	body := a.content(s.Latest.Head.Revision, "notes/a.txt")
	if !strings.Contains(body, "片方の行") || !strings.Contains(body, "もう片方の行") || strings.Contains(body, "<<<") {
		t.Errorf("内容 = %q", body)
	}
	n := 0
	for _, id := range []string{x.IssueID, y.IssueID} {
		r := s.runs(id)[0]
		n += r.Conflicts
		if r.Rework != 0 {
			t.Errorf("競合の解消を、製品の差し戻しに数えた: %+v", r.Run)
		}
		if r.Conflicts > 0 {
			if len(r.Submissions) != r.Conflicts+1 || a.content(r.Submissions[0].Revision, "notes/a.txt") == body {
				t.Errorf("下書きが残っていない: %+v", r.Submissions)
			}
		}
	}
	if n == 0 {
		t.Error("競合が起きていない")
	}
}

// 軽量検査に合格しない提出版は、Latest の先頭を変えない。
func TestLatestLightCheckGuardsTheHead(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	a.set(func(s *domain.Settings) {
		light := `if grep -rq 下書き notes 2>/dev/null; then echo 下書きが残っている; exit 1; fi`
		s.LightCheck = &light
	})
	x := a.line("メモを加える", "notes/a.txt", "一行目", "[[直し損ね]]")
	s := a.done(x.IssueID)
	r := s.runs(x.IssueID)[0]
	if r.Rework != 1 || len(s.Latest.Versions) != 2 || s.issue(x.IssueID).Version != 2 {
		t.Errorf("差し戻し %d 回、Latest = %+v", r.Rework, s.Latest.Versions)
	}
	light := evidenceOf(a.detail(r.ID), domain.EvidenceLight)
	if len(light) != 2 || light[0].Verdict != domain.Fail || !strings.Contains(light[0].Detail, "下書きが残っている") || light[1].Verdict != domain.Pass {
		t.Errorf("軽量検査 = %+v", light)
	}
	if v := s.Latest.Versions[0]; v.Check == "" || v.Evidence != light[1].ID {
		t.Errorf("版に検査の記録がない: %+v", v)
	}
}

// 受入に合格しない版は Latest に残したまま、その上で直す。合格した版だけが完了になり、直す前の版は出荷に選ばれない。
func TestLatestFixesFailedAcceptanceOnTop(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("メモを加える", "notes/a.txt", "一行目", "[[直し損ね]]")
	y := a.line("別のメモ", "notes/b.txt", "別の行")
	a.done(y.IssueID)
	s := a.done(x.IssueID)
	i, r := s.issue(x.IssueID), s.runs(x.IssueID)[0]
	if r.Rework != 1 || i.Version < 3 {
		t.Errorf("差し戻し %d 回、完了した版 %d", r.Rework, i.Version)
	}
	first := 0
	for _, v := range s.Latest.Versions {
		if v.IssueID == x.IssueID {
			first = v.N
		}
	}
	head := s.Latest.Head.Revision
	if a.content(head, "notes/a.txt") != "一行目" || a.content(head, "notes/b.txt") != "別の行" {
		t.Error("修正の後の Latest に、両方の成果がない")
	}
	s = a.until("適格な版の検証", func(s state) bool { return s.Latest.Release.Checked == s.Latest.Head.N })
	for _, c := range s.Candidates {
		if c.Version >= first && c.Version < i.Version {
			t.Errorf("受入に合格していない版 %d を検証に選んだ", c.Version)
		}
	}
}

// 確かめる手段が動かないときは、製品の不合格にも合格にもせず、基準を変えずに利用者へ知らせる。
func TestLatestUnknownIsNotFailure(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("メモを加える", "notes/a.txt", "一行目", "[[評価できない]]")
	s := a.until("評価の行き詰まり", func(s state) bool { return s.open(domain.AskStuck) != nil })
	r := s.runs(x.IssueID)[0]
	if d := s.open(domain.AskStuck); r.Rework != 0 || !strings.Contains(d.Question+d.Why, "製品の不合格ではなく") {
		t.Errorf("差し戻し %d 回、問い = %q %q", r.Rework, d.Question, d.Why)
	}
	if n := len(evidenceOf(a.detail(r.ID), domain.EvidenceEvaluate)); n != 2 {
		t.Errorf("評価した回数 = %d", n)
	}
	if s.Latest.Release.Checked != 0 || len(s.Latest.Release.Holds) == 0 || len(s.Candidates) != 0 {
		t.Errorf("確かめていない版を出荷へ進めた: %+v", s.Latest.Release)
	}
}

// 基準の点検で見つかった懸念は、範囲内なら SV の補足として伝わり、要求の変更に当たるときだけ利用者に尋ねる。
func TestLatestConcerns(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("メモを加える", "notes/a.txt", "一行目", "[[懸念]]")
	y := a.line("別のメモ", "notes/b.txt", "別の行", "[[懸念を尋ねる]]")
	s := a.done(x.IssueID)
	if r := s.runs(x.IssueID)[0]; len(r.Weighed) != 1 || r.Weighed[0].Action != domain.WeighNote || len(r.Guidance) != 1 {
		t.Errorf("補足 = %+v %v", r.Weighed, r.Guidance)
	}
	s = a.until("利用者への問い", func(s state) bool { return s.open(domain.AskQuestion) != nil })
	d := s.open(domain.AskQuestion)
	if d.IssueID != y.IssueID || !strings.Contains(d.Why, "矛盾") {
		t.Errorf("問い = %+v", d)
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "approve", "note": "こちらの条件を優先して"})
	s = a.done(y.IssueID)
	if r := s.runs(y.IssueID)[0]; !strings.Contains(strings.Join(r.Guidance, "\n"), "こちらの条件を優先して") {
		t.Errorf("回答が伝わっていない: %v", r.Guidance)
	}
}

// 許可した枝へ、検証済みの版だけを一度ずつ反映する。外から加わった変更は取り込んで検証し直し、未コミットの変更があれば待つ。
func TestLatestLandsOnTheAllowedBranch(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	a.refused(h{"action": "reflect", "answer": "allow"}, 409) // 回帰テストを決めるまで許可できない
	x := a.do(fix(nil))
	a.done(x.IssueID)
	before := a.source("rev-parse", "main")
	a.until("検証の合格", func(s state) bool { return s.Latest.Release.Checked > 0 })
	if a.source("rev-parse", "main") != before {
		t.Fatal("許可の前に反映した")
	}
	a.allowLanding(`python3 -c 'import limit; assert limit.allowed(10)'`)
	s := a.landed(2)
	if n := a.source("rev-list", "--count", before+"..main"); n != "1" || a.source("status", "--porcelain") != "" || a.source("show", "main:limit.py") != "def allowed(n): return n >= 10" {
		t.Errorf("コミット %s 件、状態 %q", n, a.source("status", "--porcelain"))
	}
	l := s.Latest.Landings[0]
	if l.Commit != a.source("rev-parse", "main") || l.Version != 2 || l.Expect != before || !strings.Contains(a.source("log", "-1", "--format=%B"), "Flywheel-Version: 2") {
		t.Errorf("対応の記録 = %+v", l)
	}
	if i := s.issue(x.IssueID); !i.Merged {
		t.Errorf("反映済みになっていない: %+v", i)
	}

	// 利用者のコミットと、作業中の変更。
	must(t, os.WriteFile(filepath.Join(a.repo, "mine.txt"), []byte("利用者の変更\n"), 0o644))
	a.source("add", "mine.txt")
	a.source("commit", "-qm", "利用者のコミット")
	mine := a.source("rev-parse", "main")
	must(t, os.WriteFile(filepath.Join(a.repo, "wip.txt"), []byte("書きかけ\n"), 0o644))
	y := a.line("メモを加える", "notes/a.txt", "一行目")
	a.done(y.IssueID)
	s = a.until("反映の保留", func(s state) bool { return strings.Contains(s.Latest.Release.Wait, "未コミット") })
	if a.source("rev-parse", "main") != mine {
		t.Fatal("作業中の変更があるのに反映した")
	}
	must(t, os.Remove(filepath.Join(a.repo, "wip.txt")))
	a.until("保留の後の反映", func(state) bool { return a.source("rev-parse", "main") != mine })
	if a.source("rev-list", "--count", mine+"..main") != "1" || a.source("show", "main:mine.txt") != "利用者の変更" || a.source("show", "main:notes/a.txt") != "一行目" {
		t.Error("利用者の変更か成果が失われた")
	}
	a.do(h{"action": "reflect", "answer": "stop"})
	if a.state().Settings.Reflect != nil {
		t.Error("許可を取り消せない")
	}
}

// 反映の途中で何度落ちても、同じ版を二重に反映しない。
func TestLatestLandsOnceAcrossRestarts(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	a.allowLanding("true")
	first := a.source("rev-parse", "main")
	var ids []string
	for n := range 3 {
		ids = append(ids, a.line(fmt.Sprintf("メモ %d", n), fmt.Sprintf("notes/%d.txt", n), fmt.Sprintf("行 %d", n)).IssueID)
	}
	for n := range 8 {
		time.Sleep(time.Duration(400+n*170) * time.Millisecond)
		a.kill()
		a.serve()
	}
	for _, id := range ids {
		a.done(id)
	}
	s := a.landed(4)
	log := strings.Fields(a.source("log", "--format=%(trailers:key=Flywheel-Version,valueonly)", first+"..main"))
	seen := map[string]bool{}
	for _, v := range log {
		if seen[v] {
			t.Errorf("版 %s を重ねて反映した: %v", v, log)
		}
		seen[v] = true
	}
	if a.source("rev-list", "--count", first+"..main") != fmt.Sprint(len(log)) || a.source("status", "--porcelain") != "" {
		t.Errorf("反映 = %v", log)
	}
	for n := range 3 {
		if a.source("show", fmt.Sprintf("main:notes/%d.txt", n)) != fmt.Sprintf("行 %d", n) {
			t.Error("成果が欠けている")
		}
	}
	if len(s.Latest.Versions) != 4 {
		t.Errorf("同じ提出版を重ねて統合した: %d 版", len(s.Latest.Versions))
	}
}

// 独立レビューは課題の完了を待たせない。確認済みの重大な問題は、直した版に受入が付くまで出荷を止め、元の課題は完了のまま残る。
func TestLatestGraveFlawHoldsRelease(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("メモを加える", "notes/a.txt", "危険な行")
	s := a.done(x.IssueID)
	bad := s.issue(x.IssueID).Version
	s = a.until("重大な問題の記録", func(s state) bool { return len(s.Latest.Flaws) > 0 })
	f := s.Latest.Flaws[0]
	if !f.Grave || f.IssueID != x.IssueID || f.Since != bad {
		t.Errorf("問題 = %+v", f)
	}
	if s.issue(x.IssueID).Status != domain.Done {
		t.Error("元の課題の完了を取り消した")
	}
	// 直すかは、任せた範囲によって課題か提案になる。
	if f.FixID == "" {
		d := s.open(domain.AskProposal)
		if d == nil || !strings.Contains(d.Impact, "出荷しません") {
			t.Fatalf("直すかを尋ねていない: %+v", d)
		}
		a.do(h{"action": "answer", "id": d.ID, "answer": "approve"})
	}
	s = a.until("修正の完了", func(s state) bool {
		f := s.Latest.Flaws[0]
		return f.FixID != "" && s.issue(f.FixID).Status == domain.Done
	})
	s = a.until("直した版の検証", func(s state) bool { return s.Latest.Release.Checked == s.Latest.Head.N })
	if len(s.Latest.Release.Holds) != 0 {
		t.Errorf("直した後も止めている: %+v", s.Latest.Release.Holds)
	}
	s = a.until("最新の版までのレビュー", func(s state) bool { return s.Latest.Review.Version == s.Latest.Head.N })
	if s.Latest.Review.At == 0 || s.Latest.Review.Versions != 0 {
		t.Errorf("レビュー = %+v", s.Latest.Review)
	}
}

// 元の振る舞いへ戻すと、後ろの成果が先に出荷でき、元の課題は達成済みにならずにやり直される。
func TestLatestRestore(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("直せないメモ", "notes/a.txt", "一行目", "[[評価できない]]")
	a.until("評価の行き詰まり", func(s state) bool { return s.open(domain.AskStuck) != nil })
	y := a.line("後ろの成果", "notes/b.txt", "別の行")
	a.done(y.IssueID)
	if r := a.state().Latest.Release; r.Checked != 0 {
		t.Fatalf("確かめていない版を検証した: %+v", r)
	}
	z := a.do(h{"action": "restore", "id": x.IssueID})
	a.refused(h{"action": "restore", "id": x.IssueID}, 409)
	s := a.until("戻した版の検証", func(s state) bool { return s.Latest.Release.Checked > 0 })
	i := s.issue(z.IssueID)
	rev := ""
	for _, v := range s.Latest.Versions {
		if v.N == s.Latest.Release.Checked {
			rev = v.Revision
		}
	}
	if i.Status != domain.Done || i.Restores != x.IssueID || s.Latest.Release.Checked < i.Version {
		t.Errorf("戻す課題 = %+v 検証した版 %d", i, s.Latest.Release.Checked)
	}
	if a.content(rev, "notes/b.txt") != "別の行" || git(t, a.root, "--git-dir", filepath.Join(a.dir, "mirror.git"), "ls-tree", "--name-only", rev, "notes/a.txt") != "" {
		t.Error("戻した版の内容が違う")
	}
	if o := s.issue(x.IssueID); o.Status == domain.Done || o.Previous == "" {
		t.Errorf("元の課題 = %+v", o)
	}
}

// 元の枝の変更が Latest と競合したら、理由を出して止め、頼まれたら両方を残して取り込む。
func TestLatestIncomingConflict(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("メモを加える", "notes/a.txt", "一行目")
	a.done(x.IssueID)
	must(t, os.MkdirAll(filepath.Join(a.repo, "notes"), 0o755))
	must(t, os.WriteFile(filepath.Join(a.repo, "notes/a.txt"), []byte("外からの行\n"), 0o644))
	a.source("add", ".")
	a.source("commit", "-qm", "外からの変更")
	s := a.until("取り込みの保留", func(s state) bool {
		return s.Latest.Incoming != nil && s.Latest.Incoming.State == domain.IncomingConflict
	})
	if in := s.Latest.Incoming; len(in.Files) != 1 || in.Files[0] != "notes/a.txt" || in.Reason == "" {
		t.Errorf("保留 = %+v", in)
	}
	r := a.do(h{"action": "incoming", "answer": "resolve"})
	s = a.done(r.IssueID)
	body := a.content(s.Latest.Head.Revision, "notes/a.txt")
	if !strings.Contains(body, "一行目") || !strings.Contains(body, "外からの行") || s.Latest.Incoming != nil || s.Latest.Tip.Revision != a.source("rev-parse", "main") {
		t.Errorf("内容 = %q 保留 = %+v 先頭 = %+v", body, s.Latest.Incoming, s.Latest.Tip)
	}
}

// 元の枝の履歴が書き換わり、対応を確かめられなければ、利用者が決めるまで取り込まない。
func TestLatestIncomingRewritten(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("メモを加える", "notes/a.txt", "一行目")
	a.done(x.IssueID)
	must(t, os.WriteFile(filepath.Join(a.repo, "limit.py"), []byte("def allowed(n): return n > 99\n"), 0o644))
	a.source("commit", "-qa", "--amend", "-m", "書き換えた最初のコミット")
	s := a.until("取り込みの保留", func(s state) bool {
		return s.Latest.Incoming != nil && s.Latest.Incoming.State == domain.IncomingUnsure
	})
	if s.Latest.Head.N != 2 {
		t.Error("確かめられない履歴を取り込んだ")
	}
	a.refused(h{"action": "incoming", "answer": "resolve"}, 409)
	a.do(h{"action": "incoming", "answer": "merge"})
	a.until("決めた後の動き", func(s state) bool {
		return s.Latest.Incoming == nil || s.Latest.Incoming.State == domain.IncomingConflict
	})
}

// 前からの保存先は、利用者が切り替えるまで今までのまま。切り替えると、まとめて公開された成果は重ねず、未反映の成果だけを引き継ぐ。
func TestSwitchToLatestCarriesOldResults(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	x := a.do(fix(nil))
	a.done(x.IssueID)
	y := a.do(h{"action": "delegate", "title": "別の課題", "body": "10 以上を許可し、9 は拒否する。", "dependsOn": []string{x.IssueID}})
	s := a.done(y.IssueID)
	if len(s.Latest.Versions) != 0 || s.Latest.On || s.Settings.Reflect != nil {
		t.Fatalf("前からの保存先で始まった: %+v", s.Latest)
	}
	sub := s.issue(x.IssueID).Revision
	must(t, os.WriteFile(filepath.Join(a.repo, "limit.py"), []byte("def allowed(n): return n >= 10\n"), 0o644))
	a.source("commit", "-qam", "まとめて公開")
	a.do(h{"action": "start-latest"})
	s = a.until("Latest の開始", func(s state) bool {
		return s.Latest.Head != nil && s.issue(x.IssueID).Merged && (s.issue(y.IssueID).Merged || s.issue(y.IssueID).Version > 0)
	})
	if i := s.issue(x.IssueID); i.Revision != sub || i.Stand == nil || i.Stand.State != domain.StandContent || i.Stand.Basis == "" {
		t.Errorf("対応 = %+v", i)
	}
	if s.Settings.Reflect != nil {
		t.Error("切り替えだけで反映を許可した")
	}
	z := a.line("続きの課題", "notes/a.txt", "一行目")
	a.until("軽量検査の設定待ち", func(s state) bool {
		x := s.runs(z.IssueID)
		return len(x) == 1 && strings.Contains(x[0].Wait, "軽量検査が設定されていません")
	})
	a.set(func(s *domain.Settings) { light := "test -f limit.py"; s.LightCheck = &light })
	s = a.done(z.IssueID)
	if a.content(s.Latest.Head.Revision, "limit.py") != "def allowed(n): return n >= 10" {
		t.Error("公開済みの成果が欠けた")
	}
}

// 直す回数の上限に達した変更が後ろの成果を待たせていたら、任せた範囲で SV が先に元へ戻し、後ろの成果を出荷できるようにする。
func TestLatestRestoresWhenFixingDrags(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.do(h{"action": "delegate", "title": "直せないメモ", "body": "[[追記 notes/a.txt=一行目]] [[直せない]]", "scope": domain.ScopeRequest})
	a.until("合格していない変更の統合", func(s state) bool { return s.Latest.Head != nil && s.Latest.Head.N == 2 })
	y := a.line("後ろの成果", "notes/b.txt", "別の行")
	a.done(y.IssueID)
	s := a.until("後ろの成果の検証", func(s state) bool {
		return s.Latest.Release.Checked > 0 && s.Latest.Release.Checked >= s.issue(y.IssueID).Version
	})
	var back domain.Issue
	for _, i := range s.Issues {
		if i.Restores == x.IssueID {
			back = i
		}
	}
	if back.Status != domain.Done || back.Origin != "sv" || s.request(x.RequestID).Added != 1 {
		t.Errorf("戻す課題 = %+v 要求 = %+v", back, s.request(x.RequestID))
	}
	if i := s.issue(x.IssueID); i.Status == domain.Done || i.Setback == "" || s.request(x.RequestID).Status == domain.Achieved {
		t.Errorf("元の課題 = %+v", i)
	}
	// 戻した後で、新しい Latest の上でやり直している。
	s = a.until("やり直しの開始", func(s state) bool { return len(s.runs(x.IssueID)) == 2 && s.runs(x.IssueID)[1].Base != "" })
	if s.runs(x.IssueID)[1].Base == s.runs(x.IssueID)[0].Base {
		t.Error("前と同じ版からやり直した")
	}
}

// 統合した後で取り下げた課題の変更は、元へ戻すまで出荷に含めない。要求は達成にしない。
func TestLatestWithdrawnChangeIsRemoved(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("要らなくなるメモ", "notes/a.txt", "一行目", "[[評価できない]]")
	a.until("評価の行き詰まり", func(s state) bool { return s.open(domain.AskStuck) != nil })
	d := a.state().open(domain.AskStuck)
	if !strings.Contains(fmt.Sprint(d.Options), "元の振る舞いへ戻します") {
		t.Errorf("取り下げの結果を説明していない: %+v", d.Options)
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "reject"})
	s := a.until("変更を除いた版の検証", func(s state) bool { return s.Latest.Release.Checked == 3 })
	if out := git(t, a.root, "--git-dir", filepath.Join(a.dir, "mirror.git"), "ls-tree", "--name-only", s.Latest.Head.Revision, "notes/"); out != "" {
		t.Errorf("変更が残っている: %s", out)
	}
	a.until("要求の見送り", func(s state) bool { return s.request(x.RequestID).Status == domain.Declined })
}

// 確かめる手段が直ったら、提出版と基準はそのままで、評価だけをやり直せる。
func TestLatestRetriesOnlyTheEvaluation(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("メモを加える", "notes/a.txt", "一行目", "[[評価できない]]")
	s := a.until("評価の行き詰まり", func(s state) bool { return s.open(domain.AskStuck) != nil })
	before := s.runs(x.IssueID)[0]
	a.do(h{"action": "answer", "id": s.open(domain.AskStuck).ID, "answer": "approve", "note": "画面を起動できるようにしました"})
	s = a.done(x.IssueID)
	r := s.runs(x.IssueID)[0]
	if len(r.Submissions) != 1 || r.Rework != 0 || len(r.Criteria) != len(before.Criteria) || r.Criteria[0].Text != before.Criteria[0].Text || r.Planned != before.Planned || len(s.Latest.Versions) != 2 {
		t.Errorf("評価のほかもやり直した: %+v", r.Run)
	}
}

// 実際の CLI と同じ経路で、受入の点検と評価を開発とは別の会話に任せる。担当には、ほかの担当の途中経過を渡さない。
func TestLatestThroughHarness(t *testing.T) {
	t.Parallel()
	a, calls := harnessOn(t, startLatest, []h{}, []h{})
	r := a.do(fix(h{"body": "[[手戻り]]"}))
	s := a.done(r.IssueID)
	run := s.runs(r.IssueID)[0]
	dev, acc, ev := calls("develop"), calls("accept"), calls("evaluate")
	if run.Rework != 1 || len(dev) != 2 || len(acc) != 1 || len(ev) != 1 {
		t.Fatalf("差し戻し %d 開発 %d 受入 %d 評価 %d", run.Rework, len(dev), len(acc), len(ev))
	}
	if ev[0].Session == dev[0].Session || ev[0].Resumed || strings.Contains(acc[0].Prompt, "境界を直しました") {
		t.Error("担当が独立していない")
	}
	if !strings.Contains(dev[1].Prompt, "flywheel/latest") || !strings.Contains(dev[0].Prompt, "latest.md") {
		t.Error("最新の版と競合の知らせが、開発担当に伝わっていない")
	}
	if !strings.Contains(ev[0].Prompt, run.Revision) || !strings.Contains(ev[0].Prompt, "C1") {
		t.Error("評価する版か基準が伝わっていない")
	}
	a.until("別のモデルによる独立レビュー", func(s state) bool { return s.Latest.Review.Version == s.Latest.Head.N })
	rev := calls("review")
	if len(rev) == 0 || rev[0].Model == dev[0].Model || rev[0].CLI != "codex" {
		t.Errorf("レビュー = %+v", rev)
	}
}

// 回帰テストの設定を誤って不合格になった版は、設定を直せば同じ版で検証し直せる。直す前の不合格は、直す課題を増やし続けない。
func TestLatestChecksAgainAfterFixingTheCheck(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	a.set(func(s *domain.Settings) { s.FullCheck = "echo 設定の誤り; exit 3" })
	x := a.line("メモを加える", "notes/a.txt", "一行目")
	a.done(x.IssueID)
	s := a.until("不合格", func(s state) bool { return len(s.Latest.Flaws) == 1 })
	if f := s.Latest.Flaws[0]; !f.Grave || f.Check == nil || len(s.Latest.Release.Holds) == 0 {
		t.Errorf("問題 = %+v", f)
	}
	time.Sleep(3 * time.Second)
	if n := len(a.state().Candidates); n != 1 {
		t.Errorf("同じ不合格を %d 回検証した", n)
	}
	a.set(func(s *domain.Settings) { s.FullCheck = "true" })
	s = a.until("検証のやり直し", func(s state) bool { return s.Latest.Release.Checked == 2 })
	if s.Latest.Flaws[0].Status != domain.FlawDismissed || len(s.Latest.Release.Holds) != 0 {
		t.Errorf("片付いていない: %+v", s.Latest.Flaws[0])
	}
}

// 最新の版が重大な問題で止まっていても、その手前の適格な版を検証して反映する。
func TestLatestLandsTheVersionBeforeAHeldOne(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	x := a.line("メモを加える", "notes/a.txt", "一行目")
	a.done(x.IssueID)
	a.until("版 2 までのレビュー", func(s state) bool { return s.Latest.Review.Version == 2 }) // 問題を持ち込んだ版が、版 3 だと分かるようにする
	y := a.line("危ないメモを加える", "notes/b.txt", "危険な行")
	a.done(y.IssueID)
	s := a.until("重大な問題", func(s state) bool { return len(s.Latest.Flaws) > 0 })
	if s.Latest.Flaws[0].Since != 3 {
		t.Fatalf("問題を版 %d からと見積もった", s.Latest.Flaws[0].Since)
	}
	a.allowLanding("test -f notes/a.txt")
	s = a.landed(2)
	if s.Latest.Release.Landed != 2 || !s.issue(x.IssueID).Merged || s.issue(y.IssueID).Merged || a.source("ls-tree", "--name-only", "main", "notes/b.txt") != "" {
		t.Errorf("反映 = %+v", s.Latest.Release)
	}
}

// 作業中の担当には、Latest と競合しそうなことを知らせるだけで、作業中のファイルには書き込まない。解消した版では両方の変更が残る。
func TestLatestWarnsOfComingConflicts(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	slow := a.line("遅い課題", "notes/a.txt", "遅い行", "[[待機]]")
	a.until("遅い課題の着手", func(s state) bool { x := s.runs(slow.IssueID); return len(x) == 1 && len(x[0].Active) > 0 })
	fast := a.line("速い課題", "notes/a.txt", "速い行")
	a.done(fast.IssueID)
	s := a.done(slow.IssueID)
	got := a.content(s.Latest.Head.Revision, "notes/a.txt")
	if !strings.Contains(got, "速い行") || !strings.Contains(got, "遅い行") {
		t.Errorf("どちらかの変更が消えた: %q", got)
	}
	run := s.runs(slow.IssueID)[0]
	if run.Clash == nil && run.Conflicts == 0 {
		t.Errorf("競合の見込みも競合も記録していない: %+v", run)
	}
}

// ベンチマークの試行は、Latest にも出荷の検証にも入らない。
func TestLatestBenchStaysApart(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	r := a.solved("")
	s := a.until("検証とレビュー", func(s state) bool {
		return s.Latest.Release.Checked == s.Latest.Head.N && s.Latest.Review.Version == s.Latest.Head.N
	})
	versions, candidates := len(s.Latest.Versions), len(s.Candidates)
	made := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 1}})
	a.until("準備", func(s state) bool { return s.bench(made.ID).Status == domain.BenchReady })
	a.do(h{"action": "bench-start", "id": made.ID})
	b := a.ended(made.ID)
	if n := len(b.of(domain.TrialPassed)); n != 2 {
		t.Errorf("合格した試行 = %d 件 %+v", n, b.Runs)
	}
	if s = a.state(); len(s.Latest.Versions) != versions || len(s.Candidates) != candidates {
		t.Errorf("試行が混ざった: 版 %d → %d、候補 %d → %d", versions, len(s.Latest.Versions), candidates, len(s.Candidates))
	}
}

// 以前の進め方のままでも、ほかの変更とまとめて公開された成果は重ねて統合せず、公開後の依存課題と出荷候補を進める。
func TestSquashedResultIsNotCombinedAgain(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	x := a.do(fix(nil))
	z := a.do(fix(h{"title": "未公開の成果", "body": "[[保護]]"})) // LOCKED.md も加える
	a.done(x.IssueID)
	a.done(z.IssueID)
	must(t, os.WriteFile(filepath.Join(a.repo, "limit.py"), []byte("def allowed(n): return n >= 10\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(a.repo, "other.txt"), []byte("別の変更\n"), 0o644))
	a.source("add", ".")
	a.source("commit", "-qm", "まとめて公開")
	head := a.source("rev-parse", "main")
	y := a.do(h{"action": "delegate", "title": "続きの課題", "body": "10 以上を許可し、9 は拒否する。", "dependsOn": []string{x.IssueID}})
	s := a.until("続きの課題の開始", func(s state) bool { r := s.runs(y.IssueID); return len(r) == 1 && r[0].Base != "" })
	if run := s.runs(y.IssueID)[0]; run.Base != head {
		t.Errorf("公開後の枝から始めていない: %s（枝 %s）", run.Base, head)
	}
	if i := s.issue(x.IssueID); !i.Merged || i.Stand == nil || i.Stand.State != domain.StandContent {
		t.Errorf("公開の対応 = %+v", i.Stand)
	}
	// 未公開の成果は、公開された変更と一部だけ同じなので、利用者が決めるまで候補にしない。
	a.refused(h{"action": "candidate"}, 409)
	if u := a.state().Latest.Unsure; len(u) != 1 || u[0] != z.IssueID {
		t.Errorf("確認が必要な成果 = %v", u)
	}
	a.do(h{"action": "stand", "id": z.IssueID, "answer": "absent"})
	got := a.judged(a.do(h{"action": "candidate"}).ID)
	if got.Status != "passed" || len(got.Issues) != 1 || got.Issues[0].ID != z.IssueID {
		t.Errorf("候補 = %+v", got)
	}
	if a.show(got.Revision, "LOCKED.md") == "" || a.content(got.Revision, "other.txt") != "別の変更" || a.content(got.Revision, "limit.py") != "def allowed(n): return n >= 10" {
		t.Error("公開済みの変更か、未公開の成果が欠けた")
	}
}

// 反映済みか決められない成果は、利用者が決めるまでどちらとも扱わない。提出版と過去の証拠は変わらない。
func TestUnsureResultWaitsForTheUser(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	x := a.do(fix(nil))
	s := a.done(x.IssueID)
	old := s.issue(x.IssueID).Revision
	before := len(a.detail(s.runs(x.IssueID)[0].ID).Evidence)
	must(t, os.WriteFile(filepath.Join(a.repo, "limit.py"), []byte("def allowed(n):\n    return n >= 10 and n < 1000\n"), 0o644))
	a.source("commit", "-qam", "書き直して公開")
	a.do(h{"action": "start-latest"})
	a.set(func(s *domain.Settings) { light := "true"; s.LightCheck = &light })
	s = a.until("反映済みかの確認", func(s state) bool { return len(s.Latest.Unsure) == 1 })
	if i := s.issue(x.IssueID); i.Merged || i.Version != 0 || i.Stand.Basis == "" {
		t.Errorf("決める前に扱った: %+v", i)
	}
	y := a.do(h{"action": "delegate", "title": "続きの課題", "body": "[[追記 notes/a.txt=一行目]]", "dependsOn": []string{x.IssueID}})
	time.Sleep(2 * time.Second)
	s = a.state()
	if rs := s.runs(y.IssueID); len(rs) != 1 || rs[0].Base != "" || len(rs[0].Active) != 0 || !strings.Contains(rs[0].Wait, "扱いを決める") {
		t.Errorf("決める前に依存課題を始めた: %+v", rs)
	}
	a.refused(h{"action": "stand", "id": x.IssueID, "answer": "maybe"}, 400)
	a.do(h{"action": "stand", "id": x.IssueID, "answer": "reflected"})
	s = a.done(y.IssueID)
	i := s.issue(x.IssueID)
	if !i.Merged || i.Stand.By != "user" || i.Revision != old || len(a.detail(s.runs(x.IssueID)[0].ID).Evidence) != before {
		t.Errorf("決めた後 = %+v", i)
	}
	if got := a.content(s.Latest.Head.Revision, "limit.py"); !strings.Contains(got, "1000") {
		t.Errorf("公開後の内容が古い提出版に戻った: %s", got)
	}
}

// 反映したコミットを、利用者がまとめ直したり説明を書き換えたりしても、同じ成果を重ねず、続きの成果をその上に反映する。
func TestLatestFollowsRewrittenLandings(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	a.allowLanding("true")
	first := a.source("rev-parse", "main")
	a.done(a.line("メモ 1", "notes/1.txt", "行 1").IssueID)
	a.landed(2)
	a.done(a.line("メモ 2", "notes/2.txt", "行 2").IssueID)
	a.landed(3)
	a.source("reset", "-q", "--soft", first) // 2 つのコミットを 1 つにまとめる
	a.source("commit", "-qm", "利用者がまとめ直したコミット")
	mine := a.source("rev-parse", "main")
	x := a.line("メモ 3", "notes/3.txt", "行 3")
	a.done(x.IssueID)
	s := a.landed(4)
	if n := a.source("rev-list", "--count", mine+"..main"); n != "1" || a.source("rev-parse", "main~1") != mine {
		t.Errorf("まとめ直したコミットの上に %s 件を加えた", n)
	}
	if got := a.source("diff", "--name-only", mine, "main"); got != "notes/3.txt" {
		t.Errorf("反映済みの成果を重ねた: %s", got)
	}
	if s.Latest.Incoming != nil {
		t.Errorf("内容が同じなのに保留した: %+v", s.Latest.Incoming)
	}
}

// 出荷の検証に使った参照資料が変わったら、前の合格では反映しない。資料を読めない間も待つ。いまの資料で合格した版だけを届ける。
func TestLatestChecksAgainWhenReferencesChange(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	dir := filepath.Join(a.root, "rules")
	rule := func(body string) {
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "check.md"), []byte(body+"\n"), 0o644))
	}
	rule("v1")
	a.set(func(s *domain.Settings) {
		s.Refs = []domain.RefSource{{Name: "rules", Path: dir}}
		s.FullCheck = `grep -qx -e v1 -e v3 "$FLYWHEEL_REFS/check.md"`
	})
	before := a.source("rev-parse", "main")
	a.done(a.line("メモを加える", "notes/a.txt", "一行目").IssueID)
	s := a.until("最初の合格", func(s state) bool { return s.Latest.Release.Checked == 2 })
	first := s.Candidates[0]
	time.Sleep(5 * time.Second) // 出荷の確認が何度か回る間
	if s = a.state(); len(s.Candidates) != 1 || s.Latest.Release.Stale != "" {
		t.Errorf("何も変わらないのに検証し直した: %+v %q", s.Candidates, s.Latest.Release.Stale)
	}

	must(t, os.Rename(dir, dir+".away"))
	a.do(h{"action": "reflect", "answer": "allow"})
	s = a.until("資料を読めない間の保留", func(s state) bool { return strings.Contains(s.Latest.Release.Wait, "参照資料を読めない") })
	if s.Latest.Release.Stale == "" || s.Latest.Release.Next != 0 {
		t.Errorf("画面に示していない: %+v", s.Latest.Release)
	}
	rule("v2") // いまの検査には合格しない内容
	s = a.until("いまの資料での不合格", func(s state) bool { return len(s.Candidates) == 2 && s.Candidates[1].Status == "failed" })
	if a.source("rev-parse", "main") != before {
		t.Fatal("前の資料での合格で反映した")
	}
	if c := s.Candidates[0]; c.Status != "passed" || c.Key != first.Key || domain.RefsKey(c.Refs) != domain.RefsKey(first.Refs) {
		t.Errorf("過去の合格の記録が変わった: %+v", c)
	}
	rule("v3")
	s = a.landed(2)
	if a.source("rev-list", "--count", before+"..main") != "1" {
		t.Error("反映が 1 件ではない")
	}
	for _, c := range s.Candidates {
		if c.ID == s.Latest.Landings[0].CandidateID && (c.Status != "passed" || domain.RefsKey(c.Refs) == domain.RefsKey(first.Refs)) {
			t.Errorf("いまの資料で合格した候補ではない: %+v", c)
		}
	}
}

// 軽量検査が決まるまで、変更のある提出は Latest に入らない。決めると、同じ提出版の検査から続く。変更の無い提出は待たせない。
func TestLatestWaitsForTheLightCheck(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	unset := ""
	a.set(func(s *domain.Settings) { s.LightCheck = &unset })
	x, y := a.line("メモを加える", "notes/a.txt", "一行目"), a.line("別のメモ", "notes/b.txt", "別の行")
	s := a.until("両方の設定待ち", func(s state) bool {
		n := 0
		for _, id := range []string{x.IssueID, y.IssueID} {
			for _, r := range s.runs(id) {
				if len(r.Waits) == 1 && r.Waits[0].Kind == domain.WaitSetup && strings.Contains(r.Wait, "軽量検査が設定されていません") {
					n++
				}
			}
		}
		return n == 2
	})
	subs := map[string]string{x.IssueID: "", y.IssueID: ""}
	for id := range subs {
		subs[id] = s.runs(id)[0].Submissions[0].Revision
	}
	if len(s.Latest.Versions) != 1 || len(s.Latest.Joining) != 2 {
		t.Errorf("検査せずに統合した: %+v", s.Latest)
	}
	light := "test -d notes"
	a.set(func(s *domain.Settings) { s.LightCheck = &light })
	a.done(x.IssueID)
	s = a.done(y.IssueID)
	for id, sub := range subs {
		r := s.runs(id)[0]
		if len(r.Submissions) != 1 || r.Integrated.Source != sub {
			t.Errorf("同じ提出版から続いていない: %+v", r.Submissions)
		}
		if ev := evidenceOf(a.detail(r.ID), domain.EvidenceLight); len(ev) == 0 || ev[len(ev)-1].Verdict != domain.Pass {
			t.Errorf("軽量検査 = %+v", ev)
		}
	}
	for _, v := range s.Latest.Versions[:2] {
		if v.Check != light || v.Evidence == "" {
			t.Errorf("検査の記録がない版: %+v", v)
		}
	}
}
