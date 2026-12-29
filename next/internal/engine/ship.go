package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 出荷の検証と、許可された枝への反映。
// 検証は、枠が空いたときに適格な最新の版を 1 つ選んで固定する。検証の間に進んだ版の結果には使わない。

// ship は、合格した版の反映を先に進め、反映するものが無ければ次の版を選んで検証を始める。
func (e *Engine) ship(ctx context.Context) error {
	if busy, err := e.land(ctx); err != nil || busy {
		return err
	}
	if err := e.relieve(); err != nil {
		return err
	}
	_, err := e.choose(ctx, false, false)
	return err
}

// choose は、出荷の検証を掛ける版を選び、候補として固定する。同じ組の検証をすでにしていれば、始めない。
// asked は利用者が頼んだとき。retry は、不合格になった同じ組をもう一度検証するとき。
func (e *Engine) choose(ctx context.Context, asked, retry bool) (work.Result, error) {
	refuse := func(f string, a ...any) (work.Result, error) {
		if !asked {
			return work.Result{}, nil
		}
		return work.Result{}, &work.Error{Status: 409, Msg: fmt.Sprintf(f, a...)}
	}
	var facts domain.ReleaseFacts
	var candidates []domain.Candidate
	var tip *domain.Tip
	var s domain.Settings
	if err := e.Store.Read(func(t *store.Tx) (err error) {
		if s, err = t.Settings(); err != nil {
			return err
		}
		if facts, err = releaseFacts(t); err != nil {
			return err
		}
		if candidates, err = store.List[domain.Candidate](t); err != nil {
			return err
		}
		tip, err = readMeta[domain.Tip](t, metaTip)
		return err
	}); err != nil {
		return work.Result{}, err
	}
	if len(facts.Versions) == 0 || tip == nil {
		return refuse("Latest をまだ用意しています")
	}
	for _, c := range candidates {
		if c.Version == 0 {
			continue
		}
		if c.Status == "checking" { // 検証の枠は 1 本。終わってから、次の最新の版を選ぶ
			if asked {
				return work.Result{OK: true, ID: c.ID, Already: true}, nil
			}
			return work.Result{}, nil
		}
	}
	refs := ""
	if facts.Versions[len(facts.Versions)-1].N > max(tip.Same, tip.From-1) { // 枝へ届けるものが無ければ、資料を読み直さない
		var err error
		if refs, err = e.observe(ctx, s); err != nil {
			return refuse("%s", err)
		}
	}
	check := s.Inputs(refs)
	now := facts.Under(check, retry)
	after := now.CheckedTo(candidates, *tip, check)
	n, holds := now.PickRelease(after)
	if n == 0 {
		if len(holds) > 0 {
			more := ""
			if slices.ContainsFunc(facts.Flaws, func(x domain.Flaw) bool { return x.ID == holds[0].FlawID && x.Check != nil }) {
				more = "。検査の環境が原因だったときは「再試行」を選ぶと、同じ版をもう一度検証します"
			}
			return refuse("出荷の検証へ進める版がありません。%s%s", holds[0].Text, more)
		}
		for _, c := range slices.Backward(candidates) {
			if asked && c.Version > 0 && c.Status == "passed" {
				return work.Result{OK: true, ID: c.ID, Already: true}, nil
			}
		}
		return refuse("前に検証した版から、新しい変更がありません")
	}
	at := slices.IndexFunc(facts.Versions, func(v domain.Version) bool { return v.N == n })
	x := target{head: tip.Revision, version: n, check: domain.CandidateCheck{Command: s.FullCheck, Network: s.CheckNetwork}}
	var err error
	if x.refs, err = e.pinRefs(ctx, s); err != nil {
		return work.Result{}, err
	}
	if err := e.Store.Read(func(t *store.Tx) error {
		done := slices.Clone(facts.Issues)
		slices.SortStableFunc(done, func(a, b domain.Issue) int { return cmp.Compare(a.Version, b.Version) })
		for _, i := range done {
			if i.Status != domain.Done || i.Merged || i.Version == 0 || i.Version > n {
				continue
			}
			run, err := store.Get[domain.Run](t, i.RunID)
			if err != nil {
				return err
			}
			item := domain.CandidateItem{ID: i.ID, Title: i.Title, Revision: i.Revision, Version: i.Version, RunID: run.ID}
			if run.Suite != nil {
				item.Suite = run.Suite.Hash
			}
			x.items = append(x.items, item)
		}
		return nil
	}); err != nil {
		return work.Result{}, err
	}
	key := x.key()
	for _, c := range slices.Backward(candidates) {
		if c.Key == key && !(retry && c.Status == "failed") {
			if c.Status == "failed" {
				return refuse("版 %d は、同じ内容の検証で不合格になっています。もう一度検証するときは「再試行」を選んでください", n)
			}
			return work.Result{OK: true, ID: c.ID, Already: true}, nil
		}
	}
	c := domain.Candidate{Key: key, Base: x.head, Revision: facts.Versions[at].Revision, Issues: x.items, Refs: x.refs, Check: x.check, Status: "checking", Version: n, Auto: !asked}
	if c.Issues == nil {
		c.Issues = []domain.CandidateItem{}
	}
	if err := e.Git.Pin(ctx, mirror, c.Revision, "release/"+key); err != nil {
		return work.Result{}, err
	}
	err = e.Store.Write(func(t *store.Tx) error {
		// 選んだ後に、重大な問題や取り下げがあったら始めない。
		now, err := releaseFacts(t)
		if err != nil {
			return err
		}
		if h := now.Under(check, retry).Holds(n); len(h) > 0 {
			return &work.Error{Status: 409, Msg: h[0].Text}
		}
		c.CreatedAt = t.Now()
		if err := store.Insert(t, &c); err != nil {
			return err
		}
		run := &domain.Run{Kind: domain.KindRelease, CandidateID: c.ID, Status: domain.Running, Stage: "full", Base: x.head, Revision: c.Revision, Refs: x.refs, Flow: domain.FlowLatest, StartedAt: t.Now(),
			Submissions: []domain.Submission{}, Choices: []domain.Choice{}, Unconfirmed: []string{}}
		if err := store.Insert(t, run); err != nil {
			return err
		}
		c.RunID = run.ID
		if err := store.Update(t, &c); err != nil {
			return err
		}
		actor := "flywheel"
		if asked {
			actor = "user"
		}
		return t.Emit(domain.Event{Kind: "candidate.created", Actor: actor, RunID: run.ID, Text: fmt.Sprintf("Latest の版 %d の出荷の検証を始めました（課題 %d 件）", n, len(c.Issues))})
	})
	if errors.Is(err, store.ErrExists) || !asked && errors.As(err, new(*work.Error)) {
		return refuse("同じ版の検証が始まったところです")
	}
	return work.Result{OK: err == nil, ID: c.ID}, err
}

// ---- 自動化していない基準の再確認 ----

// pendingCriteria は、出荷する版でもう一度確かめる基準。評価したときと同じ版なら、その評価をそのまま使う。
// failed は、固定した受入テストがこの版で不合格だった課題。後の課題が要求を置き換えたのかを、担当に確かめてもらう。
func pendingCriteria(t *store.Tx, c domain.Candidate, failed []string) (cs []domain.Criterion, notes map[string]string, err error) {
	notes = map[string]string{}
	for _, item := range c.Issues {
		if item.Version == c.Version {
			continue
		}
		red := slices.Contains(failed, item.ID)
		var later []string
		for _, x := range c.Issues {
			if x.Version > item.Version {
				later = append(later, x.ID)
			}
		}
		run, err := store.Get[domain.Run](t, item.RunID)
		if err != nil {
			return nil, nil, err
		}
		evidence, err := store.Under[domain.Evidence](t, run.ID)
		if err != nil {
			return nil, nil, err
		}
		ev := domain.Find(evidence, *run, domain.EvidenceEvaluate)
		if ev == nil {
			continue // 以前の進め方で完了した課題。固定した受入テストで確かめる
		}
		for _, m := range ev.Marks {
			if !m.Must || m.How == domain.HowSuite && item.Suite != "" && !red { // 固定した受入テストは、この検証で動かし直す
				continue
			}
			id := item.ID + "/" + m.ID
			cs = append(cs, domain.Criterion{ID: id, Text: "「" + item.Title + "」 " + m.Text, Must: true, How: m.How, Later: later, Red: red && m.How == domain.HowSuite})
			notes[id] = fmt.Sprintf("版 %d で合格したときの確かめ方（%s）: %s", item.Version, howName(m.How), clip(m.Basis, 1500))
		}
	}
	return cs, notes, nil
}

func (e *Engine) inspectJob(v *view, c domain.Candidate, cs []domain.Criterion, notes map[string]string) job {
	round := count(v.evidence, domain.EvidenceInspect)
	dir := e.work(v.run.ID, fmt.Sprintf("inspect-%d", round))
	return job{role: domain.RoleInspect, round: round, revision: c.Revision, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, c.Revision, dir, "", false)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			refs := e.refDirs(c.Refs)
			var later []domain.Issue // 後から入った課題の要求
			if err := e.Store.Read(func(t *store.Tx) error {
				for _, x := range c.Issues {
					i, err := store.Get[domain.Issue](t, x.ID)
					if err != nil {
						return err
					}
					if slices.ContainsFunc(cs, func(c domain.Criterion) bool { return slices.Contains(c.Later, i.ID) }) {
						later = append(later, *i)
					}
				}
				return nil
			}); err != nil {
				return aiCall{}, err
			}
			return aiCall{prompt: inspectPrompt(v, c, cs, notes, later, lastError(v, domain.RoleInspect, round), refs), workDir: dir, readDirs: refPaths(refs), access: "write",
				task: map[string]any{"role": domain.RoleInspect, "title": "出荷する版の確認", "criteria": cs, "later": later}}, nil
		}}
}

// inspectEvidence は、出荷する版での確認を証拠にする。対象の基準は、実行を始めたときに固定してある。
func inspectEvidence(v *view, a domain.Attempt) (*domain.Evidence, error) {
	var out evaluateOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return nil, err
	}
	if err := errors.Join(domain.CheckMarks(v.run.Criteria, out.Marks), domain.CheckReplaced(v.run.Criteria, out.Marks)); err != nil {
		return nil, err
	}
	ev := &domain.Evidence{RunID: v.run.ID, AttemptID: a.ID, Kind: domain.EvidenceInspect, Revision: a.Revision, RefsKey: domain.RefsKey(v.run.Refs), Delegation: a.Delegation,
		Model: a.ModelActual, SessionID: a.SessionID, Summary: out.Summary}
	for _, c := range v.run.Criteria {
		m := out.Marks[slices.IndexFunc(out.Marks, func(m domain.Mark) bool { return m.ID == c.ID })]
		m.Text, m.Must = c.Text, c.Must
		ev.Marks = append(ev.Marks, m)
	}
	ev.Verdict, ev.Detail = domain.MarkVerdict(ev.Marks), marks(ev.Marks, false)
	return ev, nil
}

// inspect は、出荷する版で残りの基準を確かめる。確かめ終えたら証拠を返す。対象が無ければ done だけを返す。
func (e *Engine) inspect(ctx context.Context, v *view, c domain.Candidate, failed []string) (ev *domain.Evidence, done bool, err error) {
	var cs []domain.Criterion
	var notes map[string]string
	if err := e.Store.Read(func(t *store.Tx) (err error) { cs, notes, err = pendingCriteria(t, c, failed); return }); err != nil {
		return nil, false, err
	}
	if len(cs) == 0 {
		return nil, true, nil
	}
	if len(v.run.Criteria) == 0 {
		var name string
		if err := e.Store.Read(func(t *store.Tx) error { s, err := t.Settings(); name = s.Method; return err }); err != nil {
			return nil, false, err
		}
		m, err := e.loadMethod(name)
		if err != nil {
			return nil, false, e.waiting(v, "", domain.Wait{Kind: domain.WaitSetup, Text: err.Error()})
		}
		return nil, false, e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
			v.run.Criteria, v.run.Method, v.run.MethodVersion = cs, m.Name, m.Version
			return true, recordMethod(t, *m)
		})
	}
	ev = domain.Find(v.evidence, v.run, domain.EvidenceInspect)
	if ev == nil || ev.Verdict == domain.Unknown && v.again(domain.RoleInspect, *ev) < 2 {
		_, err := e.ensure(ctx, v, e.inspectJob(v, c, v.run.Criteria, notes))
		return nil, false, err
	}
	return ev, true, nil
}

// ---- ローカルの枝への反映 ----

func (e *Engine) targetOf(r domain.Reflect) gitx.Target {
	return gitx.Target{Source: r.Repo, Branch: r.Branch}
}

// landFacts は、反映の直前に照合する事実。refs は、直前に読んだ参照資料の版。
func (e *Engine) landFacts(t *store.Tx, c domain.Candidate, head, refs string) (f domain.LandFacts, err error) {
	f.Candidate, f.Head, f.Refs, f.Source = c, head, refs, e.Repo.Source
	if f.Settings, err = t.Settings(); err != nil {
		return f, err
	}
	if f.Release, err = releaseFacts(t); err != nil {
		return f, err
	}
	tip, err := readMeta[domain.Tip](t, metaTip)
	if err != nil {
		return f, err
	}
	if tip != nil {
		f.Tip = *tip
	}
	return f, nil
}

// land は、検証に合格した最新の版を、許可された枝へ反映する。用意、枝を進めること、完了の記録を分け、
// どこで落ちても、枝の先頭を見れば続きが決まるようにする。反映の途中か、待つ間は busy を返す。
func (e *Engine) land(ctx context.Context) (busy bool, err error) {
	var s domain.Settings
	var ready *domain.Landing
	var passed []domain.Candidate // 合格して、まだ届けていない版。新しい順
	if err := e.Store.Read(func(t *store.Tx) error {
		if s, err = t.Settings(); err != nil {
			return err
		}
		all, err := store.List[domain.Landing](t)
		if err != nil {
			return err
		}
		done := 0
		for i := range all {
			switch all[i].Status {
			case domain.LandReady:
				ready = &all[i]
			case domain.LandDone:
				done = max(done, all[i].Version)
			}
		}
		cs, err := store.List[domain.Candidate](t)
		if err != nil {
			return err
		}
		tip, err := readMeta[domain.Tip](t, metaTip)
		if err != nil || tip == nil {
			return err
		}
		for _, c := range slices.Backward(cs) {
			if c.Version > max(done, tip.From-1) && c.Status == "passed" && !c.Published {
				passed = append(passed, c)
			}
		}
		slices.SortStableFunc(passed, func(a, b domain.Candidate) int { return cmp.Compare(b.Version, a.Version) })
		return nil
	}); err != nil {
		return false, err
	}
	if ready != nil {
		if err := e.carry(ctx, s, *ready); err != nil {
			return true, err
		}
		waiting := false // 利用者の作業を待つ間も、次の版の検証は進める
		return !waiting, e.Store.Read(func(t *store.Tx) error {
			l, err := store.Get[domain.Landing](t, ready.ID)
			waiting = err == nil && l.Status == domain.LandReady
			return err
		})
	}
	if s.Reflect == nil || len(passed) == 0 {
		return false, nil
	}
	to := e.targetOf(*s.Reflect)
	head, err := e.Git.Tip(ctx, to)
	if err != nil {
		return false, e.landWait(passed[0].ID, err.Error())
	}
	refs, err := e.observe(ctx, s)
	if err != nil {
		return false, e.landWait(passed[0].ID, err.Error())
	}
	best, why := passed[0], ""
	if err := e.Store.Read(func(t *store.Tx) error {
		f, err := e.landFacts(t, best, head, refs)
		if err != nil {
			return err
		}
		held := true
		for _, c := range passed { // 反映できる最新の版。無ければ、止まっていない最新の版を選び、待つ理由を示す
			f.Candidate = c
			w := domain.MayLand(f)
			if h := len(f.Release.Holds(c.Version)) > 0; w == "" || why == "" || held && !h {
				best, why, held = c, w, h
			}
			if w == "" {
				break
			}
		}
		return nil
	}); err != nil {
		return false, err
	}
	if why != "" {
		return false, e.landWait(best.ID, why)
	}
	if err := e.Git.Sync(ctx, e.Repo); err != nil {
		return false, err
	}
	if same, err := e.Git.SameTree(ctx, mirror, best.Revision, head); err != nil {
		return false, err
	} else if same {
		return false, e.setTip(ctx, head, best.Version, fmt.Sprintf("枝 %s の内容は、検証した版 %d と同じです", to.Branch, best.Version))
	}
	at := time.Now()
	message, err := e.landMessage(best)
	if err != nil {
		return false, err
	}
	commit, err := e.Git.Snapshot(ctx, mirror, best.Revision, head, message, at)
	if err != nil {
		return false, err
	}
	l := domain.Landing{CandidateID: best.ID, Version: best.Version, Revision: best.Revision, Repo: to.Source, Branch: to.Branch, Expect: head, Commit: commit, Message: message, Status: domain.LandReady, At: at.UnixMilli()}
	if err := e.Git.Pin(ctx, mirror, commit, fmt.Sprintf("landing/%s-%s", best.ID, commit[:12])); err != nil {
		return false, err
	}
	err = e.Store.Write(func(t *store.Tx) error { // ここで照合した内容だけを反映する
		f, err := e.landFacts(t, best, head, refs)
		if err != nil || domain.MayLand(f) != "" {
			return err
		}
		return store.Insert(t, &l)
	})
	if errors.Is(err, store.ErrExists) {
		return true, nil
	}
	return true, err
}

// landMessage は、枝に加えるコミットの説明を、検証した候補に固定した課題と実行の記録から組み立てる。AI は呼ばない。
// 固定した実行と提出版で引くので、後で課題をやり直したり、Latest が先に進んだりしても、別の提出の説明は混ざらない。
func (e *Engine) landMessage(c domain.Candidate) (message string, err error) {
	local := []string{e.Dir, e.Repo.Source}
	for _, dir := range slices.Clone(local) { // 担当が見るのは、リンクをたどった場所のことがある
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			local = append(local, real)
		}
	}
	err = e.Store.Read(func(t *store.Tx) error {
		landed, err := store.List[domain.Landing](t)
		if err != nil {
			return err
		}
		done := 0
		for _, l := range landed {
			if l.Status == domain.LandDone {
				done = max(done, l.Version)
			}
		}
		var issues []domain.LandedIssue
		for _, item := range c.Issues {
			i, err := store.Get[domain.Issue](t, item.ID)
			if err != nil {
				return err
			}
			// 候補を固定した後に、前の版か利用者の手で枝に入った課題は、このコミットの変更ではない。
			if item.Version <= done || i.Merged && i.RunID == item.RunID {
				continue
			}
			x, err := landedIssue(t, item, *i)
			if err != nil {
				return err
			}
			issues = append(issues, x)
		}
		checked, err := releaseChecked(t, c)
		if err != nil {
			return err
		}
		message = domain.LandMessage(c, issues, checked, local)
		return nil
	})
	return message, err
}

func landedIssue(t *store.Tx, item domain.CandidateItem, i domain.Issue) (domain.LandedIssue, error) {
	x := domain.LandedIssue{ID: item.ID, Title: item.Title, RequestID: i.RequestID, Told: []string{i.Body, i.Acceptance}}
	if i.RequestID != "" {
		r, err := store.Get[domain.Request](t, i.RequestID)
		if err != nil {
			return x, err
		}
		x.Request, x.Asked = r.Title, []string{r.Body, r.Acceptance}
	}
	if item.RunID == "" { // 実行を残していなかった頃の候補
		return x, nil
	}
	run, err := store.Get[domain.Run](t, item.RunID)
	if err != nil {
		return x, err
	}
	x.Note, x.Told = domain.AcceptedNote(*run, item.Revision), append(x.Told, run.Guidance...)
	evidence, err := store.Under[domain.Evidence](t, run.ID)
	if err != nil {
		return x, err
	}
	for _, ev := range slices.Backward(evidence) {
		if ev.Revision != item.Revision || ev.Verdict != domain.Pass {
			continue
		}
		if ev.Kind == domain.EvidenceEvaluate {
			must := len(slices.DeleteFunc(slices.Clone(ev.Marks), func(m domain.Mark) bool { return !m.Must }))
			x.Checked = fmt.Sprintf("Latest の版 %d で、独立した担当が必須の受入基準 %d 件の合格を確認", item.Version, must)
			break
		}
		if ev.Kind == domain.EvidenceAfter {
			x.Checked = "提出版が、固定した受入テストに合格"
			break
		}
	}
	return x, nil
}

// releaseChecked は、出荷の検証で確かめたことを、証拠から書く。コマンドや出力は、場所や秘密を含みうるので載せない。
func releaseChecked(t *store.Tx, c domain.Candidate) (string, error) {
	if c.RunID == "" {
		return "", nil
	}
	evidence, err := store.Under[domain.Evidence](t, c.RunID)
	if err != nil {
		return "", err
	}
	last := map[string]domain.Evidence{}
	for _, ev := range evidence {
		if ev.Revision == c.Revision {
			last[ev.Kind] = ev
		}
	}
	full, ok := last[domain.EvidenceFull]
	if !ok {
		return "", nil
	}
	suites := len(slices.DeleteFunc(slices.Clone(c.Issues), func(i domain.CandidateItem) bool { return i.Suite == "" }))
	var parts []string
	if c.Check.Command != "" {
		parts = append(parts, "設定した回帰テストに合格")
	}
	failed, _ := failedSuites(c, full)
	if n := suites - len(failed); n > 0 {
		parts = append(parts, fmt.Sprintf("固定した受入テスト %d 件に合格", n))
	}
	if n := len(failed); n > 0 {
		parts = append(parts, fmt.Sprintf("後の課題が要求を置き換えた受入テスト %d 件は、独立した担当が基準を確認", n))
	}
	if ev, ok := last[domain.EvidenceInspect]; ok && ev.Verdict == domain.Pass {
		parts = append(parts, fmt.Sprintf("独立した担当が基準 %d 件を再確認", len(ev.Marks)))
	}
	if len(parts) == 0 {
		return "", nil
	}
	return fmt.Sprintf("固定した版 %d で、%s", c.Version, strings.Join(parts, "、")), nil
}

// carry は、用意した反映を進める。枝の先頭が用意したコミットなら完了、反映の前のままなら条件を照合し直して進め、
// どちらでもなければやめる。やめても検証済みの版は残り、外から加わった変更を取り込んで検証し直す。
func (e *Engine) carry(ctx context.Context, s domain.Settings, l domain.Landing) error {
	to := gitx.Target{Source: l.Repo, Branch: l.Branch}
	head, err := e.Git.Tip(ctx, to)
	if err != nil {
		return e.landReason(l.ID, err.Error())
	}
	if head != l.Commit && head != l.Expect {
		if err := e.Git.Sync(ctx, e.Repo); err != nil {
			return err
		}
		in, err := e.Git.Contains(ctx, mirror, head, l.Commit)
		if err != nil {
			return err
		}
		if !in {
			return e.endLanding(l, domain.LandDropped, "反映の前に枝 "+l.Branch+" が進みました。加わった変更を取り込んで検証し直します")
		}
		return e.endLanding(l, domain.LandDone, "") // 反映した後に、利用者がコミットを重ねた
	}
	if head == l.Commit {
		return e.endLanding(l, domain.LandDone, "")
	}
	refs, err := e.observe(ctx, s) // 用意した後に変わった資料も、枝を進める直前に気づく
	if err != nil {
		return e.landReason(l.ID, err.Error())
	}
	why := ""
	if err := e.Store.Read(func(t *store.Tx) error {
		c, err := store.Get[domain.Candidate](t, l.CandidateID)
		if err != nil {
			return err
		}
		f, err := e.landFacts(t, *c, head, refs)
		if err != nil {
			return err
		}
		if why = domain.MayLand(f); why == "" && (f.Settings.Reflect.Repo != l.Repo || f.Settings.Reflect.Branch != l.Branch || c.Revision != l.Revision) {
			why = "許可か検証した版が、反映を用意したときと変わりました"
		}
		return nil
	}); err != nil {
		return err
	}
	if why != "" {
		if s.Paused {
			return e.landReason(l.ID, why)
		}
		return e.endLanding(l, domain.LandDropped, why)
	}
	if err := e.Git.Land(ctx, mirror, to, l.Expect, l.Commit); err != nil {
		var held *gitx.Held
		if errors.As(err, &held) {
			return e.landReason(l.ID, held.Reason)
		}
		return errors.Join(err, e.landReason(l.ID, "反映できませんでした。時間を置いてやり直します: "+firstLine(err.Error())))
	}
	return e.endLanding(l, domain.LandDone, "")
}

func (e *Engine) landReason(id, why string) error {
	return e.Store.Write(func(t *store.Tx) error {
		l, err := store.Get[domain.Landing](t, id)
		if err != nil || l.Status != domain.LandReady || l.Reason == why {
			return err
		}
		l.Reason = why
		if err := store.Update(t, l); err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "landing.held", Text: why})
	})
}

// landWait は、反映を始められない理由を候補に残す。
func (e *Engine) landWait(id, why string) error {
	return e.Store.Write(func(t *store.Tx) error {
		c, err := store.Get[domain.Candidate](t, id)
		if err != nil || c.LandWait == why {
			return err
		}
		c.LandWait = why
		return store.Update(t, c)
	})
}

// endLanding は反映の結果を 1 度だけ記録する。完了なら、版と作ったコミットの対応、把握している先頭、反映済みの課題を一緒に更新する。
func (e *Engine) endLanding(l domain.Landing, status, why string) error {
	return e.Store.Write(func(t *store.Tx) error {
		now, err := store.Get[domain.Landing](t, l.ID)
		if err != nil || now.Status != domain.LandReady {
			return err
		}
		now.Status, now.Reason, now.EndedAt = status, why, t.Now()
		if err := store.Update(t, now); err != nil {
			return err
		}
		if status != domain.LandDone {
			return t.Emit(domain.Event{Kind: "landing.dropped", Text: why})
		}
		if err := errors.Join(moveTip(t, now.Commit, now.Version, now.Version),
			published(t, now.Version, now.Commit, fmt.Sprintf("Flywheel が、版 %d を枝 %s のコミット %s として反映しました", now.Version, now.Branch, short(now.Commit)))); err != nil {
			return err
		}
		c, err := store.Get[domain.Candidate](t, now.CandidateID)
		if err != nil {
			return err
		}
		c.Published, c.LandWait = true, ""
		if err := store.Update(t, c); err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "landing.done", RunID: c.RunID, Text: fmt.Sprintf("版 %d を、枝 %s にコミット %s として反映しました", now.Version, now.Branch, short(now.Commit))})
	})
}

// AllowReflect は、自動反映を許可する前に、反映先を確かめる。書き込みはしない。
func (e *Engine) AllowReflect(branch string) error {
	return e.Git.CheckTarget(context.Background(), gitx.Target{Source: e.Repo.Source, Branch: branch})
}
