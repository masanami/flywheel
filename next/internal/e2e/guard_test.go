package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

func (a *app) set(change func(*domain.Settings)) {
	a.t.Helper()
	s := a.state().Settings
	change(&s)
	a.do(h{"action": "settings", "settings": s})
}

func (s state) candidate(id string) domain.Candidate {
	for _, c := range s.Candidates {
		if c.ID == id {
			return c
		}
	}
	return domain.Candidate{}
}

// judged は、候補の検査が終わるのを待つ。
func (a *app) judged(id string) domain.Candidate {
	a.t.Helper()
	return a.until("候補の検査", func(s state) bool { return s.candidate(id).Status != "checking" }).candidate(id)
}

// newest は、最後に作った出荷候補。まだ無ければ空。
func (s state) newest() (c domain.Candidate) {
	if n := len(s.Candidates); n > 0 {
		c = s.Candidates[n-1]
	}
	return
}

// edit は、管理側を止めて記録を直接変え、起動し直す。
func (a *app) edit(fn func(*store.Tx) error) {
	a.t.Helper()
	a.kill()
	db, err := store.Open(filepath.Join(a.dir, "flywheel.db"), false)
	must(a.t, err)
	must(a.t, db.Write(fn))
	must(a.t, db.Close())
	a.serve()
}

// 認めた保護対象の変更も、委譲を変えたら確かめ直す。
func TestApprovalEndsWithItsDelegation(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[保護]]", "protected": []string{"LOCKED.md"}}))
	first := a.until("最初の判断", func(s state) bool { return s.open(domain.AskPaths) != nil }).open(domain.AskPaths)
	a.do(h{"action": "pause", "id": r.RequestID})
	a.do(h{"action": "answer", "id": first.ID, "answer": "approve"})
	a.until("停止", func(s state) bool { return s.runs(r.IssueID)[0].Status == domain.Paused })
	a.do(h{"action": "scope", "id": r.RequestID, "protected": []string{"LOCKED.md", "db/**"}})
	a.do(h{"action": "resume", "id": r.RequestID})
	s := a.until("新しい委譲での判断か完了", func(s state) bool {
		return s.open(domain.AskPaths) != nil || s.issue(r.IssueID).Status == domain.Done
	})
	d := s.open(domain.AskPaths)
	if d == nil {
		t.Fatal("前の委譲の許可のまま完了した")
	}
	if d.ID == first.ID || d.Delegation != 2 || !slices.Equal(d.Paths, []string{"LOCKED.md"}) {
		t.Errorf("判断 = %+v", d)
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "approve"})
	a.done(r.IssueID)
}

// 受入テストで提出物を置き換えられない。断った検査は合格にせず、新しいファイルとしての追加は使える。
func TestOverlayCannotReplaceSubmission(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	stub, err := os.ReadFile("testdata/stub-ai")
	must(t, err)
	for _, n := range []string{"claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(bin, n), stub, 0o755))
	}
	a := start(t, "--claude", filepath.Join(bin, "claude"), "--codex", filepath.Join(bin, "codex"))
	r := a.do(fix(h{"body": "[[手戻り]] [[overlay]]"}))
	run := a.done(r.IssueID).runs(r.IssueID)[0]
	var got []string
	if picks := of(a.detail(run.ID), domain.EvidencePick); len(picks) != 1 || picks[0].Verdict != domain.Plain {
		t.Errorf("追加検証の選択 = %+v", picks)
	}
	for _, e := range a.detail(run.ID).Evidence {
		if e.Kind == domain.EvidencePick { // 開発と並行して選ぶので、順番は決まらない
			continue
		}
		got = append(got, e.Kind+":"+e.Verdict)
		if e.Verdict == "unknown" && !strings.Contains(e.Detail, "limit.py") {
			t.Errorf("断った理由 = %+v", e)
		}
	}
	want := "before:unknown before:fail after:fail after:pass review:pass"
	if a.latest { // 変更前の確認は統合を待たせないので、種類ごとに順番を見る。置き換えは、統合した版でも断る
		got = slices.DeleteFunc(got, func(x string) bool { return strings.HasPrefix(x, "light:") })
		slices.SortStableFunc(got, func(x, y string) int { return strings.Compare(x[:strings.Index(x, ":")], y[:strings.Index(y, ":")]) })
		want = "after:unknown after:fail after:pass before:unknown before:fail evaluate:pass"
	}
	if strings.Join(got, " ") != want {
		t.Errorf("証拠 = %q", got)
	}
	// 元の枝に同じ名前のファイルができた候補では、重ねられないので合格にしない。
	must(t, os.MkdirAll(filepath.Join(a.repo, "checks"), 0o755))
	must(t, os.WriteFile(filepath.Join(a.repo, "checks", "t.py"), nil, 0o644))
	git(t, a.repo, "add", ".")
	git(t, a.repo, "commit", "-qm", "同じ名前")
	var c domain.Candidate
	if head := git(t, a.repo, "rev-parse", "main"); a.latest { // 枝の変更を取り込んだ版が、自動で検証される
		c = a.until("取り込んだ版の検査", func(s state) bool { return s.newest().Base == head && s.newest().Status != "checking" }).newest()
	} else {
		c = a.judged(a.do(h{"action": "candidate"}).ID)
	}
	if c.Status != "failed" {
		t.Errorf("候補 = %+v", c)
	}
}

// 候補は、作った時点の設定で検査する。合格も不合格も、別の設定の候補には使わない。
func TestCandidateRunsItsOwnCheck(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	a.done(a.do(fix(nil)).IssueID)
	command := func(c string) { a.set(func(s *domain.Settings) { s.FullCheck = c }) }

	command("exit 1")
	a.do(h{"action": "pause"})
	bad := a.do(h{"action": "candidate"}).ID
	command("exit 0")
	a.do(h{"action": "resume"})
	if c := a.judged(bad); c.Status != "failed" || c.Check.Command != "exit 1" {
		t.Fatalf("exit 1 の候補 = %+v", c)
	}
	good := a.do(h{"action": "candidate"}).ID
	if c := a.judged(good); good == bad || c.Status != "passed" || c.Check.Command != "exit 0" {
		t.Fatalf("exit 0 の候補 = %+v", c)
	}
	command("exit 1")
	if again := a.do(h{"action": "candidate"}); again.ID != bad {
		t.Errorf("exit 1 に戻した候補 = %+v", again)
	}

	// 通信の設定も検査の一部。許可を取り消した後に、通信できる検査を始めない。
	command("exit 0")
	a.set(func(s *domain.Settings) { s.CheckNetwork = true })
	a.do(h{"action": "pause"})
	open := a.do(h{"action": "candidate"}).ID
	a.set(func(s *domain.Settings) { s.CheckNetwork = false })
	a.do(h{"action": "resume"})
	if c := a.judged(open); open == good || c.Status != "failed" || !c.Check.Network {
		t.Errorf("通信を許した候補 = %+v", c)
	}
}

// 検査の設定を残していなかった頃の候補は、合格済みでも検査中でも、今の設定の合格として使わない。
func TestCandidateWithoutRecordedCheck(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	a.done(a.do(fix(nil)).IssueID)
	a.set(func(s *domain.Settings) { s.FullCheck = "exit 0" })
	passed := a.do(h{"action": "candidate"}).ID
	a.judged(passed)
	legacy := func(id string, more func(*store.Tx, *domain.Candidate) error) {
		a.edit(func(tx *store.Tx) error {
			c, err := store.Get[domain.Candidate](tx, id)
			if err != nil {
				return err
			}
			x := sha256.New()
			fmt.Fprintf(x, "%s\n%s\n%q\n", c.Base, domain.RefsKey(c.Refs), c.Check.Command)
			for _, i := range c.Issues {
				fmt.Fprintf(x, "%s %s\n", i.Revision, i.Suite)
			}
			c.Key, c.Check = hex.EncodeToString(x.Sum(nil))[:16], domain.CandidateCheck{}
			if err := more(tx, c); err != nil {
				return err
			}
			return store.Update(tx, c)
		})
	}
	legacy(passed, func(*store.Tx, *domain.Candidate) error { return nil })
	a.until("確かめられない候補", func(s state) bool { return strings.Contains(s.candidate(passed).Stale, "確かめられません") })
	next := a.do(h{"action": "candidate"}).ID
	if c := a.judged(next); next == passed || c.Status != "passed" {
		t.Fatalf("作り直した候補 = %+v", c)
	}
	// 合格の証拠だけが残り、判定がまだの状態に戻す。
	legacy(next, func(tx *store.Tx, c *domain.Candidate) error {
		run, err := store.Get[domain.Run](tx, c.RunID)
		if err != nil {
			return err
		}
		c.Status, run.Status = "checking", domain.Running
		// 1 件目の古い合格と同じ識別の値になるので、そちらは不合格にして空ける。
		old, err := store.Get[domain.Candidate](tx, passed)
		if err != nil {
			return err
		}
		old.Status = "failed"
		if err := store.Update(tx, old); err != nil {
			return err
		}
		return store.Update(tx, run)
	})
	if c := a.judged(next); c.Status != "failed" {
		t.Errorf("検査の設定が分からない候補 = %+v", c)
	}
}

// finishUnseen は、動いている開発を管理側の不在中に終わらせ、結果を取り込む前に停止した状態を作る。
// 停止は起動前の記録に書くので、取り込みとどちらが先になるかは時間に左右されない。
func (a *app) finishUnseen(r result, round int) domain.Attempt {
	a.t.Helper()
	exists := func(at domain.Attempt, name string) bool {
		_, err := os.Stat(filepath.Join(a.dir, "attempts", at.ID, name))
		return err == nil
	}
	var dev domain.Attempt
	a.until("開発の開始", func(s state) bool {
		x := s.runs(r.IssueID)
		if len(x) != 1 {
			return false
		}
		_, dev = live(a.detail(x[0].ID), domain.RoleDevelop)
		return dev.Round == round && dev.Status == domain.AttemptLive && exists(dev, "started.json")
	})
	a.kill()
	for end := time.Now().Add(30 * time.Second); !exists(dev, "result.json"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			a.t.Fatal("開発の処理が終わらない")
		}
	}
	a.edit(func(tx *store.Tx) error {
		q, err := store.Get[domain.Request](tx, r.RequestID)
		if err != nil {
			return err
		}
		q.Paused = true
		return store.Update(tx, q)
	})
	s := a.until("停止", func(s state) bool { return s.runs(r.IssueID)[0].Status == domain.Paused })
	run := s.runs(r.IssueID)[0]
	n, last := live(a.detail(run.ID), domain.RoleDevelop)
	if n != round+1 || last.ID != dev.ID || last.Status != domain.AttemptOK || last.Delegation != 1 || run.Submitted > round {
		a.t.Fatalf("取り込み前の状態になっていない: %+v %+v", last, run)
	}
	return last
}

// 前の委譲の開発が、取り込む前に終わっていても、その結果と許可は使わず、新しい委譲で依頼し直して完了まで進む。
func TestUnseenResultOfOldDelegation(t *testing.T) {
	for name, begin := range map[string]func(*testing.T, ...string) *app{"課題ごと": startByIssue, "Latest": startLatest} { // Latest では、前の許可で入った変更も、新しい範囲で確かめ直す
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			unseenResultOfOldDelegation(t, begin(t))
		})
	}
}

func unseenResultOfOldDelegation(t *testing.T, a *app) {
	t.Helper()
	r := a.do(fix(h{"body": "[[待機]] [[手戻り]] [[保護]]", "protected": []string{"LOCKED.md"}}))
	first := a.until("最初の判断", func(s state) bool { return s.open(domain.AskPaths) != nil }).open(domain.AskPaths)
	a.do(h{"action": "answer", "id": first.ID, "answer": "approve"})
	old := a.finishUnseen(r, 1) // 受入テストで差し戻された後の、2 回目の開発

	a.do(h{"action": "scope", "id": r.RequestID, "protected": []string{"LOCKED.md", "db/**"}})
	a.do(h{"action": "resume", "id": r.RequestID})
	s := a.until("新しい委譲での判断か完了", func(s state) bool {
		return s.open(domain.AskPaths) != nil || s.issue(r.IssueID).Status == domain.Done
	})
	d, run := s.open(domain.AskPaths), s.runs(r.IssueID)[0]
	if d == nil {
		t.Fatal("前の委譲の許可のまま完了した")
	}
	n, dev := live(a.detail(run.ID), domain.RoleDevelop)
	if n != 3 || dev.ID == old.ID || dev.Round != 2 || dev.Delegation != 2 {
		t.Errorf("依頼し直した開発 = %d 件 %+v", n, dev)
	}
	if x := run.Submissions; len(x) != 2 || x[0].Delegation != 1 || x[1].Delegation != 2 || x[1].Round != 2 || x[1].Revision != run.Revision {
		t.Errorf("提出 = %+v", x)
	}
	if d.ID == first.ID || d.Delegation != 2 || d.Revision != run.Revision || !slices.Equal(d.Paths, []string{"LOCKED.md"}) {
		t.Errorf("判断 = %+v", d)
	}
	for _, e := range a.detail(run.ID).Evidence {
		if e.Kind != domain.EvidenceBefore && e.Delegation != 1 {
			t.Errorf("認める前に検証した: %+v", e)
		}
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "approve"})
	run = a.done(r.IssueID).runs(r.IssueID)[0]
	passed := map[string]bool{}
	for _, e := range a.detail(run.ID).Evidence {
		if e.Delegation == 2 && e.Revision == run.Revision && e.Verdict == domain.Pass {
			passed[e.Kind] = true
		}
	}
	if !passed[domain.EvidenceAfter] || !passed[run.Verifier()] {
		t.Errorf("新しい委譲での合格 = %v", passed)
	}
}

// 前の委譲で出た問いも、新しい委譲の判断として出さない。
func TestUnseenQuestionOfOldDelegation(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[待機]] [[質問]]"}))
	a.finishUnseen(r, 0)
	a.do(h{"action": "scope", "id": r.RequestID, "exclusions": "文書は変えない"})
	a.do(h{"action": "resume", "id": r.RequestID})
	s := a.done(r.IssueID) // 代役は同じ問いを繰り返さない
	if x := s.runs(r.IssueID)[0].Submissions; len(s.Decisions) != 0 || len(x) != 1 || x[0].Round != 1 || x[0].Delegation != 2 {
		t.Errorf("判断 = %+v 提出 = %+v", s.Decisions, x)
	}
}
