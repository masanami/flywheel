package core

// このファイルは #81（docs/features/m3-invoker-delegation.md §観測
// 「flywheel runs [<C-ID>] [--open]」・§IF / API「runs」）が足す、run の一覧の
// 読み取り専用 API（Store.ListRuns）を持つ。

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Run は ListRuns が返す、run 1 件の表示用の形（§IF / API「runs」）。
// Judgment は委譲（kind=delegate）では ""。Result・CostUSD・CostSource・
// EndedAt は終了していない run では未設定（Result・CostSource は ""、
// CostUSD・EndedAt は nil）。CycleBudgetUSD は CycleID が nil（#83 決定
// 2026-09-28 親: 周の外で記録された run。例えば #83 より前の記録）なら nil、
// そうでなければその周（cycle）の上限額（USD）。
type Run struct {
	Engine         string
	ProviderUsage  string
	ID             string
	Kind           RunKind
	Judgment       JudgmentPoint
	ChallengeID    string
	CycleID        *string
	CycleBudgetUSD *float64
	SessionID      string
	Result         RunResult
	RateLimited    bool
	CostUSD        *float64
	CostSource     CostSource
	MaxBudgetUSD   float64
	StartedAt      time.Time
	EndedAt        *time.Time
	// FlywheelVersion は run を作った flywheel の版。記録の無い run（0011 より前）は nil。
	FlywheelVersion *string
	// Error は run の失敗の要約（ストアの run.error）。無ければ ""。
	Error string
	// TaskID は run が結び付くタスクの ID（"T-<n>"）。課題の単位の実行と過去の run は nil。
	TaskID *string
	// ObservationUnchanged は、変化の無かった状態確認（費用の差 0・状態・要求・要約が前回と同じ・成果物の追加なし・成功）の印。
	// 印の付いた行は出力の全文を持たない。過去の行は false。
	ObservationUnchanged bool
	// ContractRunID は契約のコマンドの run が結び付く契約の実行（委譲）の内部整数 ID。契約のコマンドでない run・過去の確認の run は nil。
	ContractRunID *int64
	// FixPendingRef は、この run が始めた契約の実行が持つ確かめ待ちの中身（コンフリクトの解消の確かめを待っている中身の識別）。
	// 課題の詳細（show）だけが埋める。無ければ nil。始めた run が詳細の一覧（件数を限る）に無いときは、一覧にある、その契約の実行の
	// 契約のコマンドの run のうち最も新しいものに載る（fillRunFixPending）。
	FixPendingRef *string
}

// RunListOptions は ListRuns の絞り込み条件。
type RunListOptions struct {
	// ChallengeID が非nilなら、その課題（"C-<n>"）の run だけに絞る
	// （形式不正・存在しない課題は ErrNotFound）。
	ChallengeID *string
	// OpenOnly が true なら、終了していない run だけに絞る。
	OpenOnly bool
	// Since が非nilなら、その時刻より後に始まった run だけに絞る（ちょうど同じ時刻は含めない）。
	Since *time.Time
	// Limit が正なら、新しい方から最大その件数だけ返す（`show` の runs は 100 件。
	// 0 以下は件数を絞らない）。
	Limit int
	// ExcludeObservationUnchanged が true なら、変化の無かった状態確認の印付きの run を除く（課題の詳細。印付きの行は
	// ObservationGroups に委譲ごとに束ねて返すので、件数の上限が意味のある run を押し出さない）。
	ExcludeObservationUnchanged bool
	// ObservationGroup が非 nil なら、その束（課題の詳細の observation_groups の 1 要素）に束ねた印付きの確認だけを返す
	// （ChallengeID が要る。束を開いて中身を見るため）。
	ObservationGroup *RunObservationRange
}

// RunObservationRange は、束ねた確認の中身を引くための束の識別（束の最初と最後の run、委譲の識別、結び付きの記録が無い過去の行はタスク）。
type RunObservationRange struct {
	FirstRunID, LastRunID string
	// ContractRunID は委譲の内部整数 ID。nil（結び付きの記録が無い過去の行）なら TaskID が同じで委譲の識別が NULL の行。
	ContractRunID *int64
	TaskID        *string
}

// showRunsLimit は `show` の runs の最大件数（S3d で 20 から 100 に上げた。
// docs/features/core-redesign.md「S3d で入れた要件（出荷済み）」の「タスクの詳細」）。
const showRunsLimit = 100

// ListRuns は run を新しい順（id 降順）で返す（§観測「flywheel runs」）。
// 呼び出しのたびに ReapInterruptedRuns を先に行う（§invoker の共通の規則
// 「次にストアを開いたflywheelのコマンドがそのrunをinterruptedで終了させる」の
// 具体化）。
func (s *Store) ListRuns(ctx context.Context, opt RunListOptions) ([]Run, error) {
	if err := s.ReapInterruptedRuns(ctx); err != nil {
		return nil, err
	}
	return s.ListRunsWithoutReap(ctx, opt)
}

// ListRunsWithoutReap は ListRuns と同じ絞り込み・並び・形で run を返すが、
// 中断した run を回収しない（ReapInterruptedRuns を呼ばない）ので、run・activity・
// lock のどの行も変えない。閲覧だけの経路（server。M4P12）が使う。
func (s *Store) ListRunsWithoutReap(ctx context.Context, opt RunListOptions) ([]Run, error) {
	var cid *int64
	if opt.ChallengeID != nil {
		id, ok := parseChallengeID(*opt.ChallengeID)
		if !ok {
			return nil, ErrNotFound
		}
		cid = &id
	}

	var result []Run
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		result, err = listRunsTx(ctx, tx, opt, cid)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	if result == nil {
		result = []Run{}
	}
	return result, nil
}

// listRunsTx は ListRunsWithoutReap の本体（読み取りのトランザクションの中で run を新しい順に読む）。課題の詳細が、run の一覧と
// 変化の無かった確認の束を 1 つの読み取りで揃えるために切り出した。
func listRunsTx(ctx context.Context, tx *sql.Tx, opt RunListOptions, cid *int64) ([]Run, error) {
	var result []Run
	if cid != nil {
		if _, err := loadChallenge(ctx, tx, *cid); err != nil {
			return nil, err
		}
	}

	query := runSelectColumns
	var conds []string
	var args []any
	if cid != nil {
		conds = append(conds, "challenge_id = ?")
		args = append(args, *cid)
	}
	if opt.OpenOnly {
		conds = append(conds, "result IS NULL")
	}
	if opt.Since != nil {
		// 保存形（UTC・ミリ秒固定）は文字列の大小が時刻の前後と一致する。ミリ秒より細かい端数の切り捨ては結果を変えない。
		conds = append(conds, "started_at > ?")
		args = append(args, formatTimestamp(*opt.Since))
	}
	if opt.ExcludeObservationUnchanged {
		conds = append(conds, "observation_unchanged = 0")
	}
	if g := opt.ObservationGroup; g != nil {
		first, ok1 := parseRunID(g.FirstRunID)
		last, ok2 := parseRunID(g.LastRunID)
		if cid == nil || !ok1 || !ok2 {
			return nil, ErrValidation
		}
		conds = append(conds, "observation_unchanged = 1", "id BETWEEN ? AND ?")
		args = append(args, first, last)
		switch {
		case g.ContractRunID != nil:
			conds = append(conds, "contract_run_id = ?")
			args = append(args, *g.ContractRunID)
		case g.TaskID != nil:
			tid, ok := parseTaskID(*g.TaskID)
			if !ok {
				return nil, ErrValidation
			}
			conds = append(conds, "contract_run_id IS NULL AND task_id = ?")
			args = append(args, tid)
		default:
			conds = append(conds, "contract_run_id IS NULL AND task_id IS NULL")
		}
	}
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY id DESC"
	if opt.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", opt.Limit)
	}

	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var rawRows []*runRow
	for rows.Next() {
		r, err := scanRunRow(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		rawRows = append(rawRows, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	budgets, err := loadCycleBudgetsForRuns(ctx, tx, rawRows)
	if err != nil {
		return nil, err
	}
	for _, r := range rawRows {
		result = append(result, toPublicRun(r, budgets))
	}
	return result, nil
}

func toPublicRun(r *runRow, cycleBudgetsMicros map[int64]int64) Run {
	pub := Run{
		Engine: r.Engine, ProviderUsage: r.ProviderUsage,
		ID:                   r.ID,
		Kind:                 r.Kind,
		Judgment:             r.Judgment,
		ChallengeID:          r.ChallengeID,
		CycleID:              r.CycleID,
		SessionID:            r.SessionID,
		Result:               r.Result,
		RateLimited:          r.RateLimited,
		CostSource:           r.CostSource,
		MaxBudgetUSD:         microsToUSD(r.MaxBudgetUSD),
		StartedAt:            r.StartedAt,
		EndedAt:              r.EndedAt,
		Error:                r.Error,
		TaskID:               r.TaskID,
		ObservationUnchanged: r.ObservationUnchanged,
		ContractRunID:        r.ContractRunID,
	}
	if r.FlywheelVersion != "" {
		v := r.FlywheelVersion
		pub.FlywheelVersion = &v
	}
	if r.CostUSD != nil {
		v := microsToUSD(*r.CostUSD)
		pub.CostUSD = &v
	}
	if r.CycleID != nil {
		if cid, ok := parseCycleID(*r.CycleID); ok {
			if budgetMicros, ok := cycleBudgetsMicros[cid]; ok {
				v := microsToUSD(budgetMicros)
				pub.CycleBudgetUSD = &v
			}
		}
	}
	return pub
}

// loadCycleBudgetsForRuns は rows が参照する（重複を除く）周ごとの
// budget_usd（USDの100万分の1単位）を1回の問い合わせで返す
// （#83・§IF / API「runs」の cycle_budget_usd。決定 2026-09-28 親: `--auto`の
// 個別の操作もcycle表に1行を作るため、runのcycle_idはNULL可のまま――NULLは
// 周の外で記録されたrunを表す）。
func loadCycleBudgetsForRuns(ctx context.Context, tx *sql.Tx, rows []*runRow) (map[int64]int64, error) {
	budgets := map[int64]int64{}
	seen := map[int64]bool{}
	var ids []int64
	for _, r := range rows {
		if r.CycleID == nil {
			continue
		}
		cid, ok := parseCycleID(*r.CycleID)
		if !ok || seen[cid] {
			continue
		}
		seen[cid] = true
		ids = append(ids, cid)
	}
	if len(ids) == 0 {
		return budgets, nil
	}

	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	query := "SELECT id, budget_usd FROM cycle WHERE id IN (" + strings.Join(placeholders, ",") + ")"
	rowsResult, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rowsResult.Close() }()
	for rowsResult.Next() {
		var id, budget int64
		if err := rowsResult.Scan(&id, &budget); err != nil {
			return nil, err
		}
		budgets[id] = budget
	}
	return budgets, rowsResult.Err()
}
