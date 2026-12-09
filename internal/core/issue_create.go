package core

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const issueRetryLimit = 3

// issueBodyMaxRunes は GitHub の Issue の本文の上限（文字数）。
const issueBodyMaxRunes = 65536

type issueCreation struct {
	repo, marker, state string
	version, failures   int
	approvedVersion     int
	approvedRepo        string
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
		j := issueCreation{}
		err = tx.QueryRowContext(ctx, `SELECT repo,marker,create_state,plan_version,create_failures FROM challenge_issue WHERE challenge_id=?`, cid).Scan(&j.repo, &j.marker, &j.state, &j.version, &j.failures)
		if errors.Is(err, sql.ErrNoRows) {
			if repo.String == "" {
				return nil
			}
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
		if j.state == "done" || j.state == "skipped" || (j.state == "pending" && repo.String == "") {
			return nil
		}
		j.approvedVersion, j.approvedRepo = plan.Version, repo.String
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
	unlock, err := s.tryIssueWriteLock(formatChallengeID(cid))
	if err != nil {
		return "", err
	}
	if unlock == nil {
		return "Issue の書き込み処理中", nil
	}
	defer unlock()
	return s.ensureChallengeIssueLocked(ctx, in, cid)
}

func (s *Store) ensureChallengeIssueLocked(ctx context.Context, in DelegateInput, cid int64) (string, error) {
	j, err := s.prepareIssueCreation(ctx, cid)
	if err != nil || j == nil {
		return "", err
	}
	hold := func(reason string) (string, error) {
		_, err := s.transition(ctx, ChannelCLI, formatChallengeID(cid), OpHold, func(ctx context.Context, tc *transitionCtx) error {
			id, err := insertHoldWithOptions(ctx, tc, fmt.Sprintf("Issue 作成先: %s\n%d 回失敗: %s", j.repo, j.failures, reason), HoldKindHuman, tc.current.Status, nil, HoldOptionsInput{Required: true, ChallengeWide: true, Options: []HoldOption{{ID: "retry", Label: "もう一度作る", Description: "前回の Issue を照合し、見つからない場合だけ再作成します。"}, {ID: "skip", Label: "Issue を作らずに進める"}}})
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
	writer, ok := in.Upstream.(IssueWriter)
	if !ok {
		return fail("Issue 書き込み接続がありません", false)
	}
	var issue *UpstreamIssue
	if j.state == "creating" || j.state == "retrying" {
		issue, err = writer.FindIssueByMarker(ctx, j.repo, j.marker)
		if err != nil {
			return fail("前回の Issue 作成結果を確認できません: "+err.Error(), false)
		}
		if issue == nil {
			if j.state != "retrying" {
				return fail("前回の Issue 作成結果を確認できません", false)
			}
			// A human explicitly authorized one retry. A successful full
			// lookup with no marker permits rearming, never a failed read.
			rearmed, err := s.rearmIssueCreation(ctx, cid, j)
			if err != nil {
				return "", err
			}
			if !rearmed {
				return "Issue 作成状態を確認中", nil
			}
			return s.ensureChallengeIssueLocked(ctx, in, cid)
		}
		if !strings.EqualFold(j.repo, j.approvedRepo) {
			return fail(fmt.Sprintf("作成済み Issue %s は最新の承認先 %s と異なります。紐づけずに停止します", issue.ExternalKey, j.approvedRepo), false)
		}
	}
	sources, err := LoadSourcesDeclaration(s.workspace)
	if err != nil || issueDestination(in.ConnDecl, sourcesOrEmpty(sources), j.repo) == "" {
		return fail("承認済みの Issue 作成先を利用できません", false)
	}
	src, _, _ := findDeclaredSource(sources.Sources, j.repo)
	if issue == nil {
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
		var requestDoc *RequestDocument
		err = s.db.Read(ctx, func(tx *sql.Tx) error {
			ch, err = loadChallenge(ctx, tx, cid)
			if err != nil {
				return err
			}
			if requestDoc, err = loadRequestDocument(ctx, tx, cid); err != nil {
				return err
			}
			return tx.QueryRowContext(ctx, `SELECT r.url FROM challenge c LEFT JOIN requirement r ON r.id=c.requirement_id WHERE c.id=?`, cid).Scan(&origin)
		})
		if err != nil {
			return "", err
		}
		// 課題自身の要求の文書（解決の 1）があれば、課題の説明の代わりに本文の先頭へ置く。
		// 要求の記録の文書（requirement）・取り込んだ Issue（issue）は課題の説明のまま（区切りの範囲を書くため）。
		lead := ch.Description
		if requestDoc != nil && requestDoc.Kind == RequestDocumentKindChallenge {
			lead = requestDoc.Body
		}
		body := s.publicIssueText(lead) + "\n\n## 達成条件\n\n" + s.publicIssueText(ch.DoneCriteria)
		if origin.Valid {
			body += "\n\n元の Issue: " + origin.String
		}
		body += "\n\n" + j.marker
		// 組み立てた本文が上限を超えると GitHub は毎回拒否し、再試行しても直らない。送る前に確定の失敗として止める。
		if n := utf8.RuneCountInString(body); n > issueBodyMaxRunes {
			return fail(fmt.Sprintf("Issue の本文が GitHub の上限（%d 文字）を超えています（%d 文字）。要求の文書か達成条件を短くするか、Issue を作らずに進めてください", issueBodyMaxRunes, n), true)
		}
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
		plan, ok, err := loadApprovedPlan(ctx, tx, cid)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidTransition
		}
		var approvedRepo sql.NullString
		if err = tx.QueryRowContext(ctx, `SELECT issue_repo FROM task_plan WHERE challenge_id=? AND version=?`, cid, plan.Version).Scan(&approvedRepo); err != nil {
			return err
		}
		if !strings.EqualFold(approvedRepo.String, j.repo) {
			return fmt.Errorf("最新の承認先 %s と作成済み Issue %s の作成先が異なります", approvedRepo.String, issue.ExternalKey)
		}
		if isChild, err := sourceChildExists(ctx, tx, issue.ExternalKey); err != nil {
			return err
		} else if isChild {
			return ErrIssueBoundElsewhere
		}
		_, err = insertSourceBinding(ctx, tx, rec.at, cid, createSourceBindingInput{SourceID: src.ID, ExternalKey: issue.ExternalKey, URL: issue.URL, Fingerprint: Fingerprint(issue.Body), UpstreamState: upstreamStateOpen, PolicyState: policyStateInPolicy, CommentsCount: issue.Comments, UpstreamUpdatedAt: issue.UpdatedAt, ReadUpstreamUpdatedAt: issue.UpdatedAt, ContentFingerprint: ContentFingerprint(issue.Title, issue.Body)})
		if err != nil {
			return err
		}
		version, err := bumpChallengeVersion(ctx, tx, formatTimestamp(rec.at), cid, ch)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE challenge_issue SET create_state='done',plan_version=?,external_key=?,create_failures=0,create_error='' WHERE challenge_id=?`, plan.Version, issue.ExternalKey, cid); err != nil {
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
	state := "CASE WHEN create_state IN ('creating','retrying') THEN 'retrying' ELSE 'pending' END"
	if option == "skip" {
		state = "'skipped'"
	} else if option != "retry" {
		return nil
	}
	_, err := tc.tx.ExecContext(ctx, `UPDATE challenge_issue SET create_state=`+state+`,create_failures=0,create_error='',hold_id=NULL WHERE challenge_id=? AND hold_id=?`, tc.id, holdID)
	return err
}

// rearmIssueCreation is called only after explicit retry and successful marker
// reconciliation. Keep the marker, but use the currently approved destination.
func (s *Store) rearmIssueCreation(ctx context.Context, cid int64, j *issueCreation) (bool, error) {
	var rearmed bool
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		plan, ok, err := loadApprovedPlan(ctx, tx, cid)
		if err != nil || !ok || plan.Version != j.approvedVersion {
			return err
		}
		var repo sql.NullString
		if err = tx.QueryRowContext(ctx, `SELECT issue_repo FROM task_plan WHERE challenge_id=? AND version=?`, cid, plan.Version).Scan(&repo); err != nil {
			return err
		}
		if !strings.EqualFold(repo.String, j.approvedRepo) {
			return nil
		}
		state := "pending"
		dest := repo.String
		if dest == "" {
			state = "skipped"
			dest = j.repo
		}
		res, err := tx.ExecContext(ctx, `UPDATE challenge_issue SET create_state=?,plan_version=?,repo=?,create_error='' WHERE challenge_id=? AND create_state='retrying' AND marker=? AND NOT EXISTS(SELECT 1 FROM source_binding WHERE challenge_id=?) AND EXISTS(SELECT 1 FROM challenge WHERE id=? AND status=?)`, state, plan.Version, dest, cid, j.marker, cid, cid, StatusInProgress)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		rearmed = n == 1
		return err
	})
	return rearmed, err
}
