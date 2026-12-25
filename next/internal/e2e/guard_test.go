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
	for _, e := range a.detail(run.ID).Evidence {
		got = append(got, e.Kind+":"+e.Verdict)
		if e.Verdict == "unknown" && !strings.Contains(e.Detail, "limit.py") {
			t.Errorf("断った理由 = %+v", e)
		}
	}
	if want := "before:unknown before:fail after:fail after:pass review:pass"; strings.Join(got, " ") != want {
		t.Errorf("証拠 = %q", got)
	}
	// 元の枝に同じ名前のファイルができた候補では、重ねられないので合格にしない。
	must(t, os.MkdirAll(filepath.Join(a.repo, "checks"), 0o755))
	must(t, os.WriteFile(filepath.Join(a.repo, "checks", "t.py"), nil, 0o644))
	git(t, a.repo, "add", ".")
	git(t, a.repo, "commit", "-qm", "同じ名前")
	if c := a.judged(a.do(h{"action": "candidate"}).ID); c.Status != "failed" {
		t.Errorf("候補 = %+v", c)
	}
}

// 候補は、作った時点の設定で検査する。合格も不合格も、別の設定の候補には使わない。
func TestCandidateRunsItsOwnCheck(t *testing.T) {
	t.Parallel()
	a := start(t)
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
	a := start(t)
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
