package engine

import (
	"cmp"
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
	return slices.DeleteFunc(slices.Clone(v.req.Held), func(h domain.HeldProposal) bool { return !v.considers(h.Title) })
}

func (v *view) considers(title string) bool {
	return slices.ContainsFunc(v.run.Considers, func(x string) bool { return titleKey(x) == titleKey(title) })
}

func heldText(v *view) string {
	var b strings.Builder
	for _, h := range considered(v) {
		n := slices.IndexFunc(v.run.Considers, func(x string) bool { return titleKey(x) == titleKey(h.Title) }) + 1
		fmt.Fprintf(&b, "- 番号 %d: %s\n  - 内容: %s\n  - 確かめ方: %s\n  - 挙げた理由: %s\n  - 挙げたときの版: %s（%s）\n", n, h.Title, clip(h.Body, 3000), clip(h.Acceptance, 1500), clip(h.Why, 1500),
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
	var ids, revisions []string
	for _, i := range issues {
		if i.Status == domain.Done && i.Revision != "" {
			ids, revisions = append(ids, i.ID), append(revisions, i.Revision)
		}
	}
	base, err := e.combine(ctx, head, ids, "提案を確かめ直す版")
	var clash clashed
	var held unsure
	switch {
	case errors.As(err, &clash):
		return revisions[len(revisions)-1], nil // 元の枝の版は依頼に書き添える
	case errors.As(err, &held): // 反映済みか決まるまで、推測で合わせた版では確かめ直さない
		return "", err
	case err != nil:
		return "", err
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

// unclear は、どの候補への答えかを決められないこと。
const unclear = -2

// candidate は、答えが Considers の何番目の候補を指すか。どの候補の番号も題名も無ければ -1。
func (v *view) candidate(n nextOut) int {
	named := slices.IndexFunc(v.run.Considers, func(x string) bool { return titleKey(x) == titleKey(n.Title) })
	switch i := n.Candidate - 1; {
	case n.Candidate == 0:
		return named
	case i < 0 || i >= len(v.run.Considers) || (named >= 0 && named != i): // 番号と題名が別の候補を指す
		return unclear
	default:
		return i
	}
}

// matchHeld は、確かめ直しの答えを、いまも保留中の候補 hs に番号と題名で結び付ける。
// 確かめ直す間に保留から外れた候補（頼まれて提案した、見送ったなど）への答えは使わない。新しい案も足さない。
// 題名や番号がほかの答えと重なるもの、今回は確かめていない保留中の候補の題名のものは、別の候補の内容かもしれないので使わない。
// taken は、すでにある仕事の題名。題名がそれに変わった答えも、要らないという答えを含めて使わない。
// 使えない答えがあれば、答えの無かった候補は、要らないと答えたのか分からないので、keep として保留に残す。
func matchHeld(v *view, hs []domain.HeldProposal, next []nextOut, taken []string) (out []nextOut, keep []domain.HeldProposal) {
	titles, answers := map[string]int{}, map[int]int{}
	for _, n := range next {
		titles[titleKey(n.Title)]++
		answers[v.candidate(n)]++
	}
	rest, doubt := slices.Clone(hs), false
	var renamed []nextOut // 番号が無く、題名も候補と違う答え
	for _, n := range next {
		k, c := titleKey(n.Title), v.candidate(n)
		other := !v.considers(n.Title) && (slices.Contains(taken, k) || slices.ContainsFunc(v.req.Held, func(h domain.HeldProposal) bool { return titleKey(h.Title) == k }))
		if k == "" || titles[k] > 1 || other || c == unclear || (c >= 0 && answers[c] > 1) {
			doubt = true
			continue
		}
		if c < 0 {
			renamed = append(renamed, n)
			continue
		}
		i := slices.IndexFunc(rest, func(h domain.HeldProposal) bool { return titleKey(h.Title) == titleKey(v.run.Considers[c]) })
		if i < 0 { // もう保留から外れた候補。題名だけでは、残っている候補の言い換えかもしれない
			doubt = doubt || n.Candidate == 0
			continue
		}
		h := rest[i]
		n.held, rest = &h, slices.Delete(rest, i, i+1)
		out = append(out, n)
	}
	if len(renamed) > 0 {
		if doubt || len(hs) < len(v.run.Considers) || len(renamed) != len(rest) {
			doubt = true
		} else { // 答えの無い候補と数が合うので、その言い換えとみなす
			for i := range renamed {
				renamed[i].held = &rest[i]
			}
			return append(out, renamed...), nil
		}
	}
	if doubt {
		keep = rest
	}
	return out, keep
}

// release は、確かめ直した候補を保留から外す。
func release(t *store.Tx, v *view) error {
	v.req.Held = slices.DeleteFunc(v.req.Held, func(h domain.HeldProposal) bool { return v.considers(h.Title) })
	v.req.HeldUntil = 0
	return store.Update(t, &v.req)
}

// putBack は、答えを決められなかった候補を、元の内容のまま保留に戻す。1 件も進まなかったら、続けては試さない。
func putBack(t *store.Tx, v *view, keep []domain.HeldProposal, moved bool) error {
	if len(keep) == 0 {
		return nil
	}
	v.req.Held = append(v.req.Held, keep...)
	if !moved {
		v.req.HeldUntil = t.Now() + reconsiderAfter.Milliseconds()
	}
	return store.Update(t, &v.req)
}

// noteDropped は、確かめ直した候補 hs のうち、出さないことにしたものを記録に残す。
func noteDropped(t *store.Tx, v *view, hs []domain.HeldProposal, next []nextOut) error {
	issues, err := store.Under[domain.Issue](t, v.req.ID)
	if err != nil {
		return err
	}
	open, err := work.OpenDecisions(t, v.req.ID)
	if err != nil {
		return err
	}
	for _, x := range hs {
		title := x.Title
		keys := []string{titleKey(title)}
		if i := slices.IndexFunc(next, func(n nextOut) bool { return n.held.Title == title }); i >= 0 {
			keys = append(keys, titleKey(next[i].Title)) // 題名を変えて出したもの
		}
		if slices.ContainsFunc(v.req.Held, func(h domain.HeldProposal) bool { return slices.Contains(keys, titleKey(h.Title)) }) ||
			slices.ContainsFunc(open, func(d domain.Decision) bool {
				return d.Proposal != nil && slices.Contains(keys, titleKey(d.Proposal.Title))
			}) ||
			slices.ContainsFunc(issues, func(i domain.Issue) bool { return slices.Contains(keys, titleKey(i.Title)) }) {
			continue
		}
		if err := t.Emit(domain.Event{Kind: "proposal.dropped", Actor: "sv", RequestID: v.req.ID, RunID: v.run.ID, Text: title}); err != nil {
			return err
		}
	}
	return nil
}

const (
	maxChecked = 14_000 // ほかの課題で確かめたことの、詳しい記録の合計の長さ
	maxIdeas   = 4_000  // ほかの要求で挙がっている提案の一覧の長さ
)

// verified は、ほかの課題と出荷検証が、どの版で何を確かめたか。すでに確かめたことを、もう一度仕事にしないために渡す。
// 長さは欄ごとに抑え、どれかの記録が長くても、出荷検証と、各課題の対象の版は残す。
func verified(t *store.Tx, v *view) (string, error) {
	requests, err := store.List[domain.Request](t)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := releaseChecks(t, &b); err != nil {
		return "", err
	}
	if err := otherIssues(t, &b, v.req.ID, requests); err != nil {
		return "", err
	}
	if err := otherIdeas(t, &b, v.req.ID, requests); err != nil {
		return "", err
	}
	return b.String(), nil
}

func releaseChecks(t *store.Tx, b *strings.Builder) error {
	candidates, err := store.List[domain.Candidate](t)
	if err != nil {
		return err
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
			state += "、いまの対象とは違う（" + clip(c.Stale, 200) + "）"
		}
		fmt.Fprintf(b, "- %s: 対象の版 %s（元の枝 %s に合わせたもの）、%s\n", c.ID, short(c.Revision), short(c.Base), state)
		run, err := store.Get[domain.Run](t, c.RunID)
		if err != nil {
			return err
		}
		if run.Summary != "" {
			fmt.Fprintf(b, "  - 結果: %s\n", firstLine(run.Summary))
		}
		var items []string
		for _, i := range c.Issues {
			items = append(items, short(i.Revision)+"「"+clip(i.Title, 90)+"」")
		}
		fmt.Fprintf(b, "  - 含む課題 %d 件: %s\n  - 掛けた検査: 各課題の受入テスト、設定した検査 %s\n", len(items), clip(strings.Join(items, "、"), 1000), clip(orNone(c.Check.Command), 300))
	}
	if len(candidates) == 0 {
		b.WriteString("- 記録はありません\n")
	}
	return nil
}

func otherIssues(t *store.Tx, b *strings.Builder, own string, requests []domain.Request) error {
	names := map[string]string{}
	for _, r := range requests {
		names[r.ID] = r.Title
	}
	issues, err := store.List[domain.Issue](t)
	if err != nil {
		return err
	}
	issues = slices.DeleteFunc(issues, func(i domain.Issue) bool { return i.Status != domain.Done || i.RequestID == own })
	slices.SortStableFunc(issues, func(a, b domain.Issue) int { return cmp.Compare(b.EndedAt, a.EndedAt) })
	b.WriteString("\n#### ほかの要求の、終わった課題（新しい順、最大 20 件）\n")
	left := maxChecked
	for _, i := range issues[:min(len(issues), 20)] {
		fmt.Fprintf(b, "- %s「%s」（要求「%s」）: 対象の版 %s、%s\n", i.ID, clip(i.Title, 200), clip(names[i.RequestID], 200), short(i.Revision), mergedName(i))
		detail, err := checkedIn(t, i)
		if err != nil {
			return err
		}
		if detail = clip(detail, 3000); len(detail) > left {
			b.WriteString("  - 確かめた範囲の詳しい記録は、長いため省きました（無いという意味ではありません）\n")
			continue
		}
		left -= len(detail)
		b.WriteString(strings.TrimRight(detail, "\n") + "\n")
	}
	if len(issues) == 0 {
		b.WriteString("- 記録はありません\n")
	}
	return nil
}

// checkedIn は、終わった課題で確かめたこと。
func checkedIn(t *store.Tx, i domain.Issue) (string, error) {
	var b strings.Builder
	run, err := store.Get[domain.Run](t, i.RunID)
	if err != nil {
		return "", err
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
	if run.Suite != nil {
		fmt.Fprintf(&b, "  - 受入テストで確かめた範囲: %s\n", orNone(clip(strings.Join(run.Suite.Cases, "、"), 1000)))
	}
	for _, x := range evidence {
		if x.Kind != domain.EvidenceProbe || x.Revision != run.Revision {
			continue
		}
		for _, p := range x.Probes {
			fmt.Fprintf(&b, "  - 追加検証 %s「%s」: %s／未確認の範囲 %s\n", domain.ProbeName(p.Kind), clip(p.Aim, 300), x.Verdict, clip(orNone(p.Uncovered), 300))
		}
	}
	for _, u := range run.Unconfirmed {
		fmt.Fprintf(&b, "  - 未確認: %s\n", clip(u, 400))
	}
	return b.String(), nil
}

func otherIdeas(t *store.Tx, b *strings.Builder, own string, requests []domain.Request) error {
	var list strings.Builder
	for _, r := range requests {
		if r.ID == own {
			continue
		}
		open, err := work.OpenDecisions(t, r.ID)
		if err != nil {
			return err
		}
		for _, d := range open {
			if d.Proposal != nil {
				fmt.Fprintf(&list, "- 「%s」（要求「%s」、未回答）\n", clip(d.Proposal.Title, 200), clip(r.Title, 200))
			}
		}
		for _, h := range r.Held {
			fmt.Fprintf(&list, "- 「%s」（要求「%s」、保留中）\n", clip(h.Title, 200), clip(r.Title, 200))
		}
	}
	if list.Len() > 0 {
		b.WriteString("\n#### ほかの要求で、すでに挙がっている提案\n" + clip(list.String(), maxIdeas))
	}
	return nil
}
