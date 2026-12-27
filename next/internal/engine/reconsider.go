package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 休止か上限のために保留した自動提案は、空きができたら、そのまま出さずに現在の版と記録で確かめ直す。

const reconsiderAfter = 30 * time.Minute // 確かめ直しに失敗した後、もう一度試すまで

// reconsider は、次に確かめ直す要求を 1 つ選んで始める。選ぶことと始めることを同じトランザクションで行う。
func (e *Engine) reconsider() error {
	var next *domain.Request
	if err := e.Store.Read(func(t *store.Tx) (err error) { next, err = work.NextHeld(t); return }); err != nil || next == nil {
		return err
	}
	return e.Store.Write(func(t *store.Tx) error {
		r, err := work.NextHeld(t)
		if err != nil || r == nil {
			return err
		}
		held := slices.Clone(r.Held)
		domain.SortHeld(held)
		run := &domain.Run{Kind: domain.KindReconsider, RequestID: r.ID, Status: domain.Running, Stage: domain.RoleAdvise, Delegation: r.Delegation.Version, StartedAt: t.Now()}
		for _, h := range held[:min(len(held), 3)] {
			run.Considers = append(run.Considers, h.Title)
		}
		if err := store.Insert(t, run); errors.Is(err, store.ErrExists) {
			return nil
		} else if err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "reconsider.started", Actor: "sv", RequestID: r.ID, RunID: run.ID, Text: r.Title})
	})
}

// dropReconsider は、AI を動かす前に休止・停止・上限などで尋ねられなくなった確かめ直しをやめる。候補は残り、再開したら新しい版で始め直す。
func (e *Engine) dropReconsider(v *view) (dropped bool, err error) {
	err = e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		if slices.ContainsFunc(v.attempts, func(a domain.Attempt) bool {
			return a.Status == domain.AttemptLive || a.Status == domain.AttemptOK
		}) { // 動かした分の結果は使う。尋ねるかどうかは、結果を扱うときにもう一度照らす
			return false, nil
		}
		room, err := work.Room(t)
		if err != nil {
			return false, err
		}
		why := domain.HeldWait(domain.HeldFacts{Settings: v.settings, Request: v.req, Room: room, Attempts: v.spent, Now: t.Now()})
		if why == "" && len(considered(v)) == 0 {
			why = "確かめ直す候補がなくなりました"
		}
		if why == "" {
			if newer, err := newerDone(t, v); err != nil {
				return false, err
			} else if newer {
				why = "別の課題が終わったため、いまの版で始め直します"
			}
		}
		if why == "" {
			return false, nil
		}
		dropped = true
		v.run.Status, v.run.Reason, v.run.Wait, v.run.RetryAt, v.run.EndedAt = domain.Cancelled, why, "", 0, t.Now()
		return true, nil
	})
	return dropped, err
}

// considered は、この実行が確かめ直す、いまも保留中の候補。
func considered(v *view) []domain.HeldProposal {
	return slices.DeleteFunc(slices.Clone(v.req.Held), func(h domain.HeldProposal) bool { return !slices.Contains(v.run.Considers, h.Title) })
}

func heldText(hs []domain.HeldProposal) string {
	var b strings.Builder
	for _, h := range hs {
		fmt.Fprintf(&b, "- %s\n  - 内容: %s\n  - 確かめ方: %s\n  - 挙げた理由: %s\n  - 挙げたときの版: %s（%s）\n", h.Title, clip(h.Body, 3000), clip(h.Acceptance, 1500), clip(h.Why, 1500),
			short(h.Revision), time.UnixMilli(h.At).Format("2006-01-02 15:04"))
	}
	return b.String()
}

// current は、元の枝の現在の版に、この要求の未反映の成果を合わせた版。合わせられなければ、最後の成果の版を使う。
func (e *Engine) current(ctx context.Context, v *view, head string) (string, error) {
	var issues []domain.Issue
	if err := e.Store.Read(func(t *store.Tx) (err error) { issues, err = store.Under[domain.Issue](t, v.run.RequestID); return }); err != nil {
		return "", err
	}
	var revisions []string
	for _, i := range issues {
		if i.Status == domain.Done && i.Revision != "" {
			revisions = append(revisions, i.Revision)
		}
	}
	base, conflict, err := e.Git.Merge(ctx, mirror, head, revisions, "提案を確かめ直す版")
	if err != nil {
		return "", err
	}
	if conflict != nil {
		return revisions[len(revisions)-1], nil // 元の枝の版は依頼に書き添える
	}
	if base == head || slices.Contains(revisions, base) {
		return base, nil
	}
	return base, e.Git.Pin(ctx, mirror, base, "reconsider/"+v.run.ID)
}

// newerDone は、確かめ直しを始めた後に終わった課題があるか。その成果は、読む版と記録に入っていないことがある。
func newerDone(t *store.Tx, v *view) (bool, error) {
	issues, err := store.List[domain.Issue](t)
	return slices.ContainsFunc(issues, func(i domain.Issue) bool { return i.Status == domain.Done && i.EndedAt >= v.run.StartedAt }), err
}

// reconsidered は、確かめ直した候補を保留から外す。at は、そのうち最も古い候補を挙げた時刻になる。
// 確かめ直す間に課題が終わっていたら、その結果を見ていないので何も変えずに false を返す。
func reconsidered(t *store.Tx, v *view, at *int64) (bool, error) {
	if newer, err := newerDone(t, v); err != nil || newer {
		return false, err
	}
	hs := considered(v)
	for _, h := range hs {
		*at = min(*at, h.At)
	}
	v.req.Held = slices.DeleteFunc(v.req.Held, func(h domain.HeldProposal) bool { return slices.Contains(v.run.Considers, h.Title) })
	v.req.HeldUntil = 0
	return true, store.Update(t, &v.req)
}

// noteDropped は、確かめ直した結果、出さないことにした候補を記録に残す。
func noteDropped(t *store.Tx, v *view) error {
	issues, err := store.Under[domain.Issue](t, v.req.ID)
	if err != nil {
		return err
	}
	open, err := work.OpenDecisions(t, v.req.ID)
	if err != nil {
		return err
	}
	for _, title := range v.run.Considers {
		k := titleKey(title)
		if slices.ContainsFunc(v.req.Held, func(h domain.HeldProposal) bool { return titleKey(h.Title) == k }) ||
			slices.ContainsFunc(open, func(d domain.Decision) bool { return d.Proposal != nil && titleKey(d.Proposal.Title) == k }) ||
			slices.ContainsFunc(issues, func(i domain.Issue) bool { return titleKey(i.Title) == k }) {
			continue
		}
		if err := t.Emit(domain.Event{Kind: "proposal.dropped", Actor: "sv", RequestID: v.req.ID, RunID: v.run.ID, Text: title}); err != nil {
			return err
		}
	}
	return nil
}

// verified は、ほかの課題と出荷検証が、どの版で何を確かめたか。すでに確かめたことを、もう一度仕事にしないために渡す。
func verified(t *store.Tx, v *view) (string, error) {
	var b strings.Builder
	requests, err := store.List[domain.Request](t)
	if err != nil {
		return "", err
	}
	names := map[string]string{}
	for _, r := range requests {
		names[r.ID] = r.Title
	}
	issues, err := store.List[domain.Issue](t)
	if err != nil {
		return "", err
	}
	issues = slices.DeleteFunc(issues, func(i domain.Issue) bool { return i.Status != domain.Done || i.RequestID == v.req.ID })
	slices.SortStableFunc(issues, func(a, b domain.Issue) int { return int(b.EndedAt - a.EndedAt) })
	b.WriteString("\n#### ほかの要求の、終わった課題（新しい順、最大 20 件）\n")
	for _, i := range issues[:min(len(issues), 20)] {
		fmt.Fprintf(&b, "- %s「%s」（要求「%s」）: 対象の版 %s、%s\n", i.ID, i.Title, names[i.RequestID], short(i.Revision), mergedName(i))
		run, err := store.Get[domain.Run](t, i.RunID)
		if err != nil {
			return "", err
		}
		if run.Suite != nil {
			fmt.Fprintf(&b, "  - 受入テストで確かめた範囲: %s\n", orNone(clip(strings.Join(run.Suite.Cases, "、"), 1000)))
		}
		evidence, err := store.Under[domain.Evidence](t, run.ID)
		if err != nil {
			return "", err
		}
		for _, kind := range []string{domain.EvidenceAfter, domain.EvidenceReview} {
			if x := domain.Find(evidence, *run, kind); x != nil {
				fmt.Fprintf(&b, "  - %s: %s %s\n", map[string]string{domain.EvidenceAfter: "提出版の受入テスト", domain.EvidenceReview: "独立レビュー"}[kind], x.Verdict, firstLine(x.Summary))
			}
		}
		for _, x := range evidence {
			if x.Kind != domain.EvidenceProbe || x.Revision != run.Revision {
				continue
			}
			for _, p := range x.Probes {
				fmt.Fprintf(&b, "  - 追加検証 %s「%s」: %s／未確認の範囲 %s\n", domain.ProbeName(p.Kind), p.Aim, x.Verdict, clip(orNone(p.Uncovered), 300))
			}
		}
		for _, u := range run.Unconfirmed {
			fmt.Fprintf(&b, "  - 未確認: %s\n", clip(u, 400))
		}
	}
	if len(issues) == 0 {
		b.WriteString("- 記録はありません\n")
	}
	candidates, err := store.List[domain.Candidate](t)
	if err != nil {
		return "", err
	}
	b.WriteString("\n#### 出荷検証（新しい順、最大 5 件）\n")
	for n, c := range slices.Backward(candidates) {
		if n < len(candidates)-5 {
			break
		}
		state := map[string]string{"checking": "検査中（結果はまだ無い）", "passed": "合格", "failed": "不合格"}[c.Status]
		if c.Published {
			state += "、元の枝に反映済み"
		}
		if c.Stale != "" {
			state += "、いまの対象とは違う（" + c.Stale + "）"
		}
		var items []string
		for _, i := range c.Issues {
			items = append(items, "「"+i.Title+"」"+short(i.Revision))
		}
		fmt.Fprintf(&b, "- %s: 対象の版 %s（元の枝 %s に合わせたもの）、%s\n  - 含む課題: %s\n  - 掛けた検査: 各課題の受入テスト、設定した検査 %s\n", c.ID, short(c.Revision), short(c.Base), state, strings.Join(items, "、"), orNone(c.Check.Command))
		if run, err := store.Get[domain.Run](t, c.RunID); err != nil {
			return "", err
		} else if run.Summary != "" {
			fmt.Fprintf(&b, "  - 結果: %s\n", firstLine(run.Summary))
		}
	}
	if len(candidates) == 0 {
		b.WriteString("- 記録はありません\n")
	}
	var waiting strings.Builder
	for _, r := range requests {
		if r.ID == v.req.ID {
			continue
		}
		open, err := work.OpenDecisions(t, r.ID)
		if err != nil {
			return "", err
		}
		for _, d := range open {
			if d.Proposal != nil {
				fmt.Fprintf(&waiting, "- 「%s」（要求「%s」、未回答）\n", d.Proposal.Title, r.Title)
			}
		}
		for _, h := range r.Held {
			fmt.Fprintf(&waiting, "- 「%s」（要求「%s」、保留中）\n", h.Title, r.Title)
		}
	}
	if waiting.Len() > 0 {
		b.WriteString("\n#### ほかの要求で、すでに挙がっている提案\n" + waiting.String())
	}
	return clip(b.String(), 24_000), nil
}
