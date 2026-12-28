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
			i := domain.Issue{Title: fmt.Sprintf("課題 %d", h.n), Status: domain.Done, Version: h.n}
			if err := store.Insert(t, &i); err != nil {
				return err
			}
			v.Kind, v.IssueID = domain.VersionIssue, i.ID
			c.Issues = []domain.CandidateItem{{ID: i.ID, Title: i.Title, Version: h.n}}
		} else {
			tip, err := readMeta[domain.Tip](t, metaTip)
			if err != nil {
				return err
			}
			if err := moveTip(t, upstream, h.n, tip.Same); err != nil {
				return err
			}
		}
		return errors.Join(store.Insert(t, &v), store.Insert(t, &c))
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
