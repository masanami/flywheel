package core

// 取り込んだ Issue（課題の取り込み元の対応）を、課題の完了と必要な反映の後に flywheel が閉じる（表 source_issue_close）。
// 記録は実際の完了の操作（ExecuteApproval）で作られた行を使う。GitHub は IssueWriter の差し替えで、呼ばれた回数と渡った番号を見る。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

func newSourceCloseWriter(key string, number int, state string) *issueWriterFake {
	repo := key[:strings.Index(key, "#")]
	return &issueWriterFake{fakeUpstreamThreads: newFakeUpstreamThreads(), issue: UpstreamIssue{ExternalKey: key, Repo: repo, Number: number, State: state, Body: "Closes: なし\n"}}
}

// 取り込み元の対応を持つ、完了確認待ちの課題を作る。
func sourceCloseChallenge(t *testing.T, s *Store, key string) *Challenge {
	t.Helper()
	c := createAndAdvance(t, s, StatusUnclassified)
	if _, err := createSourceBindingForTest(s, c.ID, time.Now(), validBindingInput(key)); err != nil {
		t.Fatalf("bind %s: %v", key, err)
	}
	setChallengeStatus(t, s, mustParseChallengeID(t, c.ID), StatusAwaitingCompletionApproval)
	return c
}

func sicApprove(t *testing.T, s *Store, id string, holdRelease bool) {
	t.Helper()
	prev, err := s.PrepareApproval(context.Background(), id)
	if err != nil {
		t.Fatalf("PrepareApproval() error = %v", err)
	}
	c, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: id, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved, HoldRelease: holdRelease}, verifiedAttestationForTest(t, id))
	if err != nil || c.Status != StatusDone {
		t.Fatalf("ExecuteApproval() = %v, %v, want done", c, err)
	}
}

func sourceCloseRows(t *testing.T, s *Store) (n int, state string, failures int) {
	t.Helper()
	readForTest(t, s, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM source_issue_close`).Scan(&n); err != nil {
			return err
		}
		err := tx.QueryRow(`SELECT COALESCE(MAX(close_state),''), COALESCE(MAX(close_failures),0) FROM source_issue_close`).Scan(&state, &failures)
		return err
	})
	return
}

func sicExec(t *testing.T, s *Store, q string, args ...any) {
	t.Helper()
	writeForTest(t, s, func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err })
}

// AC-8149939a・AC-57cb0e01・AC-0bc88ea7・AC-4e2b1bf9・AC-12ddba62・AC-8bcdce44: ふつうの承認で記録ができ、別のリポジトリの Issue（本文に「Closes: なし」）も
// コメント 1 回・クローズ 1 回で閉じる。検証へ戻って再び完了しても、記録も完了のコメントも増えない。
func TestSourceIssueClose_NormalApprovalClosesOnceAndNotAgainAfterRecompletion(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := sourceCloseChallenge(t, s, "other/repo#7")
	w := newSourceCloseWriter("other/repo#7", 7, "open")
	if err := s.processIssueClosures(ctx, w); err != nil || w.posts != 0 || w.closes != 0 {
		t.Fatalf("before completion: %v posts=%d closes=%d", err, w.posts, w.closes)
	}
	sicApprove(t, s, c.ID, false)
	if n, st, _ := sourceCloseRows(t, s); n != 1 || st != "pending" {
		t.Fatalf("rows=%d state=%s, want 1 pending", n, st)
	}
	for i := 0; i < 2; i++ {
		if err := s.processIssueClosures(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if w.posts != 1 || w.closes != 1 || w.issue.State != "closed" || !strings.Contains(w.comments[0].Body, "Flywheel で課題を完了しました") || !strings.Contains(w.comments[0].Body, ":close -->") {
		t.Fatalf("posts=%d closes=%d comments=%v", w.posts, w.closes, w.comments)
	}
	// 検証へ戻って再び完了しても、記録は 1 行のまま、閉じる状態も戻らず、コメントも増えない。
	setChallengeStatus(t, s, mustParseChallengeID(t, c.ID), StatusVerifying)
	setChallengeStatus(t, s, mustParseChallengeID(t, c.ID), StatusAwaitingCompletionApproval)
	sicApprove(t, s, c.ID, false)
	if err := s.processIssueClosures(ctx, w); err != nil {
		t.Fatal(err)
	}
	if n, st, _ := sourceCloseRows(t, s); n != 1 || st != "done" || w.posts != 1 || w.closes != 1 {
		t.Fatalf("after recompletion rows=%d state=%s posts=%d closes=%d", n, st, w.posts, w.closes)
	}
}

// AC-0bc88ea7・AC-a0b758cd: 反映を保留したままの承認でも記録ができ、反映が済むまで閉じず、済めば閉じる。
func TestSourceIssueClose_HoldReleaseApprovalWaitsForReflection(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	if _, err := createSourceBindingForTest(s, c.ID, time.Now(), validBindingInput("o/r#3")); err != nil {
		t.Fatal(err)
	}
	createPendingOperation(t, s, c.ID, "release")
	setChallengeStatus(t, s, mustParseChallengeID(t, c.ID), StatusAwaitingCompletionApproval)
	sicApprove(t, s, c.ID, true)
	w := newSourceCloseWriter("o/r#3", 3, "open")
	if n, _, _ := sourceCloseRows(t, s); n != 1 {
		t.Fatalf("rows=%d, want 1", n)
	}
	if err := s.processIssueClosures(ctx, w); err != nil || w.posts != 0 || w.closes != 0 {
		t.Fatalf("with a pending release: %v posts=%d closes=%d", err, w.posts, w.closes)
	}
	sicExec(t, s, `UPDATE operation SET state='executed' WHERE challenge_id=?`, mustParseChallengeID(t, c.ID))
	if err := s.processIssueClosures(ctx, w); err != nil || w.posts != 1 || w.closes != 1 {
		t.Fatalf("after reflection: %v posts=%d closes=%d", err, w.posts, w.closes)
	}
}

// AC-d72b25c2・AC-bb1c14e3・AC-f867bf61・AC-b7c25cd0: 閉じてはいけない課題には記録ができない（取り下げ・一部だけ・取り込み元の子・
// flywheel が作った Issue）。後で一部だけで承認し直した課題は、記録があっても閉じない。
func TestSourceIssueClose_NoRecordOrNoCloseWhereItMustNot(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")

	// 一部だけ（partial）で完了する課題。
	p := sourceCloseChallenge(t, s, "o/r#10")
	sicExec(t, s, `UPDATE challenge SET source_issue_scope='partial' WHERE id=?`, mustParseChallengeID(t, p.ID))
	sicApprove(t, s, p.ID, false)

	// flywheel が作った Issue を持つ課題（challenge_issue が done で同じ external_key）。
	f := sourceCloseChallenge(t, s, "o/r#11")
	sicExec(t, s, `INSERT INTO challenge_issue(challenge_id,plan_version,repo,marker,external_key,create_state) VALUES(?,1,'o/r','m-created','o/r#11','done')`, mustParseChallengeID(t, f.ID))
	sicApprove(t, s, f.ID, false)

	// 取り込み元の対応が無い課題（タスクが対応する取り込み元の子は source_binding に載らない）。
	n := createAndAdvance(t, s, StatusAwaitingCompletionApproval)
	sicApprove(t, s, n.ID, false)

	// 取り下げた課題（記録があっても完了でなければ対象にならない）。
	wd := sourceCloseChallenge(t, s, "o/r#12")
	sicApprove(t, s, wd.ID, false)
	setStatusForSettle(t, s, wd.ID, StatusWithdrawn)

	// whole で完了した後に partial で承認し直した課題。
	re := sourceCloseChallenge(t, s, "o/r#13")
	sicApprove(t, s, re.ID, false)
	sicExec(t, s, `UPDATE challenge SET source_issue_scope='partial' WHERE id=?`, mustParseChallengeID(t, re.ID))

	// flywheel が作った Issue は、今までの道で 1 回だけコメントして 1 回だけ閉じる（この変更で変わらない）。
	wf := newSourceCloseWriter("o/r#11", 11, "open")
	for i := 0; i < 2; i++ {
		if err := s.processIssueClosures(ctx, wf); err != nil {
			t.Fatal(err)
		}
	}
	if wf.posts != 1 || wf.closes != 1 {
		t.Fatalf("flywheel-created issue: posts=%d closes=%d, want 1 and 1", wf.posts, wf.closes)
	}

	var got int
	readForTest(t, s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM source_issue_close WHERE challenge_id IN (?,?,?)`, mustParseChallengeID(t, p.ID), mustParseChallengeID(t, f.ID), mustParseChallengeID(t, n.ID)).Scan(&got)
	})
	if got != 0 {
		t.Fatalf("records for partial/flywheel-created/no-binding = %d, want 0", got)
	}
	for _, key := range []string{"o/r#10", "o/r#12", "o/r#13"} {
		w := newSourceCloseWriter(key, 1, "open")
		if err := s.processIssueClosures(ctx, w); err != nil || w.posts != 0 || w.closes != 0 {
			t.Fatalf("%s: %v posts=%d closes=%d, want no write", key, err, w.posts, w.closes)
		}
	}
}

// AC-b52f2af7・AC-d5eebbc6: すでに閉じている Issue にはコメントもクローズもせず済みにし、閉じ終えた後に人が開き直した Issue は閉じ直さない。
func TestSourceIssueClose_AlreadyClosedAndReopenedByHuman(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := sourceCloseChallenge(t, s, "o/r#20")
	sicApprove(t, s, c.ID, false)
	w := newSourceCloseWriter("o/r#20", 20, "closed")
	if err := s.processIssueClosures(ctx, w); err != nil || w.posts != 0 || w.closes != 0 {
		t.Fatalf("already closed: %v posts=%d closes=%d", err, w.posts, w.closes)
	}
	if _, st, _ := sourceCloseRows(t, s); st != "done" {
		t.Fatalf("state=%s, want done", st)
	}

	c2 := sourceCloseChallenge(t, s, "o/r#21")
	sicApprove(t, s, c2.ID, false)
	w2 := newSourceCloseWriter("o/r#21", 21, "open")
	if err := s.processIssueClosures(ctx, w2); err != nil || w2.closes != 1 {
		t.Fatalf("close: %v closes=%d", err, w2.closes)
	}
	w2.issue.State = "open" // 人が開き直す
	if err := s.processIssueClosures(ctx, w2); err != nil || w2.posts != 1 || w2.closes != 1 {
		t.Fatalf("after reopen: %v posts=%d closes=%d, want no further writes", err, w2.posts, w2.closes)
	}
}

// AC-b64953bf・AC-92b5897c・AC-aa696df3・AC-123acae4・AC-e60b3557: クローズが 3 回続けて失敗すると自動の再試行を止め、状況の知らせに課題・Issue・最後の理由が出て、
// close-issue（RetryIssueClose）で再試行できる。失敗した課題は、同じサイクルのほかの課題を止めない。
func TestSourceIssueClose_FailuresStopAndCanBeRetried(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	bad := sourceCloseChallenge(t, s, "o/r#30")
	good := sourceCloseChallenge(t, s, "o/r#31")
	sicApprove(t, s, bad.ID, false)
	w := newSourceCloseWriter("o/r#30", 30, "open")
	w.closeErr = errors.New("close blocked")
	for i := 0; i < 4; i++ {
		if err := s.processIssueClosures(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if w.closes != 3 || w.posts != 1 {
		t.Fatalf("closes=%d posts=%d, want 3 attempts and one comment then stop", w.closes, w.posts)
	}
	ov, err := s.GetOverviewFor(ctx, nil)
	if err != nil || len(ov.FailedIssueClosures) != 1 {
		t.Fatalf("failures=%+v err=%v", ov.FailedIssueClosures, err)
	}
	f := ov.FailedIssueClosures[0]
	if f.Target != bad.ID || f.Repo != "o/r" || !strings.HasSuffix(f.URL, "o/r#30") || f.CloseFailures != 3 || !strings.Contains(f.CloseError, "close blocked") {
		t.Fatalf("failure = %+v", f)
	}
	w.closeErr = nil
	st, err := s.RetryIssueClose(ctx, w, bad.ID)
	if err != nil || st.CloseState != "done" || w.issue.State != "closed" || w.posts != 1 {
		t.Fatalf("retry: %+v %v posts=%d", st, err, w.posts)
	}
	// もう 1 つの課題の Issue は、別の対象として、失敗の影響を受けずに閉じる。
	sicApprove(t, s, good.ID, false)
	w2 := newSourceCloseWriter("o/r#31", 31, "open")
	if err := s.processIssueClosures(ctx, w2); err != nil || w2.closes != 1 {
		t.Fatalf("other challenge: %v closes=%d", err, w2.closes)
	}
}

// AC-6b40a6d8: 記録は書き出して空のストアへ読み込んでも変わらず、書き出し直しもバイト単位で同じ。
// 閉じる前（pending・失敗 0 回）・コメント済みで失敗中・3 回失敗して止まった後の 3 状態で、印・閉じる状態・失敗の回数・理由が変わらない。
func TestSourceIssueClose_ExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name, state string
		failures    int
		errText     string
	}{
		{"pending", "pending", 0, ""},
		{"commented", "commented", 2, "close blocked once"},
		{"stopped", "pending", 3, "完了コメントに失敗: comment blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, _ := newWorkspaceStore(t)
			fixedActor(t, "alice")
			c := sourceCloseChallenge(t, src, "o/r#40")
			sicApprove(t, src, c.ID, false)
			sicExec(t, src, `UPDATE source_issue_close SET close_state=?,close_failures=?,close_error=?`, tc.state, tc.failures, tc.errText)
			data := mustExport(t, src)
			dst, _ := newWorkspaceStore(t)
			if _, err := dst.Import(ctx, data); err != nil {
				t.Fatalf("import: %v", err)
			}
			type rec struct {
				marker, state, errText string
				failures               int
			}
			read := func(s *Store) (r rec) {
				readForTest(t, s, func(tx *sql.Tx) error {
					return tx.QueryRow(`SELECT marker, close_state, close_failures, close_error FROM source_issue_close`).Scan(&r.marker, &r.state, &r.failures, &r.errText)
				})
				return
			}
			got, want := read(dst), read(src)
			if got != want || got.marker == "" || got.state != tc.state || got.failures != tc.failures || got.errText != tc.errText {
				t.Fatalf("after import %+v, source %+v, want state=%s failures=%d error=%q", got, want, tc.state, tc.failures, tc.errText)
			}
			if again := mustExport(t, dst); string(again) != string(data) {
				t.Error("export of the imported store differs")
			}
		})
	}
}

// AC-d67f42ac: 移行の前の版（82 と直前の版）のストアで完了していた課題は、移行の後も記録が無く、取り込んだ Issue を閉じない。その版の書き出しも読み込める。
func TestSourceIssueClose_StoreBeforeMigrationDoesNotCloseCompletedChallenges(t *testing.T) {
	for _, from := range []int{82, sourceIssueCloseSchemaVersion - 1} {
		t.Run(fmt.Sprintf("version %d", from), func(t *testing.T) { testSourceIssueCloseBeforeMigration(t, from) })
	}
}

func testSourceIssueCloseBeforeMigration(t *testing.T, from int) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	coretest.CreateStoreAtSchema(t, ws, from)
	db, err := store.OpenExisting(storeDBPath(ws), ms[:from])
	if err != nil {
		t.Fatal(err)
	}
	const at = "2026-12-01T00:00:00.000Z"
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('t', 'done', 'tester', '` + at + `', '` + at + `')`,
			`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, created_at, updated_at) VALUES (1, 'src', 'o/r#50', 'https://example.test/50', 'fp', 'open', 'in_policy', '` + at + `', '` + at + `')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	data := mustExport(t, &Store{db: db, workspace: ws})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, s *Store) {
		t.Helper()
		if n, _, _ := sourceCloseRows(t, s); n != 0 {
			t.Fatalf("records = %d, want 0", n)
		}
		w := newSourceCloseWriter("o/r#50", 50, "open")
		if err := s.processIssueClosures(ctx, w); err != nil || w.posts != 0 || w.closes != 0 {
			t.Fatalf("%v posts=%d closes=%d, want no write", err, w.posts, w.closes)
		}
	}
	t.Run("migrate", func(t *testing.T) {
		r, err := MigrateWorkspace(ctx, ws)
		if err != nil || r.FromVersion != from || r.ToVersion < sourceIssueCloseSchemaVersion {
			t.Fatalf("migration %+v: %v", r, err)
		}
		s, err := OpenWorkspace(ws)
		must(t, err)
		defer func() { _ = s.Close() }()
		check(t, s)
	})
	t.Run("import", func(t *testing.T) {
		dst, _ := newWorkspaceStore(t)
		if got, err := dst.Import(ctx, data); err != nil || got != from {
			t.Fatalf("import: version %d, err %v", got, err)
		}
		check(t, dst)
	})
}

// 複数の Issue を持ち、渡されたリポジトリと番号を記録する IssueWriter の差し替え。
type multiIssueWriter struct {
	*fakeUpstreamThreads
	issues             map[string]*UpstreamIssue
	comments           map[string][]UpstreamComment
	commentKeys        []string
	closeKeys          []string
	threadErr, comErr  map[string]error
	uncertainCommentOn map[string]bool
}

func newMultiIssueWriter(keys ...string) *multiIssueWriter {
	w := &multiIssueWriter{fakeUpstreamThreads: newFakeUpstreamThreads(), issues: map[string]*UpstreamIssue{}, comments: map[string][]UpstreamComment{},
		threadErr: map[string]error{}, comErr: map[string]error{}, uncertainCommentOn: map[string]bool{}}
	for _, k := range keys {
		var n int
		_, _ = fmt.Sscanf(k[strings.Index(k, "#")+1:], "%d", &n)
		w.issues[k] = &UpstreamIssue{ExternalKey: k, Repo: k[:strings.Index(k, "#")], Number: n, State: "open", Body: "Closes: なし\n"}
	}
	return w
}
func (w *multiIssueWriter) GetIssueThread(_ context.Context, repo string, n int) (UpstreamIssueThread, error) {
	k := fmt.Sprintf("%s#%d", repo, n)
	if err := w.threadErr[k]; err != nil {
		return UpstreamIssueThread{}, err
	}
	return UpstreamIssueThread{Issue: *w.issues[k], Comments: w.comments[k]}, nil
}
func (w *multiIssueWriter) FindIssueByMarker(context.Context, string, string) (*UpstreamIssue, error) {
	return nil, nil
}
func (w *multiIssueWriter) CreateIssue(context.Context, string, string, string, string) (UpstreamIssue, error) {
	return UpstreamIssue{}, errors.New("unused")
}
func (w *multiIssueWriter) CommentIssue(_ context.Context, repo string, n int, body string) error {
	k := fmt.Sprintf("%s#%d", repo, n)
	w.commentKeys = append(w.commentKeys, k)
	if err := w.comErr[k]; err != nil {
		return err
	}
	w.comments[k] = append(w.comments[k], UpstreamComment{Body: body})
	if w.uncertainCommentOn[k] {
		return ErrIssueWriteUncertain
	}
	return nil
}
func (w *multiIssueWriter) CloseIssue(_ context.Context, repo string, n int) error {
	k := fmt.Sprintf("%s#%d", repo, n)
	w.closeKeys = append(w.closeKeys, k)
	w.issues[k].State = "closed"
	return nil
}
func (w *multiIssueWriter) ListOpenIssues(context.Context, string) ([]UpstreamIssue, error) {
	return nil, nil
}
func (w *multiIssueWriter) GetIssue(_ context.Context, repo string, n int) (UpstreamIssue, error) {
	return *w.issues[fmt.Sprintf("%s#%d", repo, n)], nil
}
func (w *multiIssueWriter) CurrentLogin(context.Context) (string, error) { return "me", nil }

func sicRecord(t *testing.T, s *Store, cid string) (key, state string, failures int, errText string) {
	t.Helper()
	readForTest(t, s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT external_key,close_state,close_failures,close_error FROM source_issue_close WHERE challenge_id=?`, mustParseChallengeID(t, cid)).Scan(&key, &state, &failures, &errText)
	})
	return
}

// AC-7566b4e6・AC-f867bf61・AC-12ddba62・AC-57cb0e01: 同じ要求の記録の未完了の課題が残っていても、完了した課題の取り込んだ Issue だけを、渡した別リポジトリの番号で閉じる。
// 取り込み元の子の Issue は閉じない。コメントには入った PR が載る。
func TestSourceIssueClose_ClosesOnlyItsOwnIssueWithoutWaitingForSiblingsAndListsMergedPR(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := sourceCloseChallenge(t, s, "other/repo#7")
	sibling := createAndAdvance(t, s, StatusInProgress)
	cid := mustParseChallengeID(t, c.ID)
	sicExec(t, s, `INSERT INTO requirement(origin,title,evidence_path,created_at) VALUES ('issue','split','p','2026-01-01')`)
	sicExec(t, s, `UPDATE challenge SET requirement_id=1 WHERE id IN (?,?)`, cid, mustParseChallengeID(t, sibling.ID))
	sicExec(t, s, `INSERT INTO source_child(challenge_id,source_id,external_key,upstream_state,created_at,updated_at) VALUES (?,'src','o/r#99','open','2026-01-01','2026-01-01')`, cid)
	sicExec(t, s, `INSERT INTO operation(challenge_id,kind,summary,ref,state,created_at) VALUES(?,'release','reflect','https://github.com/o/r/pull/9','executed','2026-11-30T00:00:00.000Z')`, cid)
	sicApprove(t, s, c.ID, false)
	w := newMultiIssueWriter("other/repo#7", "o/r#99")
	if err := s.processIssueClosures(ctx, w); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(w.commentKeys) != "[other/repo#7]" || fmt.Sprint(w.closeKeys) != "[other/repo#7]" || w.issues["o/r#99"].State != "open" {
		t.Fatalf("comments=%v closes=%v", w.commentKeys, w.closeKeys)
	}
	if !strings.Contains(w.comments["other/repo#7"][0].Body, "https://github.com/o/r/pull/9") {
		t.Fatalf("comment lacks the merged PR: %s", w.comments["other/repo#7"][0].Body)
	}
}

// 完了の後に取り込み元の対応が別の Issue へ付け替えられても、完了のときの Issue だけが対象で、付け替え先は閉じない。
func TestSourceIssueClose_RebindAfterCompletionDoesNotCloseTheNewIssue(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := sourceCloseChallenge(t, s, "o/r#1")
	sicApprove(t, s, c.ID, false)
	sicExec(t, s, `UPDATE source_binding SET external_key='o/r#2' WHERE challenge_id=?`, mustParseChallengeID(t, c.ID))
	w := newMultiIssueWriter("o/r#1", "o/r#2")
	if err := s.processIssueClosures(ctx, w); err != nil || len(w.commentKeys) != 0 || len(w.closeKeys) != 0 {
		t.Fatalf("%v comments=%v closes=%v, want no write", err, w.commentKeys, w.closeKeys)
	}
}

// 完了の後に一部だけ（partial）で承認し直した課題（検証への差し戻しと再承認）は、記録が 1 行のまま残り、閉じない。
func TestSourceIssueClose_WholeThenPartialReapprovalKeepsRecordAndDoesNotClose(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := sourceCloseChallenge(t, s, "o/r#5")
	id := mustParseChallengeID(t, c.ID)
	sicApprove(t, s, c.ID, false)
	setChallengeStatus(t, s, id, StatusVerifying)
	sicExec(t, s, `UPDATE challenge SET source_issue_scope='partial' WHERE id=?`, id)
	setChallengeStatus(t, s, id, StatusAwaitingCompletionApproval)
	sicApprove(t, s, c.ID, false)
	if n, _, _ := sourceCloseRows(t, s); n != 1 {
		t.Fatalf("rows=%d, want 1", n)
	}
	w := newMultiIssueWriter("o/r#5")
	if err := s.processIssueClosures(ctx, w); err != nil || len(w.commentKeys) != 0 || len(w.closeKeys) != 0 {
		t.Fatalf("%v comments=%v closes=%v, want no write", err, w.commentKeys, w.closeKeys)
	}
}

// AC-e60b3557: 先の課題の読み取り・コメントが失敗しても、同じサイクルで後ろの課題は閉じる。
// 読み取り失敗は状態を変えず失敗を数え、コメント失敗は pending のまま数え、コメント結果が不明なら commenting のまま止まる。
func TestSourceIssueClose_FailureDoesNotStopOtherChallengesInTheSameCycle(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	read := sourceCloseChallenge(t, s, "o/r#61")
	com := sourceCloseChallenge(t, s, "o/r#62")
	unc := sourceCloseChallenge(t, s, "o/r#63")
	ok := sourceCloseChallenge(t, s, "o/r#64")
	for _, c := range []*Challenge{read, com, unc, ok} {
		sicApprove(t, s, c.ID, false)
	}
	w := newMultiIssueWriter("o/r#61", "o/r#62", "o/r#63", "o/r#64")
	w.threadErr["o/r#61"] = errors.New("read blocked")
	w.comErr["o/r#62"] = errors.New("comment blocked")
	w.uncertainCommentOn["o/r#63"] = true
	if err := s.processIssueClosures(ctx, w); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(w.closeKeys) != "[o/r#64]" {
		t.Fatalf("closes=%v, want o/r#64 closed in the same cycle", w.closeKeys)
	}
	if _, st, f, e := sicRecord(t, s, read.ID); st != "pending" || f != 1 || !strings.Contains(e, "read blocked") {
		t.Errorf("read failure: %s %d %q", st, f, e)
	}
	if _, st, f, e := sicRecord(t, s, com.ID); st != "pending" || f != 1 || !strings.Contains(e, "comment blocked") {
		t.Errorf("comment failure: %s %d %q", st, f, e)
	}
	if _, st, f, e := sicRecord(t, s, unc.ID); st != "commenting" || f != 1 || !strings.Contains(e, "完了コメントに失敗") {
		t.Errorf("uncertain comment: %s %d %q, want commenting with one failure", st, f, e)
	}
	if _, st, _, _ := sicRecord(t, s, ok.ID); st != "done" {
		t.Errorf("other challenge state = %s, want done", st)
	}
}

func countKey(keys []string, k string) (n int) {
	for _, x := range keys {
		if x == k {
			n++
		}
	}
	return
}

// AC-e60b3557: コメントの結果が分からない課題は commenting のまま、サイクルを重ねても二重にコメントせず、失敗を数えて 3 回で自動の再試行を止める。
func TestSourceIssueClose_UncertainCommentStaysCommentingAndStopsAfterThreeFailures(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := sourceCloseChallenge(t, s, "o/r#63")
	sicApprove(t, s, c.ID, false)
	w := newMultiIssueWriter("o/r#63")
	w.uncertainCommentOn["o/r#63"] = true
	for i := 0; i < 5; i++ {
		if err := s.processIssueClosures(ctx, w); err != nil {
			t.Fatal(err)
		}
		// コメントは実際には届いていなかった（結果が分からないまま）ものとして扱う。
		w.comments["o/r#63"] = nil
		if _, st, f, _ := sicRecord(t, s, c.ID); st != "commenting" || f != min(i+1, 3) {
			t.Fatalf("cycle %d: state=%s failures=%d", i+1, st, f)
		}
	}
	if n := countKey(w.commentKeys, "o/r#63"); n != 1 || len(w.closeKeys) != 0 {
		t.Fatalf("comments=%d closes=%v, want one comment and no close", n, w.closeKeys)
	}
}

// AC-e60b3557: 読み取りの失敗・コメントの失敗も、サイクルを重ねると 3 回で自動の再試行が止まる（直っても自動では閉じない）。
func TestSourceIssueClose_ReadAndCommentFailuresStopAfterThreeCycles(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	read := sourceCloseChallenge(t, s, "o/r#65")
	com := sourceCloseChallenge(t, s, "o/r#66")
	sicApprove(t, s, read.ID, false)
	sicApprove(t, s, com.ID, false)
	w := newMultiIssueWriter("o/r#65", "o/r#66")
	w.threadErr["o/r#65"] = errors.New("read blocked")
	w.comErr["o/r#66"] = errors.New("comment blocked")
	for i := 0; i < 5; i++ {
		if err := s.processIssueClosures(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if n := countKey(w.commentKeys, "o/r#66"); n != 3 {
		t.Fatalf("comment attempts = %d, want 3", n)
	}
	for _, c := range []*Challenge{read, com} {
		if _, st, f, e := sicRecord(t, s, c.ID); st != "pending" || f != 3 || e == "" {
			t.Errorf("%s: %s %d %q, want pending with 3 failures", c.ID, st, f, e)
		}
	}
	// 原因が直っても、自動の再試行は止まったまま。
	delete(w.threadErr, "o/r#65")
	delete(w.comErr, "o/r#66")
	if err := s.processIssueClosures(ctx, w); err != nil {
		t.Fatal(err)
	}
	if len(w.closeKeys) != 0 || countKey(w.commentKeys, "o/r#66") != 3 {
		t.Fatalf("closes=%v comments=%v, want no automatic retry", w.closeKeys, w.commentKeys)
	}
}

// flywheel が作った Issue の行（skipped）と取り込んだ Issue の記録が共存しても、状況・再試行は取り込んだ Issue の記録を読み、別の表を返さない。
func TestSourceIssueClose_CoexistingChallengeIssueRowDoesNotMixStatusAndRetry(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := sourceCloseChallenge(t, s, "o/r#70")
	id := mustParseChallengeID(t, c.ID)
	sicExec(t, s, `INSERT INTO challenge_issue(challenge_id,plan_version,repo,marker,create_state,close_failures,close_error) VALUES(?,1,'o/r','m-skipped','skipped',2,'other table')`, id)
	sicApprove(t, s, c.ID, false)
	sicExec(t, s, `UPDATE source_issue_close SET close_failures=3,close_error='mine'`)
	ov, err := s.GetOverviewFor(ctx, nil)
	if err != nil || len(ov.FailedIssueClosures) != 1 || ov.FailedIssueClosures[0].CloseError != "mine" {
		t.Fatalf("failures=%+v err=%v", ov.FailedIssueClosures, err)
	}
	w := newMultiIssueWriter("o/r#70")
	st, err := s.RetryIssueClose(ctx, w, c.ID)
	if err != nil || st.CloseState != "done" || st.CloseFailures != 0 || fmt.Sprint(w.closeKeys) != "[o/r#70]" {
		t.Fatalf("retry = %+v, %v closes=%v", st, err, w.closeKeys)
	}
}
