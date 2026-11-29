package core

import (
	"context"
	"database/sql"
	"fmt"
)

// IssueLifecycle is the persisted result, not a second challenge status.
type IssueLifecycle struct {
	Target         string `json:"target"`
	Title          string `json:"title"`
	URL            string `json:"url"`
	Repo           string `json:"repo"`
	CreateState    string `json:"create_state"`
	CreateFailures int    `json:"create_failures"`
	CreateError    string `json:"create_error"`
	CloseState     string `json:"close_state"`
	CloseFailures  int    `json:"close_failures"`
	CloseError     string `json:"close_error"`
}

const challengeIssueStatusSelect = `SELECT c.id,c.title,COALESCE(sb.url,''),ci.repo,ci.create_state,ci.create_failures,ci.create_error,ci.close_state,ci.close_failures,ci.close_error FROM challenge_issue ci JOIN challenge c ON c.id=ci.challenge_id LEFT JOIN source_binding sb ON sb.challenge_id=c.id`
const requirementIssueStatusSelect = `SELECT r.id,r.title,COALESCE(r.url,''),'','',0,'',ri.close_state,ri.close_failures,ri.close_error FROM requirement_issue ri JOIN requirement r ON r.id=ri.requirement_id`

func queryIssueStatuses(ctx context.Context, tx *sql.Tx, requirement bool, where string, args ...any) ([]IssueLifecycle, error) {
	q := challengeIssueStatusSelect
	if requirement {
		q = requirementIssueStatusSelect
	}
	var out []IssueLifecycle
	err := forEachRow(ctx, tx, q+" WHERE "+where, args, func(rows *sql.Rows) error {
		var id int64
		var st IssueLifecycle
		if err := rows.Scan(&id, &st.Title, &st.URL, &st.Repo, &st.CreateState, &st.CreateFailures, &st.CreateError, &st.CloseState, &st.CloseFailures, &st.CloseError); err != nil {
			return err
		}
		st.Target = formatChallengeID(id)
		if requirement {
			st.Target = formatRequirementID(id)
		}
		out = append(out, st)
		return nil
	})
	return out, err
}
func loadIssueLifecycle(ctx context.Context, tx *sql.Tx, id int64, requirement bool) (*IssueLifecycle, error) {
	where := "c.id=?"
	if requirement {
		where = "r.id=?"
	}
	rows, err := queryIssueStatuses(ctx, tx, requirement, where, id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}
func failedIssueClosures(ctx context.Context, tx *sql.Tx) ([]IssueLifecycle, error) {
	c, err := queryIssueStatuses(ctx, tx, false, "ci.close_failures>=3 ORDER BY c.id")
	if err != nil {
		return nil, err
	}
	r, err := queryIssueStatuses(ctx, tx, true, "ri.close_failures>=3 ORDER BY r.id")
	return append(c, r...), err
}

// RetryIssueClose resets the failure count only for the explicitly selected
// target, then uses exactly the same eligibility check and write procedure.
func (s *Store) RetryIssueClose(ctx context.Context, w IssueWriter, target string) (*IssueLifecycle, error) {
	id, requirement := parseRequirementID(target)
	if !requirement {
		var ok bool
		id, ok = parseChallengeID(target)
		if !ok {
			return nil, ErrNotFound
		}
	}
	j := issueCloseJob{id: id, requirement: requirement}
	unlock, err := s.tryIssueWriteLock(j.target())
	if err != nil {
		return nil, err
	}
	if unlock == nil {
		return nil, fmt.Errorf("%w: Issue の書き込み処理中", ErrConflict)
	}
	defer unlock()
	table, key := j.table()
	var picked *issueCloseJob
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		targetTable := "challenge"
		if requirement {
			targetTable = "requirement"
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM `+targetTable+` WHERE id=?)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		previous, err := loadIssueLifecycle(ctx, tx, id, requirement)
		if err != nil || previous == nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET close_failures=0 WHERE `+key+`=? AND close_state NOT IN ('done','skipped')`, id); err != nil {
			return err
		}
		jobs, err := selectIssueCloseJobs(ctx, tx)
		if err != nil {
			return err
		}
		for _, x := range jobs {
			if x.id == id && x.requirement == requirement {
				if w == nil {
					return fmt.Errorf("%w: GitHub Issue connection unavailable", ErrUpstreamFetchFailed)
				}
				x.body, err = s.closeJobBody(ctx, tx, x)
				x.retry = true
				picked = &x
				return err
			}
		}
		// Ineligible targets retain the prior failure count and will not be
		// silently removed from the status screen.
		_, err = tx.ExecContext(ctx, `UPDATE `+table+` SET close_failures=? WHERE `+key+`=?`, previous.CloseFailures, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if picked != nil {
		if err = s.processIssueClose(ctx, w, *picked); err != nil {
			return nil, err
		}
	}
	var result *IssueLifecycle
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = loadIssueLifecycle(ctx, tx, id, requirement)
		return err
	})
	return result, err
}
