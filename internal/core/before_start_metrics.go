package core

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// 「着手まで」の前と後の比べ（docs/features/before-start-evaluation.md の「4. 前と後の分け方」と「5. 「着手まで」の画面」）。
// 読み取りだけで、ストアを書かず、判断点も claude も起動しない。
//
// 時刻の比較: 課題の計画（task_plan.created_at）も変更の時刻（instruction_record.recorded_at・contract_run.started_at）も
// formatTimestamp の形（UTC・ミリ秒つき）で入る。比べるときは parseTimestamp で時刻にしてから比べ、日付はサーバーのローカルの時刻で取る。

// BeforeStartMinSample は、前か後の件数がこれより少ないとき「件数が少なめ」と出す境の件数。
const BeforeStartMinSample = 10

// BeforeStartChangeItem は、まとめた変更に含まれる変わったもの 1 つ。
type BeforeStartChangeItem struct {
	Target InstructionChangeTarget
	Kind   InstructionChangeKind
	// Path は利用者の文書の相対のパス（ほかは nil）。
	Path *string
}

// BeforeStartChange は、同じ日（サーバーのローカルの時刻の日付）の変更を 1 つにまとめたもの。
type BeforeStartChange struct {
	// Date はローカルの日付（YYYY-MM-DD）。
	Date string
	// At はその日のいちばん早い変更の時刻（formatTimestamp の形）。
	At string
	// Items は変わったもの。同じ対象・種類・文書は 1 つにし、変更の並びの順で持つ。
	Items []BeforeStartChangeItem
}

// BeforeStartSide は前か後の 1 つの組の集計。
type BeforeStartSide struct {
	// Count は組に入った課題の数（状態は問わない）。
	Count int
	// Answered はいま完了していて答えのある課題の数。
	Answered int
	Good     int
	Fair     int
	Poor     int
	// Reasons は理由ごとの件数（4 つの理由の全部をキーに持つ）。
	Reasons map[SurveyReason]int
	// Reference は参考の数字（11 個の値。記録のある課題が無い値は nil）。
	Reference ReferenceValues
}

// BeforeStartMetrics は変更の一覧と、選んだ変更の前と後の集計。
type BeforeStartMetrics struct {
	// Changes は新しい順の変更の一覧。
	Changes []BeforeStartChange
	// Selected・Before・After は、変更が 1 つも無いとき nil。
	Selected *BeforeStartChange
	Before   *BeforeStartSide
	After    *BeforeStartSide
}

func newBeforeStartSide() *BeforeStartSide {
	return &BeforeStartSide{Reasons: map[SurveyReason]int{
		SurveyReasonTooMuch: 0, SurveyReasonNotEnough: 0, SurveyReasonWrongDirection: 0, SurveyReasonHardToUse: 0,
	}}
}

// groupInstructionChangesByDay は、時刻の古い順の変更を、ローカルの日付ごとに 1 つにまとめて古い順で返す。
// 時刻を読めない変更は数えない。
func groupInstructionChangesByDay(changes []InstructionChange) []BeforeStartChange {
	var out []BeforeStartChange
	for _, c := range changes {
		t, err := parseTimestamp(c.At)
		if err != nil {
			continue
		}
		date := t.In(time.Local).Format(MetricsDateLayout)
		item := BeforeStartChangeItem{Target: c.Target, Kind: c.Kind, Path: c.Path}
		if n := len(out); n > 0 && out[n-1].Date == date {
			g := &out[n-1]
			dup := false
			for _, it := range g.Items {
				if it.Target == item.Target && it.Kind == item.Kind && samePathPtr(it.Path, item.Path) {
					dup = true
					break
				}
			}
			if !dup {
				g.Items = append(g.Items, item)
			}
			continue
		}
		out = append(out, BeforeStartChange{Date: date, At: c.At, Items: []BeforeStartChangeItem{item}})
	}
	return out
}

func samePathPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// BeforeStartMetrics は、変更 change（YYYY-MM-DD。空なら、いちばん新しい変更）の前と後の集計を返す。
// 形の違う日付・一覧に無い日付（変更が 1 つも無いときの日付を含む）は ErrValidation。
//
// 前は「1 つ前の変更の時刻以上、選んだ変更の時刻未満」、後は「選んだ変更の時刻以上、次の変更の時刻未満」に計画ができた課題
// （1 つ前が無ければ記録の始めから、次が無ければいままで。1 つ前・次はまとめた後の並びで決める）。計画ができた時刻は計画の版 1 の
// created_at で、作り直しても 1 回だけ数える。課題の状態は問わない。答えは、いま完了（done）していて答えのある課題だけを数える。
func (s *Store) BeforeStartMetrics(ctx context.Context, change string) (*BeforeStartMetrics, error) {
	if change != "" {
		if _, err := time.Parse(MetricsDateLayout, change); err != nil {
			return nil, fmt.Errorf("%w: change must be a date in YYYY-MM-DD form", ErrValidation)
		}
	}
	raw, err := s.ListInstructionChanges(ctx)
	if err != nil {
		return nil, err
	}
	asc := groupInstructionChangesByDay(raw)
	res := &BeforeStartMetrics{Changes: make([]BeforeStartChange, 0, len(asc))}
	for i := len(asc) - 1; i >= 0; i-- {
		res.Changes = append(res.Changes, asc[i])
	}
	if len(asc) == 0 {
		if change != "" {
			return nil, fmt.Errorf("%w: change %s is not in the list of changes", ErrValidation, change)
		}
		return res, nil
	}
	sel := len(asc) - 1
	if change != "" {
		sel = -1
		for i, c := range asc {
			if c.Date == change {
				sel = i
				break
			}
		}
		if sel < 0 {
			return nil, fmt.Errorf("%w: change %s is not in the list of changes", ErrValidation, change)
		}
	}
	selAt, err := parseTimestamp(asc[sel].At)
	if err != nil {
		return nil, err
	}
	var prevAt, nextAt *time.Time
	if sel > 0 {
		t, err := parseTimestamp(asc[sel-1].At)
		if err != nil {
			return nil, err
		}
		prevAt = &t
	}
	if sel+1 < len(asc) {
		t, err := parseTimestamp(asc[sel+1].At)
		if err != nil {
			return nil, err
		}
		nextAt = &t
	}
	chosen := asc[sel]
	res.Selected = &chosen
	res.Before, res.After = newBeforeStartSide(), newBeforeStartSide()
	res.Before.Reference, res.After.Reference = newReferenceValues(), newReferenceValues()
	// 次の変更が無いときの後は「いままで」。いまより未来の時刻の計画（時計の補正・別の環境の記録）は数えない。
	now := s.currentTime()
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT p.challenge_id, p.created_at, c.status, s.answer, s.reason
FROM task_plan p
JOIN challenge c ON c.id = p.challenge_id
LEFT JOIN completion_survey s ON s.challenge_id = p.challenge_id
WHERE p.version = 1`)
		if err != nil {
			return err
		}
		var beforeIDs, afterIDs []int64
		for rows.Next() {
			var cid int64
			var created, status string
			var answer, reason sql.NullString
			if err := rows.Scan(&cid, &created, &status, &answer, &reason); err != nil {
				return err
			}
			t, err := parseTimestamp(created)
			if err != nil {
				continue
			}
			var side *BeforeStartSide
			switch {
			case t.Before(selAt) && (prevAt == nil || !t.Before(*prevAt)):
				side = res.Before
				beforeIDs = append(beforeIDs, cid)
			case !t.Before(selAt) && ((nextAt == nil && !t.After(now)) || (nextAt != nil && t.Before(*nextAt))):
				side = res.After
				afterIDs = append(afterIDs, cid)
			default:
				continue
			}
			side.Count++
			if Status(status) != StatusDone || !answer.Valid {
				continue
			}
			side.Answered++
			switch SurveyAnswer(answer.String) {
			case SurveyGood:
				side.Good++
			case SurveyFair:
				side.Fair++
			case SurveyPoor:
				side.Poor++
			}
			if reason.Valid {
				side.Reasons[SurveyReason(reason.String)]++
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		for _, g := range []struct {
			ids  []int64
			side *BeforeStartSide
		}{{beforeIDs, res.Before}, {afterIDs, res.After}} {
			per, err := loadReferenceForChallenges(ctx, tx, g.ids)
			if err != nil {
				return err
			}
			g.side.Reference = aggregateReference(per)
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return res, nil
}
