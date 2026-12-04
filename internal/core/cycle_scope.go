package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// CycleScope is the saved selection and its current effective descendants.
type CycleScope struct {
	Selected    []string
	Descendants []string
	Missing     []string
	Waiting     []CycleScopeWait
}

// CycleScopeWait は対象課題が待つ範囲外の依存先を表す。
type CycleScopeWait struct {
	ChallengeID  string
	DependencyID string
}

type cycleScopeKey struct{}
type cycleScopeSnapshot struct {
	CycleScope
	ids map[int64]bool // nil means all; non-nil empty means nothing
}

func scopeSnapshot(ctx context.Context) *cycleScopeSnapshot {
	v, _ := ctx.Value(cycleScopeKey{}).(*cycleScopeSnapshot)
	return v
}
func cycleScopeAllows(ctx context.Context, id int64) bool {
	v := scopeSnapshot(ctx)
	return v == nil || v.ids == nil || v.ids[id]
}
func cycleScopeRestricted(ctx context.Context) bool {
	v := scopeSnapshot(ctx)
	return v != nil && v.ids != nil
}

// cycleScopeWhere uses exclusively internally parsed integer IDs. The caller supplies
// a constant column name. The predicate is shared by selection and counting.
func cycleScopeWhere(ctx context.Context, column string) string {
	if !cycleScopeRestricted(ctx) {
		return ""
	}
	ids := make([]string, 0, len(scopeSnapshot(ctx).ids))
	for id := range scopeSnapshot(ctx).ids {
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	if len(ids) == 0 {
		return " AND 0"
	}
	sort.Strings(ids)
	return " AND " + column + " IN (" + strings.Join(ids, ",") + ")"
}

func readCycleScopeTx(ctx context.Context, tx *sql.Tx) (*cycleScopeSnapshot, error) {
	v := &cycleScopeSnapshot{CycleScope: CycleScope{Selected: []string{}, Descendants: []string{}, Missing: []string{}, Waiting: []CycleScopeWait{}}}
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT selected FROM cycle_scope WHERE id = 1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &v.Selected); err != nil || len(v.Selected) == 0 {
		return nil, fmt.Errorf("%w: invalid cycle scope", ErrStoreError)
	}
	v.ids = map[int64]bool{}
	selected := map[int64]bool{}
	for _, id := range v.Selected {
		n, ok := parseChallengeID(id)
		if !ok || selected[n] {
			return nil, fmt.Errorf("%w: invalid cycle scope ID %q", ErrStoreError, id)
		}
		selected[n] = true
		var exists int
		err := tx.QueryRowContext(ctx, "SELECT id FROM challenge WHERE id = ?", n).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			v.Missing = append(v.Missing, id)
			continue
		}
		if err != nil {
			return nil, err
		}
		v.ids[n] = true
	}
	// Split challenges point at the requirement created by the split of the original challenge.
	// General parent relationships and follow-ups do not imply membership.
	rows, err := tx.QueryContext(ctx, `SELECT c.id, r.origin_challenge_id FROM challenge c JOIN requirement r ON r.id = c.requirement_id
		JOIN slice_split ss ON ss.challenge_id = r.origin_challenge_id AND ss.requirement_id = r.id
		WHERE c.origin = ? AND ss.state = 'split' ORDER BY c.id`, string(ChallengeOriginSplit))
	if err != nil {
		return nil, err
	}
	children := map[int64][]int64{}
	for rows.Next() {
		var child, parent int64
		if err := rows.Scan(&child, &parent); err != nil {
			_ = rows.Close()
			return nil, err
		}
		children[parent] = append(children[parent], child)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	queue := make([]int64, 0, len(v.ids))
	for n := range v.ids {
		queue = append(queue, n)
	}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, child := range children[n] {
			if !v.ids[child] {
				v.ids[child] = true
				queue = append(queue, child)
			}
		}
	}
	ids := make([]int64, 0, len(v.ids))
	for n := range v.ids {
		ids = append(ids, n)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	deps, err := evaluateDependencies(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, n := range ids {
		if !selected[n] {
			v.Descendants = append(v.Descendants, formatChallengeID(n))
		}
		for _, d := range deps.Dependencies[n] {
			if !d.Met && !v.ids[d.DependsOn] {
				v.Waiting = append(v.Waiting, CycleScopeWait{ChallengeID: formatChallengeID(n), DependencyID: formatChallengeID(d.DependsOn)})
			}
		}
	}
	return v, nil
}

func (s *Store) readCycleScope(ctx context.Context) (*cycleScopeSnapshot, error) {
	var v *cycleScopeSnapshot
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) { v, err = readCycleScopeTx(ctx, tx); return err })
	return v, classifyReadWriteErr(err)
}

// ReadCycleScope は保存済み選択と現在の実効範囲を読み取る。
func (s *Store) ReadCycleScope(ctx context.Context) (*CycleScope, error) {
	v, err := s.readCycleScope(ctx)
	if err != nil {
		return nil, err
	}
	return &v.CycleScope, nil
}

// SetCycleScope replaces the entire selection or explicitly clears it. Validation
// and the write share one transaction; the previous selection survives any failure.
func (s *Store) SetCycleScope(ctx context.Context, ids []string, reset bool) (*CycleScope, error) {
	if reset == (len(ids) > 0) {
		return nil, ErrValidation
	}
	var result *cycleScopeSnapshot
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if reset {
			if _, err := tx.ExecContext(ctx, "DELETE FROM cycle_scope"); err != nil {
				return err
			}
		} else {
			seen := map[int64]bool{}
			selected := []string{}
			for _, id := range ids {
				n, ok := parseChallengeID(id)
				if !ok {
					return fmt.Errorf("%w: %s", ErrValidation, id)
				}
				if seen[n] {
					continue
				}
				if _, err := loadChallenge(ctx, tx, n); err != nil {
					return err
				}
				seen[n] = true
				selected = append(selected, formatChallengeID(n))
			}
			sort.Strings(selected)
			raw, err := json.Marshal(selected)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO cycle_scope(id, selected) VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET selected = excluded.selected", string(raw)); err != nil {
				return err
			}
		}
		var err error
		result, err = readCycleScopeTx(ctx, tx)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &result.CycleScope, nil
}

func (s *Store) cycleScopedContext(ctx context.Context) (context.Context, error) {
	if scopeSnapshot(ctx) != nil {
		return ctx, nil
	}
	v, err := s.readCycleScope(ctx)
	if err != nil {
		return nil, err
	}
	return context.WithValue(ctx, cycleScopeKey{}, v), nil
}

// listReleaseMonitors identifies approved releases that already have an external
// execution. They are observed even outside scope, but never sent a new command
// to start or land. Waiting runs must also be read on each pass; whether a wait
// keeps the cycle running is decided separately by CountRoundWork.
func (s *Store) listReleaseMonitors(ctx context.Context) ([]string, error) {
	var out []string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT o.id, o.challenge_id FROM operation o JOIN challenge c ON c.id = o.challenge_id
			JOIN contract_run k ON k.challenge_id = c.id WHERE o.kind = 'release' AND o.state = 'approved'
			AND c.status = 'done' AND k.ended_at IS NULL
			AND (k.operation_id = o.id OR k.kind = 'task') ORDER BY o.id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id, cid int64
			if err := rows.Scan(&id, &cid); err != nil {
				return err
			}
			if !cycleScopeAllows(ctx, cid) {
				out = append(out, formatOperationID(id))
			}
		}
		return rows.Err()
	})
	return out, classifyReadWriteErr(err)
}
