package engine

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/store"
)

// harbor は、使い捨ての元のリポジトリと、本物の反映（land・carry・Git・SQLite）。Latest の版は、別の作業場所で作って控えへ渡す。
type harbor struct {
	*testing.T
	e        *Engine
	src, lab string
	log      []string

	n, flaws int
	refs     string   // 参照資料の場所
	users    []string // 利用者がコミットしたファイル
	dirty    bool
	landed   []int // 枝に現れた版
}

func (h *harbor) git(dir string, args ...string) string {
	h.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=u", "GIT_AUTHOR_EMAIL=u@example.com", "GIT_COMMITTER_NAME=u", "GIT_COMMITTER_EMAIL=u@example.com")
	out, err := c.CombinedOutput()
	if err != nil {
		h.Fatalf("git %v: %v\n%s\n%s", args, err, out, strings.Join(h.log, "\n"))
	}
	return strings.TrimSpace(string(out))
}

func (h *harbor) write(fn func(*store.Tx) error) { h.Helper(); check(h.T, h.e.Store.Write(fn)) }

func (h *harbor) set(fn func(*domain.Settings)) {
	h.write(func(t *store.Tx) error {
		s, err := t.Settings()
		fn(&s)
		return errors.Join(err, t.SetSettings(s))
	})
}

func newHarbor(t *testing.T) *harbor {
	root := t.TempDir()
	h := &harbor{T: t, src: filepath.Join(root, "app"), lab: filepath.Join(root, "lab")}
	check(t, os.MkdirAll(h.src, 0o755))
	h.git(h.src, "init", "-q", "-b", "main")
	check(t, os.WriteFile(filepath.Join(h.src, "start.txt"), []byte("start\n"), 0o644))
	h.git(h.src, "add", ".")
	h.git(h.src, "commit", "-qm", "start")
	h.git(root, "clone", "-q", h.src, h.lab)
	dir := newModelDir(t)
	check(t, os.MkdirAll(dir, 0o700))
	h.e = newModelEngine(t, dir, true)
	h.e.Git, h.e.Repo = &gitx.Git{Root: dir}, gitx.Repo{Name: mirror, Source: h.src}
	check(t, h.e.Git.Sync(t.Context(), h.e.Repo))
	h.refs = filepath.Join(root, "rules")
	check(t, os.MkdirAll(h.refs, 0o755))
	h.rule("1")
	h.write(func(t *store.Tx) error {
		return t.SetSettings(domain.Settings{Mode: "auto", Method: "demo", Branch: "main", FullCheck: "true", Integration: domain.FlowLatest, Refs: []domain.RefSource{{Name: "rules", Path: h.refs}}})
	})
	check(t, h.e.begin(t.Context(), h.git(h.src, "rev-parse", "main")))
	h.n = 1
	return h
}

func (h *harbor) rule(body string) {
	check(h.T, os.WriteFile(filepath.Join(h.refs, "rule.md"), []byte(body), 0o644))
}

// rules は、参照資料のいまの版。
func (h *harbor) rules() []domain.Ref {
	s, _ := h.facts()
	refs, err := h.e.refVersions(h.Context(), s)
	check(h.T, err)
	return refs
}

// verified は、版 n が、いまの参照資料での検証に合格しているか。
func (h *harbor) verified(n int) (ok bool) {
	now := domain.RefsKey(h.rules())
	check(h.T, h.e.Store.Read(func(t *store.Tx) error {
		cs, err := store.List[domain.Candidate](t)
		ok = slices.ContainsFunc(cs, func(c domain.Candidate) bool {
			return c.Version == n && c.Status == "passed" && domain.RefsKey(c.Refs) == now
		})
		return err
	}))
	return ok
}

// verify は、最新の版が、いまの参照資料での検証に合格したことにする。
func (h *harbor) verify() {
	refs := h.rules()
	if h.n == 1 || h.verified(h.n) {
		return
	}
	h.write(func(t *store.Tx) error {
		cs, err := store.List[domain.Candidate](t)
		if err != nil {
			return err
		}
		c := cs[slices.IndexFunc(cs, func(c domain.Candidate) bool { return c.Version == h.n })]
		c.ID, c.Refs, c.LandWait, c.Published, c.Key = "", refs, "", false, fmt.Sprintf("%d %s", h.n, domain.RefsKey(refs))
		return store.Insert(t, &c)
	})
}

// version は、lab の先頭を次の版として記録し、検証に合格したことにする。upstream なら、元の枝の変更を取り込んだ版。
func (h *harbor) version(upstream string) {
	rev := h.git(h.lab, "rev-parse", "HEAD")
	h.n++
	h.git(h.lab, "push", "-q", h.e.Git.BareDir(mirror), fmt.Sprintf("HEAD:refs/test/%d", h.n))
	refs := h.rules()
	h.write(func(t *store.Tx) error {
		v := domain.Version{N: h.n, Revision: rev, Kind: domain.VersionUpstream}
		c := domain.Candidate{Version: h.n, Revision: rev, Status: "passed", Check: domain.CandidateCheck{Command: "true"}, Refs: refs, Key: fmt.Sprintf("%d %s", h.n, domain.RefsKey(refs))}
		if upstream == "" {
			req := domain.Request{Title: fmt.Sprintf("要求 %d", h.n), Body: fmt.Sprintf("本文の秘密 %d", h.n)}
			if err := store.Insert(t, &req); err != nil {
				return err
			}
			// 1 度目の提出は合格せず、直した 2 度目の提出を統合した版が合格した。
			source := fmt.Sprintf("source-%d", h.n)
			run := domain.Run{Kind: domain.KindDevelop, RequestID: req.ID, Status: domain.Done, Revision: rev,
				Submissions: []domain.Submission{{Round: 0, Revision: source + "-old", Note: &domain.Note{Purpose: "古い説明", Change: "古い説明"}},
					{Round: 1, Revision: source, Note: &domain.Note{Purpose: "理由", Change: fmt.Sprintf("変更 %d の中身", h.n)}}},
				Integrated: &domain.Integrated{Version: h.n, Revision: rev, Source: source, Round: 2}}
			if err := store.Insert(t, &run); err != nil {
				return err
			}
			i := domain.Issue{RequestID: req.ID, RunID: run.ID, Title: fmt.Sprintf("課題 %d", h.n), Status: domain.Done, Version: h.n, Revision: rev}
			if err := store.Insert(t, &i); err != nil {
				return err
			}
			run.IssueID = i.ID
			if err := store.Update(t, &run); err != nil {
				return err
			}
			v.Kind, v.IssueID = domain.VersionIssue, i.ID
		} else {
			tip, err := readMeta[domain.Tip](t, metaTip)
			if err != nil {
				return err
			}
			if err := moveTip(t, upstream, h.n, tip.Same); err != nil {
				return err
			}
		}
		all, err := store.List[domain.Issue](t)
		for _, i := range all { // choose と同じ。固定したときに、まだ枝に無い課題
			if !i.Merged {
				c.Issues = append(c.Issues, domain.CandidateItem{ID: i.ID, Title: i.Title, Revision: i.Revision, Version: i.Version, RunID: i.RunID})
			}
		}
		return errors.Join(err, store.Insert(t, &v), store.Insert(t, &c))
	})
}

func (h *harbor) commit(dir, file string) {
	check(h.T, os.WriteFile(filepath.Join(dir, file), []byte(file+"\n"), 0o644))
	h.git(dir, "add", file)
	h.git(dir, "commit", "-qm", file)
}

// absorb は、元の枝に外から加わった変更を取り込んだ版を作る。
func (h *harbor) absorb() {
	head := h.git(h.src, "rev-parse", "main")
	known := ""
	check(h.T, h.e.Store.Read(func(t *store.Tx) error {
		tip, err := readMeta[domain.Tip](t, metaTip)
		known = tip.Revision
		return err
	}))
	if head == known || h.pending() != nil { // 用意した反映は、先に照合される
		return
	}
	h.git(h.lab, "fetch", "-q", "origin", "main")
	h.git(h.lab, "merge", "-q", "--no-edit", "FETCH_HEAD")
	h.version(head)
}

func (h *harbor) pending() (l *domain.Landing) {
	check(h.T, h.e.Store.Read(func(t *store.Tx) error {
		all, err := store.List[domain.Landing](t)
		for i := range all {
			if all[i].Status == domain.LandReady {
				l = &all[i]
			}
		}
		return err
	}))
	return l
}

func (h *harbor) facts() (s domain.Settings, f domain.ReleaseFacts) {
	check(h.T, h.e.Store.Read(func(t *store.Tx) (err error) {
		if s, err = t.Settings(); err == nil {
			f, err = releaseFacts(t)
		}
		return err
	}))
	return s, f
}

// moved は、枝が動いたなら、許された前進だけかを確かめる。
func (h *harbor) moved(before string) {
	h.Helper()
	now := h.git(h.src, "rev-parse", "main")
	fail := func(f string, a ...any) { h.Helper(); h.Fatalf(f+"\n%s", append(a, strings.Join(h.log, "\n"))...) }
	for _, u := range h.users {
		if h.git(h.src, "show", "main:"+u) != u {
			fail("利用者の変更 %s が失われた", u)
		}
	}
	if h.dirty {
		if b, err := os.ReadFile(filepath.Join(h.src, "wip.txt")); err != nil || string(b) != "書きかけ" {
			fail("書きかけが変わった: %q %v", b, err)
		}
	}
	if now == before {
		return
	}
	s, f := h.facts()
	if s.Reflect == nil || s.Paused || h.dirty {
		fail("許可が無いか、停止中か、書きかけがあるのに反映した")
	}
	if h.git(h.src, "rev-list", "--parents", "--max-count=1", "main") != now+" "+before {
		fail("元の先頭に 1 つ重ねる前進ではない")
	}
	n := 0
	if _, err := fmt.Sscan(h.git(h.src, "log", "-1", "--format=%(trailers:key=Flywheel-Version,valueonly)", "main"), &n); err != nil {
		fail("版の記録がない: %v", err)
	}
	if len(h.landed) > 0 && n <= slices.Max(h.landed) {
		fail("版 %d を、%v の後で反映した", n, h.landed)
	}
	last := 1
	if len(h.landed) > 0 {
		last = slices.Max(h.landed)
	}
	// 説明に載るのは、このコミットで初めて枝に入る課題だけ。前の版や後の版の課題は混ざらない。
	var want []string
	body := h.git(h.src, "log", "-1", "--format=%B", "main")
	for _, i := range f.Issues {
		in := i.Version > last && i.Version <= n
		if in {
			want = append(want, i.RequestID+"/"+i.ID)
		}
		if strings.Contains(body, fmt.Sprintf("変更: 変更 %d の中身\n", i.Version)) != in {
			fail("%s（版 %d）の説明の有無が違う: 前は版 %d\n%s", i.ID, i.Version, last, body)
		}
	}
	if got := strings.Fields(h.git(h.src, "log", "-1", "--format=%(trailers:key=Flywheel-Issue,valueonly)", "main")); !slices.Equal(got, want) {
		fail("課題の対応 = %v、正しくは %v", got, want)
	}
	if strings.Contains(body, "古い説明") || strings.Contains(body, "本文の秘密") {
		fail("合格しなかった提出の説明か、要求の本文が載った\n%s", body)
	}
	h.landed = append(h.landed, n)
	if holds := f.Holds(n); len(holds) > 0 {
		fail("出荷できない版 %d を反映した: %+v", n, holds)
	}
	if !h.verified(n) {
		fail("版 %d を、いまの参照資料で検証しないまま反映した", n)
	}
	if h.git(h.src, "rev-parse", "main^{tree}") != h.git(h.lab, "rev-parse", f.Versions[n-1].Revision+"^{tree}") {
		fail("枝の内容が、検証した版 %d と違う", n)
	}
	if st := h.git(h.src, "status", "--porcelain"); st != "" {
		fail("作業ツリーが枝と違う: %s", st)
	}
}

// 許可・停止・利用者のコミットと書きかけ・参照資料の変更・重大な問題・途中の停止が、どの順で起きても、
// 許した間に、いまの資料で検証した適格な版だけを、1 度だけ、利用者の変更の上に重ねる。障害が無くなれば、最新の版まで届く。
func TestLandingUnderAnyOrder(t *testing.T) {
	seeds := 16
	if os.Getenv("MODEL_FULL") != "" {
		seeds = 60
	}
	counts := make(chan map[string]int, seeds)
	t.Run("seeds", func(t *testing.T) {
		for seed := range seeds {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				r, h, seen := rand.New(rand.NewSource(int64(seed))), newHarbor(t), map[string]int{}
				h.set(func(s *domain.Settings) { s.Reflect = &domain.Reflect{Repo: h.src, Branch: "main"} })
				step := func(name string) { h.log = append(h.log, name); seen[name]++ }
				land := func() {
					before := h.git(h.src, "rev-parse", "main")
					_, _ = h.e.land(t.Context()) // 保留の理由は記録に残る
					h.moved(before)
				}
				for range 32 {
					switch k := r.Intn(21); {
					case k < 3:
						step("版")
						h.commit(h.lab, fmt.Sprintf("v%d.txt", h.n+1))
						h.version("")
					case k == 3 && !h.dirty:
						step("利用者のコミット")
						u := fmt.Sprintf("u%d.txt", len(h.users))
						h.commit(h.src, u)
						h.users = append(h.users, u)
					case k == 4 || k == 5:
						step("取り込み")
						h.absorb()
					case k == 6:
						step("書きかけ")
						if h.dirty = !h.dirty; h.dirty {
							check(t, os.WriteFile(filepath.Join(h.src, "wip.txt"), []byte("書きかけ"), 0o644))
						} else {
							check(t, os.Remove(filepath.Join(h.src, "wip.txt")))
						}
					case k == 7:
						step("許可の変更")
						h.set(func(s *domain.Settings) {
							if s.Reflect == nil {
								s.Reflect = &domain.Reflect{Repo: h.src, Branch: "main"}
							} else {
								s.Reflect = nil
							}
						})
					case k == 8:
						step("停止か再開")
						h.set(func(s *domain.Settings) { s.Paused = !s.Paused })
					case k == 9:
						step("重大な問題")
						h.flaws++
						h.write(func(t *store.Tx) error {
							return store.Insert(t, &domain.Flaw{RunID: fmt.Sprintf("E-%d", h.flaws), Finding: domain.Finding{ID: "F1"}, Grave: true, Status: domain.FlawOpen, Since: 1 + r.Intn(h.n)})
						})
					case k == 10:
						step("問題の不問")
						h.calm()
					case k == 18 || k == 19:
						step("資料の変更")
						h.rule(fmt.Sprint(1 + r.Intn(3)))
					case k == 20:
						step("検証のやり直し")
						h.verify()
					case k < 14 && h.pending() != nil: // 枝を進めた直後、記録する前に落ちる
						l := h.pending()
						s, f := h.facts()
						if l == nil || s.Reflect == nil || s.Paused || len(f.Holds(l.Version)) > 0 || !h.verified(l.Version) {
							continue
						}
						before := h.git(h.src, "rev-parse", "main")
						if h.e.Git.Land(t.Context(), mirror, gitx.Target{Source: l.Repo, Branch: l.Branch}, l.Expect, l.Commit) == nil {
							step("記録の前に停止")
						}
						h.moved(before)
					default:
						step("反映")
						land()
					}
				}
				// 障害を片付ける。
				if h.dirty {
					h.dirty = false
					check(t, os.Remove(filepath.Join(h.src, "wip.txt")))
				}
				h.calm()
				h.set(func(s *domain.Settings) { s.Paused, s.Reflect = false, &domain.Reflect{Repo: h.src, Branch: "main"} })
				for range 6 {
					h.verify()
					land()
					h.absorb()
				}
				if h.git(h.src, "rev-parse", "main^{tree}") != h.git(h.lab, "rev-parse", "HEAD^{tree}") {
					t.Errorf("最新の版 %d まで届いていない: %v\n%s", h.n, h.landed, strings.Join(h.log, "\n"))
				}
				_, f := h.facts()
				for _, i := range f.Issues {
					if !i.Merged {
						t.Errorf("%s が反映済みになっていない\n%s", i.Title, strings.Join(h.log, "\n"))
					}
				}
				seen["反映した版"] = len(h.landed)
				counts <- seen
			})
		}
	})
	close(counts)
	sum := map[string]int{}
	for c := range counts {
		for k, n := range c {
			sum[k] += n
		}
	}
	if sum["反映した版"] < seeds || sum["利用者のコミット"] == 0 || sum["記録の前に停止"] == 0 || sum["資料の変更"] == 0 {
		t.Errorf("確かめた場面が少ない: %v", sum)
	}
	t.Log(sum)
}

func (h *harbor) calm() {
	h.write(func(t *store.Tx) error {
		all, err := store.List[domain.Flaw](t)
		for _, f := range all {
			f.Status = domain.FlawDismissed
			err = errors.Join(err, store.Update(t, &f))
		}
		return err
	})
}

// 反映を用意した後に参照資料が変われば、枝を進めずにやめる。読めないだけなら、用意したまま待つ。
func TestLandingRechecksReferences(t *testing.T) {
	h := newHarbor(t)
	h.set(func(s *domain.Settings) { s.Reflect = &domain.Reflect{Repo: h.src, Branch: "main"} })
	h.commit(h.lab, "v2.txt")
	h.version("")
	before := h.git(h.src, "rev-parse", "main")
	land := func() {
		_, err := h.e.land(t.Context())
		check(t, err)
	}
	stays := func(what string) {
		if h.git(h.src, "rev-parse", "main") != before {
			t.Fatalf("%s のに反映した", what)
		}
	}
	land()
	check(t, os.Rename(h.refs, h.refs+".away"))
	land()
	if l := h.pending(); l == nil || !strings.Contains(l.Reason, "参照資料を読めない") {
		t.Fatalf("読めない間 = %+v", l)
	}
	stays("資料を読めない")
	check(t, os.Rename(h.refs+".away", h.refs))
	h.rule("2")
	land()
	if h.pending() != nil {
		t.Error("前の資料での合格のまま、反映を用意している")
	}
	land()
	stays("資料が変わった")
	h.verify()
	land()
	land()
	h.moved(before)
	if len(h.landed) != 1 {
		t.Error("いまの資料で合格した版を反映していない")
	}
}

// 実物の choose で固定した候補から、説明の無い記録、やり直した課題、用意した後の再開を通しても、検証した提出の説明だけを同じ内容で載せる。
func TestLandingMessageFollowsTheFrozenCandidate(t *testing.T) {
	h := newHarbor(t)
	h.set(func(s *domain.Settings) { s.Reflect = &domain.Reflect{Repo: h.src, Branch: "main"} })
	h.commit(h.lab, "v2.txt")
	h.version("")
	h.commit(h.lab, "v3.txt")
	h.version("")
	var plain domain.Issue
	h.write(func(t *store.Tx) error { // 説明を残していなかった頃の記録
		all, err := store.List[domain.Issue](t)
		plain = all[len(all)-1]
		run, e := store.Get[domain.Run](t, plain.RunID)
		run.Submissions[1].Note = nil
		cs, e2 := store.List[domain.Candidate](t)
		for _, c := range cs { // 手で作った候補は使わない
			c.Status = "failed"
			e2 = errors.Join(e2, store.Update(t, &c))
		}
		return errors.Join(err, e, e2, store.Update(t, run))
	})
	r, err := h.e.choose(t.Context(), true, true)
	check(t, err)
	h.write(func(t *store.Tx) error {
		c, err := store.Get[domain.Candidate](t, r.ID)
		if err != nil {
			return err
		}
		c.Status = "passed"
		run, err := store.Get[domain.Run](t, c.RunID)
		run.Status = domain.Done
		ev := domain.Evidence{RunID: run.ID, Kind: domain.EvidenceFull, Revision: c.Revision, Verdict: domain.Pass, Exits: []int{0}, Detail: "出力の秘密"}
		// 候補を固定した後に、先頭の課題をやり直し始めた。
		i, e := store.Get[domain.Issue](t, c.Issues[0].ID)
		again := domain.Run{Kind: domain.KindDevelop, IssueID: i.ID, RequestID: i.RequestID, Status: domain.Running, Submissions: []domain.Submission{{Revision: i.Revision, Note: &domain.Note{Change: "後の実行の説明"}}}}
		e = errors.Join(e, store.Insert(t, &again))
		i.RunID, i.Title = again.ID, "変えた題名"
		return errors.Join(err, e, store.Update(t, c), store.Update(t, run), store.Insert(t, &ev), store.Update(t, i))
	})
	_, err = h.e.land(t.Context())
	check(t, err)
	ready := h.pending()
	if ready == nil {
		t.Fatal("反映を用意していない")
	}
	h.write(func(t *store.Tx) error { // 用意した後に記録が変わっても、用意したコミットを使う
		run, err := store.Get[domain.Run](t, plain.RunID)
		run.Submissions[1].Note = &domain.Note{Change: "後から書いた説明"}
		return errors.Join(err, store.Update(t, run))
	})
	_, err = h.e.land(t.Context())
	check(t, err)
	if got := h.git(h.src, "rev-parse", "main"); got != ready.Commit {
		t.Fatalf("用意したコミットと違う: %s", got)
	}
	body := h.git(h.src, "log", "-1", "--format=%B", "main")
	want := fmt.Sprintf(`課題 3ほか 1 件

課題 I-1: 課題 2（要求 R-1「要求 2」）
目的: 理由
変更: 変更 2 の中身

課題 I-2: 課題 3（要求 R-2「要求 3」）
説明: 載せられる記録がありません

出荷の検証: 固定した版 3 で、設定した回帰テストに合格

Flywheel-Version: 3
Flywheel-Revision: %s
Flywheel-Release: %s
Flywheel-Issue: R-1/I-1
Flywheel-Issue: R-2/I-2`, ready.Revision, ready.CandidateID)
	if body != want {
		t.Errorf("説明 =\n%s\n\n正しくは\n%s", body, want)
	}
	if h.git(h.src, "rev-list", "--count", "main") != "2" {
		t.Error("途中の提出が履歴に入った")
	}
}
