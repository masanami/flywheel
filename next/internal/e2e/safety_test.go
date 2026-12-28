package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
)

func digest(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintln(h, p, st.Mode(), st.ModTime().UnixNano())
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			_, _ = h.Write(b)
		}
		return nil
	}))
	return fmt.Sprintf("%x", h.Sum(nil))
}

func run(t *testing.T, cwd string, args ...string) (string, error) {
	t.Helper()
	c := exec.Command(binary, args...)
	c.Dir = cwd
	var b bytes.Buffer
	c.Stdout, c.Stderr = &b, &b
	must(t, c.Start())
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return b.String(), err
	case <-time.After(10 * time.Second):
		_ = c.Process.Kill()
		<-done
		t.Fatalf("断らずに起動した: %v", args)
		return "", nil
	}
}

// 親に運用中の環境があっても、保存先の指定が無い・違うときに、それを使わず、変えない。
func TestLegacyWorkspaceIsNeverTouched(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	legacy := filepath.Join(root, ".flywheel")
	must(t, os.MkdirAll(legacy, 0o755))
	must(t, os.WriteFile(filepath.Join(legacy, "flywheel.db"), []byte("SQLite format 3\x00 運用中の記録"), 0o600))
	must(t, os.WriteFile(filepath.Join(legacy, "token"), []byte("operational-key"), 0o600))
	must(t, os.WriteFile(filepath.Join(root, "flywheel.db"), []byte("SQLite format 3\x00 別の記録"), 0o600))
	repo := filepath.Join(root, "work", "app")
	newRepo(t, repo)
	before := digest(t, root)
	for name, args := range map[string][]string{
		"指定なし":      {"serve", "--demo", "--repo", repo},
		"空の指定":      {"serve", "--demo", "--repo", repo, "--dir", ""},
		"旧版の保存先":    {"serve", "--demo", "--repo", repo, "--dir", legacy},
		"旧版の親":      {"serve", "--demo", "--repo", repo, "--dir", root},
		"リポジトリの中":   {"serve", "--demo", "--repo", repo, "--dir", filepath.Join(repo, "ws")},
		"リポジトリ自身":   {"serve", "--demo", "--repo", repo, "--dir", repo},
		"相対のリポジトリ":  {"serve", "--demo", "--repo", "app", "--dir", filepath.Join(root, "new")},
		"リポジトリでない":  {"serve", "--demo", "--repo", legacy, "--dir", filepath.Join(root, "new")},
		"起動していない操作": {"do", "--dir", legacy, `{"action":"record","title":"x"}`},
	} {
		if out, err := run(t, filepath.Join(root, "work"), args...); err == nil {
			t.Errorf("%s を断らなかった: %s", name, out)
		}
	}
	if digest(t, root) != before {
		t.Error("断った起動で、既存のファイルが変わった")
	}
	_, err := run(t, root, "serve", "--demo", "--repo", filepath.Join(root, "none"), "--dir", filepath.Join(root, "new"))
	if _, serr := os.Stat(filepath.Join(root, "new")); err == nil || serr == nil {
		t.Error("失敗した起動で保存先ができた")
	}
}

func TestWorkspaceIdentity(t *testing.T) {
	t.Parallel()
	a := start(t)
	key := a.key
	if out, err := run(t, a.root, "serve", "--dir", a.dir, "--repo", a.repo, "--demo"); err == nil || !strings.Contains(out, "使っています") {
		t.Errorf("同じ保存先を 2 つの管理側で開けた: %s", out)
	}
	rec := a.do(h{"action": "record", "title": "残る記録"})
	a.kill()
	other := filepath.Join(a.root, "other")
	newRepo(t, other)
	if _, err := run(t, a.root, "serve", "--dir", a.dir, "--repo", other, "--demo"); err == nil {
		t.Error("別のリポジトリで開けた")
	}
	if _, err := run(t, a.root, "serve", "--dir", a.dir, "--repo", a.repo); err == nil {
		t.Error("試験の記録を通常の形で開けた")
	}
	a.serve()
	if a.key != key || a.state().request(rec.ID).Title != "残る記録" {
		t.Error("再起動で鍵か記録が変わった")
	}
	for _, f := range []string{"token", "flywheel.db"} {
		st, err := os.Stat(filepath.Join(a.dir, f))
		must(t, err)
		if st.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s の権限 %v", f, st.Mode())
		}
	}
	// 記録が消えていたら、空の記録で始めずに知らせる。
	a.kill()
	for _, f := range []string{"flywheel.db", "flywheel.db-wal", "flywheel.db-shm"} {
		if err := os.Rename(filepath.Join(a.dir, f), filepath.Join(a.root, f)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if _, err := run(t, a.root, "serve", "--dir", a.dir, "--repo", a.repo, "--demo"); err == nil {
		t.Error("記録の無い保存先を開けた")
	}
}

// 2 つのワークスペースが同じ枠を分け合い、合計が上限を超えない。
func TestSlotsAreSharedAcrossWorkspaces(t *testing.T) {
	t.Parallel()
	a := start(t)
	b := &app{t: t, root: a.root, dir: filepath.Join(a.root, "ws2"), repo: filepath.Join(a.root, "app2"), args: a.args, latest: a.latest}
	newRepo(t, b.repo)
	b.open()
	t.Cleanup(b.kill)
	a.do(h{"action": "slots", "slots": h{"ai": 2}})
	a.refused(h{"action": "slots", "slots": h{"ai": 0}}, 400)
	var ids [2][]string
	for range 3 {
		ids[0] = append(ids[0], a.do(fix(nil)).IssueID)
		ids[1] = append(ids[1], b.do(fix(nil)).IssueID)
	}
	peak, end := 0, time.Now().Add(60*time.Second)
	for {
		n, left := 0, 0
		// 2 つの状態は同時に読めないので、処理の期間で重なりを数える。
		type span struct{ from, to int64 }
		var spans []span
		for k, x := range []*app{a, b} {
			s := x.state()
			for _, id := range ids[k] {
				if s.issue(id).Status != domain.Done {
					left++
				}
			}
			if left > 0 {
				continue
			}
			for _, r := range s.Runs {
				for _, at := range x.detail(r.ID).Attempts {
					if domain.IsAI(at.Role) {
						spans = append(spans, span{at.StartedAt, at.EndedAt})
					}
				}
			}
		}
		if left == 0 {
			for _, x := range spans {
				n = 0
				for _, y := range spans {
					if y.from <= x.from && x.from < y.to {
						n++
					}
				}
				peak = max(peak, n)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("終わらない")
		}
		time.Sleep(200 * time.Millisecond)
	}
	if peak != 2 {
		t.Errorf("同時に動いた AI は最大 %d（上限 2）", peak)
	}
}

type stubCall struct {
	CLI, Role, Model, Session, Prompt string
	Resumed                           bool
	Env                               []string
}

// 実際の Claude Code と Codex につなぐ経路を、同じ入出力をする代役の実行ファイルで確かめる。
func TestRealHarnessPath(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	stub, err := os.ReadFile("testdata/stub-ai")
	must(t, err)
	for _, n := range []string{"claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(bin, n), stub, 0o755))
	}
	a := start(t, "--claude", filepath.Join(bin, "claude"), "--codex", filepath.Join(bin, "codex"))
	r := a.do(fix(h{"body": "[[手戻り]]"}))
	s := a.done(r.IssueID)
	run := s.runs(r.IssueID)[0]
	if run.Mock || run.Rework != 1 || s.issue(r.IssueID).Size != "M" {
		t.Errorf("実行 = %+v", run)
	}
	usage := run.Usage
	if a.latest { // 別モデルの独立レビューは課題の完了を待たせず、別の実行として後から動く
		s = a.until("独立レビュー", func(s state) bool { return s.Latest.Review.Version == s.Latest.Head.N })
		for _, x := range s.Activities {
			if x.Kind == domain.KindReview {
				usage.CostUnknown += x.Usage.CostUnknown
			}
		}
	}
	b, err := os.ReadFile(filepath.Join(bin, "calls.jsonl"))
	must(t, err)
	var calls []stubCall
	for _, l := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var c stubCall
		must(t, json.Unmarshal(l, &c))
		calls = append(calls, c)
	}
	by := map[string][]stubCall{}
	for _, c := range calls {
		by[c.Role] = append(by[c.Role], c)
		for _, e := range c.Env {
			// GH_TOKEN は、利用者の gh の認証を使えないように無効な値で上書きしている。
			if !strings.HasPrefix(e, "GH_") && (strings.Contains(e, "TOKEN") || strings.Contains(e, "SECRET")) {
				t.Errorf("AI に渡した環境変数 %s", e)
			}
		}
		if strings.Contains(c.Prompt, a.key) {
			t.Error("AI に接続の鍵を渡した")
		}
	}
	dev, rev := by["develop"], by["review"]
	if len(dev) != 2 || !dev[1].Resumed || dev[0].Session != dev[1].Session || !strings.Contains(dev[1].Prompt, "前回の提出への証拠") || dev[0].CLI != "claude" {
		t.Errorf("開発 = %+v", dev)
	}
	if last := rev[len(rev)-1]; !a.latest && len(rev) != 1 || last.CLI != "codex" || last.Model == dev[0].Model || !strings.Contains(last.Prompt, run.Revision) || !strings.Contains(last.Prompt, "n >= 10") {
		t.Errorf("レビュー = %+v", rev)
	}
	if len(by["accept"]) != 1 || strings.Contains(by["accept"][0].Prompt, "境界を直しました") {
		t.Errorf("受入テストの担当に実装の説明が渡った: %+v", by["accept"])
	}
	if ev := by[a.verifier()]; a.latest && (len(ev) != 1 || ev[0].Resumed || ev[0].Session == dev[0].Session || !strings.Contains(ev[0].Prompt, run.Revision)) {
		t.Errorf("受入評価 = %+v", ev)
	}
	// 追加検証を使うかは、整理の担当が開発とは別の会話で 1 度だけ選ぶ。
	if pick := by["pick"]; len(pick) != 1 || pick[0].CLI != "claude" || pick[0].Resumed || pick[0].Session == dev[0].Session {
		t.Errorf("追加検証の選択 = %+v", pick)
	}
	// 微小な費用をゼロにせず、費用を返さない Codex を未計測として数える。
	if u := usage; u.Cost == nil || *u.Cost <= 0 || *u.Cost > 0.0001 || u.CostUnknown != len(rev) || u.Tokens == nil || u.Calls != 5 {
		t.Errorf("使用量 = %+v", u)
	}
	// 相談も、実際の経路で読むだけの依頼になる。
	a.do(h{"action": "consult", "kind": "", "text": "いまの状況は？"})
	a.until("相談の返事", func(s state) bool {
		return len(s.Messages) == 2 && s.Messages[1].Text == "条件: いまの状況は？ / 発言 1 件"
	})
}

// 開発と検証の担当を入れ替えた方法でも、同じ証拠が揃うまで進む。始めた後に方法を変えても、進行中の版は変わらない。
func TestCrossedHarnesses(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	stub, err := os.ReadFile("testdata/stub-ai")
	must(t, err)
	for _, n := range []string{"claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(bin, n), stub, 0o755))
	}
	a := start(t, "--claude", filepath.Join(bin, "claude"), "--codex", filepath.Join(bin, "codex"))
	r := a.do(fix(h{"method": "crosscheck", "body": "[[手戻り]]"}))
	s := a.until("着手", func(s state) bool { return len(s.runs(r.IssueID)) == 1 })
	version := s.runs(r.IssueID)[0].MethodVersion
	a.do(h{"action": "method", "id": "crosscheck", "develop": h{"harness": "codex", "model": "another-model"}})
	a.refused(h{"action": "method", "id": "crosscheck", "review": h{"harness": "codex", "model": "another-model"}}, 400) // 開発と同じモデル
	a.refused(h{"action": "method", "id": "crosscheck", "review": h{"harness": "demo", "model": "x"}}, 400)
	run := a.done(r.IssueID).runs(r.IssueID)[0]
	d := a.detail(run.ID)
	if run.MethodVersion != version || run.Rework != 1 || d.Method.Version != version {
		t.Errorf("版 %s → %s 差し戻し %d", version, run.MethodVersion, run.Rework)
	}
	for _, x := range d.Attempts {
		if x.Role == domain.RoleDevelop && (x.Harness != "codex" || x.Model == "another-model") || x.Role == domain.RoleReview && x.Harness != "claude" {
			t.Errorf("担当 = %+v", x)
		}
	}
	n := a.do(fix(h{"method": "crosscheck"}))
	if got := a.done(n.IssueID).runs(n.IssueID)[0]; got.MethodVersion == version {
		t.Error("新しい実行が新しい版を使わない")
	}
}
