package work

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// 自動提案を尋ねるか保留するかは、挙げた経路によらず Offer で決める。

// AutoOpen は、未回答の自動提案の数。ワークスペース全体で数える。
func AutoOpen(t *store.Tx) (int, error) {
	all, err := store.List[domain.Decision](t)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range all {
		if d.Status != domain.Open || d.Kind != domain.AskProposal {
			continue
		}
		kind := ""
		if d.Origin == "" && d.RunID != "" { // 出どころを残していなかった頃の提案
			run, err := store.Get[domain.Run](t, d.RunID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return 0, err
			}
			if err == nil {
				kind = run.Kind
			}
		}
		if domain.ProposalOrigin(d, kind) == domain.OriginSV {
			n++
		}
	}
	return n, nil
}

// Room は、自動提案をいまあと何件尋ねられるか。
func Room(t *store.Tx) (int, error) {
	s, err := t.Settings()
	if err != nil {
		return 0, err
	}
	open, err := AutoOpen(t)
	return domain.Room(s.Auto(), open), err
}

// Propose は次の課題の提案を尋ねる。origin は domain.OriginSV か OriginUser。自動提案は、直接ではなく Offer から出す。
func Propose(t *store.Tx, r domain.Request, run domain.Run, p domain.Proposal, origin string) (*domain.Decision, error) {
	version := 0
	if r.Delegation != nil {
		version = r.Delegation.Version
	}
	recommend, reason := "approve", "要求「"+r.Title+"」のうち、まだ確かめられていない部分に対応します。"
	if p.Standing != domain.StandingNeeded { // 要ると確かめていないものを、勧めない
		recommend, reason = "", "いまも必要かを確かめられていないため、SV の推奨はありません。"
	}
	s, err := t.Settings()
	if err != nil {
		return nil, err
	}
	waits := "いま任されている範囲には含まれないため、始めずに待っています。"
	switch {
	case r.Delegation == nil || r.Delegation.Scope != domain.ScopeRequest:
	case r.Delegation.Excludes():
		waits = "追加の課題も任されていますが、除外事項があるため、始めずに待っています。除外事項に当たらないかを確かめてください。"
	case domain.MayAdd(s, r): // 保留を経た案や振り返りの案などは、任されていても尋ねる
		waits = "SV の判断だけでは始めない案のため、始めずに待っています。"
	}
	return Ask(t, domain.Decision{Kind: domain.AskProposal, RequestID: r.ID, RunID: run.ID, Delegation: version, Proposal: &p, Origin: origin, Revision: run.Base,
		Question:    fmt.Sprintf("次の課題「%s」を始めますか？", p.Title),
		Why:         p.Why + "\n" + waits,
		Recommend:   recommend,
		Reason:      cmp.Or(p.Reason, reason),
		Alternative: "いまの成果で十分なら、見送って要求をそのまま残すか、達成にできます。",
		Impact:      "規模の目安は " + p.Size + "（" + fmt.Sprint(domain.Points(p.Size)) + " pt）。始めると AI の使用量が発生します。",
		Options: []domain.Option{{ID: "approve", Label: "採用して始める", Effect: "課題に加えます。停止中や順番待ちでなければ、そのまま着手します。"},
			{ID: "reject", Label: "見送る", Effect: "始めません。" + cmp.Or(p.Skip, "要求の未確認の部分は記録に残ります。")}}})
}

// carryProposals は、未回答の提案と、並行する要求との矛盾の判断を、r のいまの委譲に合わせる。どちらの意味も、任せた範囲が決まったり変わったりしても変わらない。
func carryProposals(t *store.Tx, r domain.Request) error {
	open, err := OpenDecisions(t, r.ID)
	if err != nil {
		return err
	}
	for _, q := range open {
		if (q.Kind == domain.AskProposal || q.Kind == domain.AskConflict) && q.Delegation != r.Delegation.Version {
			q.Delegation = r.Delegation.Version
			if err := store.Update(t, &q); err != nil {
				return err
			}
		}
	}
	return nil
}

// Offer は自動提案を 1 件扱う。空きがあれば尋ね、休止中・上限・先に尋ねる候補があるときは r に保留する。r は保存まで行う。
// 数えることと尋ねることを同じトランザクションで行うので、完了が重なっても上限を超えない。
// h には、案と、最初に挙げた時刻を入れて渡す。
// first は、先に尋ねる候補があっても空きを使う（確かめ直した候補のうち 1 件は必ず進め、同じ確認を繰り返さない）。
func Offer(t *store.Tx, r *domain.Request, run domain.Run, h domain.HeldProposal, first bool) (*domain.Decision, error) {
	room, err := Room(t)
	if err != nil {
		return nil, err
	}
	h.RunID, h.Revision = run.ID, run.Base
	if room > 0 && !first {
		waiting, err := aheadOf(t, *r, h, room)
		if err != nil {
			return nil, err
		}
		if waiting {
			room = 0
		}
	}
	if room > 0 {
		return Propose(t, *r, run, h.Proposal, domain.OriginSV)
	}
	r.Held = append(r.Held, h)
	if err := store.Update(t, r); err != nil {
		return nil, err
	}
	return nil, t.Emit(domain.Event{Kind: "proposal.held", Actor: "sv", RequestID: r.ID, RunID: run.ID, Text: h.Title})
}

// aheadOf は、h より先に尋ねる保留中の候補があるか。いま確かめ直せない候補のために、ほかを待たせることはしない。
func aheadOf(t *store.Tx, r domain.Request, h domain.HeldProposal, room int) (bool, error) {
	s, err := t.Settings()
	if err != nil {
		return false, err
	}
	all, err := store.List[domain.Request](t)
	if err != nil {
		return false, err
	}
	for _, o := range all {
		if o.ID == r.ID {
			o = r
		}
		if !slices.ContainsFunc(o.Held, func(k domain.HeldProposal) bool { return domain.Precedes(o, k, r, h) }) {
			continue
		}
		if wait, err := heldWait(t, s, o, room); err != nil {
			return false, err
		} else if wait == "" {
			return true, nil
		}
	}
	return false, nil
}

func heldWait(t *store.Tx, s domain.Settings, r domain.Request, room int) (string, error) {
	f := domain.HeldFacts{Settings: s, Request: r, Room: room, Now: t.Now()}
	if r.Delegation != nil && r.Delegation.TokenLimit > 0 {
		runs, err := store.Under[domain.Run](t, r.ID)
		if err != nil {
			return "", err
		}
		for _, x := range runs {
			if x.Kind == domain.KindConsult {
				continue
			}
			as, err := store.Under[domain.Attempt](t, x.ID)
			if err != nil {
				return "", err
			}
			f.Attempts = append(f.Attempts, as...)
		}
	}
	return domain.HeldWait(f), nil
}

// NextHeld は、次に確かめ直す候補を持つ要求。空きが無いか、もう確かめ直している間は nil。
func NextHeld(t *store.Tx) (*domain.Request, error) {
	all, err := store.List[domain.Request](t)
	if err != nil || !slices.ContainsFunc(all, func(r domain.Request) bool { return len(r.Held) > 0 }) {
		return nil, err
	}
	s, err := t.Settings()
	if err != nil {
		return nil, err
	}
	room, err := Room(t)
	if err != nil || room == 0 {
		return nil, err
	}
	runs, err := store.List[domain.Run](t)
	if err != nil || slices.ContainsFunc(runs, func(x domain.Run) bool { return x.Kind == domain.KindReconsider && x.Active() }) {
		return nil, err // 優先度の順に 1 件ずつ進める
	}
	var fail error
	i := domain.NextHeld(all, func(r domain.Request) bool {
		wait, err := heldWait(t, s, r, room)
		fail = cmp.Or(fail, err)
		return wait == ""
	})
	if i < 0 || fail != nil {
		return nil, fail
	}
	return &all[i], nil
}

// ---- 設定と通知 ----

func setAuto(t *store.Tx, s *domain.Settings, paused bool, limit int) error {
	if err := domain.CheckProposalLimit(limit); err != nil {
		return invalid("%s", err)
	}
	was := s.Auto()
	s.AutoProposals = &domain.AutoProposals{Paused: paused, Limit: limit}
	if was.Paused != paused {
		kind := map[bool]string{true: "proposals.paused", false: "proposals.resumed"}[paused]
		if err := t.Emit(domain.Event{Kind: kind, Actor: "user", Text: "自動提案"}); err != nil {
			return err
		}
	}
	if was.Limit != limit {
		return t.Emit(domain.Event{Kind: "proposals.limit_changed", Actor: "user", Text: fmt.Sprintf("未回答の自動提案の上限 %d 件", limit)})
	}
	return nil
}

// proposals は、自動提案の休止と上限だけを変える。未回答の提案と保留した候補は消さない。
func (w *Service) proposals(t *store.Tx, a Action) (Result, error) {
	if a.Paused == nil && a.Limit == nil {
		return Result{}, invalid("休止するか（paused）、上限（limit）を指定してください")
	}
	s, err := t.Settings()
	if err != nil {
		return Result{}, err
	}
	n := s.Auto()
	if a.Paused != nil {
		n.Paused = *a.Paused
	}
	if a.Limit != nil {
		n.Limit = *a.Limit
	}
	if n == s.Auto() {
		return Result{Already: true}, nil
	}
	if err := setAuto(t, &s, n.Paused, n.Limit); err != nil {
		return Result{}, err
	}
	s.Revision++
	return Result{}, t.SetSettings(s)
}

// notify は、まだ知らせていない未回答の判断を、呼んだ画面が受け持つ。複数の画面が同時に呼んでも、1 件を受け持つのは 1 つだけ。
// 知らせたことだけを残し、判断には答えない。
func (w *Service) notify(t *store.Tx, a Action) (Result, error) {
	out := Result{}
	for _, id := range a.IDs {
		d, err := store.Get[domain.Decision](t, id)
		if err != nil {
			return Result{}, err
		}
		if d.Status != domain.Open || d.NotifiedAt != 0 {
			continue
		}
		d.NotifiedAt = t.Now()
		if err := store.Update(t, d); err != nil {
			return Result{}, err
		}
		out.Claimed = append(out.Claimed, d.ID)
	}
	out.Already = len(out.Claimed) == 0
	return out, nil
}
