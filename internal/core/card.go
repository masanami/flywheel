// このファイルは課題カードの「現在の状態」と「人間の次の操作」を導く公開 API
// （DeriveCard）を持つ。値は読むたびに決定的に導き、保存しない。表示文は持たず、
// 閉集合のコードだけを返す（表示文は UI が持つ）。ストアへは書かず、中断した run の
// 回収（ReapInterruptedRuns）も呼ばない。

package core

import (
	"context"
	"database/sql"
	"time"
)

// CardAction は Card.NextHumanActions の値（閉集合。導く順に並べる）。
type CardAction string

// CardAction の値。
const (
	CardActionApprovePlan       CardAction = "approve_plan"
	CardActionApproveCompletion CardAction = "approve_completion"
	CardActionAnswerQuestion    CardAction = "answer_question"
	CardActionTriage            CardAction = "triage"
	CardActionIncreaseBudget    CardAction = "increase_budget"
	CardActionApproveOperation  CardAction = "approve_operation"
	CardActionReviewDiscrepancy CardAction = "review_discrepancy"
	CardActionClearSlot         CardAction = "clear_slot"
)

// CardActionValues は CardAction の閉集合（導く順）の写しを返す。
func CardActionValues() []CardAction {
	return []CardAction{
		CardActionApprovePlan, CardActionApproveCompletion, CardActionAnswerQuestion, CardActionTriage,
		CardActionIncreaseBudget, CardActionApproveOperation, CardActionReviewDiscrepancy, CardActionClearSlot,
	}
}

// CardModifier は Card.Modifiers の値（閉集合。導く順に並べる）。
type CardModifier string

// CardModifier の値。
const (
	CardModifierRunning         CardModifier = "running"
	CardModifierUnresponsive    CardModifier = "unresponsive"
	CardModifierWaitingCI       CardModifier = "waiting_ci"
	CardModifierBudgetExhausted CardModifier = "budget_exhausted"
	CardModifierDiscrepancy     CardModifier = "discrepancy"
)

// CardModifierValues は CardModifier の閉集合（導く順）の写しを返す。
func CardModifierValues() []CardModifier {
	return []CardModifier{
		CardModifierRunning, CardModifierUnresponsive, CardModifierWaitingCI,
		CardModifierBudgetExhausted, CardModifierDiscrepancy,
	}
}

// Card は課題カードの導出結果。Headline・Context は challenge の列の値（無ければ nil）。
type Card struct {
	State            Status
	Modifiers        []CardModifier
	NextHumanActions []CardAction
	// SlotIDs は、スロットごとの直近の run（run.slot_id が一致する run のうち最新）がこの課題の
	// run であるスロットの ID（昇順の文字列）。過去にスロットを使っただけの課題には載らない。
	SlotIDs  []string
	Headline *string
	Context  *string
	// Activity は課題の、いま実際に動いているかの集約（着手済みのタスクが無ければ nil）。進捗（State）とは別の軸。
	Activity *TaskActivity
	// Progress は課題の区分（進行中・停止・あなた待ち・順番待ち・不明）と、走っているタスクの今のステップ・止まった理由。
	// 課題の一覧の API と詳細が返す（小文字の deriveCard 単体では nil。Derive・DeriveCard は入れる）。
	Progress *Progress
}

// CardRuns は、課題のカードの導出に要る run（終了済みを含む）を、ストアから読んだ時点のまま持つ。
// ストアの読み取りと、外部（GitHub）の応答を待つ導出を、別の借りに分けずに済ませるために使う。
type CardRuns struct {
	runs  []*runRow
	slots []string
	stale time.Duration
	// activity は課題の稼働の導出の材料（ストアから読んだまま。Derive に渡す now で導く。対象のタスクが無ければ nil）。
	activity *taskActivitySource
	// progress は区分の導出の材料（タスクに関わるもの。無ければ nil）。
	progress *progressSource
}

// LoadCardRuns は challenge の run をストアから読む。
func (s *Store) LoadCardRuns(ctx context.Context, challenge Challenge) (*CardRuns, error) {
	var out *CardRuns
	if _, ok := parseChallengeID(challenge.ID); !ok {
		return &CardRuns{stale: s.effectiveStaleAfter()}, nil
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		out, err = s.loadCardRunsTx(ctx, tx, challenge)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// loadCardRunsTx は LoadCardRuns の読み取り（読み取りのトランザクションの中で呼ぶ。ID の形が正しい課題だけ）。
func (s *Store) loadCardRunsTx(ctx context.Context, tx *sql.Tx, challenge Challenge) (*CardRuns, error) {
	var runs []*runRow
	var slots []string
	if id, ok := parseChallengeID(challenge.ID); ok {
		rows, err := tx.QueryContext(ctx, runSelectColumns+" WHERE challenge_id = ? ORDER BY started_at ASC", id)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			r, err := scanRunRow(rows)
			if err != nil {
				return nil, err
			}
			runs = append(runs, r)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		// スロットごとの直近の run がこの課題の run であるスロット（同時刻は id の大きい方を新しいとする）。
		srows, err := tx.QueryContext(ctx, `SELECT DISTINCT r.slot_id FROM run r WHERE r.challenge_id = ? AND r.slot_id IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM run r2 WHERE r2.slot_id = r.slot_id
				AND (r2.started_at > r.started_at OR (r2.started_at = r.started_at AND r2.id > r.id)))
			ORDER BY r.slot_id ASC`, id)
		if err != nil {
			return nil, err
		}
		defer func() { _ = srows.Close() }()
		for srows.Next() {
			var n int64
			if err := srows.Scan(&n); err != nil {
				return nil, err
			}
			slots = append(slots, formatSlotID(n))
		}
		if err := srows.Err(); err != nil {
			return nil, err
		}
	}
	var activity *taskActivitySource
	if id, ok := parseChallengeID(challenge.ID); ok {
		var err error
		if activity, err = s.loadTaskActivitySource(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	var progress *progressSource
	if id, ok := parseChallengeID(challenge.ID); ok {
		var err error
		if progress, err = s.loadProgressSource(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	return &CardRuns{runs: runs, slots: slots, stale: s.effectiveStaleAfter(), activity: activity, progress: progress}, nil
}

// Derive は読んだ run から challenge のカードを導く（ストアに触れない）。課題の稼働（Activity）も同じ now で導く。
func (r *CardRuns) Derive(challenge Challenge, st *Overview, now time.Time) *Card {
	card := deriveCard(challenge, st, r.runs, r.slots, now, r.stale)
	card.Activity = r.activity.Aggregate(now)
	card.Progress = deriveProgress(challenge, card, st, r.progress)
	return card
}

// deriveTaskActivities は、読んだ材料から now の時点のタスクの稼働（タスクの内部 ID がキー）を導く（ストアに触れない）。
func (r *CardRuns) deriveTaskActivities(now time.Time) map[int64]TaskActivity {
	return r.activity.Derive(now)
}

// ApplyTaskActivities は tasks（課題の詳細のタスク）の稼働を、カードと同じ材料・同じ now で入れ直す（ストアに触れない）。
// 対象（ツリーに出す版〔shownPlanVersion〕の着手済み）でないタスクは nil にする。API はカード・ツリーと同じ now を渡す。
func (r *CardRuns) ApplyTaskActivities(tasks []Task, now time.Time) {
	acts := r.deriveTaskActivities(now)
	for i := range tasks {
		tasks[i].Activity = nil
		if a, ok := acts[taskIntID(&tasks[i])]; ok {
			tasks[i].Activity = &a
		}
	}
}

// DeriveCard は challenge のカードを導く。st は status の結果（GetOverviewFor の結果に
// ListWaitingExternal の結果を WaitingExternal へ入れたもの）、now は現在時刻。
// 課題の run（終了済みを含む）だけをストアから読む。
func (s *Store) DeriveCard(ctx context.Context, challenge Challenge, st *Overview, now time.Time) (*Card, error) {
	r, err := s.LoadCardRuns(ctx, challenge)
	if err != nil {
		return nil, err
	}
	return r.Derive(challenge, st, now), nil
}

func deriveCard(c Challenge, st *Overview, runs []*runRow, ownSlots []string, now time.Time, stale time.Duration) *Card {
	if st == nil {
		st = &Overview{}
	}
	card := &Card{State: c.Status, Modifiers: []CardModifier{}, NextHumanActions: []CardAction{}, SlotIDs: []string{}, Headline: c.Headline, Context: c.Context}

	running, unresponsive := false, false
	linkedSlots := map[string]bool{}
	for _, id := range ownSlots {
		linkedSlots[id] = true
		card.SlotIDs = append(card.SlotIDs, id)
	}
	for _, r := range runs {
		if r.EndedAt == nil && r.Result == "" {
			running = true
			if now.Sub(r.HeartbeatAt) > stale {
				unresponsive = true
			}
		}
	}

	inParentAgent := false
	for _, p := range st.ParentAgentChallenges {
		inParentAgent = inParentAgent || p.ID == c.ID
	}
	inTriage, inBudget, inDisc, waiting := false, false, false, false
	for _, t := range st.NeedsHumanTriage {
		inTriage = inTriage || t.ChallengeID == c.ID
	}
	for _, b := range st.NeedsHumanBudgetExhausted {
		inBudget = inBudget || b.ChallengeID == c.ID
	}
	for _, d := range st.Discrepancies {
		inDisc = inDisc || (d.ChallengeID == c.ID && !d.CycleOnly() && !d.NotificationOnly())
	}
	for _, w := range st.WaitingExternal {
		waiting = waiting || w.ChallengeID == c.ID
	}
	pendingOp := false
	for _, o := range st.NeedsHumanOperations {
		pendingOp = pendingOp || (o.ChallengeID == c.ID && o.Approvable())
	}
	slotAttention := false
	for _, sl := range st.NeedsHumanSlots {
		slotAttention = slotAttention || linkedSlots[sl.SlotID]
	}

	addA := func(cond bool, a CardAction) {
		if cond {
			card.NextHumanActions = append(card.NextHumanActions, a)
		}
	}
	addA(c.Status == StatusAwaitingPlanApproval, CardActionApprovePlan)
	addA(c.Status == StatusAwaitingCompletionApproval, CardActionApproveCompletion)
	// 親が直接行う保留はオーナーが答える問いではないので、問いに答える操作を出さない。
	addA(c.Status == StatusAwaitingHuman && !inParentAgent, CardActionAnswerQuestion)
	addA(inTriage, CardActionTriage)
	addA(inBudget, CardActionIncreaseBudget)
	addA(pendingOp, CardActionApproveOperation)
	addA(inDisc, CardActionReviewDiscrepancy)
	addA(slotAttention, CardActionClearSlot)

	addM := func(cond bool, m CardModifier) {
		if cond {
			card.Modifiers = append(card.Modifiers, m)
		}
	}
	addM(running, CardModifierRunning)
	addM(unresponsive, CardModifierUnresponsive)
	addM(waiting, CardModifierWaitingCI)
	addM(inBudget, CardModifierBudgetExhausted)
	addM(inDisc, CardModifierDiscrepancy)
	return card
}

// CycleOnly は、種類が dependency_cycle だけの食い違いか返す。
// 循環は status の discrepancies では見えるが、カードの印・review_discrepancy・帯の件数には数えない。
// この判定の正本はここ 1 か所（view が JSON の cycle_only に出し、web はそれを使う）。
func (d Discrepancy) CycleOnly() bool {
	if len(d.Kinds) == 0 {
		return false
	}
	for _, k := range d.Kinds {
		if k != DiscrepancyKindDependencyCycle {
			return false
		}
	}
	return true
}

// NotificationOnly は、確認用の通知にとどまる食い違いか返す。種類が upstream_updated（更新日時だけの変化）か、
// それと単独では数えない dependency_cycle の組み合わせだけで、更新日時だけの変化と言い切れるときに真になる。
// 既読の題名・本文の指紋が無く（移行前からの対応）既読の更新日時が観測と違う間は、題名・本文が変わったかを
// 判別できないので通知に格下げせず判断待ちに残す（readBaselineUnknown）。
// オーナーの判断を待たないので、カードの review_discrepancy・印には数えない
// （status の discrepancies には載せる。この判定の正本はここ 1 か所で、view が JSON の notification_only に出す）。
func (d Discrepancy) NotificationOnly() bool {
	if d.readBaselineUnknown {
		return false
	}
	updated := false
	for _, k := range d.Kinds {
		switch k {
		case DiscrepancyKindUpstreamUpdated:
			updated = true
		case DiscrepancyKindDependencyCycle:
		default:
			return false
		}
	}
	return updated
}
