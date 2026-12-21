package core

// このファイルは、閲覧だけの経路（internal/server。docs/features/m4-ui-server.md
// §アーキテクチャ決定）のために core が公開する読み取り専用の API を持つ。
// どれもストアへ書き込まない（回収もしない）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// ResolveWorkspaceDir は M1 の探索規則（--workspace → FLYWHEEL_WORKSPACE →
// カレントディレクトリから上位へ）でワークスペースのディレクトリだけを解決する。
// ストアを開かず、ストアが無くてもパスを返す。明示された基点はそのまま返す。
// 明示が無く、上位にもストアが見つからなければカレントディレクトリを返す。
func ResolveWorkspaceDir(workspaceFlag string) (string, error) {
	base, explicit, err := resolveBaseDirExplicit(workspaceFlag)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrStoreError, err)
	}
	if explicit {
		return base, nil
	}
	if dir, ok := findWorkspace(base); ok {
		return dir, nil
	}
	return base, nil
}

// SchemaVersion は開いているストアの現在のスキーマ版（PRAGMA user_version）を
// 読み直して返す。
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	})
	if err = classifyReadWriteErr(err); err != nil {
		return 0, err
	}
	return v, nil
}

// IsCurrent は、このストアを開いたときのファイルが今もワークスペースの
// ストアのパスにあるか（削除・別のファイルへの差し替えをされていないか）を返す。
// ファイルを読み書きしない。
func (s *Store) IsCurrent() bool {
	if s.file == nil {
		return true
	}
	info, err := os.Stat(storeDBPath(s.workspace))
	return err == nil && os.SameFile(s.file, info)
}

// LatestSchemaVersion はこのバイナリが知るスキーマ版の最大値を返す。SchemaVersion が
// これより大きければ、開いた後にストアが新しい版へ上げられている。
func LatestSchemaVersion() (int, error) {
	migrations, err := store.Migrations()
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrStoreError, err)
	}
	latest := 0
	for _, m := range migrations {
		if m.Version > latest {
			latest = m.Version
		}
	}
	return latest, nil
}

// UnansweredHold は未回答の保留 1 件（課題の情報つき）。RunID は "R-<n>" か nil。
type UnansweredHold struct {
	QuestionTitle *string
	AwaitingHuman bool
	// HoldID は保留の表示用の ID（"H-<番号>"）、Scope は止める範囲（task か challenge）。
	HoldID      string
	Scope       string
	ChallengeID string
	Title       string
	Question    string
	RaisedAt    time.Time
	FromStatus  Status
	RunID       *string
	// TaskID は保留が付いているタスクの ID（"T-<n>"）。タスクに付いていなければ nil。
	TaskID *string
	// Options・OptionButtons・Check は、画面のボタンで答えるための値（Hold の同名の欄と同じ。選択肢が無ければ Options は nil）。
	Options       []HoldOption
	OptionButtons []bool
	Check         string
	// SupervisorFindings・SupervisorRecommendation は、スーパーバイザーがオーナーへ上げたときに残した調べたことと推奨（無ければ空）。
	SupervisorFindings       string
	SupervisorRecommendation string
	// Explanation は問いの説明（無ければ nil）。
	Explanation *HoldExplanation
	// SpecDraftQuestions は、この保留が仕様の下書きに残った問いへの回答を待つ保留（課題の下書きづくりの記録が指している保留で、理由が問い〔spec_question〕か回数の上限〔spec_attempt_limit〕のもの）のとき、
	// 記録に残っている問いの数。ほかの保留は nil。nil でないことが「下書きの保留」の印で、問いが記録に無い保留は 0。
	SpecDraftQuestions *int
	// SpecDraftQuestionList は、説明を持つ（新しい見せ方の）下書きの問いの保留のときだけ入る、記録に残っている問いの全部（全文・題名・読む文つき）。
	// 説明の無い保留は nil。
	SpecDraftQuestionList []SpecDraftQuestion
}

// ListUnansweredHolds は未回答の保留を raised_at の古い順（同時刻は課題の ID の
// 昇順）で返す。回答済みの保留・閉じた保留・種類が親が直接行うの保留（オーナーが答える問いではない）は含めない。
func (s *Store) ListUnansweredHolds(ctx context.Context) ([]UnansweredHold, error) {
	return s.ListUnansweredHoldsFor(ctx, nil)
}

// ListUnansweredHoldsFor は確認中も一覧に残し、現在の宣言に従って人の回答待ちかを返す。
func (s *Store) ListUnansweredHoldsFor(ctx context.Context, agent *AgentDeclaration) ([]UnansweredHold, error) {
	enabled := supervisorEnabled(agent)
	out := []UnansweredHold{}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT h.id, h.scope, h.challenge_id, c.title, h.question, h.question_title, h.supervisor_state, h.raised_at, h.from_status, h.run_id, h.task_id,
			        h.options, h.option_required, h.reason, h.supervisor_findings, h.supervisor_recommendation, h.stop_kind, h.explanation,
			        s.challenge_id, s.questions, s.hold_reason
			 FROM hold h JOIN challenge c ON c.id = h.challenge_id
			 LEFT JOIN spec_draft s ON s.hold_id = h.id
			 WHERE h.answer IS NULL AND h.closed_at IS NULL AND h.kind = ?
			 ORDER BY h.raised_at, h.challenge_id, h.id`, string(HoldKindHuman))
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var (
				hid         int64
				scope       sql.NullString
				cid         int64
				raisedAt    string
				fromStatus  string
				runID       sql.NullInt64
				taskID      sql.NullInt64
				optsJSON    sql.NullString
				optReq      int
				reason      sql.NullString
				supFind     sql.NullString
				supRec      sql.NullString
				stopKind    sql.NullString
				draftCID    sql.NullInt64
				draftQs     sql.NullString
				draftWhy    sql.NullString
				explanation sql.NullString
				state       sql.NullString
				h           UnansweredHold
			)
			if err := rows.Scan(&hid, &scope, &cid, &h.Title, &h.Question, &h.QuestionTitle, &state, &raisedAt, &fromStatus, &runID, &taskID, &optsJSON, &optReq, &reason, &supFind, &supRec, &stopKind, &explanation, &draftCID, &draftQs, &draftWhy); err != nil {
				return err
			}
			h.AwaitingHuman = !enabled || state.String != string(SupervisorStatePending)
			// 下書きの保留の印は、理由が問い（spec_question）と回数の上限（spec_attempt_limit。問いが残ったまま止まりうる）のときに付け、課題の詳細で問いを見て答えさせる。
			// 失敗（spec_failed）の保留は問いが無く問いへの回答待ちではないので、今までどおり行の中の選択肢で答える。
			if draftCID.Valid && specDraftHoldPointsToDetail(SpecDraftHoldReason(draftWhy.String)) {
				var qs []SpecDraftQuestion
				if draftQs.Valid {
					if err := json.Unmarshal([]byte(draftQs.String), &qs); err != nil {
						return fmt.Errorf("spec_draft questions: %w", err)
					}
				}
				n := len(qs)
				h.SpecDraftQuestions = &n
				if explanation.Valid && explanation.String != "" {
					h.SpecDraftQuestionList = append([]SpecDraftQuestion{}, qs...)
				}
			}
			if optsJSON.Valid {
				opts, err := parseHoldOptions(&optsJSON.String)
				if err != nil {
					return err
				}
				h.Options = opts
			}
			specQs, err := specQuestionsForCheck(draftWhy, draftQs, h.Options)
			if err != nil {
				return err
			}
			h.Check = holdCheckValueWithQuestions(h.Question, h.Options, optReq == 1, specQs)
			h.OptionButtons = holdOptionButtons(holdButtonReason(reason.String, stopKind.String), h.Options)
			h.SupervisorFindings, h.SupervisorRecommendation = supFind.String, supRec.String
			if h.Explanation, err = parseHoldExplanation(explanation); err != nil {
				return err
			}
			t, err := parseTimestamp(raisedAt)
			if err != nil {
				return err
			}
			h.ChallengeID = formatChallengeID(cid)
			h.HoldID = formatHoldID(hid)
			h.Scope = holdScopeLabel(HoldScope(scope.String))
			h.RaisedAt = t
			h.FromStatus = Status(fromStatus)
			if runID.Valid {
				v := formatRunID(runID.Int64)
				h.RunID = &v
			}
			if taskID.Valid {
				v := formatTaskID(taskID.Int64)
				h.TaskID = &v
			}
			out = append(out, h)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// RunReport は委譲の run の報告のうち、人間が読む 2 つ。無ければ空の配列。
type RunReport struct {
	RunID       string
	Assumptions []string
	Unverified  []string
}

// ReadRunReport は run の報告（.flywheel/runs/<ID>/stdout.json の
// structured_output の assumptions と unverified）を読む。run の ID の形
// （R-<正の整数>）が違えばファイルを読まずに ErrValidation、ストアに run が
// 無ければ ErrNotFound。ファイル・キーが無い、または読み取れない形なら空の配列。
func (s *Store) ReadRunReport(ctx context.Context, runID string) (*RunReport, error) {
	n, ok := parseRunID(runID)
	if !ok {
		return nil, ErrValidation
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		r, err := loadRunByID(ctx, tx, n)
		if err != nil {
			return err
		}
		if r == nil {
			return ErrNotFound
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}

	report := &RunReport{RunID: runID, Assumptions: []string{}, Unverified: []string{}}
	data, err := os.ReadFile(filepath.Join(runDirPath(s.workspace, runID), "stdout.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return report, nil
		}
		return nil, fmt.Errorf("%w: read run report: %w", ErrStoreError, err)
	}
	var doc struct {
		StructuredOutput map[string]json.RawMessage `json:"structured_output"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return report, nil
	}
	if v, ok := decodeStrings(doc.StructuredOutput["assumptions"]); ok {
		report.Assumptions = v
	}
	if v, ok := decodeStrings(doc.StructuredOutput["unverified"]); ok {
		report.Unverified = v
	}
	return report, nil
}

func decodeStrings(raw json.RawMessage) ([]string, bool) {
	var v []string
	if raw == nil || json.Unmarshal(raw, &v) != nil || v == nil {
		return nil, false
	}
	return v, true
}
