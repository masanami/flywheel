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
			if len(f.Issues) > 0 && !slices.ContainsFunc(f.Issues, func(i domain.Issue) bool { return i.Status != domain.Withdrawn && i.Restores == "" }) {
				return work.Decline(t, r) // 取り下げた課題の変更を、元へ戻し終えた
			}
			r.Assess = false
			return store.Update(t, r)
		case domain.AssessReuse:
			basis := "提出版 " + short(last.Revision) + " が受入テストに合格し、別モデルのレビューで今回直す問題は残っていません"
			if last.Version > 0 {
				basis = fmt.Sprintf("Latest の版 %d（%s）が、必須の受入基準をすべて満たしていると、独立した担当が確かめました", last.Version, short(last.Revision))
			}
			if x := last.Accepted; x != nil {
				basis = fmt.Sprintf("提出版 %s が受入テストに合格しました。別モデルのレビューの指摘 %d 件は直っておらず、利用者が残存リスクとして受け入れました", short(last.Revision), len(x.Risks))
			}
			if n := len(last.Breaches); n > 0 { // 残した違反の報告を、満たしたことにしない
				basis += fmt.Sprintf("。受入条件の違反の報告 %d 件は、主目的を妨げないと判断し、直さずに残しています", n)
			}
			if n, err := waitingFindings(t, id); err != nil {
				return err
			} else if n > 0 {
				basis += fmt.Sprintf("。後で直す指摘 %d 件を後続候補に残しています", n)
			}
			r.Conditions = []domain.Condition{{Text: r.Title, Status: "met", Basis: basis}}
			return work.Achieve(t, r, "sv")
		case domain.AssessReview:
			return begin(t, domain.KindAssess, r)
		}
		return nil
	})
}

// waitingFindings は、利用者がまだ採否を決めていない、レビューの指摘の後続候補の数。
func waitingFindings(t *store.Tx, requestID string) (int, error) {
	kept, err := work.KeptFindings(t, requestID)
	return len(slices.DeleteFunc(kept, func(d domain.Decision) bool { return d.Status != domain.Kept })), err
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

// advise は、整理・照合・提案・振り返りを 1 回の依頼で行い、結果を記録する。
func (e *Engine) advise(ctx context.Context, v *view) error {
	if v.run.Kind == domain.KindReconsider {
		if dropped, err := e.dropReconsider(v); dropped || err != nil {
			return err
		}
	}
	if v.run.Kind == domain.KindChoose {
		if dropped, err := e.dropChoose(v); dropped || err != nil {
			return err
		}
	}
	if held, err := e.hold(v); held || err != nil {
		return err
	}
	if v.run.MethodVersion == "" {
		return e.pinAdvise(ctx, v)
	}
	if v.ask() != nil {
		return e.waiting(v, "", domain.Wait{Kind: domain.WaitDecision, Text: "あなたの判断を待っています"})
	}
	dir := e.path("work", v.run.ID, "repo")
	refs := e.refDirs(v.run.Refs)
	a, err := e.ensure(ctx, v, job{role: domain.RoleAdvise, slot: "ai", revision: v.run.Base,
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, v.run.Base, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			m, err := e.material(v)
			if err != nil {
				return aiCall{}, err
			}
			task := map[string]any{"role": domain.RoleAdvise, "kind": v.run.Kind, "title": v.req.Title, "body": v.req.Body, "waiting": m.waiting, "done": m.done, "held": considered(v)}
			if v.run.Kind == domain.KindPlan {
				if err := e.noteParallel(v, m.parallel); err != nil {
					return aiCall{}, err
				}
				task["peers"] = m.peers
			}
			if v.run.Kind == domain.KindChoose {
				task["title"], task["body"], task["options"] = v.issue.Title, v.issue.Body, v.run.Pick.Basis
			}
			if o := v.message.Order; o != nil {
				task["title"], task["body"], task["text"] = o.Title, o.Body, o.Reason
			}
			return aiCall{prompt: advisePrompt(v, m, refs), workDir: dir, readDirs: refPaths(refs), access: "read", task: task}, nil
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
		return e.waiting(v, "", domain.Wait{Kind: domain.WaitSetup, Text: err.Error()})
	}
	if v.run.RetryAt > time.Now().UnixMilli() {
		return nil
	}
	head, err := e.head(ctx, v.settings)
	base := head
	var top *domain.Version
	if err == nil && v.settings.Integration == domain.FlowLatest {
		top, err = e.newest()
	}
	if top != nil { // 最新の版には、完了した成果がすべて入っている
		base = top.Revision
	} else if err == nil && (v.run.Kind == domain.KindReconsider || v.run.Kind == domain.KindResearch && v.req.ID != "") { // 仕事についての調査では、未反映の成果も読む
		base, err = e.current(ctx, v, head)
	}
	var refs []domain.Ref
	if err == nil {
		refs, err = e.pinRefs(ctx, v.settings)
	}
	if err != nil {
		return e.waiting(v, "", domain.Wait{Kind: domain.WaitRetry, Text: "読む版を用意できません。時間を置いてやり直します: " + firstLine(err.Error()), RetryAt: time.Now().Add(15 * time.Second).UnixMilli()})
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		r.Head = head
		r.Method, r.MethodVersion, r.Base, r.Refs, r.Status, r.Wait, r.RetryAt = m.Name, m.Version, base, refs, domain.Running, "", 0
		if v.run.Kind == domain.KindAssess && top == nil {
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
	Summary  string       `json:"summary"`
	Parallel *parallelOut `json:"parallel"`
}

type adviceOut struct {
	Summary    string             `json:"summary"`
	Conditions []domain.Condition `json:"conditions"`
	Next       []nextOut          `json:"next"`
}

type nextOut struct {
	domain.Proposal
	Same      string `json:"same"`      // 同じ仕事を残している後続候補
	Candidate int    `json:"candidate"` // 確かめ直した候補の番号。1 から。無ければ 0

	held *domain.HeldProposal // 確かめ直した、元の保留中の候補
}

// titleKey は、題名が同じ仕事かを比べる値。勝手に始めないための比較なので、空白と大文字小文字の違いは同じとみなす。
func titleKey(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }

type consultOut struct {
	Reply string        `json:"reply"`
	Draft *domain.Draft `json:"draft"`

	Change *domain.Change `json:"change"`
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
			if why, err := addPlanned(t, *r, &v.req, out); err != nil {
				return false, err
			} else if why != "" {
				return true, askStuck(t, v, domain.RoleAdvise, "要求を課題に分けられませんでした", why+"\n"+out.Summary, nil)
			}
			return done(out.Summary + parallelNote(r.Parallel, out.Parallel))
		case domain.KindConsult:
			var out consultOut
			if len(a.Output) == 0 { // 決めた形にならなかった応答は、文章だけを使う
				out.Reply = a.Text
			} else if err := json.Unmarshal(a.Output, &out); err != nil {
				return false, err
			}
			m := v.message
			m.Status = "answered"
			if err := store.Update(t, &m); err != nil {
				return false, err
			}
			draft, note, err := attachable(t, out.Draft)
			if err != nil {
				return false, err
			}
			change, why, err := e.attachChange(t, m, out.Change)
			if err != nil {
				return false, err
			}
			note = strings.TrimSpace(note + "\n" + why)
			if err := store.Insert(t, &domain.Message{Kind: m.Kind, TargetID: m.TargetID, ConversationID: m.ConversationID, Role: "ai", Text: out.Reply, Draft: draft, Change: change, Reason: note, At: t.Now()}); err != nil {
				return false, err
			}
			return done(out.Reply)
		case domain.KindChoose:
			summary, err := applyChoice(t, v, a)
			if err != nil {
				return false, err
			}
			return done(summary)
		case domain.KindResearch, domain.KindDocument:
			if v.settings.Paused || v.req.Paused { // 停止の後には、結果を取り込まず、業務知識にも書かない。再開したら続ける
				return false, nil
			}
			summary, err := e.concludeOrder(t, v, a)
			if err != nil {
				return false, err
			}
			return done(summary)
		}
		var out adviceOut
		if err := json.Unmarshal(a.Output, &out); err != nil {
			return false, err
		}
		if r.Kind == domain.KindAssess {
			if v.req.Status != domain.Adopted {
				return done(out.Summary)
			}
			issues, err := store.Under[domain.Issue](t, v.req.ID)
			if err != nil {
				return false, err
			}
			if domain.AssessStale(*r, issues) { // 印を残し、加わった課題が終わってから照合し直す
				return done("照合の途中で課題が加わったため、この結果は使わず、その課題が終わってから照合し直します")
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
		next, hs := out.Next, considered(v)
		var keep []domain.HeldProposal
		if r.Kind == domain.KindReconsider {
			if len(hs) == 0 {
				return done("確かめ直す候補がなくなったため、この結果は使いませんでした")
			}
			if newer, err := newerDone(t, v); err != nil {
				return false, err
			} else if newer {
				return done("確かめ直す間に別の課題が終わったため、この結果は使わず、いまの記録で確かめ直します")
			}
			titles, declined, _, err := existing(t, v)
			if err != nil {
				return false, err
			}
			next, keep = matchHeld(v, hs, next, append(titles, declined...))
			if err := release(t, v); err != nil {
				return false, err
			}
		}
		left, err := suggest(t, v, next)
		if err != nil {
			return false, err
		}
		if r.Kind == domain.KindReconsider {
			if err := putBack(t, v, keep, len(next) > 0 || len(hs) < len(r.Considers)); err != nil {
				return false, err
			}
			for _, h := range keep {
				left += "\n- 「" + h.Title + "」は、答えの番号や題名がほかの仕事と重なるか食い違い、どの候補への答えか決められないため、保留に残します。"
			}
			if err := noteDropped(t, v, hs, next); err != nil {
				return false, err
			}
		}
		return done(strings.TrimSpace(out.Summary + left))
	})
}

// addPlanned は計画の課題を作る。作れない計画なら理由を返す。
func addPlanned(t *store.Tx, run domain.Run, r *domain.Request, out planOut) (string, error) {
	if len(out.Issues) == 0 || len(out.Issues) > 12 {
		return fmt.Sprintf("課題の数が %d 件です（1〜12 件で分けます）", len(out.Issues)), nil
	}
	known := map[string]bool{}
	for _, p := range out.Issues {
		if strings.TrimSpace(p.Title) == "" || known[p.Key] {
			return "課題の題名か識別子が正しくありません", nil
		}
		if clash, err := foreign(t, run.Parallel, p.Key); clash || err != nil {
			return "課題の識別子が、並行している要求の課題の ID と重なっています", err
		}
		for _, d := range p.DependsOn {
			if known[d] {
				continue
			}
			// 前か、すでにある課題だけを指せて、すでにある課題はこの計画の課題を待たないので、循環しない。
			if ok, err := foreign(t, run.Parallel, d); err != nil {
				return "", err
			} else if !ok {
				return "「" + p.Title + "」の先行課題が、前に並んでいないか、照合した要求の課題ではありません", nil
			}
		}
		known[p.Key] = true
	}
	if why, err := checkParallel(t, *r, run.Parallel, out.Parallel, known); why != "" || err != nil {
		return why, err
	}
	made, order := map[string]*domain.Issue{}, []string{}
	for _, p := range out.Issues {
		deps := []string{}
		for _, d := range p.DependsOn {
			if i := made[d]; i != nil {
				d = i.ID
			}
			deps = append(deps, d)
		}
		i, err := work.AddIssue(t, r, domain.Issue{Title: p.Title, Body: p.Body, Acceptance: p.Acceptance, Size: p.Size, DependsOn: deps, Origin: "sv"})
		if err != nil {
			return "", err
		}
		made[p.Key], order = i, append(order, p.Key)
	}
	if err := reconcile(t, r, out.Parallel, order, made); err != nil {
		return "", err
	}
	r.Planned, r.Conditions = true, []domain.Condition{}
	for _, c := range out.Conditions {
		basis := "今回の課題で確かめます"
		if !c.Covered {
			basis = "今回の課題の後も残ります"
		}
		r.Conditions = append(r.Conditions, domain.Condition{Text: c.Text, Status: domain.Unknown, Basis: basis})
	}
	if r.Acceptance != "" { // 計画に書き漏らしがあっても、合意した条件を達成の目安から落とさない
		r.Conditions = append(r.Conditions, domain.Condition{Text: "合意した受入条件: " + r.Acceptance, Status: domain.Unknown, Basis: "課題が終わってから照合します"})
	}
	return "", store.Update(t, r)
}

// existing は、この要求にすでにある仕事の題名。titles は課題・尋ねている提案・後続候補、declined は見送った提案。
func existing(t *store.Tx, v *view) (titles, declined []string, kept []domain.Decision, err error) {
	issues, err := store.Under[domain.Issue](t, v.req.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	supervising := v.run.Kind == domain.KindAssess || v.run.Kind == domain.KindReconsider
	for _, i := range issues {
		titles = append(titles, titleKey(i.Title))
		if i.Accepted != nil && supervising { // 受け入れたリスクを、頼まれないまま直し始めない
			for _, x := range i.Accepted.Risks {
				titles = append(titles, titleKey(x.Title))
			}
		}
	}
	all, err := store.Under[domain.Decision](t, v.req.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, d := range all {
		switch {
		case d.Proposal == nil || d.FindingKey != "":
		case d.Status == domain.Open:
			titles = append(titles, titleKey(d.Proposal.Title))
		case d.Status == domain.Answered && d.Answer == "reject":
			declined = append(declined, titleKey(d.Proposal.Title))
		}
	}
	kept, err = work.KeptFindings(t, v.req.ID) // 後続候補は、利用者が採るまで課題にしない
	for _, d := range kept {
		titles = append(titles, titleKey(d.Proposal.Title))
	}
	return titles, declined, kept, err
}

// suggest は次の課題の案を扱う。委譲に含まれるなら加え、含まれないなら提案として答えを待つ。
// 利用者が頼んでいない提案は、休止中か上限なら保留する。SV が要らないと確かめた案は出さず、その理由を返す。
func suggest(t *store.Tx, v *view, next []nextOut) (string, error) {
	asked := v.run.Kind == domain.KindPropose
	titles, declined, kept, err := existing(t, v)
	if err != nil {
		return "", err
	}
	var left strings.Builder
	next = slices.Clone(next)
	domain.SortByNeed(next, func(n nextOut) domain.Proposal { return n.Proposal })
	next = slices.DeleteFunc(next, func(n nextOut) bool {
		if n.Unneeded() {
			fmt.Fprintf(&left, "\n- 「%s」は提案しません（%s）。%s", strings.TrimSpace(n.Title), standingName(n.Standing), clip(n.Checked, 600))
		}
		return n.Unneeded()
	})
	first := v.run.Kind == domain.KindReconsider
	for _, n := range next[:min(len(next), 3)] {
		p := n.Proposal
		p.Title = strings.TrimSpace(p.Title)
		if p.Title == "" || slices.Contains(titles, titleKey(p.Title)) ||
			slices.ContainsFunc(kept, func(d domain.Decision) bool { return d.ID == n.Same }) {
			continue
		}
		titles = append(titles, titleKey(p.Title))
		if domain.Points(p.Size) == 0 {
			p.Size = "S"
		}
		if !asked && (v.req.Status == domain.Declined || slices.Contains(declined, titleKey(p.Title))) { // 見送った要求や提案を、頼まれないまま聞き直さず、始めもしない
			continue
		}
		// 同じ仕事を保留していたら、新しい記録に基づく内容に置き換える。最初に挙げた時刻は引き継ぐ。
		h, had := domain.HeldProposal{Proposal: p, At: t.Now()}, len(v.req.Held)
		if n.held != nil {
			h.At = n.held.At
		}
		v.req.Held = slices.DeleteFunc(v.req.Held, func(x domain.HeldProposal) bool {
			if titleKey(x.Title) != titleKey(p.Title) {
				return false
			}
			h.At = x.At
			return true
		})
		// 聞かずに加えるのは、いまの委譲で頼んだ照合が、新しく挙げた案だけ。
		// 一度保留した案は、保留した後の委譲や出どころによらず、いつも尋ねる。依頼した後に委譲が変わったときも、AI は新しい除外事項を知らないので尋ねる。
		fresh := v.run.Kind == domain.KindAssess && len(v.req.Held) == had
		if d := v.req.Delegation; fresh && d != nil && d.Version == v.run.Delegation && domain.MayAdd(v.settings, v.req) {
			v.req.Added++
			if err := store.Update(t, &v.req); err != nil {
				return "", err
			}
			if _, err := work.AddIssue(t, &v.req, domain.Issue{Title: p.Title, Body: p.Body, Acceptance: p.Acceptance, Size: p.Size, Origin: "sv", Auto: true}); err != nil {
				return "", err
			}
			first = false
			continue
		}
		if len(v.req.Held) != had {
			if err := store.Update(t, &v.req); err != nil {
				return "", err
			}
		}
		if asked {
			if _, err := work.Propose(t, v.req, v.run, p, domain.OriginUser); err != nil {
				return "", err
			}
			continue
		}
		if _, err := work.Offer(t, &v.req, v.run, h, first); err != nil {
			return "", err
		}
		first = false
	}
	return left.String(), nil
}

func standingName(s string) string {
	return map[string]string{domain.StandingResolved: "すでに解決しています", domain.StandingDuplicate: "確認済みの範囲と重なります", domain.StandingObserve: "実際の利用の観察で足ります"}[s]
}

// failLinked は、失敗した実行に結び付く記録も終わらせる。
func failLinked(t *store.Tx, r domain.Run) error {
	if r.Kind == domain.KindResearch || r.Kind == domain.KindDocument {
		m, err := store.Get[domain.Message](t, r.MessageID)
		if err != nil {
			return err
		}
		return work.Tell(t, *m, orderName(*m.Order)+"を終えられませんでした。\n"+clip(strings.TrimSpace(r.Reason), 1000), domain.Report{Status: domain.Failed})
	}
	if r.Kind == domain.KindChoose {
		i, err := store.Get[domain.Issue](t, r.IssueID)
		if err != nil {
			return err
		}
		if i.Status != domain.Todo { // 選ぶ間に終わった課題は変えない
			return nil
		}
		i.Pick = &domain.MethodPick{Reason: "SV が開発方法を選べませんでした。" + firstLine(r.Reason), Fallback: true, Basis: r.Pick.Basis, RunID: r.ID, At: t.Now()}
		i.Wait, i.WaitKind = "", ""
		return store.Update(t, i)
	}
	if r.MessageID != "" { // 会話へ渡す前に進めなくなった発言。渡した後の失敗は failChat が扱う
		m, err := store.Get[domain.Message](t, r.MessageID)
		if err != nil {
			return err
		}
		m.Status, m.Cause, m.Reason = "failed", domain.CauseUnsent, "発言は届いていません。（"+firstLine(r.Reason)+"）"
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

// fact は、判断に要る記録の 1 まとまり。
type fact struct{ title, text string }

// material は、相談や照合に渡す記録。
type material struct {
	facts    []fact
	question string
	overview string // 相談だけ。仕事の一覧
	waiting  int
	done     int

	parallel *domain.Parallel // 計画だけ。others に抜粋した、並行する要求
	peers    []peer
	others   string
}

// text は記録の全体。
func (m material) text() string {
	var b strings.Builder
	for _, f := range m.facts {
		b.WriteString(f.text)
	}
	return b.String()
}

const maxFacts = 60_000 // 渡す記録の合計の長さ

func (e *Engine) material(v *view) (material, error) {
	m := material{question: v.message.Text}
	chat := v.run.Kind == domain.KindConsult
	err := e.Store.Read(func(t *store.Tx) error {
		requests, only := []domain.Request{v.req}, v.run.IssueID
		if v.req.ID == "" {
			var err error
			if requests, err = store.List[domain.Request](t); err != nil {
				return err
			}
			requests, only = requests[max(0, len(requests)-12):], ""
		}
		left := maxFacts
		for _, r := range requests {
			var b strings.Builder
			if err := describe(t, &b, r, only); err != nil {
				return err
			}
			if left <= 0 {
				break
			}
			text := clip(b.String(), left)
			left -= len(text)
			m.facts = append(m.facts, fact{"要求 " + r.ID, text})
		}
		ds, err := store.List[domain.Decision](t)
		if err != nil {
			return err
		}
		for _, d := range ds {
			if d.Status == domain.Open {
				m.waiting++
			}
		}
		if chat {
			all, err := overview(t)
			if err != nil {
				return err
			}
			m.facts, m.overview = append(m.facts, fact{"仕事の一覧（いまの状態）", all}), all
			asked, err := orders(t, v.message)
			if err != nil {
				return err
			}
			if asked != "" {
				m.facts = append(m.facts, fact{"この会話から利用者が出した依頼と結果", asked})
			}
			if v.message.Kind == "improve" {
				more, err := e.improveFacts(t, v.message)
				if err != nil {
					return err
				}
				m.facts = append(m.facts, more...)
			}
		}
		if !chat && v.run.Kind != domain.KindPlan && v.run.Kind != domain.KindDocument && v.run.Kind != domain.KindChoose {
			known, err := verified(t, v)
			if err != nil {
				return err
			}
			m.facts = append(m.facts, fact{"確認済みの範囲", known})
		}
		if v.run.Kind == domain.KindPlan {
			if m.others, m.peers, m.parallel, err = peerFacts(t, v.req.ID); err != nil {
				return err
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
		if q := v.message; q.Kind == "decision" {
			d, err := store.Get[domain.Decision](t, q.TargetID)
			if err != nil {
				return err
			}
			var b strings.Builder
			fmt.Fprintf(&b, "%s（%s）\n理由: %s\n推奨の根拠: %s\n別の案が優れる条件: %s\n影響: %s\n", d.Question, statusName(d.Status), domain.OwnWhy(*d), d.Reason, d.Alternative, d.Impact)
			for _, o := range d.Options {
				fmt.Fprintf(&b, "- %s: %s\n", o.Label, o.Effect)
			}
			m.facts = append(m.facts, fact{"相談の対象の判断", b.String()})
		}
		if !chat { // 会話のやり取りは、調査や記録の担当に渡さない
			return nil
		}
		past, err := e.carried(t, v.message)
		if past != "" {
			m.facts = append(m.facts, fact{"以前の相談", past})
		}
		return err
	})
	return m, err
}

// carried は、会話が分かれる前の版で残した相談のやり取り。それを引き継ぐ会話の、最初の依頼にだけ添える。
func (e *Engine) carried(t *store.Tx, q domain.Message) (string, error) {
	if q.ID == "" {
		return "", nil
	}
	first, err := store.Get[domain.Message](t, q.Thread())
	if err != nil || !first.Carry {
		return "", err
	}
	all, err := store.Under[domain.Message](t, q.Kind+":"+q.TargetID)
	if err != nil {
		return "", err
	}
	all = slices.DeleteFunc(all, func(x domain.Message) bool { return x.ConversationID != "" || x.Status == "pending" }) // まだ渡していない相談は、この会話の発言になる
	var b strings.Builder
	for _, x := range all[max(0, len(all)-12):] {
		fmt.Fprintf(&b, "- %s: %s\n", map[string]string{"user": "利用者", "ai": "あなた"}[x.Role], clip(x.Text, 2000))
	}
	return b.String(), nil
}

// describe は 1 つの要求の記録を文章にする。
func describe(t *store.Tx, b *strings.Builder, r domain.Request, only string) error {
	fmt.Fprintf(b, "\n### 要求 %s: %s（%s）\n%s\n", r.ID, r.Title, statusName(r.Status), clip(r.Body, 6000))
	if r.Acceptance != "" {
		fmt.Fprintf(b, "合意した受入条件:\n%s\n", clip(r.Acceptance, 6000))
	}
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
		if i.Status == domain.Done && i.Revision != "" {
			fmt.Fprintf(b, "  - 成果の版 %s（%s）\n", short(i.Revision), mergedName(i))
		}
		if a := i.Accepted; a != nil {
			fmt.Fprintf(b, "  - 利用者が残存リスクを受け入れて完了（判断 %s、版 %s）。直っていないが、直す課題は利用者が頼むまで始めない。%s\n", a.Decision, short(a.Revision), clip(a.Note, 1000))
			for _, x := range a.Risks {
				fmt.Fprintf(b, "    - 残存リスク「%s」: %s（条件: %s）\n", x.Title, clip(x.Impact, 600), clip(x.Condition, 600))
			}
		}
		for _, x := range i.Breaches {
			fmt.Fprintf(b, "  - 受入条件の指摘「%s」を直さずに完了（版 %s、%s）。%s残る影響: %s（条件: %s）\n", x.Title, short(x.Revision), actionName(x.Outcome), strings.TrimSpace(breachNote(x)), clip(x.Remaining, 600), clip(x.Condition, 600))
		}
		if i.RunID == "" {
			continue
		}
		run, err := store.Get[domain.Run](t, i.RunID)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "  - 結果: %s（差し戻し %d 回、方法 %s）\n", orNone(run.Summary), run.Rework, run.MethodVersion)
		for _, u := range run.Unconfirmed {
			fmt.Fprintf(b, "  - 未確認: %s\n", clip(u, 2000))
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
			if x.Kind == domain.EvidenceAfter && run.Suite != nil && x.Suite == run.Suite.Hash {
				fmt.Fprintf(b, "    - 確かめた範囲: %s\n", orNone(clip(strings.Join(run.Suite.Cases, "、"), 1500)))
			}
			for _, p := range x.Probes {
				fmt.Fprintf(b, "    - %s「%s」: 通常想定する条件 %s／耐性試験の仮定 %s／未確認の範囲 %s\n", domain.ProbeName(p.Kind), p.Aim, clip(p.Normal, 300), clip(orNone(p.Assumed), 300), clip(p.Uncovered, 300))
			}
			for _, c := range x.Calls {
				fmt.Fprintf(b, "    - 指摘「%s」: %s（%s）\n", c.Title, actionName(c.Outcome), clip(c.Reason, 600))
			}
		}
	}
	decisions, err := store.Under[domain.Decision](t, r.ID)
	if err != nil {
		return err
	}
	for _, d := range decisions {
		if d.Status == domain.Kept {
			fmt.Fprintf(b, "- 後続候補 %s「%s」: 利用者が採るまで始めない。%s\n  %s\n", d.ID, d.Proposal.Title, clip(d.Why, 1000), clip(d.Impact, 1000))
			continue
		}
		if d.Kind == domain.AskConflict && d.Status == domain.Answered { // 条件を改めたことがあるので、決めた内容まで伝える
			fmt.Fprintf(b, "- 利用者が決めたこと（元の条件と食い違うときは、こちらを優先する）: %s\n", domain.Ruling(d))
			continue
		}
		fmt.Fprintf(b, "- 判断: %s → %s %s\n", d.Question, statusName(d.Status), domain.OptionLabel(d, d.Answer))
	}
	for _, a := range r.Adjusted {
		fmt.Fprintf(b, "- 並行する要求 %s との調整: %s\n", a.RequestID, a.Note)
	}
	for _, h := range r.Held {
		fmt.Fprintf(b, "- 保留中の自動提案「%s」: まだ利用者に尋ねていない（版 %s のときに挙げた）\n", h.Title, short(h.Revision))
	}
	return nil
}

func mergedName(i domain.Issue) string {
	switch {
	case i.Merged:
		return "元の枝に反映済み"
	case i.Stand != nil && i.Stand.State == domain.StandUnsure:
		return "元の枝に反映済みか要確認"
	case i.Version > 0:
		return fmt.Sprintf("Latest の版 %d で受入に合格、元の枝に未反映", i.Version)
	}
	return "元の枝に未反映"
}

func actionName(a string) string {
	return map[string]string{domain.ActNow: "今回直す", domain.ActLater: "後で直す", domain.ActNone: "対応しない", domain.ActAsk: "利用者の判断が必要"}[a]
}

func orNone(s string) string {
	if s == "" {
		return "なし"
	}
	return s
}

func statusName(s string) string {
	if n, ok := map[string]string{domain.Considering: "検討中", domain.Adopted: "採用", domain.Achieved: "達成", domain.Declined: "見送り", domain.Todo: "未着手", domain.Running: "実行中",
		domain.Done: "完了", domain.Withdrawn: "取り下げ", domain.Open: "未回答", domain.Answered: "回答済み", domain.Void: "取消", domain.Kept: "後続候補"}[s]; ok {
		return n
	}
	return s
}
