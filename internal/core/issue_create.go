package core

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const issueRetryLimit = 3

type issueCreation struct {
	repo, marker, state string
	version, failures   int
}

func newIssueMarker() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("<!-- flywheel-issue:%x -->", b), nil
}

// prepareIssueCreation records the approved plan and the marker before any
// network write. Only the process changing pending to creating may POST.
func (s *Store) prepareIssueCreation(ctx context.Context, cid int64) (*issueCreation, error) {
	var out *issueCreation
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		ch, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if ch.Status != StatusInProgress {
			return nil
		}
		bound, err := loadSourceBindingByChallengeID(ctx, tx, cid)
		if err != nil {
			return err
		}
		if bound != nil {
			_, err = tx.ExecContext(ctx, `UPDATE challenge_issue SET create_state='skipped',create_failures=0,create_error='' WHERE challenge_id=? AND create_state='pending'`, cid)
			return err
		}
		plan, ok, err := loadApprovedPlan(ctx, tx, cid)
		if err != nil || !ok {
			return err
		}
		var repo sql.NullString
		if err = tx.QueryRowContext(ctx, `SELECT issue_repo FROM task_plan WHERE challenge_id=? AND version=?`, cid, plan.Version).Scan(&repo); err != nil {
			return err
		}
		if !repo.Valid || repo.String == "" {
			return nil
		}
		j := issueCreation{}
		err = tx.QueryRowContext(ctx, `SELECT repo,marker,create_state,plan_version,create_failures FROM challenge_issue WHERE challenge_id=?`, cid).Scan(&j.repo, &j.marker, &j.state, &j.version, &j.failures)
		if errors.Is(err, sql.ErrNoRows) {
			marker, err := newIssueMarker()
			if err != nil {
				return err
			}
			j = issueCreation{repo: repo.String, marker: marker, state: "pending", version: plan.Version}
			if _, err = tx.ExecContext(ctx, `INSERT INTO challenge_issue(challenge_id,plan_version,repo,marker) VALUES(?,?,?,?)`, cid, j.version, j.repo, j.marker); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if j.state == "done" || j.state == "skipped" {
			return nil
		}
		// An uncertain write is tied to its original destination. Never switch it
		// to another repo until the previous result is known.
		if j.version != plan.Version && j.state == "pending" {
			j.version, j.repo, j.failures = plan.Version, repo.String, 0
			if _, err = tx.ExecContext(ctx, `UPDATE challenge_issue SET plan_version=?,repo=?,create_failures=0,create_error='' WHERE challenge_id=?`, j.version, j.repo, cid); err != nil {
				return err
			}
		}
		out = &j
		return nil
	})
	return out, classifyReadWriteErr(err)
}

func (s *Store) ensureChallengeIssue(ctx context.Context, in DelegateInput, cid int64) (string, error) {
	j, err := s.prepareIssueCreation(ctx, cid)
	if err != nil || j == nil {
		return "", err
	}
	hold := func(reason string) (string, error) {
		_, err := s.transition(ctx, ChannelCLI, formatChallengeID(cid), OpHold, func(ctx context.Context, tc *transitionCtx) error {
			id, err := insertHoldWithOptions(ctx, tc, fmt.Sprintf("Issue 作成先: %s\n%d 回失敗: %s", j.repo, j.failures, reason), HoldKindHuman, tc.current.Status, nil, HoldOptionsInput{Required: true, ChallengeWide: true, Options: []HoldOption{{ID: "retry", Label: "もう一度作る"}, {ID: "skip", Label: "Issue を作らずに進める"}}})
			if err != nil {
				return err
			}
			_, err = tc.tx.ExecContext(ctx, `UPDATE challenge_issue SET hold_id=? WHERE challenge_id=?`, id, cid)
			return err
		})
		return reason, err
	}
	if j.failures >= issueRetryLimit {
		return hold("Issue 作成の対応待ち（前回までの失敗）")
	}
	fail := func(reason string, definite bool) (string, error) {
		j.failures++
		err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE challenge_issue SET create_failures=?,create_error=?,create_state=CASE WHEN ? THEN 'pending' ELSE create_state END WHERE challenge_id=?`, j.failures, reason, definite, cid)
			return err
		})
		if err != nil {
			return "", err
		}
		if j.failures >= issueRetryLimit {
			return hold(reason)
		}
		return reason, nil
	}
	sources, err := LoadSourcesDeclaration(s.workspace)
	if err != nil || issueDestination(in.ConnDecl, sourcesOrEmpty(sources), j.repo) == "" {
		return fail("承認済みの Issue 作成先を利用できません", false)
	}
	writer, ok := in.Upstream.(IssueWriter)
	if !ok {
		return fail("Issue 書き込み接続がありません", false)
	}
	src, _, _ := findDeclaredSource(sources.Sources, j.repo)
	var issue *UpstreamIssue
	if j.state == "creating" {
		issue, err = writer.FindIssueByMarker(ctx, j.repo, j.marker)
		if err != nil || issue == nil {
			return fail("前回の Issue 作成結果を確認できません", false)
		}
	} else {
		login := ""
		if len(src.SelfAssignees) > 0 {
			login = NormalizeLogin(src.SelfAssignees[0])
		} else {
			login, err = writer.CurrentLogin(ctx)
		}
		if err != nil || login == "" {
			return fail("Issue の担当者を確認できません", false)
		}
		var ch *Challenge
		var origin sql.NullString
		err = s.db.Read(ctx, func(tx *sql.Tx) error {
			ch, err = loadChallenge(ctx, tx, cid)
			if err != nil {
				return err
			}
			return tx.QueryRowContext(ctx, `SELECT r.url FROM challenge c LEFT JOIN requirement r ON r.id=c.requirement_id WHERE c.id=?`, cid).Scan(&origin)
		})
		if err != nil {
			return "", err
		}
		body := s.publicIssueText(ch.Description) + "\n\n## 達成条件\n\n" + s.publicIssueText(ch.DoneCriteria)
		if origin.Valid {
			body += "\n\n元の Issue: " + origin.String
		}
		body += "\n\n" + j.marker
		won := false
		err = s.db.Write(ctx, func(tx *sql.Tx) error {
			// Recheck the approval after loading the assignee and text; a new
			// approved plan may have arrived while the upstream was read.
			plan, ok, err := loadApprovedPlan(ctx, tx, cid)
			if err != nil || !ok || plan.Version != j.version {
				return err
			}
			res, err := tx.ExecContext(ctx, `UPDATE challenge_issue SET create_state='creating' WHERE challenge_id=? AND create_state='pending' AND plan_version=? AND repo=? AND NOT EXISTS(SELECT 1 FROM source_binding WHERE challenge_id=?) AND EXISTS(SELECT 1 FROM challenge WHERE id=? AND status=?)`, cid, j.version, j.repo, cid, cid, StatusInProgress)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			won = n == 1
			return err
		})
		if err != nil {
			return "", err
		}
		if !won {
			return "Issue 作成状態を確認中", nil
		}
		created, err := writer.CreateIssue(ctx, j.repo, s.publicIssueText(ch.Title), body, login)
		if err != nil {
			return fail("GitHub Issue 作成失敗: "+err.Error(), !errors.Is(err, ErrIssueWriteUncertain))
		}
		issue = &created
	}
	if issue.State != "open" || !strings.EqualFold(issue.Repo, j.repo) || !strings.Contains(issue.Body, j.marker) {
		return fail("作成済み Issue が閉じているか、照合できません", false)
	}
	err = s.mutate(ctx, ChannelCLI, func(tx *sql.Tx, rec *activityRecorder) error {
		ch, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if ch.Status != StatusInProgress {
			return ErrInvalidTransition
		}
		if isChild, err := sourceChildExists(ctx, tx, issue.ExternalKey); err != nil {
			return err
		} else if isChild {
			return ErrIssueBoundElsewhere
		}
		_, err = insertSourceBinding(ctx, tx, rec.at, cid, createSourceBindingInput{SourceID: src.ID, ExternalKey: issue.ExternalKey, URL: issue.URL, Fingerprint: Fingerprint(issue.Body), UpstreamState: upstreamStateOpen, PolicyState: policyStateInPolicy, CommentsCount: issue.Comments, UpstreamUpdatedAt: issue.UpdatedAt, ReadUpstreamUpdatedAt: issue.UpdatedAt})
		if err != nil {
			return err
		}
		version, err := bumpChallengeVersion(ctx, tx, formatTimestamp(rec.at), cid, ch)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE challenge_issue SET create_state='done',external_key=?,create_failures=0,create_error='' WHERE challenge_id=?`, issue.ExternalKey, cid); err != nil {
			return err
		}
		return rec.record("challenge", cid, "bind", map[string]any{"external_key": nil}, map[string]any{"external_key": issue.ExternalKey, "source_id": src.ID, "url": issue.URL, "version": version})
	})
	if err != nil {
		return fail("作成済み Issue を紐づけられません: "+err.Error(), false)
	}
	return "", nil
}

func sourcesOrEmpty(d *SourcesDeclaration) []SourceEntry {
	if d == nil {
		return nil
	}
	return d.Sources
}

func applyIssueCreationAnswer(ctx context.Context, tc *transitionCtx, holdID int64, option string) error {
	state := "CASE WHEN create_state='creating' THEN 'creating' ELSE 'pending' END"
	if option == "skip" {
		state = "'skipped'"
	} else if option != "retry" {
		return nil
	}
	_, err := tc.tx.ExecContext(ctx, `UPDATE challenge_issue SET create_state=`+state+`,create_failures=0,create_error='',hold_id=NULL WHERE challenge_id=? AND hold_id=?`, tc.id, holdID)
	return err
}
