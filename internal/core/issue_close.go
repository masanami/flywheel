package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Only confirmed reflections count. Rejected completion's discarded releases
// and superseded releases are no longer required; their current replacements
// are checked independently. A closed unmerged PR is not a reflection.
const reflectionIncomplete = `EXISTS (SELECT 1 FROM operation o WHERE o.challenge_id=c.id AND o.kind='release' AND NOT (o.state='executed' OR (o.state='closed' AND COALESCE(o.closed_reason,'') IN ('superseded','challenge_rejected','merged_outside'))))`
const challengeCloseWhere = `c.status='done' AND ci.create_state='done' AND ci.close_state NOT IN ('done','skipped') AND ci.close_failures<3 AND sb.external_key=ci.external_key AND NOT ` + reflectionIncomplete
const requirementCloseWhere = `ri.close_state NOT IN ('done','skipped') AND ri.close_failures<3 AND r.origin='issue' AND EXISTS(SELECT 1 FROM challenge c WHERE c.requirement_id=r.id AND c.status='done') AND NOT EXISTS(SELECT 1 FROM challenge c WHERE c.requirement_id=r.id AND (c.status NOT IN ('done','withdrawn') OR (c.status='done' AND ` + reflectionIncomplete + `)))`

// 取り込んだ Issue の記録（source_issue_close）の対象。完了・必要な反映が済み・いま partial でない課題だけ。
// 記録の作成時は partial でなくても、後で partial で承認し直した課題は閉じない。
const sourceCloseWhere = `c.status='done' AND si.close_state NOT IN ('done','skipped') AND si.close_failures<3 AND COALESCE(c.source_issue_scope,'whole')<>'partial' AND NOT ` + reflectionIncomplete

type issueCloseJob struct {
	id                       int64
	requirement, retry       bool
	source                   bool // 取り込んだ Issue の記録（source_issue_close）
	key, marker, state, body string
	failures                 int
}

func (j issueCloseJob) table() (string, string) {
	if j.requirement {
		return "requirement_issue", "requirement_id"
	}
	if j.source {
		return "source_issue_close", "challenge_id"
	}
	return "challenge_issue", "challenge_id"
}

func selectIssueCloseJobs(ctx context.Context, tx *sql.Tx) ([]issueCloseJob, error) {
	var jobs []issueCloseJob
	err := forEachRow(ctx, tx, `SELECT c.id,ci.external_key,ci.marker,ci.close_state,ci.close_failures FROM challenge_issue ci JOIN challenge c ON c.id=ci.challenge_id JOIN source_binding sb ON sb.challenge_id=c.id WHERE `+challengeCloseWhere+` ORDER BY c.id`, nil, func(rows *sql.Rows) error {
		var j issueCloseJob
		if err := rows.Scan(&j.id, &j.key, &j.marker, &j.state, &j.failures); err != nil {
			return err
		}
		jobs = append(jobs, j)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = forEachRow(ctx, tx, `SELECT c.id,si.external_key,si.marker,si.close_state,si.close_failures FROM source_issue_close si JOIN challenge c ON c.id=si.challenge_id JOIN source_binding sb ON sb.challenge_id=c.id AND sb.external_key=si.external_key WHERE `+sourceCloseWhere+` ORDER BY c.id`, nil, func(rows *sql.Rows) error {
		j := issueCloseJob{source: true}
		if err := rows.Scan(&j.id, &j.key, &j.marker, &j.state, &j.failures); err != nil {
			return err
		}
		jobs = append(jobs, j)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = forEachRow(ctx, tx, `SELECT r.id,r.external_key,ri.marker,ri.close_state,ri.close_failures FROM requirement_issue ri JOIN requirement r ON r.id=ri.requirement_id WHERE `+requirementCloseWhere+` ORDER BY r.id`, nil, func(rows *sql.Rows) error {
		j := issueCloseJob{requirement: true}
		if err := rows.Scan(&j.id, &j.key, &j.marker, &j.state, &j.failures); err != nil {
			return err
		}
		jobs = append(jobs, j)
		return nil
	})
	return jobs, err
}

// Record only demands settled after the migration, whether or not all
// reflections have landed yet. S3a demands resolved earlier are untouched.
func registerRequirementIssue(ctx context.Context, tx *sql.Tx, id int64) error {
	marker, err := newIssueMarker()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO requirement_issue(requirement_id,marker) SELECT r.id,? FROM requirement r WHERE r.id=? AND r.origin='issue' AND r.external_key IS NOT NULL AND EXISTS(SELECT 1 FROM challenge c WHERE c.requirement_id=r.id AND c.status='done')`, marker, id)
	return err
}

// registerSourceIssueClose は課題 id が完了へ遷移したとき、課題の取り込み元の Issue を閉じるための記録を作る。
// 作るのは、取り込み元の対応があり、flywheel が作った Issue でなく、計画の範囲が partial でない課題（NULL は whole と同じ）。
// すでに行があれば何もしない（再び完了しても増やさず、閉じる状態も戻さない）。
func registerSourceIssueClose(ctx context.Context, tx *sql.Tx, id int64) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM source_issue_close WHERE challenge_id=?)`, id).Scan(&exists); err != nil || exists {
		return err
	}
	marker, err := newIssueMarker()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO source_issue_close(challenge_id,external_key,marker) SELECT c.id,sb.external_key,? FROM challenge c JOIN source_binding sb ON sb.challenge_id=c.id WHERE c.id=? AND sb.external_key IS NOT NULL AND sb.external_key<>'' AND COALESCE(c.source_issue_scope,'whole')<>'partial' AND NOT EXISTS(SELECT 1 FROM challenge_issue ci WHERE ci.challenge_id=c.id AND ci.create_state='done' AND ci.external_key=sb.external_key)`, marker, id)
	return err
}

func (s *Store) closeJobBody(ctx context.Context, tx *sql.Tx, j issueCloseJob) (string, error) {
	var b strings.Builder
	if j.requirement {
		b.WriteString("Flywheel の区切りごとの結果:\n\n")
		err := forEachRow(ctx, tx, `SELECT c.title,c.status,COALESCE(sb.url,'') FROM challenge c LEFT JOIN source_binding sb ON sb.challenge_id=c.id WHERE c.requirement_id=? AND c.id NOT IN (SELECT COALESCE(origin_challenge_id,0) FROM requirement WHERE id=?) ORDER BY c.id`, []any{j.id, j.id}, func(rows *sql.Rows) error {
			var title, status, url string
			if err := rows.Scan(&title, &status, &url); err != nil {
				return err
			}
			result := "完了"
			if status == "withdrawn" {
				result = "取り下げ"
			}
			if url == "" {
				url = "Issue なし"
			}
			fmt.Fprintf(&b, "- %s: %s (%s)\n", title, result, url)
			return nil
		})
		if err != nil {
			return "", err
		}
	} else {
		ch, err := loadChallenge(ctx, tx, j.id)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "Flywheel で課題を完了しました: %s\n\n%s\n\nマージ済み PR:\n", ch.Title, ch.DoneCriteria)
		n := 0
		err = forEachRow(ctx, tx, `SELECT DISTINCT ref FROM operation WHERE challenge_id=? AND kind='release' AND (state='executed' OR (state='closed' AND closed_reason='merged_outside')) AND ref IS NOT NULL ORDER BY ref`, []any{j.id}, func(rows *sql.Rows) error {
			var ref string
			if err := rows.Scan(&ref); err != nil {
				return err
			}
			if _, _, ok := parseReleasePullRequestRef(ref); ok {
				fmt.Fprintf(&b, "- %s\n", ref)
				n++
			}
			return nil
		})
		if err != nil {
			return "", err
		}
		if n == 0 {
			b.WriteString("- PR なし\n")
		}
	}
	b.WriteString("\n" + strings.Replace(j.marker, " -->", ":close -->", 1))
	return s.publicIssueText(b.String()), nil
}

func (s *Store) closeIssueEligible(ctx context.Context, j issueCloseJob) (bool, error) {
	var ok bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		jobs, err := selectIssueCloseJobs(ctx, tx)
		if err != nil {
			return err
		}
		for _, x := range jobs {
			if x.id == j.id && x.requirement == j.requirement && x.source == j.source && x.key == j.key {
				ok = true
				break
			}
		}
		return nil
	})
	return ok, err
}
func (s *Store) updateCloseJob(ctx context.Context, j issueCloseJob, state, message string, failures int) error {
	table, key := j.table()
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE `+table+` SET close_state=?,close_error=?,close_failures=? WHERE `+key+`=?`, state, message, failures, j.id)
		return err
	})
}

func (s *Store) processIssueClose(ctx context.Context, w IssueWriter, j issueCloseJob) error {
	fail := func(reason string) error { return s.updateCloseJob(ctx, j, j.state, reason, j.failures+1) }
	repo, number, ok := parseExternalKey(j.key)
	if !ok {
		return fail("Issue の対応が不正です")
	}
	thread, err := w.GetIssueThread(ctx, repo, number)
	if err != nil {
		return fail("Issue を確認できません: " + err.Error())
	}
	if !strings.EqualFold(thread.Issue.ExternalKey, j.key) {
		return fail("Issue の対応を確認できません")
	}
	if !j.requirement && thread.Issue.State == "closed" {
		return s.updateCloseJob(ctx, j, "done", "", 0)
	}
	marker := strings.Replace(j.marker, " -->", ":close -->", 1)
	commented := false
	for _, comment := range thread.Comments {
		if strings.Contains(comment.Body, marker) {
			commented = true
			break
		}
	}
	if j.state == "commented" {
		commented = true
	}
	if !commented {
		// Only an explicit retry may resend after a successful read found
		// no marker. The target lock excludes another in-flight writer.
		if j.state == "commenting" && !j.retry {
			return fail("前回のコメントの結果が確認できません")
		}
		eligible, err := s.closeIssueEligible(ctx, j)
		if err != nil || !eligible {
			return err
		}
		claimed := false
		table, key := j.table()
		err = s.db.Write(ctx, func(tx *sql.Tx) error {
			res, err := tx.ExecContext(ctx, `UPDATE `+table+` SET close_state='commenting' WHERE `+key+`=? AND close_state=?`, j.id, j.state)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			claimed = n == 1
			return err
		})
		if err != nil || !claimed {
			return err
		}
		j.state = "commenting"
		if err = w.CommentIssue(ctx, repo, number, j.body); err != nil {
			if !errors.Is(err, ErrIssueWriteUncertain) {
				j.state = "pending"
			}
			return fail("完了コメントに失敗: " + err.Error())
		}
	}
	if err = s.updateCloseJob(ctx, j, "commented", "", j.failures); err != nil {
		return err
	}
	j.state = "commented"
	if thread.Issue.State != "closed" {
		eligible, err := s.closeIssueEligible(ctx, j)
		if err != nil || !eligible {
			return err
		}
		if err = w.CloseIssue(ctx, repo, number); err != nil {
			return fail("Issue クローズに失敗: " + err.Error())
		}
	}
	return s.updateCloseJob(ctx, j, "done", "", 0)
}

func (s *Store) processIssueClosures(ctx context.Context, w IssueWriter) error {
	if w == nil {
		return nil
	}
	var jobs []issueCloseJob
	err := s.db.Read(ctx, func(tx *sql.Tx) error { var err error; jobs, err = selectIssueCloseJobs(ctx, tx); return err })
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if err = s.processIssueCloseTarget(ctx, w, j); err != nil {
			return err
		}
	}
	return nil
}

func (j issueCloseJob) target() string {
	if j.requirement {
		return formatRequirementID(j.id)
	}
	return formatChallengeID(j.id)
}

func (s *Store) processIssueCloseTarget(ctx context.Context, w IssueWriter, initial issueCloseJob) error {
	unlock, err := s.tryIssueWriteLock(initial.target())
	if err != nil || unlock == nil {
		return err
	}
	defer unlock()
	// A manual retry may have completed after the initial job selection.
	var picked *issueCloseJob
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		jobs, err := selectIssueCloseJobs(ctx, tx)
		if err != nil {
			return err
		}
		for _, j := range jobs {
			if j.id == initial.id && j.requirement == initial.requirement && j.source == initial.source {
				j.body, err = s.closeJobBody(ctx, tx, j)
				picked = &j
				return err
			}
		}
		return nil
	})
	if err != nil || picked == nil {
		return err
	}
	return s.processIssueClose(ctx, w, *picked)
}
