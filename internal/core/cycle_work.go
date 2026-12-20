package core

// このファイルは、サイクルを回すと進むものの数え（CountCycleWork）を持つ。LLM を呼ばず、上流を読まず、
// 状態を変えない。各段が対象を選ぶ関数を、段と同じ形で呼んで数える（条件を写さない）。
// 迷う所は多めに数える（数えが 0 なのに進められるものがある、という食い違いを作らない。
// 逆は何もしないサイクルが 1 回回るだけ）。

import (
	"context"
	"database/sql"
	"errors"
)

// CycleNotStartedNothingToAdvance は、サイクルを回すと進むものが無く周を始めなかった理由（cycle --json の not_started_reason）。
const CycleNotStartedNothingToAdvance = "nothing_to_advance"

// CycleWorkStages はサイクルを回すと進むものの、段ごとの件数。
type CycleWorkStages struct {
	Release int
	// Settle は片付けの段の対象（解決したが、まだ解決の日時を持たない要求の記録）の数。
	Settle   int
	Classify int
	Plan     int
	Run      int
	Verify   int
	// Supervise はスーパーバイザー待ちの保留の数。
	Supervise int
	Learn     int
	Improve   int
	Cleanup   int
}

// CycleWork はサイクルを回すと進むものの数え。Total は Stages の合計。
type CycleWork struct {
	Total  int
	Stages CycleWorkStages
	// IngestCheck は、自動の取り込みの確認のためだけに周を始めてよいか。上流を読まないと件数が分からないので、
	// 段の件数と Total には数えない。
	IngestCheck bool
}

// Idle は周を始める理由が無いかを返す。
func (w *CycleWork) Idle() bool { return w.Total == 0 && !w.IngestCheck }

// sum は段の件数の合計を返す。
func (st CycleWorkStages) sum() int {
	return st.Release + st.Settle + st.Classify + st.Plan + st.Run + st.Verify + st.Supervise + st.Learn + st.Improve + st.Cleanup
}

// CountCycleWorkForSide は CountCycleWork のうち、側 side の周の段が進めるものだけを数える（空なら CountCycleWork と同じ）。
// 終わっていない仕様の下書きの実行は計画の側、ほかの実行と、止まった実行の片付けは実行の側に数える。
func (s *Store) CountCycleWorkForSide(ctx context.Context, agent *AgentDeclaration, conn *ConnectorsDeclaration, side CycleSide) (*CycleWork, error) {
	if !side.validOrNone() {
		return nil, ErrValidation
	}
	return s.CountCycleWork(withCycleSide(ctx, side), agent, conn)
}

// CountCycleWork はサイクルを回すと進むものを数える（読み取りだけ。ストアを書かない）。
// agent が nil（agent.json が無い）なら全段 0。conn が nil（connectors.json が無い）なら、反映・計画・委譲・
// 完了の検証の段は飛ぶので 0。
func (s *Store) CountCycleWork(ctx context.Context, agent *AgentDeclaration, conn *ConnectorsDeclaration) (*CycleWork, error) {
	var st CycleWorkStages
	if agent == nil {
		return &CycleWork{}, nil
	}

	ctx, err := s.cycleScopedContext(ctx)
	if err != nil {
		return nil, err
	}
	// 宣言が無い・読めないときは、自動の取り込みは数えない（読めないことは取り込みを呼ぶ側が示す）。
	sources, err := LoadSourcesDeclaration(s.Workspace())
	if err != nil {
		sources = nil
	}
	var runTargets []int64
	var contractRuns, blockedRuns, specDrafts, flowHolds, expand int
	var ingestCheck bool
	side := cycleSideOf(ctx)
	if side == CycleSideRetro {
		// 人が始める数えなので、見送る課題も数える（周が理由を結果に出す）。
		err := s.db.Read(ctx, func(tx *sql.Tx) error {
			ids, err := selectJ6AutoTargets(ctx, tx)
			if err != nil {
				return err
			}
			st.Learn = len(ids)
			if !cycleScopeRestricted(ctx) {
				st.Improve, err = s.countImprove(ctx, tx, agent)
				if err == nil && st.Improve > 0 {
					// 周が呼ばない改修の提案（成功した呼び出しより後に対象が増えていない）は数えない。
					var has bool
					if has, err = j8HasNew(ctx, tx, true); !has {
						st.Improve = 0
					}
				}
			}
			return err
		})
		if err = classifyReadWriteErr(err); err != nil {
			return nil, err
		}
		return &CycleWork{Total: st.sum(), Stages: st}, nil
	}
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		ids, _, err := selectJ1AutoTargets(ctx, tx)
		if err != nil {
			return err
		}
		st.Classify = len(ids)

		if sources != nil && !cycleScopeRestricted(ctx) {
			if ingestCheck, err = autoIngestDue(ctx, tx, sources.Sources, s.currentTime()); err != nil {
				return err
			}
		}

		settle, err := selectRequirementSettleTargets(ctx, tx)
		if err != nil {
			return err
		}
		st.Settle = len(settle)
		jobs, err := selectIssueCloseJobs(ctx, tx)
		if err != nil {
			return err
		}
		st.Settle += len(jobs)

		learn, err := selectJ6AutoTargets(ctx, tx)
		if err != nil {
			return err
		}
		st.Learn = len(learn)

		if !cycleScopeRestricted(ctx) {
			if st.Improve, err = s.countImprove(ctx, tx, agent); err != nil {
				return err
			}
		}

		stale, err := s.loadStaleRuns(ctx, tx)
		if err != nil {
			return err
		}
		st.Cleanup = len(stale)

		if st.Supervise, err = countSupervisorWork(ctx, tx, agent, 0); err != nil {
			return err
		}

		if conn == nil {
			return nil
		}
		// 区切りを分ける判断点も、分類の段が進める。
		splits, _, err := selectJ10AutoTargets(ctx, tx)
		if err != nil {
			return err
		}
		st.Classify += len(splits)
		plan, _, err := selectJ2AutoTargets(ctx, tx, agent)
		if err != nil {
			return err
		}
		st.Plan = len(plan)
		// 計画の後に足す処理（足す依頼を作る・判断点を「足す」の形で呼ぶ）。実行の側の周では委譲の段、側を分けない周では計画の段が進める。
		if expand, err = countExpandWork(ctx, tx, agent); err != nil {
			return err
		}
		verify, _, err := selectJ5AutoTargets(ctx, tx)
		if err != nil {
			return err
		}
		st.Verify = len(verify)
		if cycleScopeRestricted(ctx) {
			tasks, err := selectJ5TaskTargets(ctx, tx)
			if err != nil {
				return err
			}
			fixes, _, err := selectJ5FixTargets(ctx, tx, nil)
			if err != nil {
				return err
			}
			st.Verify += len(tasks) + len(fixes)
		}
		picked, err := selectDelegationTargetsFor(ctx, tx, s.workspace, conn)
		if err != nil {
			return err
		}
		runTargets, blockedRuns = picked.Targets, len(picked.Blocked)
		// 下書きづくりを始められる課題と、行き止まりの下書きづくり（失敗の保留にする）も、委譲の段が進める。
		startable, stalls, err := selectSpecDraftWork(ctx, tx, nil)
		if err != nil {
			return err
		}
		specDrafts = len(startable) + len(stalls)
		// 定義を直したかもしれない flow_definition_invalid の保留も、委譲の段が確かめ直して進める。
		if flowHolds, err = countRecheckableFlowDefinitionHolds(ctx, tx, s.workspace); err != nil {
			return err
		}
		if cycleScopeRestricted(ctx) {
			return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run WHERE ended_at IS NULL AND NOT `+deferredSpecEndWhere+` AND (state = 'running' OR (state = 'waiting' AND requested_kind = 'observe') OR (1=1`+cycleScopeWhere(ctx, "challenge_id")+`))`+runSideCond(ctx, `(kind = 'spec')`)).Scan(&contractRuns)
		}
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run WHERE ended_at IS NULL AND NOT `+deferredSpecEndWhere+runSideCond(ctx, `(kind = 'spec')`)).Scan(&contractRuns)
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	if conn != nil && side != CycleSidePlan {
		releases, err := s.ListExecutableReleases(ctx)
		if err != nil {
			return nil, err
		}
		st.Release = len(releases)
		n, err := s.countRunnableDelegations(ctx, agent, conn, runTargets)
		if err != nil {
			return nil, err
		}
		// 上げる依頼を始められる課題（全部のタスクが済み、開いた契約の実行が無い、統合先を使う進行中の課題）も、委譲の段が進める。
		reflects, err := s.reflectCandidates(ctx, nil, agent)
		if err != nil {
			return nil, err
		}
		st.Run = n + contractRuns + blockedRuns + len(reflects) + flowHolds
	}
	switch side {
	case CycleSidePlan:
		st = CycleWorkStages{Classify: st.Classify, Plan: st.Plan + specDrafts + contractRuns, Supervise: st.Supervise}
	case CycleSideExec:
		st.Classify, st.Plan, st.Learn, st.Improve, ingestCheck = 0, 0, 0, 0, false
		st.Run += expand
	default:
		st.Plan += expand
		st.Run += specDrafts
	}
	return &CycleWork{Total: st.sum(), Stages: st, IngestCheck: ingestCheck}, nil
}

// CountCycleWorkInWorkspace は connectors.json をワークスペースから読んで CountCycleWork を呼ぶ
// （status が使う。connectors.json が無ければ conn は nil。不備は ErrConfigInvalid）。
func (s *Store) CountCycleWorkInWorkspace(ctx context.Context, agent *AgentDeclaration) (*CycleWork, error) {
	conn, err := LoadConnectorsDeclaration(s.workspace)
	if err != nil {
		if !errors.Is(err, ErrConfigNotFound) {
			return nil, err
		}
		conn = nil
	}
	return s.CountCycleWork(ctx, agent, conn)
}

// countImprove は改修提案の段が判断点を呼ぶ条件（ImproveJ8 の自動の呼び出しと同じ）を満たせば 1、満たさなければ 0。
func (s *Store) countImprove(ctx context.Context, tx *sql.Tx, agent *AgentDeclaration) (int, error) {
	threshold := improveThreshold(agent)
	// 要るのは発生の件数と失敗の上限だけ。指標の集計と過去の改修課題の前後の比較（J8 の入力の残り）は作らない。
	cands, err := loadJ8TriggeringTx(ctx, tx, threshold)
	if err != nil {
		return 0, err
	}
	if len(cands) < threshold {
		return 0, nil
	}
	hit, err := loadJ8LimitHit(ctx, tx, judgmentFailureLimit(agent))
	if err != nil {
		return 0, err
	}
	if hit != nil {
		return 0, nil
	}
	return 1, nil
}

// countRunnableDelegations は委譲の対象（selectDelegationTargets の選んだ課題）のうち、サイクルを回しても
// 何も進まないと LLM を呼ばずに決まるもの（plan_unavailable・run_budget）を除いた件数。
// 完了の照合のやり直し（子を起動しない）は進むものとして数える。連続の失敗の上限・やり直しの上限に達した課題も
// 数える（委譲の段が、その課題を対応待ちにしてオーナーへ見せる。数えから外すと、ほかに進むものが無いときに
// サイクルが始まらず、課題が進行中のまま、どこにも出ずに止まる）。判定は委譲の段と同じ関数（loadPlanCandidates〔起動するタスクごとに数える〕・
// loadDelegationContextForTask・implBudgetExhausted）で行い、書き込みをしない。
func (s *Store) countRunnableDelegations(ctx context.Context, agent *AgentDeclaration, conn *ConnectorsDeclaration, targets []int64) (int, error) {
	p, err := s.runnableDelegationParts(ctx, agent, conn, targets)
	if err != nil {
		return 0, err
	}
	return p.retries + p.holds + p.launches, nil
}

// delegationParts は委譲の対象の課題の、委譲の段が進めるものの内訳（runnableDelegationParts の結果）。
type delegationParts struct {
	// retries は完了の照合のやり直し（子を起動しない）。holds は連続の失敗・やり直しの上限に達していて、段が対応待ちにするもの。
	retries, holds int
	// launches は起動できるタスク（課題の枠で起動できないものを除く）。同時に走らせる数の上限は見ていない。
	launches int
}

// runnableDelegationParts は countRunnableDelegations の数え方（判定は委譲の段と同じ関数で行う）を、内訳つきで返す。
func (s *Store) runnableDelegationParts(ctx context.Context, agent *AgentDeclaration, conn *ConnectorsDeclaration, targets []int64) (delegationParts, error) {
	in := DelegateInput{AgentDecl: agent, ConnDecl: conn, countOnly: true}
	var p delegationParts
	retries, rest, err := s.splitReconcileRetriesWith(ctx, targets, true)
	if err != nil {
		return p, err
	}
	p.retries = len(retries)
	for _, cid := range rest {
		ones, ok, _, err := s.loadPlanCandidates(ctx, in, cid)
		if err != nil {
			return p, err
		}
		if !ok {
			continue // plan_unavailable
		}
		ch, err := s.loadChallengeForAuto(ctx, formatChallengeID(cid))
		if err != nil {
			return p, err
		}
		// 起動するタスクごとに数える。
		for _, one := range ones {
			dc, err := s.loadDelegationContextForTask(ctx, in, *ch, one.cand.TaskSeq)
			if err != nil {
				if errors.Is(err, ErrStoreError) {
					return p, err
				}
				p.launches++ // 読み切れない理由は多めに数える
				continue
			}
			if dc.LimitHit != nil || dc.ReworkHit != nil {
				p.holds++
				continue
			}
			if dc.implBudgetExhausted() {
				continue // run_budget（状況の「予算切れ」に出る。サイクルを回しても変わらない）
			}
			p.launches++
		}
	}
	return p, nil
}

// advancesWhenTheStageRuns は、委譲の段がこの課題に着くと何かが進むか（delegateOnce と同じ順で見る）。
// 連続の失敗の上限・やり直しの上限に達していれば、段がその課題を対応待ちにするので、進む（実装枠が尽きていても、
// 段は先に上限を見る）。上限に達しておらず、実装枠が尽きていれば、段は起動しないので、進まない（run_budget）。
// それ以外は、起動するので、進む。
func (dc *delegationContext) advancesWhenTheStageRuns() bool {
	if dc.LimitHit != nil || dc.ReworkHit != nil {
		return true
	}
	return !dc.implBudgetExhausted()
}

// RoundWork は回りの終わりの数え（CountRoundWork の結果）。LLM を呼ばず、上流を読まず、状態を変えない。
// CountCycleWork（サイクルを始めるかの数え。多めに数える）とは別物で、サイクルを続けるか・待つか・終えるかを決める。
type RoundWork struct {
	// Startable は、いま始められるもの（次の回りで進めうるもの）の件数。Stages はその段ごとの内訳
	// （Cleanup は常に 0。Learn・Improve は振り返りの側の数えだけが持ち、ほかは 0）。
	Startable int
	Stages    CycleWorkStages
	// Active は作業中の実行の件数（委譲先が作業している実行。同時に走らせる数に数える実行と同じ決まり〔activeDelegationCount〕）。
	// オーナーへの問いを返して待っているだけの実行・完了確認を待っているだけの課題の実行は数えない。
	Active int
}

// CountRoundWork は、回りの終わりに「いま始められるもの」と「作業中の実行」を数える（読み取りだけ。ストアを書かない）。
//
// いま始められるものに数えるもの: 実行できる反映・分類・計画・完了の検証（課題の単位・タスクの単位・コンフリクトの解消の確かめを含む）の対象・
// 起動できるタスク・上げる依頼を始められる課題・flywheel が返事か再開を返す番の実行（回答が記録された保留・差し戻しを返せる実行）。
// 数えないもの: オーナーの承認・回答を待っているだけのもの・前提が終わっていないタスク・同時に走らせる数の上限で待つタスク・
// 課題の枠（run_budget）で起動できないタスク・書き出し・片付けの対象・委譲先が作業している実行。学びと改修の提案は、
// 振り返りの側の数え（retroDueTx）だけが数える。
//
// agent が nil なら全て 0。conn が nil（connectors.json が無い）なら、反映・計画・委譲・完了の検証は飛ぶので 0。
// 排他を放した後の「いま始められるもの」の数えも、この関数を使う。
func (s *Store) CountRoundWork(ctx context.Context, agent *AgentDeclaration, conn *ConnectorsDeclaration) (*RoundWork, error) {
	return s.countRoundWork(ctx, agent, conn, 0)
}

// CountRoundWorkForSide は CountRoundWork のうち、側 side の周の段が進めるものと、その側が受け持つ作業中の実行だけを数える
// （空なら CountRoundWork と同じ）。承認済みで未実行の release の操作は実行の側に数える。
func (s *Store) CountRoundWorkForSide(ctx context.Context, agent *AgentDeclaration, conn *ConnectorsDeclaration, side CycleSide) (*RoundWork, error) {
	if !side.validOrNone() {
		return nil, ErrValidation
	}
	return s.countRoundWork(withCycleSide(ctx, side), agent, conn, 0)
}

// countRoundWork は CountRoundWork の本体。context に周の側があれば、その側の分だけを数える。cycleDBID が 0 でないとき、そのサイクルで見送った（手 defer）スーパーバイザー待ちの保留は数えない
// （見送りだけで次の回りへ進まない）。
func (s *Store) countRoundWork(ctx context.Context, agent *AgentDeclaration, conn *ConnectorsDeclaration, cycleDBID int64) (*RoundWork, error) {
	w := &RoundWork{}
	if agent == nil {
		return w, nil
	}
	ctx, err := s.cycleScopedContext(ctx)
	if err != nil {
		return nil, err
	}
	side := cycleSideOf(ctx)
	if side == CycleSideRetro {
		// cycleDBID がある数えは、振り返りの側の周の終わりの始め直し（呼んだばかりのものは数えない）。
		due, err := s.readRetroDue(ctx, agent, cycleDBID != 0)
		if err != nil {
			return nil, err
		}
		w.Stages.Learn = due.learn
		if due.improve {
			w.Stages.Improve = 1
		}
		w.Startable = w.Stages.sum()
		return w, nil
	}
	var st CycleWorkStages
	var runTargets []int64
	var answered, heldSuccess, unheldStops, landable, parked int
	// active は両側を合わせた作業中の実行（同時に走らせる数の枠の残りを出す）。specStarts・specStalls・expand は、側によって数える段が変わる。
	var active, specStarts, specStalls, expand int
	// slotWaiting は、枠が埋まっているために今は始められないものが実行の側に残っているか（切る前のタスク・上げる依頼・反映の依頼）。
	var slotWaiting bool
	var reviewRuns []*contractRunRow
	planVersions := map[int64]*int64{}
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		ids, _, err := selectJ1AutoTargets(ctx, tx)
		if err != nil {
			return err
		}
		st.Classify = len(ids)
		jobs, err := selectIssueCloseJobs(ctx, tx)
		if err != nil {
			return err
		}
		st.Settle = len(jobs)
		if active, err = activeDelegationCount(ctx, tx); err != nil {
			return err
		}
		if w.Active, err = activeSideDelegationCount(ctx, tx); err != nil {
			return err
		}
		if cycleScopeRestricted(ctx) {
			// Waiting outside the saved scope is not newly actionable. Keep the shared capacity count unchanged.
			q := `SELECT COUNT(DISTINCT k.challenge_id || ':' || COALESCE(k.task_id,0)) FROM contract_run k JOIN challenge c ON c.id = k.challenge_id WHERE k.ended_at IS NULL AND k.state = 'waiting' AND COALESCE(k.requested_kind, '') <> 'observe' AND NOT ` + contractRunReviewWaitWhere + ` AND NOT ` + ownerWaitContractRunWhere + ` AND NOT EXISTS (SELECT 1 FROM run r WHERE r.challenge_id = k.challenge_id AND r.task_id IS k.task_id AND r.result IS NULL)`
			q += ` AND NOT (1=1` + cycleScopeWhere(ctx, "k.challenge_id") + `)` + runSideCond(ctx, specContractRunWhere)
			if err := tx.QueryRowContext(ctx, q).Scan(&parked); err != nil {
				return err
			}
		}
		if st.Supervise, err = countSupervisorWork(ctx, tx, agent, cycleDBID); err != nil {
			return err
		}
		if conn == nil {
			return nil
		}
		splits, _, err := selectJ10AutoTargets(ctx, tx)
		if err != nil {
			return err
		}
		st.Classify += len(splits)
		plan, _, err := selectJ2AutoTargets(ctx, tx, agent)
		if err != nil {
			return err
		}
		st.Plan = len(plan)
		// 計画の後に足す処理（足す依頼を作る・判断点を「足す」の形で呼ぶ）。実行の側の周では委譲の段、側を分けない周では計画の段が進める。
		if expand, err = countExpandWork(ctx, tx, agent); err != nil {
			return err
		}
		verify, _, err := selectJ5AutoTargets(ctx, tx)
		if err != nil {
			return err
		}
		tasks, err := selectJ5TaskTargets(ctx, tx)
		if err != nil {
			return err
		}
		fixes, _, err := selectJ5FixTargets(ctx, tx, nil)
		if err != nil {
			return err
		}
		st.Verify = len(verify) + len(tasks) + len(fixes)
		picked, err := selectDelegationTargetsFor(ctx, tx, s.workspace, conn)
		if err != nil {
			return err
		}
		runTargets = picked.Targets
		startable, stalls, err := selectSpecDraftWork(ctx, tx, nil)
		if err != nil {
			return err
		}
		flowHolds, err := countRecheckableFlowDefinitionHolds(ctx, tx, s.workspace)
		if err != nil {
			return err
		}
		specStarts, specStalls = len(startable), len(stalls)
		st.Run = flowHolds + len(picked.Blocked) // 進めようが無い課題は、委譲の段が保留にする
		// 回答が記録された保留を持つ実行（resume で答えを返す番）。
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run k JOIN hold h ON h.id = k.wait_hold_id JOIN challenge c ON c.id = k.challenge_id
			WHERE k.ended_at IS NULL AND k.state = 'waiting' AND h.answered_at IS NOT NULL
			AND `+taskMayProceedSQL("c", "k.task_id")+cycleScopeWhere(ctx, "k.challenge_id")).Scan(&answered); err != nil {
			return err
		}
		// 保留の間に成功していた実行（検証中へ進める番）と、保留にし損ねた停止（保留にする番）。
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run k JOIN challenge c ON c.id = k.challenge_id WHERE `+heldSuccessWhere).Scan(&heldSuccess); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run k JOIN challenge c ON c.id = k.challenge_id WHERE `+unheldContractStopWhere).Scan(&unheldStops); err != nil {
			return err
		}
		// 検証した中身を持つ、統合先を使う課題のタスクの実行（レビュー待ち）。「入れてよい」を返す番（まだ返していない中身）。チェックが通っているかは、
		// 上流を読まない数えでは見ない（多めに数える。チェックが終わっていなければ、次の状態の確認は何も返さず、進み無しの回りになる）。
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run k JOIN challenge c ON c.id = k.challenge_id JOIN task t ON t.id = k.task_id
			WHERE k.ended_at IS NULL AND k.state = 'waiting' AND k.requested_kind = 'review' AND COALESCE(k.verified_ref, '') <> ''
			AND NOT (k.land_delivered = 1 AND k.land_ref = k.verified_ref)
			AND `+taskMayProceedSQL("c", "k.task_id")+` AND COALESCE(c.uses_integration, 0) = 1 AND t.status = 'verifying'`+cycleScopeWhere(ctx, "k.challenge_id")).Scan(&landable); err != nil {
			return err
		}
		// 進行中の課題の、レビュー待ちの実行（差し戻しを返す番かは、下で決める）。
		rs, err := tx.QueryContext(ctx, contractRunSelect+` WHERE ended_at IS NULL AND kind = 'task' AND state = 'waiting' AND requested_kind = 'review'
			AND EXISTS (SELECT 1 FROM challenge c WHERE c.id = contract_run.challenge_id AND `+taskMayProceedSQL("c", "contract_run.task_id")+`)`+cycleScopeWhere(ctx, "challenge_id")+` ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rs.Close() }()
		for rs.Next() {
			r, err := scanContractRun(rs)
			if err != nil {
				return err
			}
			reviewRuns = append(reviewRuns, r)
		}
		if err := rs.Err(); err != nil {
			return err
		}
		for _, r := range reviewRuns {
			if p, found, err := loadApprovedPlanAnySpec(ctx, tx, r.ChallengeID); err != nil {
				return err
			} else if found {
				v := int64(p.Version)
				planVersions[r.ChallengeID] = &v
			}
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	// 同時に走らせる数の上限で待つタスクは数えない（作業中の実行が上限に達していれば起動できない）。
	room := max(0, s.currentMaxParallelRuns(agent.MaxParallelRuns)-active)
	if conn != nil && side != CycleSidePlan {
		releases, err := s.ListExecutableReleases(ctx)
		if err != nil {
			return nil, err
		}
		st.Release = len(releases)
		slotWaiting = room == 0 && len(releases) > 0
		parts, err := s.runnableDelegationParts(ctx, agent, conn, runTargets)
		if err != nil {
			return nil, err
		}
		launches := parts.launches
		slotWaiting = slotWaiting || (room == 0 && launches > 0)
		if launches > room {
			launches = room
		}
		replies := 0
		for _, r := range reviewRuns {
			rr, err := s.pendingReviewReply(ctx, r, planVersions[r.ChallengeID], agent)
			if err != nil {
				return nil, err
			}
			if rr != nil && !rr.Skip {
				replies++
			}
		}
		// 上げる依頼を始められる課題も、委譲の段が進める。
		reflects, err := s.reflectCandidates(ctx, nil, agent)
		if err != nil {
			return nil, err
		}
		slotWaiting = slotWaiting || (room == 0 && len(reflects) > 0)
		st.Run += parts.retries + parts.holds + launches + answered + heldSuccess + unheldStops + landable + replies + len(reflects)
	}
	w.Active = max(0, w.Active-parked)
	switch side {
	case CycleSidePlan:
		// 下書きづくりも枠を使う。枠が埋まっている間は始められないので数えない。
		if room == 0 {
			// 上限を下げて待たされた下書きが残るなら、別の側の作業中の実行が終わるまでサイクルを終わらせない（共有の枠が空けば同じサイクルで始める）。
			if specStarts > 0 {
				w.Active = max(w.Active, active)
			}
			specStarts = 0
		}
		st = CycleWorkStages{Classify: st.Classify, Plan: st.Plan + specStarts + specStalls, Supervise: st.Supervise}
	case CycleSideExec:
		if slotWaiting {
			// 計画の側の下書きだけが枠を埋めていても、枠を待つものが残る間は、別の側の作業中の実行が終わるまでサイクルを終わらせない。
			w.Active = max(w.Active, active)
		}
		st = CycleWorkStages{Release: st.Release, Settle: st.Settle, Run: st.Run + expand, Verify: st.Verify, Supervise: st.Supervise}
	default:
		st.Plan += expand
		st.Run += specStarts + specStalls
	}
	w.Stages = st
	w.Startable = st.sum()
	return w, nil
}

// countSupervisorWork は、スーパーバイザーの段で次のサイクルが処理できるものの数。開いたままのスーパーバイザー待ち（supervisor_state が pending）の保留
// （対応待ちの課題のもの）と、任せるモードの計画の承認の出番の対象（selectPlanApprovalTargets。判断した版は記録があって数えない）を足す。
// 宣言の supervisor が偽の間は、残っていてもスーパーバイザー待ちの保留として扱わないので 0（行は書き換えない）。
// cycleDBID が 0 でないとき、そのサイクルで見送った保留は数えない。
func countSupervisorWork(ctx context.Context, tx *sql.Tx, agent *AgentDeclaration, cycleDBID int64) (int, error) {
	n := 0
	if supervisorEnabled(agent) {
		targets, err := selectSupervisorTargets(ctx, tx, cycleDBID)
		if err != nil {
			return 0, err
		}
		n = len(targets)
	}
	plans, err := selectPlanApprovalTargets(ctx, tx, agent)
	return n + len(plans), err
}
