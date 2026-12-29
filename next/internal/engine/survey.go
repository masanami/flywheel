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
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 独立レビュー。課題ごとには待たせず、枠が空いたときに、前に見た版からいまの最新版までの差分をまとめて見る。
// 指摘をどう扱うかは SV が決める。レビューが終わったことや、指摘が無いことは、出荷の条件にしない。

const metaReviewed = "reviewed" // 最後まで見た版の番号

const (
	clashEvery  = 5 * time.Second
	surveyRetry = 30 * time.Minute // 失敗したレビューを、同じ範囲でもう一度試すまで
)

// flow は、Latest に統合する進め方の、課題に結び付かない仕事を進める。
func (e *Engine) flow(ctx context.Context) error {
	var s domain.Settings
	if err := e.Store.Read(func(t *store.Tx) (err error) { s, err = t.Settings(); return }); err != nil || s.Integration != domain.FlowLatest {
		return err
	}
	if top, err := e.newest(); err != nil {
		return err
	} else if e.due("follow", map[bool]time.Duration{true: time.Second, false: 5 * time.Second}[top == nil]) {
		e.spawn(ctx, "follow", func() error { return e.follow(ctx) })
	}
	if s.Paused {
		return nil
	}
	if e.due("survey", 2*time.Second) {
		e.spawn(ctx, "survey", func() error { return e.beginSurvey(ctx) })
	}
	if e.due("ship", 2*time.Second) {
		e.spawn(ctx, "ship", func() error { return e.ship(ctx) })
	}
	return nil
}

func reviewed(t *store.Tx) (int, error) {
	n, err := readMeta[int](t, metaReviewed)
	if err != nil || n == nil {
		return 0, err
	}
	return *n, nil
}

// beginSurvey は、見ていない変更があり、通常の仕事が枠を待っていなければ、レビューを 1 つ始める。対象の版は、始めるときに固定する。
func (e *Engine) beginSurvey(ctx context.Context) error {
	var from, to domain.Version
	ok := false
	if err := e.Store.Read(func(t *store.Tx) error {
		versions, err := store.List[domain.Version](t)
		if err != nil {
			return err
		}
		last, err := reviewed(t)
		if err != nil {
			return err
		}
		if from, to, ok = domain.ReviewSpan(versions, last); !ok {
			return nil
		}
		runs, err := store.List[domain.Run](t)
		if err != nil {
			return err
		}
		for _, r := range slices.Backward(runs) {
			if r.Kind != domain.KindReview {
				continue
			}
			ok = !r.Active() && !(r.Status == domain.Failed && r.To == to.N && t.Now()-r.EndedAt < surveyRetry.Milliseconds())
			break
		}
		return nil
	}); err != nil || !ok {
		return err
	}
	if why, err := e.yield("ai"); err != nil || why != "" {
		return err
	}
	m, err := e.reviewer(from.N, to.N)
	if err != nil {
		return err
	}
	err = e.Store.Write(func(t *store.Tx) error {
		run := &domain.Run{Kind: domain.KindReview, Status: domain.Running, Stage: stageReview, Method: m.Name, MethodVersion: m.Version, Flow: domain.FlowLatest,
			Base: from.Revision, Revision: to.Revision, From: from.N, To: to.N, Refs: []domain.Ref{}, Submissions: []domain.Submission{}, Choices: []domain.Choice{}, Unconfirmed: []string{}, StartedAt: t.Now()}
		if err := errors.Join(recordMethod(t, *m), store.Insert(t, run)); err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "review.started", RunID: run.ID, Text: fmt.Sprintf("Latest の版 %d から %d までの独立レビュー", from.N+1, to.N)})
	})
	if errors.Is(err, store.ErrExists) {
		return nil
	}
	return err
}

// reviewer は、範囲の変更を作ったモデルとは別のモデルがレビューする開発方法。設定の方法を先に見る。
func (e *Engine) reviewer(from, to int) (*domain.Method, error) {
	var name string
	var made []string
	if err := e.Store.Read(func(t *store.Tx) error {
		s, err := t.Settings()
		if err != nil {
			return err
		}
		name = s.Method
		versions, err := store.List[domain.Version](t)
		if err != nil {
			return err
		}
		for _, v := range versions {
			if v.N <= from || v.N > to || v.RunID == "" {
				continue
			}
			as, err := store.Under[domain.Attempt](t, v.RunID)
			if err != nil {
				return err
			}
			for _, a := range as {
				if a.Role == domain.RoleDevelop && a.Status == domain.AttemptOK {
					made = append(made, cmp.Or(a.ModelActual, a.Model))
				}
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	names, err := method.Names(e.path("methods"))
	if err != nil {
		return nil, err
	}
	var first *domain.Method
	for _, n := range append([]string{name}, names...) {
		m, err := method.Load(e.path("methods"), n)
		if err != nil {
			continue
		}
		if first == nil {
			first = m
		}
		if _, ok := e.Harness[m.Review.Harness]; ok && !slices.ContainsFunc(made, func(x string) bool { return domain.SameModel(x, m.Review.Model) }) {
			return m, nil
		}
	}
	if first == nil {
		return nil, errors.New("独立レビューに使える開発方法がありません")
	}
	return first, nil // 別のモデルが無い。同じモデルで見たことは、証拠のモデル名で分かる
}

// survey は、レビュー、SV の仕分け、課題への反映の順に進める。
func (e *Engine) survey(ctx context.Context, v *view) error {
	if held, err := e.hold(v); held || err != nil {
		return err
	}
	r := v.run
	review := domain.Find(v.evidence, r, domain.EvidenceReview)
	if review == nil {
		_, err := e.ensure(ctx, v, e.surveyJob(v))
		return err
	}
	if review.Verdict == domain.Unknown {
		return e.stuck(v, domain.RoleReview, "独立レビューで調べきれませんでした", review.Summary, nil)
	}
	if len(review.Findings) == 0 {
		return e.endSurvey(v, *review, nil)
	}
	sorted := domain.Find(v.evidence, r, domain.EvidenceSort)
	if sorted == nil {
		if r.Stage != stageJudge {
			return e.state(r.ID, domain.Running, stageJudge)
		}
		_, err := e.ensure(ctx, v, e.sortJob(v, *review))
		return err
	}
	return e.endSurvey(v, *review, sorted)
}

// spanFacts は、範囲の中の変更と、その受入評価。
func spanFacts(t *store.Tx, from, to int) (string, error) {
	versions, err := store.List[domain.Version](t)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, x := range versions {
		if x.N <= from || x.N > to {
			continue
		}
		fmt.Fprintf(&b, "\n### 版 %d: %s（%s、%d ファイル、%d 行）\n", x.N, x.Title, short(x.Revision), x.Files, x.Lines)
		if x.IssueID == "" {
			b.WriteString("元の枝に、外から加わった変更です。\n")
			continue
		}
		i, err := store.Get[domain.Issue](t, x.IssueID)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "課題 %s（%s）\n%s\n受入条件: %s\n", i.ID, statusName(i.Status), clip(i.Body, 2500), clip(orNone(i.Acceptance), 2000))
		run, err := store.Get[domain.Run](t, x.RunID)
		if err != nil {
			return "", err
		}
		evidence, err := store.Under[domain.Evidence](t, run.ID)
		if err != nil {
			return "", err
		}
		for _, ev := range evidence {
			if ev.Kind == domain.EvidenceEvaluate && ev.Revision == x.Revision {
				fmt.Fprintf(&b, "受入評価: %s %s\n%s\n", ev.Verdict, clip(ev.Summary, 1000), clip(ev.Detail, 3000))
			}
			if ev.Kind == domain.EvidenceJudge && ev.Revision == x.Revision { // 評価で見つけ、扱いを決めた問題は、もう一度挙げさせない
				for _, c := range ev.Calls {
					fmt.Fprintf(&b, "評価で見つけた問題への対応: %s → %s（%s）\n", c.Title, actionName(c.Outcome), clip(c.Reason, 500))
				}
			}
		}
	}
	return b.String(), nil
}

func (e *Engine) surveyJob(v *view) job {
	r := v.run
	dir := e.work(r.ID, "review")
	return job{role: domain.RoleReview, round: 0, revision: r.Revision, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, r.Revision, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			var facts string
			var open []domain.Flaw
			if err := e.Store.Read(func(t *store.Tx) (err error) {
				if facts, err = spanFacts(t, r.From, r.To); err != nil {
					return err
				}
				open, err = store.List[domain.Flaw](t)
				return err
			}); err != nil {
				return aiCall{}, err
			}
			if err := os.MkdirAll(dir+"-diff", 0o700); err != nil {
				return aiCall{}, err
			}
			d := diffText{title: fmt.Sprintf("版 %d から %d への差分", r.From, r.To), file: filepath.Join(dir+"-diff", "span.diff")}
			var err error
			if d.body, err = e.Git.Diff(context.Background(), mirror, r.Base, r.Revision); err != nil {
				return aiCall{}, err
			}
			if err := os.WriteFile(d.file, []byte(d.body), 0o600); err != nil {
				return aiCall{}, err
			}
			return aiCall{prompt: surveyPrompt(v, facts, open, d), workDir: dir, readDirs: []string{dir + "-diff"}, access: "read",
				task: map[string]any{"role": domain.RoleReview, "kind": domain.KindReview, "title": "独立レビュー", "body": facts}}, nil
		}}
}

func (e *Engine) sortJob(v *view, review domain.Evidence) job {
	r := v.run
	dir := e.work(r.ID, "sort")
	return job{role: domain.RoleSort, round: 0, revision: r.Revision, about: review.ID, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, r.Revision, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			var facts string
			var owners []string
			if err := e.Store.Read(func(t *store.Tx) (err error) {
				if facts, err = spanFacts(t, r.From, r.To); err != nil {
					return err
				}
				versions, err := store.List[domain.Version](t)
				for _, x := range versions {
					if x.N > r.From && x.N <= r.To && x.IssueID != "" && !slices.Contains(owners, x.IssueID) {
						owners = append(owners, x.IssueID)
					}
				}
				return err
			}); err != nil {
				return aiCall{}, err
			}
			return aiCall{prompt: sortPrompt(v, facts, review, lastError(v, domain.RoleSort, 0)), workDir: dir, access: "read",
				task: map[string]any{"role": domain.RoleSort, "title": "独立レビュー", "findings": review.Findings, "issues": owners}}, nil
		}}
}

type sortOut struct {
	Summary string           `json:"summary"`
	Items   []domain.Sorting `json:"items"`
}

func sortEvidence(v *view, a domain.Attempt) (*domain.Evidence, error) {
	var out sortOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(v.evidence, func(x domain.Evidence) bool { return x.ID == a.About })
	if i < 0 {
		return nil, fmt.Errorf("対象のレビュー %q がありません", a.About)
	}
	if err := domain.CheckSortings(v.evidence[i].Findings, out.Items, func(string) bool { return true }); err != nil {
		return nil, err
	}
	return &domain.Evidence{RunID: v.run.ID, AttemptID: a.ID, Kind: domain.EvidenceSort, Revision: a.Revision, RefsKey: domain.RefsKey(v.run.Refs), Delegation: a.Delegation,
		Model: a.ModelActual, SessionID: a.SessionID, About: a.About, Verdict: domain.Plain, Summary: out.Summary, Sortings: out.Items}, nil
}

// endSurvey は、指摘を問題として記録し、直すものを課題か提案にして、見た範囲を進める。すべて同じトランザクションで行う。
func (e *Engine) endSurvey(v *view, review domain.Evidence, sorted *domain.Evidence) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		versions, err := store.List[domain.Version](t)
		if err != nil {
			return false, err
		}
		grave := 0
		if sorted != nil {
			for _, s := range sorted.Sortings {
				f := review.Findings[slices.IndexFunc(review.Findings, func(f domain.Finding) bool { return f.ID == s.ID })]
				owner := s.IssueID
				if _, err := store.Get[domain.Issue](t, owner); err != nil {
					owner = "" // 知らない課題を挙げた答えでは、元の課題を決めない
				}
				x := domain.Flaw{RunID: r.ID, Finding: f, Action: s.Action, Grave: domain.Grave(f, s), Actual: domain.Grave(f, domain.Sorting{}), Since: domain.SinceOf(versions, owner, r.From, r.To), Seen: r.To,
					IssueID: owner, Size: s.Size, Reason: s.Reason, Status: domain.FlawOpen, At: t.Now()}
				if x.Grave { // 規則で重大とした問題は、SV が対応しないと答えても直す
					x.Action = domain.SortFix
					grave++
				}
				p := domain.Proposal{Title: cmp.Or(strings.TrimSpace(s.Title), f.Title), Body: s.Body, Acceptance: cmp.Or(s.Acceptance, "次の条件でも問題が起きないことを確かめられる: "+f.Condition), Size: s.Size, Why: s.Reason}
				if err := raise(t, v, &x, p, r.To); err != nil {
					return false, err
				}
			}
		}
		if err := writeMeta(t, metaReviewed, r.To); err != nil {
			return false, err
		}
		r.Status, r.Stage, r.Wait, r.Summary, r.EndedAt = domain.Done, domain.Done, "", review.Summary, t.Now()
		text := fmt.Sprintf("版 %d までの独立レビューが終わりました。指摘 %d 件", r.To, len(review.Findings))
		if grave > 0 {
			text += fmt.Sprintf("、このうち %d 件は直るまで出荷を止めます", grave)
		}
		return true, t.Emit(domain.Event{Kind: "review.done", RunID: r.ID, Text: text})
	})
}

// raise は、問題 x を記録し、直すものは課題か提案に、改善は候補にする。着手できる範囲は、元の仕事の委譲だけで決める。
func raise(t *store.Tx, v *view, x *domain.Flaw, p domain.Proposal, to int) error {
	if domain.Points(p.Size) == 0 {
		p.Size = "S"
	}
	x.Size = p.Size
	if err := store.Insert(t, x); err != nil {
		return err
	}
	if x.Action == domain.SortNone {
		return nil
	}
	owner := x.IssueID
	if owner == "" { // 元の課題が分からなければ、範囲の中で最後に入った仕事に結ぶ
		versions, err := store.List[domain.Version](t)
		if err != nil {
			return err
		}
		for _, y := range versions {
			if y.IssueID != "" && y.N <= to {
				owner = y.IssueID
			}
		}
	}
	if owner == "" {
		return nil // 結ぶ仕事が無い。問題の一覧から、利用者が扱いを決める
	}
	i, err := store.Get[domain.Issue](t, owner)
	if err != nil {
		return err
	}
	q, err := store.Get[domain.Request](t, i.RequestID)
	if err != nil {
		return err
	}
	p.Body = strings.TrimSpace(p.Body + "\n\n見つかった事実（Latest の版 " + fmt.Sprint(x.Seen) + "）:\n" + report(x.Finding) + "  - SV の理由: " + x.Reason)
	settings, err := t.Settings()
	if err != nil {
		return err
	}
	// 任せた要求の中で入った重大な問題なら、達成とした後でも、その要求の範囲で直す。
	reopened := *q
	if x.Grave && x.IssueID != "" && q.Status == domain.Achieved {
		reopened.Status, reopened.EndedAt = domain.Adopted, 0
	}
	if x.Action == domain.SortFix && domain.MayAdd(settings, reopened) {
		*q = reopened
		q.Added++
		if err := store.Update(t, q); err != nil {
			return err
		}
		fix, err := work.AddIssue(t, q, domain.Issue{Title: p.Title, Body: p.Body, Acceptance: p.Acceptance, Size: p.Size, Origin: "sv", Auto: true, Fixes: x.ID})
		if err != nil {
			return err
		}
		x.FixID = fix.ID
		return store.Update(t, x)
	}
	d := domain.Decision{Kind: domain.AskProposal, RequestID: q.ID, IssueID: i.ID, RunID: x.RunID, Revision: v.run.Revision, Finding: x.Finding.ID, Flaw: x.ID,
		Question:  "「" + p.Title + "」を直しますか？",
		Why:       fmt.Sprintf("独立した確認が、Latest の版 %d で見つけた問題です。任せた範囲の外の仕事になるため、始めずに尋ねています。\n\n%s", x.Seen, clip(report(x.Finding), 5000)),
		Recommend: "approve", Reason: "SV の理由: " + x.Reason,
		Alternative: "発生条件が実際の使い方では起きないと分かっているなら、見送って記録だけを残せます。",
		Impact:      "残る影響: " + cmp.Or(x.Finding.Impact, "記録にありません"),
		Proposal:    &p,
		Options: []domain.Option{{ID: "approve", Label: "直す", Effect: "課題に加えて始めます。"},
			{ID: "reject", Label: "見送る", Effect: "始めません。問題の記録は残ります。"}}}
	if q.Delegation != nil {
		d.Delegation = q.Delegation.Version
	}
	if x.Grave {
		d.Impact += fmt.Sprintf("\nこの問題が直るまで、版 %d 以降は出荷しません。", x.Since)
		d.Options[1].Effect = "始めません。出荷は止まったままです。出荷を止めないと決めるときは、問題の一覧から選べます。"
	}
	if x.Action == domain.SortImprove { // 改善の候補は、答えなくても何も待たせない
		d.FindingKey, d.Question = domain.FindingKey(x.Finding), "独立レビューで見つかった「"+p.Title+"」を改善しますか？"
		d.Why = strings.Replace(d.Why, "任せた範囲の外の仕事になるため、始めずに尋ねています。", "SV は、急がない改善の候補としました。", 1)
		k, err := work.KeepFinding(t, "", d)
		if err != nil || k == nil {
			return err
		}
		x.AskID = k.ID
		return store.Update(t, x)
	}
	made, err := work.Ask(t, d)
	if err != nil {
		return err
	}
	x.AskID = made.ID
	return store.Update(t, x)
}

// ---- 作業中の知らせ ----

// noticeDir は、作業中の開発担当に Latest の変化を知らせる場所。作業場所の外に置き、担当は読むだけ。
func (e *Engine) noticeDir(runID string) string { return e.work(runID, "notice") }

func (e *Engine) noticeDirs(r domain.Run) []string {
	if !r.Latest() {
		return nil
	}
	dir := e.noticeDir(r.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil
	}
	return []string{dir}
}

func (e *Engine) notice(runID string, c domain.Clash) error {
	dir := e.noticeDir(runID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	text := fmt.Sprintf("# Latest との競合の見込み\n\nLatest が版 %d に進みました。いまの変更と競合しそうなファイル:\n\n- %s\n\n加わった変更:\n\n- %s\n\n確定した競合ではありません。提出すると、Flywheel が Latest に合わせます。競合したときは、Latest の内容を渡して解消を頼みます。\n",
		c.Version, strings.Join(c.Files, "\n- "), cmp.Or(strings.Join(c.Titles, "\n- "), "（記録がありません）"))
	tmp := filepath.Join(dir, ".latest.md.new")
	if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "latest.md"))
}

// ---- 開始版と、元の振る舞いへの復元 ----

// latestBase は、Latest に統合する進め方の開始版。先行課題は、すべて Latest に入っているか、元の枝に反映済みでなければならない。
func (e *Engine) latestBase(v *view) (base, wait string, err error) {
	err = e.Store.Read(func(t *store.Tx) error {
		top, err := topVersion(t)
		if err != nil {
			return err
		}
		if top == nil {
			wait = "Latest の用意を待っています"
			return nil
		}
		for _, id := range v.issue.DependsOn {
			d, err := store.Get[domain.Issue](t, id)
			if err != nil {
				return err
			}
			if d.Version == 0 && !d.Merged {
				wait = "先行課題「" + d.Title + "」の成果を Latest に取り込んでいます"
				if s := d.Stand; s != nil && (s.State == domain.StandUnsure || s.State == domain.StandConflict) {
					wait = "先行課題「" + d.Title + "」の成果を Latest に取り込めていません。課題の画面で扱いを決めると続きます。" + s.Basis
				}
				return nil
			}
		}
		base = top.Revision
		return nil
	})
	return base, wait, err
}

// stuckLatest は、直す回数の上限に達したことを尋ねる。後ろの成果が待っていれば、元の振る舞いへ先に戻す（relieve）。
func stuckLatest(t *store.Tx, v *view, title, evidence string) error {
	return askStuck(t, v, domain.RoleDevelop, title, evidence, append([]domain.Option{{ID: "retest", Label: "受入テストを作り直す", Effect: "提出版と受入の基準はそのままにして、確かめ方の方を作り直します。"}}, restoreOption(*v)...))
}

// restoreOption は、Latest に入った変更だけを先に取り除く選択肢。戻す課題そのものには出さない。
func restoreOption(v view) []domain.Option {
	if v.issue.Restores != "" || v.run.Integrated == nil {
		return nil
	}
	return []domain.Option{{ID: domain.AnswerRestore, Label: "先に元の振る舞いへ戻す", Effect: "この課題の変更だけを Latest から取り除く課題を加え、後ろの成果を先に出荷できるようにします。この課題は達成済みにせず、その後でやり直します。"}}
}

// relieve は、Latest に残った合格していない変更が後ろの成果を待たせ続けないように、元の振る舞いへ戻す課題を加える。
//   - 取り下げた課題の変更は、取り下げた時点で要らないので戻す。
//   - 直す回数の上限に達した課題は、任された範囲で課題を加えてよいときだけ戻す。そうでなければ、利用者の判断を待つ。
func (e *Engine) relieve() error {
	return e.Store.Write(func(t *store.Tx) error {
		f, err := releaseFacts(t)
		if err != nil {
			return err
		}
		s, err := t.Settings()
		if err != nil {
			return err
		}
		landed := map[string]bool{}
		for _, v := range f.Versions {
			landed[v.IssueID] = true
		}
		for _, i := range f.Issues {
			if !landed[i.ID] || i.Restores != "" || slices.ContainsFunc(f.Issues, func(x domain.Issue) bool { return x.Restores == i.ID }) {
				continue // 前に戻したことのある課題は、繰り返さずに利用者へ任せる
			}
			if i.Status == domain.Withdrawn {
				_, err := work.Restore(t, i.ID, "user")
				return err
			}
			if i.Status != domain.Running || !f.Blocks(i.ID) {
				continue
			}
			r, err := store.Get[domain.Request](t, i.RequestID)
			if err != nil {
				return err
			}
			open, err := work.OpenDecisions(t, r.ID)
			if err != nil {
				return err
			}
			if !domain.MayAdd(s, *r) || !slices.ContainsFunc(open, func(d domain.Decision) bool {
				return d.RunID == i.RunID && d.Kind == domain.AskStuck && d.Role == domain.RoleDevelop
			}) {
				continue
			}
			r.Added++
			if err := store.Update(t, r); err != nil {
				return err
			}
			if err := t.Emit(domain.Event{Kind: "issue.restoring", Actor: "sv", RequestID: r.ID, IssueID: i.ID, RunID: i.RunID, Text: "後ろの成果が出荷を待っているため、「" + i.Title + "」の変更を先に元へ戻します"}); err != nil {
				return err
			}
			_, err = work.Restore(t, i.ID, "sv")
			return err
		}
		return nil
	})
}

func releaseFacts(t *store.Tx) (f domain.ReleaseFacts, err error) {
	if f.Versions, err = store.List[domain.Version](t); err != nil {
		return f, err
	}
	if f.Issues, err = store.List[domain.Issue](t); err != nil {
		return f, err
	}
	f.Flaws, err = store.List[domain.Flaw](t)
	return f, err
}
