package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// noteAssess は、課題が終わったイベントを受けて、要求との照合が必要だと印を付ける。
// 何度届いても印が付くだけなので、再配送で判断が重なることはない。
func noteAssess(t *store.Tx, ev domain.Event) error {
	if ev.Kind != "issue.done" && ev.Kind != "issue.withdrawn" {
		return nil
	}
	r, err := store.Get[domain.Request](t, ev.RequestID)
	if err != nil || r.Assess || r.Status != domain.Adopted {
		return err
	}
	r.Assess = true
	return store.Update(t, r)
}

// supervise は、要求を課題に分けるか、終わった課題の成果を要求と照合する。
func (e *Engine) supervise(id string) error {
	return e.Store.Write(func(t *store.Tx) error {
		r, err := store.Get[domain.Request](t, id)
		if err != nil || r.Status != domain.Adopted {
			return err
		}
		if r.Plan && !r.Planned {
			return begin(t, domain.KindPlan, r)
		}
		if !r.Assess {
			return nil
		}
		f := domain.AssessFacts{Request: *r}
		if f.Issues, err = store.Under[domain.Issue](t, id); err != nil {
			return err
		}
		if f.Open, err = work.OpenDecisions(t, id); err != nil {
			return err
		}
		var last domain.Issue
		for _, i := range f.Issues {
			if i.Status != domain.Done {
				continue
			}
			last = i
			run, err := store.Get[domain.Run](t, i.RunID)
			if err != nil {
				return err
			}
			f.Unconfirmed = append(f.Unconfirmed, run.Unconfirmed...)
		}
		switch domain.Assess(f) {
		case domain.AssessNone:
			r.Assess = false
			return store.Update(t, r)
		case domain.AssessReuse:
			r.Conditions = []domain.Condition{{Text: r.Title, Status: "met", Basis: "提出版 " + short(last.Revision) + " が受入テストと別モデルのレビューに合格"}}
			return work.Achieve(t, r, "sv")
		case domain.AssessReview:
			return begin(t, domain.KindAssess, r)
		}
		return nil
	})
}

func begin(t *store.Tx, kind string, r *domain.Request) error {
	run := &domain.Run{Kind: kind, RequestID: r.ID, Status: domain.Running, Stage: domain.RoleAdvise, Delegation: r.Delegation.Version, StartedAt: t.Now()}
	if err := store.Insert(t, run); errors.Is(err, store.ErrExists) {
		return nil // もう動いている
	} else if err != nil {
		return err
	}
	return t.Emit(domain.Event{Kind: kind + ".started", Actor: "sv", RequestID: r.ID, RunID: run.ID, Text: r.Title})
}

// advise は、整理・照合・提案・振り返り・相談を 1 回の依頼で行い、結果を記録する。
func (e *Engine) advise(ctx context.Context, v *view) error {
	if v.run.Kind != domain.KindConsult {
		if held, err := e.hold(v); held || err != nil {
			return err
		}
	}
	if v.run.MethodVersion == "" {
		return e.pinAdvise(ctx, v)
	}
	if v.ask() != nil {
		return e.waiting(v, "", "あなたの判断を待っています", 0)
	}
	dir := e.path("work", v.run.ID, "repo")
	refs := e.refDirs(v.run.Refs)
	a, err := e.ensure(ctx, v, job{role: domain.RoleAdvise, slot: map[bool]string{true: "chat", false: "ai"}[v.run.Kind == domain.KindConsult], revision: v.run.Base,
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, v.run.Base, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			m, err := e.material(v)
			if err != nil {
				return aiCall{}, err
			}
			return aiCall{prompt: advisePrompt(v, m, refs), workDir: dir, readDirs: refPaths(refs), access: "read",
				task: map[string]any{"role": domain.RoleAdvise, "kind": v.run.Kind, "title": v.req.Title, "body": v.req.Body, "text": m.question, "waiting": m.waiting, "done": m.done}}, nil
		}})
	if err != nil || a == nil {
		return err
	}
	return e.apply(v, *a)
}

// pinAdvise は、この実行の方法と、読む版を固定する。
func (e *Engine) pinAdvise(ctx context.Context, v *view) error {
	name := v.settings.Method
	if d := v.req.Delegation; d != nil && d.Method != "" {
		name = d.Method
	}
	m, err := method.Load(e.path("methods"), name)
	if err != nil {
		return e.waiting(v, "", err.Error(), 0)
	}
	if v.run.RetryAt > time.Now().UnixMilli() {
		return nil
	}
	base, err := e.head(ctx, v.settings)
	var refs []domain.Ref
	if err == nil {
		refs, err = e.pinRefs(ctx, v.settings)
	}
	if err != nil {
		return e.waiting(v, "", "読む版を用意できません。時間を置いてやり直します: "+firstLine(err.Error()), time.Now().Add(15*time.Second).UnixMilli())
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		r.Method, r.MethodVersion, r.Base, r.Refs, r.Status, r.Wait, r.RetryAt = m.Name, m.Version, base, refs, domain.Running, "", 0
		if v.run.Kind == domain.KindAssess {
			issues, err := store.Under[domain.Issue](t, r.RequestID)
			if err != nil {
				return false, err
			}
			for _, i := range issues {
				if i.Revision != "" {
					r.Base = i.Revision // 最後に完了した成果を見て照合する
				}
			}
		}
		return true, recordMethod(t, *m)
	})
}

type planOut struct {
	Issues []struct {
		Key        string   `json:"key"`
		Title      string   `json:"title"`
		Body       string   `json:"body"`
		Acceptance string   `json:"acceptance"`
		Size       string   `json:"size"`
		DependsOn  []string `json:"depends_on"`
	} `json:"issues"`
	Conditions []struct {
		Text    string `json:"text"`
		Covered bool   `json:"covered"`
	} `json:"conditions"`
	Summary string `json:"summary"`
}

type adviceOut struct {
	Summary    string             `json:"summary"`
	Conditions []domain.Condition `json:"conditions"`
	Next       []domain.Proposal  `json:"next"`
}

type consultOut struct {
	Reply string        `json:"reply"`
	Draft *domain.Draft `json:"draft"`
}

// apply は AI の結果を記録にする。始められる範囲は、結果の文面ではなく、記録した委譲だけで決める。
func (e *Engine) apply(v *view, a domain.Attempt) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		done := func(summary string) (bool, error) {
			r.Status, r.Stage, r.Summary, r.Wait, r.EndedAt = domain.Done, domain.Done, summary, "", t.Now()
			return true, t.Emit(domain.Event{Kind: r.Kind + ".done", Actor: "sv", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: firstLine(summary)})
		}
		switch r.Kind {
		case domain.KindPlan:
			var out planOut
			if err := json.Unmarshal(a.Output, &out); err != nil {
				return false, err
			}
			if v.req.Status != domain.Adopted || v.req.Planned {
				return done("要求の状態が変わったため、計画は使いませんでした")
			}
			if why, err := addPlanned(t, &v.req, out); err != nil {
				return false, err
			} else if why != "" {
				return true, askStuck(t, v, domain.RoleAdvise, "要求を課題に分けられませんでした", why+"\n"+out.Summary, nil)
			}
			return done(out.Summary)
		case domain.KindConsult:
			var out consultOut
			if err := json.Unmarshal(a.Output, &out); err != nil {
				return false, err
			}
			m, err := store.Get[domain.Message](t, r.MessageID)
			if err != nil {
				return false, err
			}
			m.Status = "answered"
			if err := store.Update(t, m); err != nil {
				return false, err
			}
			if out.Draft != nil && strings.TrimSpace(out.Draft.Title) == "" {
				out.Draft = nil
			}
			if err := store.Insert(t, &domain.Message{Kind: m.Kind, TargetID: m.TargetID, Role: "ai", Text: out.Reply, Draft: out.Draft, At: t.Now()}); err != nil {
				return false, err
			}
			return done(out.Reply)
		}
		var out adviceOut
		if err := json.Unmarshal(a.Output, &out); err != nil {
			return false, err
		}
		if r.Kind == domain.KindAssess {
			if v.req.Status != domain.Adopted {
				return done(out.Summary)
			}
			v.req.Conditions, v.req.Assess = out.Conditions, false
			if domain.AllMet(out.Conditions) {
				if err := work.Achieve(t, &v.req, "sv"); err != nil {
					return false, err
				}
				return done(out.Summary)
			}
			if err := store.Update(t, &v.req); err != nil {
				return false, err
			}
		}
		if err := suggest(t, v, out.Next); err != nil {
			return false, err
		}
		return done(out.Summary)
	})
}

// addPlanned は計画の課題を作る。作れない計画なら理由を返す。
func addPlanned(t *store.Tx, r *domain.Request, out planOut) (string, error) {
	if len(out.Issues) == 0 || len(out.Issues) > 12 {
		return fmt.Sprintf("課題の数が %d 件です（1〜12 件で分けます）", len(out.Issues)), nil
	}
	known := map[string]bool{}
	for _, p := range out.Issues {
		if strings.TrimSpace(p.Title) == "" || known[p.Key] {
			return "課題の題名か識別子が正しくありません", nil
		}
		for _, d := range p.DependsOn {
			if !known[d] {
				return "「" + p.Title + "」の先行課題が、前に並んでいません", nil // 前だけを指せるので、循環しない
			}
		}
		known[p.Key] = true
	}
	ids := map[string]string{}
	for _, p := range out.Issues {
		deps := []string{}
		for _, d := range p.DependsOn {
			deps = append(deps, ids[d])
		}
		i, err := work.AddIssue(t, r, domain.Issue{Title: p.Title, Body: p.Body, Acceptance: p.Acceptance, Size: p.Size, DependsOn: deps, Origin: "sv"})
		if err != nil {
			return "", err
		}
		ids[p.Key] = i.ID
	}
	r.Planned, r.Conditions = true, []domain.Condition{}
	for _, c := range out.Conditions {
		basis := "今回の課題で確かめます"
		if !c.Covered {
			basis = "今回の課題の後も残ります"
		}
		r.Conditions = append(r.Conditions, domain.Condition{Text: c.Text, Status: domain.Unknown, Basis: basis})
	}
	return "", store.Update(t, r)
}

// suggest は次の課題の案を扱う。委譲に含まれるなら加え、含まれないなら提案として答えを待つ。
func suggest(t *store.Tx, v *view, next []domain.Proposal) error {
	issues, err := store.Under[domain.Issue](t, v.req.ID)
	if err != nil {
		return err
	}
	var titles []string
	for _, i := range issues {
		titles = append(titles, i.Title)
	}
	for _, d := range v.open {
		if d.Proposal != nil {
			titles = append(titles, d.Proposal.Title)
		}
	}
	for _, p := range next[:min(len(next), 3)] {
		if p.Title = strings.TrimSpace(p.Title); p.Title == "" || slices.Contains(titles, p.Title) {
			continue
		}
		titles = append(titles, p.Title)
		if domain.Points(p.Size) == 0 {
			p.Size = "S"
		}
		if v.run.Kind == domain.KindAssess && domain.MayAdd(v.settings, v.req) {
			v.req.Added++
			if err := store.Update(t, &v.req); err != nil {
				return err
			}
			if _, err := work.AddIssue(t, &v.req, domain.Issue{Title: p.Title, Body: p.Body, Acceptance: p.Acceptance, Size: p.Size, Origin: "sv"}); err != nil {
				return err
			}
			continue
		}
		version := 0
		if v.req.Delegation != nil {
			version = v.req.Delegation.Version
		}
		if _, err := work.Ask(t, domain.Decision{Kind: domain.AskProposal, RequestID: v.req.ID, RunID: v.run.ID, Delegation: version, Proposal: &p,
			Question:    fmt.Sprintf("次の課題「%s」を始めますか？", p.Title),
			Why:         p.Why + "\nいま任されている範囲には含まれないため、始めずに待っています。",
			Recommend:   "approve",
			Reason:      "要求「" + v.req.Title + "」のうち、まだ確かめられていない部分に対応します。",
			Alternative: "いまの成果で十分なら、見送って要求をそのまま残すか、達成にできます。",
			Impact:      "規模の目安は " + p.Size + "（" + fmt.Sprint(domain.Points(p.Size)) + " pt）。始めると AI の使用量が発生します。",
			Options: []domain.Option{{ID: "approve", Label: "採用して始める", Effect: "課題に加えて、すぐに着手します。"},
				{ID: "reject", Label: "見送る", Effect: "始めません。要求の未確認の部分は記録に残ります。"}}}); err != nil {
			return err
		}
	}
	return nil
}

// failLinked は、失敗した実行に結び付く記録も終わらせる。
func failLinked(t *store.Tx, r domain.Run) error {
	if r.MessageID != "" {
		m, err := store.Get[domain.Message](t, r.MessageID)
		if err != nil {
			return err
		}
		m.Status = "failed"
		return store.Update(t, m)
	}
	if r.CandidateID != "" {
		c, err := store.Get[domain.Candidate](t, r.CandidateID)
		if err != nil {
			return err
		}
		c.Status, c.EndedAt = "failed", t.Now()
		return store.Update(t, c)
	}
	return nil
}

// material は、相談や照合に渡す記録。
type material struct {
	text     string
	question string
	waiting  int
	done     int
}

func (e *Engine) material(v *view) (material, error) {
	m := material{}
	var b strings.Builder
	err := e.Store.Read(func(t *store.Tx) error {
		if v.req.ID != "" {
			return describe(t, &b, v.req, v.run.IssueID)
		}
		requests, err := store.List[domain.Request](t)
		if err != nil {
			return err
		}
		for _, r := range requests[max(0, len(requests)-12):] {
			if err := describe(t, &b, r, ""); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return m, err
	}
	m.text = clip(b.String(), 60_000)
	err = e.Store.Read(func(t *store.Tx) error {
		ds, err := store.List[domain.Decision](t)
		if err != nil {
			return err
		}
		for _, d := range ds {
			if d.Status == domain.Open {
				m.waiting++
			}
		}
		is, err := store.List[domain.Issue](t)
		if err != nil {
			return err
		}
		for _, i := range is {
			if i.Status == domain.Done {
				m.done++
			}
		}
		if v.run.MessageID == "" {
			return nil
		}
		q, err := store.Get[domain.Message](t, v.run.MessageID)
		if err != nil {
			return err
		}
		m.question = q.Text
		thread, err := store.Under[domain.Message](t, q.Kind+":"+q.TargetID)
		if err != nil {
			return err
		}
		var talk strings.Builder
		for _, x := range thread[max(0, len(thread)-12):] {
			if x.ID != q.ID {
				fmt.Fprintf(&talk, "- %s: %s\n", map[string]string{"user": "利用者", "ai": "あなた"}[x.Role], clip(x.Text, 2000))
			}
		}
		if q.Kind == "decision" {
			d, err := store.Get[domain.Decision](t, q.TargetID)
			if err != nil {
				return err
			}
			fmt.Fprintf(&talk, "\n相談の対象の判断: %s（%s）\n理由: %s\n推奨の根拠: %s\n別の案が優れる条件: %s\n影響: %s\n", d.Question, statusName(d.Status), d.Why, d.Reason, d.Alternative, d.Impact)
			for _, o := range d.Options {
				fmt.Fprintf(&talk, "- %s: %s\n", o.Label, o.Effect)
			}
		}
		m.text += "\n\n## これまでの会話\n" + talk.String()
		return nil
	})
	return m, err
}

// describe は 1 つの要求の記録を文章にする。
func describe(t *store.Tx, b *strings.Builder, r domain.Request, only string) error {
	fmt.Fprintf(b, "\n### 要求 %s: %s（%s）\n%s\n", r.ID, r.Title, statusName(r.Status), clip(r.Body, 6000))
	if d := r.Delegation; d != nil {
		fmt.Fprintf(b, "任せた範囲: %s。除外: %s\n", map[string]string{domain.ScopeIssue: "依頼した課題だけ", domain.ScopeRequest: "達成に必要な追加の課題も含む"}[d.Scope], orNone(d.Exclusions))
	}
	for _, c := range r.Conditions {
		fmt.Fprintf(b, "- 目安: %s → %s（%s）\n", c.Text, c.Status, c.Basis)
	}
	issues, err := store.Under[domain.Issue](t, r.ID)
	if err != nil {
		return err
	}
	for _, i := range issues {
		if only != "" && i.ID != only {
			continue
		}
		fmt.Fprintf(b, "- 課題 %s「%s」: %s、%d pt。%s\n", i.ID, i.Title, statusName(i.Status), i.Points, i.Wait)
		if i.RunID == "" {
			continue
		}
		run, err := store.Get[domain.Run](t, i.RunID)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "  - 結果: %s（差し戻し %d 回、方法 %s）\n", orNone(run.Summary), run.Rework, run.MethodVersion)
		for _, u := range run.Unconfirmed {
			fmt.Fprintf(b, "  - 未確認: %s\n", u)
		}
		for _, c := range run.Choices {
			fmt.Fprintf(b, "  - 担当の判断: %s（理由: %s）\n", c.What, c.Why)
		}
		evidence, err := store.Under[domain.Evidence](t, run.ID)
		if err != nil {
			return err
		}
		for _, x := range evidence {
			fmt.Fprintf(b, "  - 証拠 %s（版 %s）: %s %s\n", x.Kind, short(x.Revision), x.Verdict, firstLine(x.Summary))
		}
	}
	decisions, err := store.Under[domain.Decision](t, r.ID)
	if err != nil {
		return err
	}
	for _, d := range decisions {
		fmt.Fprintf(b, "- 判断: %s → %s %s\n", d.Question, statusName(d.Status), domain.OptionLabel(d, d.Answer))
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "なし"
	}
	return s
}

func statusName(s string) string {
	if n, ok := map[string]string{domain.Considering: "検討中", domain.Adopted: "採用", domain.Achieved: "達成", domain.Declined: "見送り", domain.Todo: "未着手", domain.Running: "実行中",
		domain.Done: "完了", domain.Withdrawn: "取り下げ", domain.Open: "未回答", domain.Answered: "回答済み", domain.Void: "取消"}[s]; ok {
		return n
	}
	return s
}
