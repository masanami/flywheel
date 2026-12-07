package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type issueWriterFake struct {
	*fakeUpstreamThreads
	issue                             UpstreamIssue
	comments                          []UpstreamComment
	creates, closes, posts            int
	createErr, closeErr, commentErr   error
	findErr, threadErr                error
	uncertainCreate, uncertainComment bool
}

func (f *issueWriterFake) ListOpenIssues(context.Context, string) ([]UpstreamIssue, error) {
	if f.issue.State == "open" {
		return []UpstreamIssue{f.issue}, nil
	}
	return nil, nil
}
func (f *issueWriterFake) GetIssue(context.Context, string, int) (UpstreamIssue, error) {
	return f.issue, nil
}
func (f *issueWriterFake) CurrentLogin(context.Context) (string, error) { return "me", nil }
func (f *issueWriterFake) GetIssueThread(context.Context, string, int) (UpstreamIssueThread, error) {
	return UpstreamIssueThread{Issue: f.issue, Comments: f.comments}, f.threadErr
}
func (f *issueWriterFake) FindIssueByMarker(_ context.Context, repo, marker string) (*UpstreamIssue, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	if strings.EqualFold(repo, f.issue.Repo) && strings.Contains(f.issue.Body, marker) {
		return &f.issue, nil
	}
	return nil, nil
}
func (f *issueWriterFake) CreateIssue(_ context.Context, repo, title, body, assignee string) (UpstreamIssue, error) {
	f.creates++
	if f.createErr != nil {
		return UpstreamIssue{}, f.createErr
	}
	f.issue = UpstreamIssue{ExternalKey: repo + "#123", Repo: repo, Number: 123, Title: title, Body: body, Assignees: []string{assignee}, State: "open", URL: "https://github.com/" + repo + "/issues/123"}
	if f.uncertainCreate {
		return UpstreamIssue{}, ErrIssueWriteUncertain
	}
	return f.issue, nil
}
func (f *issueWriterFake) CommentIssue(_ context.Context, _ string, _ int, body string) error {
	f.posts++
	if f.commentErr != nil {
		return f.commentErr
	}
	f.comments = append(f.comments, UpstreamComment{Body: body})
	if f.uncertainComment {
		return ErrIssueWriteUncertain
	}
	return nil
}
func (f *issueWriterFake) CloseIssue(context.Context, string, int) error {
	f.closes++
	if f.closeErr != nil {
		return f.closeErr
	}
	f.issue.State = "closed"
	return nil
}

func lifecycleFixture(t *testing.T) (*delegateFixture, *issueWriterFake, DelegateInput, int64) {
	t.Helper()
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "new challenge", "", planSpec(nil))
	cid, _ := parseChallengeID(id)
	if err := os.WriteFile(filepath.Join(f.s.workspace, ".flywheel", "sources.json"), []byte(`{"version":1,"sources":[{"id":"gh","type":"github-issue","repos":["o/r"],"self_assignees":["alice"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE task_plan SET issue_repo='o/r' WHERE challenge_id=?`, cid)
		return err
	})
	w := &issueWriterFake{fakeUpstreamThreads: newFakeUpstreamThreads()}
	in := f.input("", &id)
	in.Upstream = w
	return f, w, in, cid
}
func ensureIssue(t *testing.T, f *delegateFixture, in DelegateInput, cid int64) string {
	t.Helper()
	reason, err := f.s.ensureChallengeIssue(context.Background(), in, cid)
	if err != nil {
		t.Fatal(err)
	}
	return reason
}
func TestIssueLifecycle_InterruptedCreateReconcilesAndDoesNotIngestTwice(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	w.uncertainCreate = true
	if reason := ensureIssue(t, f, in, cid); reason == "" || w.creates != 1 {
		t.Fatalf("create: %q calls=%d", reason, w.creates)
	}
	src, err := LoadSourcesDeclaration(f.s.workspace)
	if err != nil {
		t.Fatal(err)
	}
	scan, err := f.s.ScanIngestable(context.Background(), src.Sources, w)
	if err != nil || len(scan.Candidates) != 0 {
		t.Fatalf("scan=%+v err=%v", scan, err)
	}
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("reconcile: %q calls=%d", reason, w.creates)
	}
	ch, err := f.s.GetChallenge(context.Background(), formatChallengeID(cid))
	if err != nil {
		t.Fatal(err)
	}
	if ch.SourceBinding == nil || ch.SourceBinding.ExternalKey != w.issue.ExternalKey || ch.Description != "DESC-new challenge" || !strings.Contains(w.issue.Body, "DC-new challenge") || w.issue.Assignees[0] != "alice" {
		t.Fatalf("binding=%+v issue=%+v", ch.SourceBinding, w.issue)
	}
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("repeated: %q calls=%d", reason, w.creates)
	}
}
func TestIssueLifecycle_CreateFailuresHoldThenSkip(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	w.createErr = errors.New("definite rejection")
	for i := 0; i < 3; i++ {
		if reason := ensureIssue(t, f, in, cid); reason == "" {
			t.Fatal("delegation should be blocked")
		}
	}
	id := formatChallengeID(cid)
	d, err := f.s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != StatusAwaitingHuman || d.IssueLifecycle.CreateFailures != 3 || len(d.Holds) == 0 {
		t.Fatalf("unexpected hold: %+v", d)
	}
	if _, _, err = answerWith(t, f.s, id, "", "skip", false); err != nil {
		t.Fatal(err)
	}
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 3 {
		t.Fatalf("skip: %q calls=%d", reason, w.creates)
	}
}
func TestIssueLifecycle_ClosureWaitsForReflectionAndResumesWithoutDuplicateComment(t *testing.T) {
	ctx := context.Background()
	f, w, in, cid := lifecycleFixture(t)
	if r := ensureIssue(t, f, in, cid); r != "" {
		t.Fatal(r)
	}
	setStatusForSettle(t, f.s, formatChallengeID(cid), StatusDone)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO operation(challenge_id,kind,summary,ref,state,created_at) VALUES(?,'release','reflect','https://github.com/o/r/pull/9','approved','2026-11-30T00:00:00.000Z')`, cid)
		return err
	})
	if err := f.s.processIssueClosures(ctx, w); err != nil || w.posts != 0 || w.closes != 0 {
		t.Fatalf("premature closure: %v posts=%d closes=%d", err, w.posts, w.closes)
	}
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE operation SET state='executed' WHERE challenge_id=?`, cid)
		return err
	})
	w.uncertainComment = true
	if err := f.s.processIssueClosures(ctx, w); err != nil || w.posts != 1 || w.closes != 0 {
		t.Fatalf("first write: %v posts=%d closes=%d", err, w.posts, w.closes)
	}
	w.closeErr = errors.New("close blocked")
	for i := 0; i < 2; i++ {
		if err := f.s.processIssueClosures(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	ov, err := f.s.GetOverviewFor(ctx, nil)
	if err != nil || len(ov.FailedIssueClosures) != 1 || w.posts != 1 {
		t.Fatalf("failure: %+v %v posts=%d", ov.FailedIssueClosures, err, w.posts)
	}
	w.closeErr = nil
	st, err := f.s.RetryIssueClose(ctx, w, formatChallengeID(cid))
	if err != nil || st.CloseState != "done" || w.posts != 1 || w.issue.State != "closed" {
		t.Fatalf("retry: %+v %v posts=%d", st, err, w.posts)
	}
	if !strings.Contains(w.comments[0].Body, "pull/9") {
		t.Fatal(w.comments[0].Body)
	}
}

func TestIssueLifecycle_DelegationStartsOnlyAfterBinding(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	in.CycleID = f.cycle(t, 300)
	w.createErr = errors.New("blocked")
	res, err := f.s.RunDelegation(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedIssueCreationPending {
		t.Fatalf("not started: %+v", res.NotStarted)
	}
	if len(f.deleg.launched()) != 0 {
		t.Fatal("delegated before Issue was created")
	}
	w.createErr = nil
	f.deleg.onInvoke = func(_ DelegateLaunchInput) {
		d, err := f.s.GetChallenge(context.Background(), formatChallengeID(cid))
		if err != nil || d.SourceBinding == nil {
			t.Errorf("delegation started without binding: %v", err)
		}
	}
	if _, err := f.s.RunDelegation(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if len(f.deleg.launched()) != 1 || w.creates != 2 {
		t.Fatalf("delegations=%d create attempts=%d", len(f.deleg.launched()), w.creates)
	}
}

func TestIssueLifecycle_SplitRequirementClosesAfterEveryReflection(t *testing.T) {
	ctx := context.Background()
	c := newSettleCase(t, StatusDone, StatusWithdrawn)
	rid, _ := parseRequirementID(c.req.ID)
	cid, _ := parseChallengeID(c.ids[0])
	w := &issueWriterFake{fakeUpstreamThreads: newFakeUpstreamThreads(), issue: UpstreamIssue{ExternalKey: "o/r#1", Repo: "o/r", Number: 1, State: "closed", URL: "https://github.com/o/r/issues/1"}}
	writeForTest(t, c.f.s, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE requirement SET origin='issue',external_key='o/r#1',url='https://github.com/o/r/issues/1' WHERE id=?`, rid); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO operation(challenge_id,kind,summary,ref,state,created_at) VALUES(?,'release','reflect','https://github.com/o/r/pull/9','approved','2026-11-30T00:00:00.000Z')`, cid)
		return err
	})
	if _, err := c.f.s.settleRequirements(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.f.s.processIssueClosures(ctx, w); err != nil || w.posts != 0 {
		t.Fatalf("premature comment: %v", err)
	}
	writeForTest(t, c.f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE operation SET state='executed' WHERE challenge_id=?`, cid)
		return err
	})
	for i := 0; i < 2; i++ {
		if err := c.f.s.processIssueClosures(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if w.posts != 1 || w.closes != 0 || !strings.Contains(w.comments[0].Body, "slice-0: 完了") || !strings.Contains(w.comments[0].Body, "slice-1: 取り下げ") || !strings.Contains(w.comments[0].Body, "Issue なし") {
		t.Fatalf("comments=%v closes=%d", w.comments, w.closes)
	}
}

func TestIssueLifecycle_PlanDestinationPriorityAndAllowedRepos(t *testing.T) {
	c := newSettleCase(t, StatusClassified)
	ctx := context.Background()
	cid, _ := parseChallengeID(c.ids[0])
	rid, _ := parseRequirementID(c.req.ID)
	conn := &ConnectorsDeclaration{Repos: []ConnectorRepo{{Name: "slice", Remote: "o/s"}, {Name: "origin", Remote: "o/r"}, {Name: "main", Remote: "o/m"}}}
	v := &j2ValidatedOutput{issueConn: conn, issueSources: []SourceEntry{{Repos: []string{"o/s", "o/r", "o/m"}}}, Tasks: []j2Task{{Repo: "main"}}}
	writeForTest(t, c.f.s, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE requirement SET origin='issue',external_key='o/r#1' WHERE id=?`, rid); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO slice_split(challenge_id,state,classify_reason,proposal,requirement_id,created_at,updated_at) VALUES(?,'split','reason',?,?, '2026-11-30T00:00:00.000Z','2026-11-30T00:00:00.000Z')`, cid, `{"slices":[{"repo":"slice","challenge_id":"`+c.ids[0]+`"}]}`, rid)
		return err
	})
	for _, want := range []string{"o/s", "o/r", "o/m", ""} {
		var got string
		err := c.f.s.db.Read(ctx, func(tx *sql.Tx) error {
			var err error
			got, err = planIssueRepo(ctx, &transitionCtx{tx: tx, id: cid}, v)
			return err
		})
		if err != nil || got != want {
			t.Fatalf("got %q want %q: %v", got, want, err)
		}
		if len(v.issueSources[0].Repos) > 0 {
			v.issueSources[0].Repos = v.issueSources[0].Repos[1:]
		}
	}
}

func TestIssueLifecycle_RetryAfterCreateInterruptedBeforePOST(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	if _, err := f.s.prepareIssueCreation(context.Background(), cid); err != nil {
		t.Fatal(err)
	}
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge_issue SET create_state='creating' WHERE challenge_id=?`, cid)
		return err
	})
	for i := 0; i < 3; i++ {
		if reason := ensureIssue(t, f, in, cid); reason == "" {
			t.Fatal("must not automatically resend an uncertain write")
		}
	}
	id := formatChallengeID(cid)
	if _, _, err := answerWith(t, f.s, id, "", "retry", false); err != nil {
		t.Fatal(err)
	}
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("retry: %q creates=%d", reason, w.creates)
	}
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("repeated: %q creates=%d", reason, w.creates)
	}
}

func TestIssueLifecycle_RetryAfterCommentInterruptedBeforePOST(t *testing.T) {
	ctx := context.Background()
	f, w, in, cid := lifecycleFixture(t)
	if r := ensureIssue(t, f, in, cid); r != "" {
		t.Fatal(r)
	}
	id := formatChallengeID(cid)
	setStatusForSettle(t, f.s, id, StatusDone)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge_issue SET close_state='commenting' WHERE challenge_id=?`, cid)
		return err
	})
	for i := 0; i < 3; i++ {
		if err := f.s.processIssueClosures(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if w.posts != 0 || w.closes != 0 {
		t.Fatal("automatic retry must only reconcile")
	}
	st, err := f.s.RetryIssueClose(ctx, w, id)
	if err != nil || st.CloseState != "done" || w.posts != 1 || w.closes != 1 {
		t.Fatalf("retry: %+v %v posts=%d closes=%d", st, err, w.posts, w.closes)
	}
	if _, err = f.s.RetryIssueClose(ctx, w, id); err != nil || w.posts != 1 || w.closes != 1 {
		t.Fatalf("repeat: %v posts=%d closes=%d", err, w.posts, w.closes)
	}
}

func approveNewIssueRepo(t *testing.T, f *delegateFixture, cid int64, repo string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.s.workspace, ".flywheel", "sources.json"), []byte(`{"version":1,"sources":[{"id":"gh","type":"github-issue","repos":["o/r","o/s"],"self_assignees":["alice"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO task_plan(challenge_id,version,body,created_at,spec,issue_repo) SELECT challenge_id,2,body,created_at,spec,? FROM task_plan WHERE challenge_id=? AND version=1`, repo, cid); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE approval SET plan_version=2 WHERE challenge_id=? AND kind='plan'`, cid)
		return err
	})
}

func TestIssueLifecycle_ReplanDoesNotAdoptIssueInOldRepo(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	w.uncertainCreate = true
	if r := ensureIssue(t, f, in, cid); r == "" {
		t.Fatal("expected uncertain write")
	}
	approveNewIssueRepo(t, f, cid, "o/s")
	for i := 0; i < 2; i++ {
		if r := ensureIssue(t, f, in, cid); r == "" {
			t.Fatal("must not adopt the old destination")
		}
	}
	d, err := f.s.GetChallenge(context.Background(), formatChallengeID(cid))
	if err != nil || d.Status != StatusAwaitingHuman || d.SourceBinding != nil || w.creates != 1 || !strings.Contains(d.IssueLifecycle.CreateError, "o/s") {
		t.Fatalf("unexpected state: %+v %v creates=%d", d, err, w.creates)
	}
}

func TestIssueLifecycle_RetryChecksMarkerAndUsesLatestRepo(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	if _, err := f.s.prepareIssueCreation(context.Background(), cid); err != nil {
		t.Fatal(err)
	}
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge_issue SET create_state='creating' WHERE challenge_id=?`, cid)
		return err
	})
	approveNewIssueRepo(t, f, cid, "o/s")
	for i := 0; i < 3; i++ {
		ensureIssue(t, f, in, cid)
	}
	if _, _, err := answerWith(t, f.s, formatChallengeID(cid), "", "retry", false); err != nil {
		t.Fatal(err)
	}
	w.findErr = errors.New("lookup unavailable")
	if r := ensureIssue(t, f, in, cid); r == "" || w.creates != 0 {
		t.Fatalf("failed lookup: %q creates=%d", r, w.creates)
	}
	w.findErr = nil
	if r := ensureIssue(t, f, in, cid); r != "" || w.creates != 1 || w.issue.Repo != "o/s" {
		t.Fatalf("retry: %q issue=%+v creates=%d", r, w.issue, w.creates)
	}
}

func TestIssueLifecycle_ManualRetryReconcilesExistingWrites(t *testing.T) {
	ctx := context.Background()
	f, w, in, cid := lifecycleFixture(t)
	w.uncertainCreate = true
	ensureIssue(t, f, in, cid)
	w.findErr = errors.New("lookup unavailable")
	for i := 0; i < 2; i++ {
		ensureIssue(t, f, in, cid)
	}
	id := formatChallengeID(cid)
	if _, _, err := answerWith(t, f.s, id, "", "retry", false); err != nil {
		t.Fatal(err)
	}
	w.findErr = nil
	if r := ensureIssue(t, f, in, cid); r != "" || w.creates != 1 {
		t.Fatalf("reconciled: %q creates=%d", r, w.creates)
	}
	setStatusForSettle(t, f.s, id, StatusDone)
	w.uncertainComment = true
	if err := f.s.processIssueClosures(ctx, w); err != nil {
		t.Fatal(err)
	}
	if w.posts != 1 || w.closes != 0 {
		t.Fatalf("uncertain comment: posts=%d closes=%d", w.posts, w.closes)
	}
	w.threadErr = errors.New("lookup unavailable")
	if st, err := f.s.RetryIssueClose(ctx, w, id); err != nil || st.CloseFailures != 1 || w.posts != 1 || w.closes != 0 {
		t.Fatalf("failed lookup: %+v %v", st, err)
	}
	w.threadErr = nil
	if st, err := f.s.RetryIssueClose(ctx, w, id); err != nil || st.CloseState != "done" || w.posts != 1 || w.closes != 1 {
		t.Fatalf("reconciled: %+v %v posts=%d closes=%d", st, err, w.posts, w.closes)
	}
}

func TestIssueLifecycle_TargetLockPreventsConcurrentWriters(t *testing.T) {
	ctx := context.Background()
	f, w, in, cid := lifecycleFixture(t)
	id := formatChallengeID(cid)
	unlock, err := f.s.tryIssueWriteLock(id)
	if err != nil || unlock == nil {
		t.Fatalf("lock: %v", err)
	}
	if r := ensureIssue(t, f, in, cid); r == "" || w.creates != 0 {
		t.Fatalf("create while locked: %q creates=%d", r, w.creates)
	}
	unlock()
	if r := ensureIssue(t, f, in, cid); r != "" {
		t.Fatal(r)
	}
	setStatusForSettle(t, f.s, id, StatusDone)
	unlock, err = f.s.tryIssueWriteLock(id)
	if err != nil || unlock == nil {
		t.Fatalf("lock: %v", err)
	}
	defer unlock()
	if err = f.s.processIssueClosures(ctx, w); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.RetryIssueClose(ctx, w, id); !errors.Is(err, ErrConflict) || w.posts != 0 || w.closes != 0 {
		t.Fatalf("concurrent retry: %v posts=%d closes=%d", err, w.posts, w.closes)
	}
}
