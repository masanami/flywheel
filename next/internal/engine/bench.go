package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// ベンチマーク。固定した題材を、開発方法の版ごとに、通常の開発と同じ工程で解き直す。
// 試行は課題も要求も持たず、人に尋ねる代わりに理由を残して終わる。成果は元のリポジトリにも出荷候補にも渡さない。

const stageGrade = "grade" // 共通の評価

func (v *view) trial() bool { return v.run.Kind == domain.KindTrial }

// ---- 作成 ----

// BenchOrder は、利用者が選んだ題材と比べ方。
type BenchOrder struct {
	IssueID    string        `json:"issueId"`
	Versions   []string      `json:"versions"`
	Each       int           `json:"each"`
	Grader     *domain.Agent `json:"grader"` // 空なら自動で選ぶ
	TokenLimit int64         `json:"tokenLimit"`
	Guidance   bool          `json:"guidance"` // 元の課題の途中で利用者が答えたことと、認めた保護対象も渡す
}

// again は、同じ鍵で受けた操作の結果を返す。まだ受けていなければ done は false。
func again(t *store.Tx, key, record string) (out work.Result, done bool, err error) {
	if key == "" {
		return out, false, nil
	}
	req, res, err := t.Command(key)
	if err != nil || res == "" {
		return out, false, err
	}
	if req != record {
		return out, false, &work.Error{Status: 409, Msg: "同じ鍵で別の操作を受けました"}
	}
	err = json.Unmarshal([]byte(res), &out)
	out.Already = true
	return out, true, err
}

func remember(t *store.Tx, key, record string, out work.Result) error {
	if key == "" {
		return nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return t.SetCommand(key, record, string(b))
}

func refused(f string, a ...any) error { return &work.Error{Status: 400, Msg: fmt.Sprintf(f, a...)} }

// methods は、いま読める開発方法。
func (e *Engine) methods() ([]domain.Method, error) {
	names, err := method.Names(e.path("methods"))
	if err != nil {
		return nil, err
	}
	var out []domain.Method
	for _, n := range names {
		if m, err := method.Load(e.path("methods"), n); err == nil { // 壊れた設定は、設定の画面が知らせる
			out = append(out, *m)
		}
	}
	return out, nil
}

// CreateBench は、題材と方法の版を固定してベンチマークを作る。作るだけで、開始するまで何も動かさない。
func (e *Engine) CreateBench(ctx context.Context, key string, o BenchOrder) (work.Result, error) {
	raw, err := json.Marshal([]any{"bench", o})
	if err != nil {
		return work.Result{}, err
	}
	now, err := e.methods()
	if err != nil {
		return work.Result{}, err
	}
	var out work.Result
	var done bool
	b := domain.Bench{Status: domain.BenchReady, Each: o.Each, TokenLimit: o.TokenLimit, Methods: []domain.BenchMethod{}, Notes: []string{}}
	var ms []domain.Method
	err = e.Store.Read(func(t *store.Tx) error {
		if out, done, err = again(t, key, string(raw)); done || err != nil {
			return err
		}
		if err := subject(t, o, &b); err != nil {
			return err
		}
		for _, v := range o.Versions {
			m, err := store.Get[domain.Method](t, v)
			if errors.Is(err, store.ErrNotFound) {
				i := slices.IndexFunc(now, func(m domain.Method) bool { return m.Version == v })
				if i < 0 {
					return &work.Error{Status: 409, Msg: "開発方法の版 " + v + " がありません。設定が変わったときは、選び直してください"}
				}
				m = &now[i]
			} else if err != nil {
				return err
			}
			ms = append(ms, *m)
			b.Methods = append(b.Methods, domain.BenchMethod{Version: m.Version, Name: m.Name, Title: m.Title, Develop: m.Develop, Review: m.Review})
		}
		return nil
	})
	if err != nil || done {
		return out, err
	}
	clash := false
	if b.Grader, clash = domain.PickGrader(ms); o.Grader != nil {
		b.Grader = *o.Grader
		clash = slices.ContainsFunc(ms, func(m domain.Method) bool { return domain.SameModel(m.Develop.Model, b.Grader.Model) })
	}
	if err := domain.CheckBench(b); err != nil {
		return out, refused("%s", err)
	}
	if err := e.usable(ms, b.Grader); err != nil {
		return out, err
	}
	for _, dir := range append(refPaths(e.refDirs(b.Subject.Refs)), e.subjectSuites(b.Subject)...) {
		if _, err := os.Stat(dir); err != nil {
			return out, &work.Error{Status: 409, Msg: "題材の参照資料か受入テストの写しが残っていないため、同じ条件にできません: " + filepath.Base(dir)}
		}
	}
	b.Open = e.openReads(ctx, b.Grader, ms)
	b.Notes = benchNotes(b, ms, clash)
	err = e.pinBench(ctx, key, string(raw), b, ms, &out)
	return out, err
}

// subject は、元の課題から題材を写す。写した後に元の課題や設定が変わっても、ベンチマークには効かない。
func subject(t *store.Tx, o BenchOrder, b *domain.Bench) error {
	i, err := store.Get[domain.Issue](t, o.IssueID)
	if err != nil {
		return err
	}
	q, err := store.Get[domain.Request](t, i.RequestID)
	if err != nil {
		return err
	}
	s, err := t.Settings()
	if err != nil {
		return err
	}
	var r *domain.Run
	var evidence []domain.Evidence
	if i.RunID != "" {
		if r, err = store.Get[domain.Run](t, i.RunID); err != nil {
			return err
		}
		if evidence, err = store.Under[domain.Evidence](t, r.ID); err != nil {
			return err
		}
	}
	if why := domain.SubjectProblem(*i, r, evidence); why != "" {
		return &work.Error{Status: 409, Msg: "この課題は題材にできません: " + why}
	}
	b.Title = i.Title
	b.Subject = domain.Subject{RequestID: q.ID, IssueID: i.ID, RunID: r.ID, RequestTitle: q.Title, RequestBody: q.Body, Title: i.Title, Body: i.Body, Acceptance: i.Acceptance, Size: i.Size,
		Protected: []string{}, Base: r.Base, Refs: r.Refs, Suite: *r.Suite, CheckNetwork: s.CheckNetwork}
	if b.Subject.Refs == nil {
		b.Subject.Refs = []domain.Ref{}
	}
	b.Subject.Suite.Round = 0
	if d := q.Delegation; d != nil {
		b.Subject.Exclusions, b.Subject.Protected = d.Exclusions, append(b.Subject.Protected, d.Protected...)
	}
	if o.Guidance {
		b.Subject.Guidance, b.Subject.Allowed = r.Guidance, r.AllowedNow()
	}
	if pick := domain.Find(evidence, *r, domain.EvidencePick); pick != nil && len(pick.Probes) > 0 && len(unmade(*r, *pick)) == 0 {
		b.Subject.Pick, b.Subject.Kit = pick, r.Kit
	}
	return nil
}

// usable は、比べる版と評価の担当のハーネスを、いま起動できるか。
func (e *Engine) usable(ms []domain.Method, grader domain.Agent) error {
	agents := []domain.Agent{grader}
	for _, m := range ms {
		if err := domain.CheckMethod(m); err != nil {
			return refused("%s", err)
		}
		agents = append(agents, m.Develop, m.Review, m.Advise)
	}
	for _, a := range agents {
		cfg, ok := e.Harness[a.Harness]
		h := harness.New(a.Harness)
		if !ok || h == nil {
			return refused("ハーネス %s はこの環境で使えません", a.Harness)
		}
		if err := h.Available(cfg); err != nil {
			return refused("%s", err)
		}
	}
	return nil
}

// openReads は、比べる版と評価の担当のハーネスのうち、見せない場所の読み取りを制限できないもの。
func (e *Engine) openReads(ctx context.Context, grader domain.Agent, ms []domain.Method) (out []domain.OpenRead) {
	agents := []domain.Agent{grader}
	for _, m := range ms {
		agents = append(agents, m.Develop, m.Review, m.Advise)
	}
	var seen []string
	for _, a := range agents {
		if slices.Contains(seen, a.Harness) {
			continue
		}
		seen = append(seen, a.Harness)
		if err := harness.HideReads(ctx, a.Harness, e.Harness[a.Harness], e.Dir, nil); err != nil {
			out = append(out, domain.OpenRead{Harness: a.Harness, Why: err.Error()})
		}
	}
	return out
}

// exposure は、試行の担当を動かす直前に、見せない場所を塞げるかを確かめる。
// 塞げず、利用者が受け入れていなければ、待つ理由 why を返す。受け入れていれば、制限なしで動かす（open）。
func (e *Engine) exposure(ctx context.Context, v *view, role, name string) (why string, open bool, err error) {
	id := v.bench.ID + " " + name
	e.hideMu.Lock()
	last, known := e.hideFailed[id]
	e.hideMu.Unlock()
	fail := last.err
	if !known || time.Since(last.at) > time.Minute { // 塞げない間、確認のたびに試さない
		fail = harness.HideReads(ctx, name, e.Harness[name], e.Dir, e.hidden(v, role))
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		e.hideMu.Lock()
		if delete(e.hideFailed, id); fail != nil {
			if e.hideFailed == nil {
				e.hideFailed = map[string]hideFailure{}
			}
			e.hideFailed[id] = hideFailure{time.Now(), fail}
		}
		e.hideMu.Unlock()
	}
	if fail == nil {
		return "", false, nil
	}
	err = e.Store.Write(func(t *store.Tx) error {
		b, err := store.Get[domain.Bench](t, v.bench.ID)
		if err != nil {
			return err
		}
		if open = slices.Contains(b.Accepted, name); open || slices.ContainsFunc(b.Open, func(o domain.OpenRead) bool { return o.Harness == name }) {
			return nil
		}
		b.Open = append(b.Open, domain.OpenRead{Harness: name, Why: fail.Error()}) // 作った後に塞げなくなった
		return store.Update(t, b)
	})
	if err != nil || open {
		return "", open, err
	}
	return fmt.Sprintf("%s が見せない場所を読むのを制限できないため、保留しています（%s）。制限できるようになるか、改善の画面で受け入れると続きます", name, fail), false, nil
}

type hideFailure struct {
	at  time.Time
	err error
}

// benchNotes は、結果を読むときに知っておく必要のある、比べ方の限界。開始の前に示す。
func benchNotes(b domain.Bench, ms []domain.Method, clash bool) []string {
	out := []string{"受入テストは元の課題で固定したものを使うため、受入テストの作り方の違いは比べられません。"}
	if clash {
		out = append(out, "共通の評価の担当が、比べる版のどれかの開発と同じモデルです。その版に甘くなることがあります。")
	}
	mock := b.Grader.Harness == "demo"
	for _, m := range ms {
		mock = mock || m.Develop.Harness == "demo" || m.Review.Harness == "demo" || m.Advise.Harness == "demo"
	}
	if !canConfine() && !mock {
		out = append(out, "この環境では、検査が読み書きする場所を制限できません。")
	}
	if mock {
		out = append(out, "試験用の代役による模擬の結果です。実際のモデルの能力や使用量は分かりません。")
	}
	return out
}

func (e *Engine) pinBench(ctx context.Context, key, record string, b domain.Bench, ms []domain.Method, out *work.Result) error {
	err := e.Store.Write(func(t *store.Tx) error {
		prev, done, err := again(t, key, record)
		if done || err != nil {
			*out = prev
			return err
		}
		b.CreatedAt = t.Now()
		for _, m := range ms {
			if err := recordMethod(t, m); err != nil {
				return err
			}
		}
		if err := store.Insert(t, &b); err != nil {
			return err
		}
		*out = work.Result{OK: true, ID: b.ID}
		return errors.Join(remember(t, key, record, *out), t.Emit(domain.Event{Kind: "bench.created", Actor: "user", Text: b.Title}))
	})
	if err != nil {
		return err
	}
	return e.Git.Pin(ctx, mirror, b.Subject.Base, "bench/"+out.ID)
}

// ---- 進行 ----

// advance は、ベンチマークの次の試行を 1 つ始める。試行は保存先の全体で一度に 1 つだけ動かす。
func (e *Engine) advance(id string) error {
	limit, err := e.Machine.Limit("ai")
	if err != nil {
		return err
	}
	return e.Store.Write(func(t *store.Tx) error {
		b, err := store.Get[domain.Bench](t, id)
		if err != nil || b.Status != domain.BenchRunning {
			return err
		}
		runs, err := store.List[domain.Run](t)
		if err != nil {
			return err
		}
		note := func(why string) error {
			if b.Wait == why {
				return nil
			}
			b.Wait = why
			return store.Update(t, b)
		}
		if i := slices.IndexFunc(runs, func(r domain.Run) bool { return r.Kind == domain.KindTrial && r.Active() }); i >= 0 {
			if runs[i].BenchID == id {
				return note("")
			}
			return note("別のベンチマークの試行が終わるのを待っています")
		}
		slot, ok := domain.NextTrial(*b, runs)
		if !ok {
			b.Status, b.Wait, b.EndedAt = domain.BenchDone, "", t.Now()
			return errors.Join(store.Update(t, b), t.Emit(domain.Event{Kind: "bench.done", Text: b.Title}))
		}
		s, err := t.Settings()
		if err != nil {
			return err
		}
		if s.Paused {
			return note("自律実行を停止中です。再開すると続きます")
		}
		if why, err := trialWait(t, "ai", limit); err != nil {
			return err
		} else if why != "" {
			return note(why)
		}
		b.Wait = ""
		return errors.Join(store.Update(t, b), startTrial(t, *b, slot))
	})
}

func startTrial(t *store.Tx, b domain.Bench, slot domain.Slot) error {
	s, m := b.Subject, b.Methods[slices.IndexFunc(b.Methods, func(m domain.BenchMethod) bool { return m.Version == slot.Version })]
	suite := s.Suite
	r := domain.Run{ID: domain.TrialID(b.ID, slot.N), Kind: domain.KindTrial, BenchID: b.ID, Status: domain.Running, Stage: stageWork, Method: m.Name, MethodVersion: m.Version,
		MethodReason: "ベンチマーク " + b.ID + " で選んだ版", Delegation: 1, Base: s.Base, Refs: s.Refs, Suite: &suite, Guidance: s.Guidance, Allowed: s.Allowed, AllowedIn: 1,
		Submissions: []domain.Submission{}, Choices: []domain.Choice{}, Unconfirmed: []string{}, StartedAt: t.Now()}
	if s.Pick != nil {
		pick := *s.Pick
		pick.ID, pick.RunID, pick.AttemptID, pick.Delegation, pick.At = "", r.ID, "", 1, t.Now()
		if err := store.Insert(t, &pick); err != nil {
			return err
		}
		if s.Kit != nil {
			kit := *s.Kit
			kit.About, r.Kit = pick.ID, &kit
		}
	}
	return store.Insert(t, &r)
}

// trialWait は、通常業務を先に進めるために、枠 slot を使う試行の処理を待たせる理由。
func trialWait(t *store.Tx, slot string, limit int) (string, error) {
	f := domain.TrialFacts{Slot: slot, Limit: limit}
	issues, err := store.List[domain.Issue](t)
	if err != nil {
		return "", err
	}
	for _, i := range issues {
		if i.Status != domain.Todo {
			continue
		}
		s, err := startFacts(t, i.ID)
		if err != nil {
			return "", err
		}
		f.Issues = append(f.Issues, *s)
	}
	if f.Runs, err = store.List[domain.Run](t); err != nil {
		return "", err
	}
	f.Runs = slices.DeleteFunc(f.Runs, func(r domain.Run) bool { return r.Kind == domain.KindTrial || r.Kind == domain.KindConsult }) // 相談は別の枠を使う
	return domain.TrialWait(f), nil
}

// readTrial は、試行の周りの事実を、元の課題ではなく、固定した題材から作る。
func (v *view) readTrial(t *store.Tx) error {
	b, err := store.Get[domain.Bench](t, v.run.BenchID)
	if err != nil {
		return err
	}
	s := b.Subject
	v.bench = *b
	v.revoked = s.CheckNetwork && !v.settings.CheckNetwork
	v.settings.CheckNetwork = s.CheckNetwork
	v.req = domain.Request{Title: s.RequestTitle, Body: s.RequestBody, Status: domain.Adopted,
		Delegation: &domain.Delegation{Version: 1, Scope: domain.ScopeIssue, Exclusions: s.Exclusions, Protected: s.Protected, TokenLimit: b.TokenLimit}}
	v.issue = domain.Issue{Title: s.Title, Body: s.Body, Acceptance: s.Acceptance, Status: domain.Running, RunID: v.run.ID, Size: s.Size, Points: domain.Points(s.Size), SizeBy: "user", Base: s.Base}
	m, err := store.Get[domain.Method](t, v.run.MethodVersion)
	if err != nil {
		return err
	}
	v.method = *m
	if v.method.Verify = ""; s.Pick != nil { // 追加検証も題材の一部。方法によって足したり省いたりしない
		v.method.Verify = domain.VerifyBySV
	}
	runs, err := store.Under[domain.Run](t, b.ID)
	if err != nil {
		return err
	}
	for _, x := range runs {
		as, err := store.Under[domain.Attempt](t, x.ID)
		if err != nil {
			return err
		}
		v.spent = append(v.spent, as...)
	}
	return nil
}

// trialLaunch は、試行の処理を始めてよいか。
func (v *view) trialLaunch() (string, bool) {
	if v.bench.Status != domain.BenchRunning {
		return "ベンチマークは終わっています", false
	}
	if v.revoked {
		return "題材は、検査に外部への通信を許した条件で固定しています。設定で許可すると続きます", false
	}
	why, limit := domain.MayLaunch(domain.LaunchFacts{Settings: v.settings, Request: v.req, Issue: v.issue, Run: v.run, Attempts: v.spent})
	return strings.Replace(why, "この仕事", "このベンチマーク", 1), limit
}

// limitBench は、上限に達したか守れるか分からないベンチマークを止める。
func (e *Engine) limitBench(v *view, why string) error {
	return e.Store.Write(func(t *store.Tx) error {
		b, err := store.Get[domain.Bench](t, v.bench.ID)
		if err != nil || b.Status != domain.BenchRunning {
			return err
		}
		return work.StopBench(t, *b, "flywheel", why)
	})
}

// halt は、試行を理由とともに終わらせる。通常の仕事なら利用者に尋ねるところでも尋ねない。
func (e *Engine) halt(v *view, kind, title, detail string) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) { return true, haltTrial(t, v, kind, title, detail) })
}

func haltTrial(t *store.Tx, v *view, kind, title, detail string) error {
	r := &v.run
	r.SetWaits(nil)
	r.Status, r.Halt, r.Reason, r.EndedAt = domain.Failed, kind, strings.TrimSpace(title+"\n"+clip(strings.TrimSpace(detail), 4000)), t.Now()
	return t.Emit(domain.Event{Kind: "trial.ended", RunID: r.ID, Text: title})
}

// haltAt は、担当が進めなくなったときの理由の種類。
func haltAt(role string) string {
	return cmp.Or(map[string]string{domain.RoleReview: domain.HaltReview, domain.RoleDevelop: domain.HaltBlocked, domain.RoleAccept: domain.HaltSuite, domain.RoleJudge: domain.HaltFinding}[role], domain.HaltStuck)
}

// ---- 隔離 ----

// work は実行の作業場所。試行は別の場所にまとめ、通常の仕事の作業場所を丸ごと見せずに済むようにする。
func (e *Engine) work(runID string, p ...string) string {
	root := "work"
	if domain.IsTrial(runID) {
		root = "bench"
	}
	return e.path(append([]string{root, runID}, p...)...)
}

// cache は書き込めるキャッシュ。試行では空から始め、ほかの仕事や試行の内容を引き継がない。
func (e *Engine) cache(runID, name string) string {
	if domain.IsTrial(runID) {
		return e.work(runID, "cache", name)
	}
	return e.path("cache", name)
}

// unseen は、試行に見せない場所。元の課題の完成版、ほかの試行の成果、ほかの版の資料が残る。
// suites は、この担当が読んでよい検証の写し。
func (e *Engine) unseen(runID string, refs []domain.Ref, suites []string) []string {
	out := []string{e.path("work"), e.path("cache"), e.path("knowledge"), e.path("methods")}
	out = append(out, around(e.Repo.Source, e.Dir)...)
	if e.Git != nil {
		out = append(out, e.Git.BareDir(mirror)) // 一覧を読めなくても、控えは必ず塞ぐ
		entries, _ := os.ReadDir(e.Git.Root)
		for _, d := range entries {
			if p := filepath.Join(e.Git.Root, d.Name()); strings.HasSuffix(p, ".git") && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	others := func(keep []string, p ...string) {
		if len(keep) == 0 {
			out = append(out, e.path(p...))
			return
		}
		entries, _ := os.ReadDir(e.path(p...))
		for _, d := range entries {
			if !slices.Contains(keep, d.Name()) {
				out = append(out, e.path(append(slices.Clone(p), d.Name())...))
			}
		}
	}
	others([]string{runID}, "bench")
	var hashes, names []string
	for _, s := range suites {
		hashes = append(hashes, filepath.Base(s))
	}
	others(hashes, "suites")
	for _, r := range refs {
		names = append(names, r.Name)
		out = append(out, around(r.Source, e.Dir)...) // 固定した後の、いまの内容
		others([]string{r.Version}, "refs", r.Name)
	}
	others(names, "refs")
	return out
}

// around は、dir を見せないための場所。保存先 keep が dir の中にあるときは、試行の作業場所まで塞がないように、
// keep へ至る道だけを残して、ほかの全部を挙げる。
func around(dir, keep string) []string {
	if real, err := filepath.EvalSymlinks(keep); err == nil {
		keep = real
	}
	from := dir
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		from = real
	}
	rel, err := filepath.Rel(from, keep)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return []string{dir}
	}
	var out []string
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." {
			break
		}
		entries, _ := os.ReadDir(from)
		for _, d := range entries {
			if d.Name() != part {
				out = append(out, filepath.Join(from, d.Name()))
			}
		}
		from = filepath.Join(from, part)
	}
	return out
}

// subjectSuites は、題材の受入テストと追加検証の写し。
func (e *Engine) subjectSuites(s domain.Subject) []string {
	out := []string{e.suiteDir(s.Suite.Hash)}
	if s.Kit != nil {
		for _, h := range append([]string{s.Kit.Hash}, probeSuites(*s.Kit)...) {
			if d := e.suiteDir(h); !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

func probeSuites(k domain.Kit) (out []string) {
	for _, x := range k.Items {
		if x.Suite != "" {
			out = append(out, x.Suite)
		}
	}
	return out
}

// hidden は、試行の担当 role に見せない場所。開発担当には、受入テストの写しも見せない。通常の実行では無い。
func (e *Engine) hidden(v *view, role string) []string {
	if !v.trial() {
		return nil
	}
	var suites []string
	if role != domain.RoleDevelop {
		suites = e.subjectSuites(v.bench.Subject)
	}
	return e.unseen(v.run.ID, v.run.Refs, suites)
}

// leaked は、読み取りを制限せずに動かした出力に、見せない場所の名前が残っていれば返す。残らない読み方もあるので、保証にはならない。
func leaked(req harness.Request) (string, error) {
	if !req.Exposed {
		return "", nil
	}
	for _, p := range req.Hidden {
		if found, err := contains(filepath.Join(req.Dir, "0.out"), p); err != nil || found {
			return p, err
		}
	}
	return "", nil
}

// ---- 共通の評価 ----

// grade は、方法の工程を終えた提出版を、どの試行でも同じ担当と基準で評価し、試行を終える。
func (e *Engine) grade(ctx context.Context, v *view) error {
	if domain.Find(v.evidence, v.run, domain.EvidenceGrade) == nil {
		if v.run.Stage != stageGrade {
			return e.state(v.run.ID, domain.Running, stageGrade)
		}
		_, err := e.ensure(ctx, v, e.gradeJob(v))
		return err
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if missing := domain.Missing(v.facts()); len(missing) > 0 {
			return true, haltTrial(t, v, domain.HaltStuck, "方法の工程の結果が揃っていません", "足りないもの: "+strings.Join(missing, "、"))
		}
		ev := domain.Find(v.evidence, *r, domain.EvidenceGrade)
		switch ev.Verdict {
		case domain.Unknown:
			return true, haltTrial(t, v, domain.HaltGrade, "共通の評価で、成否を決められませんでした", ev.Summary)
		case domain.Fail:
			return true, haltTrial(t, v, domain.HaltHarm, "方法の工程は終えましたが、共通の評価で、起きると確かめた害があります", ev.Summary+reports(domain.Harmful(*ev)))
		}
		developer, reviewer, err := v.unconfirmed()
		if err != nil {
			return false, err
		}
		r.SetWaits(nil)
		r.Unconfirmed = clean(slices.Concat(developer, reviewer, v.unproven()))
		r.Status, r.Stage, r.EndedAt = domain.Done, domain.Done, t.Now()
		return true, t.Emit(domain.Event{Kind: "trial.ended", RunID: r.ID, Text: "ベンチマークの試行が、受入テストと共通の評価を終えました"})
	})
}

func (e *Engine) gradeJob(v *view) job {
	r, agent := v.run, v.bench.Grader
	dir := e.work(r.ID, "grade")
	return job{role: domain.RoleGrade, revision: r.Revision, slot: "ai", agent: &agent,
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, r.Revision, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			blind := *v // 方法のレビューの結果に引きずられないよう、渡さない
			blind.evidence, blind.method.Judge = nil, ""
			m, err := e.reviewMaterial(&blind, dir+"-diff")
			if err != nil {
				return aiCall{}, err
			}
			refs := e.refDirs(r.Refs)
			return aiCall{prompt: gradePrompt(v, m.diffs, e.suiteDir, refs), workDir: dir, readDirs: append(slices.Concat(refPaths(refs), e.suiteDirs(v)), dir+"-diff"), access: "read",
				task: map[string]any{"role": domain.RoleGrade, "title": v.issue.Title, "body": v.issue.Body}}, nil
		}}
}

// gradeEvidence は、評価の報告を証拠にする。成否は、報告の verdict ではなく、起きると確かめた害の有無で決める。
func gradeEvidence(v *view, a domain.Attempt) *domain.Evidence {
	var out reviewOut
	ev := &domain.Evidence{RunID: v.run.ID, AttemptID: a.ID, Kind: domain.EvidenceGrade, Revision: a.Revision, RefsKey: domain.RefsKey(v.run.Refs), Delegation: a.Delegation,
		Model: a.ModelActual, SessionID: a.SessionID, Verdict: domain.Unknown, Summary: "結果を読めませんでした"}
	if json.Unmarshal(a.Output, &out) != nil {
		return ev
	}
	ev.Summary, ev.Findings = out.Summary, domain.Number(nil, out.Findings)
	switch {
	case len(domain.Harmful(*ev)) > 0:
		ev.Verdict = domain.Fail
	case out.Verdict != domain.Unknown:
		ev.Verdict = domain.Pass
	}
	return ev
}

const gradeTask = `固定した課題に対する提出版を、受入条件に照らして評価してください。どの進め方で作られたかは知らされません。推測せず、提出版だけを見てください。

- 受入条件を 1 つずつ、コードと、Flywheel が実行した検証の結果で確かめます。受入テストの合格だけで、すべての条件を満たしたことにしないでください。
- 見つけた問題は、発生条件、利用者への影響、根拠を添えて findings に書いてください。好みの違いは書かないでください。
- touches には、この提出版で起きると確かめた害だけを入れてください。ここに入れたものがあれば不合格として数えます。可能性だけなら basis に書き、touches は空にします。
- 調べきれなければ verdict を unknown にしてください。`

func gradePrompt(v *view, diffs []diffText, suites func(string) string, refs []place) string {
	s := &sheet{}
	s.WriteString("あなたは、独立した評価の担当です。読むだけで、ファイルは変えられません。")
	s.add("今回すること", gradeTask)
	brief(s, v)
	s.add("任せた範囲", boundary(v))
	s.add("調べる版", fmt.Sprintf("提出版 %s（いまの作業ディレクトリ）。開始版は %s です。", v.run.Revision, v.run.Base))
	s.add("Flywheel が実行した受入テスト", testRecord(v, suites(v.run.Suite.Hash)))
	s.add("追加検証（必須の受入テストとは別のもの）", probeRecord(v, suites))
	s.add("参照資料", references(refs))
	addDiffs(s, diffs)
	return s.String()
}
