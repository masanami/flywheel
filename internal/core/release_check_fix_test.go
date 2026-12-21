package core

// 承認の後の検査の失敗を直したコミットを、AI の確かめ（J5）に回して、直しただけなら承認を保って進める道（反映の段の見分けと、J5 の入力・結果）を、
// 実ストア・偽の比較の口・偽の判断の呼び出しで固定する。足場は release_fix_check_test.go（反映の段）と judgment_j5_fix_test.go（J5）のもの。

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

const (
	checkFixAnswerAfter  = "2099-01-01T00:00:00.000Z" // 最後の承認より後
	checkFixAnswerBefore = "2000-01-01T00:00:00.000Z" // 最後の承認より前
)

// seedFixAnswer は、反映の操作 opWhere（SQL の式）に、「直す」と答えた記録（操作の問い。回答済み）を at の時刻で足す。
func seedFixAnswer(t *testing.T, f *reviewFlowFixture, opWhere, at, failure, text string) {
	t.Helper()
	f.sql(t, `INSERT INTO operation_question (operation_id, contract_run_id, reason, options, raised_at, wait_key, answer_option, answer_text, answered_at, answered_by, answered_channel, answered_verification, closed_at, closed_reason)
		SELECT `+opWhere+`, (SELECT id FROM contract_run LIMIT 1), ?, '[]', ?, 'k'||`+opWhere+`||?, 'fix', ?, ?, 'owner', 'cli', 'tty_confirm', ?, 'handed'`,
		failure, at, at, text, at, at)
}

// checkFixMove は from から to へ、PR 側の普通のコミット 1 つ（検査の失敗の直し）が足された履歴を置く。
func (f *fixCheckFixture) checkFixMove(from, to, patch string) {
	f.cmp.set(from, to, withFiles(ahead(commit(to, "fix the tests", from)), UpstreamFile{Filename: "a_test.go", Patch: patch}))
	f.cmp.set("main", to, ahead(commit(from, "fix", "p0"), commit(to, "fix the tests", from)))
}

func (f *fixCheckFixture) seed(t *testing.T, at string) {
	seedFixAnswer(t, f.reviewFlowFixture, `(SELECT id FROM operation WHERE id = 1)`, at, "go test failed: FAIL TestX", "テストを直して")
}

// 記録のある普通のコミット → 承認を保ち、確かめ待ちにする（再開は呼ばない）。
func TestReleaseCheckFix_PlainCommitWithAnAnswerRecordWaitsForTheCheck(t *testing.T) {
	t.Parallel()
	f := newFixCheckFixture(t)
	f.seed(t, checkFixAnswerAfter)
	f.checkFixMove(f.head, "h1", "PATCH")
	f.moveHeadTo("h1")
	item := f.one(t)
	if item.Result != ExecutionResultWaitingFixCheck || f.opState(t) != "approved" || f.refs(t).Pending != "h1" || len(f.client.resumes) != 0 {
		t.Fatalf("item = %+v op = %s refs = %+v resumes = %v", item, f.opState(t), f.refs(t), f.client.resumes)
	}
}

// 記録の範囲: 記録が無い・最後の承認より前の記録だけ・別の操作の記録だけ・記録があっても履歴が書き換わった/親が 2 つある普通のコミット
// → 確かめに回さず、承認を取り消して承認待ちへ戻す。
func TestReleaseCheckFix_WithoutARecordInRangeTheApprovalIsCancelled(t *testing.T) {
	t.Parallel()
	for name, prep := range map[string]func(*testing.T, *fixCheckFixture){
		"no record":                       func(*testing.T, *fixCheckFixture) {},
		"record before the last approval": func(t *testing.T, f *fixCheckFixture) { f.seed(t, checkFixAnswerBefore) },
		"record of another operation": func(t *testing.T, f *fixCheckFixture) {
			f.sql(t, `INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at) SELECT challenge_id, 'release', 's', 'https://github.com/o/r/pull/9', 'executed', 1, '2026-09-25T00:00:00.000Z' FROM operation WHERE id = 1`)
			seedFixAnswer(t, f.reviewFlowFixture, `(SELECT MAX(id) FROM operation)`, checkFixAnswerAfter, "x", "")
		},
		"history rewritten": func(t *testing.T, f *fixCheckFixture) {
			f.seed(t, checkFixAnswerAfter)
			f.cmp.set(f.head, "h1", UpstreamComparison{Status: "diverged"})
		},
		"a plain commit with two parents": func(t *testing.T, f *fixCheckFixture) {
			f.seed(t, checkFixAnswerAfter)
			f.cmp.set(f.head, "h1", ahead(commit("h1", "merge of another branch", f.head, "px")))
			f.cmp.set("main", "h1", ahead(commit(f.head, "fix", "p0"), commit("px", "other", "p0"), commit("h1", "merge of another branch", f.head, "px")))
		},
	} {
		prep := prep
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixCheckFixture(t)
			prep(t, f)
			if name != "history rewritten" && name != "a plain commit with two parents" {
				f.checkFixMove(f.head, "h1", "PATCH")
			}
			f.moveHeadTo("h1")
			item := f.one(t)
			if item.Result != ExecutionResultHeadChanged || f.opState(t) != "pending" || f.refs(t) != (contractFixRefs{}) || len(f.client.resumes) != 0 {
				t.Fatalf("item = %+v op = %s refs = %+v", item, f.opState(t), f.refs(t))
			}
		})
	}
}

// 取り込みと直しが混ざった動き（取り込みのマージと普通のコミット）も、記録があれば確かめ待ち、無ければ承認待ちへ戻す。
func TestReleaseCheckFix_MergeInMixedWithAFixCommit(t *testing.T) {
	t.Parallel()
	for _, withRecord := range []bool{true, false} {
		f := newFixCheckFixture(t)
		if withRecord {
			f.seed(t, checkFixAnswerAfter)
		}
		f.cmp.set(f.head, "h1", withFiles(ahead(commit("m1", "main", "m0"), commit("f1", "fix the tests", f.head), commit("h1", "Merge", "f1", "m1")), UpstreamFile{Filename: "a_test.go", Patch: "P"}))
		f.cmp.set("main", "h1", ahead(commit(f.head, "fix", "p0"), commit("f1", "fix the tests", f.head), commit("h1", "Merge", "f1", "m1")))
		f.cmp.set("f1", "h1", ahead(commit("f1", "fix the tests", f.head)))
		f.cmp.set("m1", "h1", ahead(commit("f1", "fix the tests", f.head)))
		f.cmp.set(f.head, "f1", withFiles(ahead(commit("f1", "fix the tests", f.head)), UpstreamFile{Filename: "a_test.go", Patch: "P"}))
		f.moveHeadTo("h1")
		want := ExecutionResultHeadChanged
		if withRecord {
			want = ExecutionResultWaitingFixCheck
		}
		if item := f.one(t); item.Result != want {
			t.Fatalf("withRecord=%v: item = %+v, want %s", withRecord, item, want)
		}
	}
}

// 通らなかった中身で承認待ちへ戻すときは、確かめが残した理由を、試行の記録の詳細へ書く。
func TestReleaseCheckFix_RejectedDetailCarriesTheCheckReason(t *testing.T) {
	t.Parallel()
	f := newFixCheckFixture(t)
	f.setRefs(t, "", "", "h1")
	f.sql(t, `INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, after) VALUES ('2026-09-26T00:00:00.000Z', 'x', 'invoker', 'none', 'operation', 1, 'conflict_fix_rejected', '{"ref":"h1","reason":"試験を消している"}')`)
	f.moveHeadTo("h1")
	item := f.one(t)
	if item.Result != ExecutionResultHeadChanged {
		t.Fatalf("item = %+v", item)
	}
	if got := f.text(t, `SELECT detail FROM operation_execution WHERE result = 'head_changed'`); !strings.Contains(got, "試験を消している") {
		t.Fatalf("detail = %q, want the reason", got)
	}
}

// 確かめを通した直しは承認を取り直さずに入れてよいと返す（land が送られる）。承認の記録が無い操作は、確かめを通っても入らない（承認した中身が無い）。
func TestReleaseCheckFix_VerifiedLandsAndAnOperationWithoutApprovalDoesNot(t *testing.T) {
	t.Parallel()
	f := newFixCheckFixture(t)
	f.seed(t, checkFixAnswerAfter)
	f.checkFixMove(f.head, "h1", "PATCH")
	f.setRefs(t, "", "h1", "")
	f.moveHeadTo("h1")
	if item := f.one(t); item.Result != ExecutionResultLandSent || f.opState(t) != "approved" || len(f.client.resumes) != 1 {
		t.Fatalf("item = %+v op = %s", item, f.opState(t))
	}
	g := newFixCheckFixture(t)
	g.seed(t, checkFixAnswerAfter)
	g.checkFixMove(g.head, "h1", "PATCH")
	g.setRefs(t, "", "h1", "")
	g.sql(t, `UPDATE approval SET decision = 'rejected'`)
	g.moveHeadTo("h1")
	if item := g.one(t); item.Result == ExecutionResultLandSent || len(g.client.resumes) != 0 {
		t.Fatalf("item = %+v, an operation without an approval record must not land", item)
	}
}

// 記録を渡さない呼び出し（ClassifyHeadChange）の結果は、普通のコミットを中身の変更のままにする。記録を渡す側（WithFixes）だけが直しとして読む。
func TestClassifyHeadChange_PlainCommitStaysContentChangedWithoutTheFixFlag(t *testing.T) {
	t.Parallel()
	f := newFakeCompare()
	f.set("v", "h1", withFiles(ahead(commit("h1", "fix", "v")), UpstreamFile{Filename: "a", Patch: "P"}))
	f.set("main", "h1", ahead(commit("p0", "x", "m0"), commit("v", "y", "p0"), commit("h1", "fix", "v")))
	if got := ClassifyHeadChange(context.Background(), f, "o/r", "main", "v", "h1"); got.Kind != HeadChangeContentChanged || len(got.FixCommits) != 0 {
		t.Fatalf("ClassifyHeadChange = %+v", got)
	}
	got := ClassifyHeadChangeWithFixes(context.Background(), f, "o/r", "main", "v", "h1")
	if got.Kind != HeadChangeFixCommits || len(got.FixCommits) != 1 || got.FixCommits[0].Files[0].Patch != "P" {
		t.Fatalf("ClassifyHeadChangeWithFixes = %+v", got)
	}
	if classifyContentMove(got) != contentMoveCheckFix {
		t.Fatalf("classifyContentMove = %v", classifyContentMove(got))
	}
}

// ---- J5 の入力・結果 ----

func newCheckFixReflectFixture(t *testing.T, patch string) *fixFixture {
	t.Helper()
	f := newFixReflectFixture(t)
	f.s.fixWriters = f.s.defaultFixWriters()
	f.cmp.results = map[[2]string]UpstreamComparison{}
	f.cmp.set(fixPassed, fixPending, withFiles(ahead(commit(fixPending, "fix the tests", fixPassed)), UpstreamFile{Filename: "a_test.go", Patch: patch}))
	f.cmp.set("main", fixPending, ahead(commit("p0", "feat", "m0"), commit(fixPassed, "x", "p0"), commit(fixPending, "fix the tests", fixPassed)))
	return f
}

func (f *fixFixture) seedAnswer(t *testing.T, at string) {
	seedFixAnswer(t, f.reviewFlowFixture, `(SELECT id FROM operation LIMIT 1)`, at, "FAILURE-OUTPUT-TAIL", "ANSWER-NOTE")
}

// 記録が無い・承認より前の記録だけなら、J5 を呼ばない。記録があれば、直しの差分・落ちた検査の出力・回答の文を、出どころつきの区画に入れて呼ぶ。
func TestJ5CheckFix_InputSectionsAndTheRecordRange(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"", checkFixAnswerBefore} {
		f := newCheckFixReflectFixture(t, "PATCH-BODY")
		if at != "" {
			f.seedAnswer(t, at)
		}
		f.setVerdict("met")
		f.verify(t)
		if n := f.j5RunCount(t); n != 0 {
			t.Fatalf("at=%q: J5 runs = %d, want 0", at, n)
		}
	}
	f := newCheckFixReflectFixture(t, "PATCH-BODY")
	f.seedAnswer(t, "2026-09-26T00:00:00.000Z")
	f.setVerdict("met")
	f.verify(t)
	sec := f.sectionsOf(t)
	for label, want := range map[string]string{
		labelFixCheckDiffSection: "PATCH-BODY",
		labelFixFailureSection:   "FAILURE-OUTPUT-TAIL",
		labelFixAnswerSection:    "ANSWER-NOTE",
		labelFixPassedSection:    fixPassed,
	} {
		if !strings.Contains(sec[label], want) {
			t.Errorf("section %q = %q, want %q", label, sec[label], want)
		}
	}
	if _, ok := sec[labelFixDiffSection]; ok {
		t.Errorf("a check fix must use the 直しの差分 section only")
	}
	if !strings.Contains(sec[labelFixAnswerSection], "出どころ") || !strings.Contains(sec[labelFixFailureSection], "出どころ") {
		t.Errorf("external text must carry its origin: %q / %q", sec[labelFixAnswerSection], sec[labelFixFailureSection])
	}
	// 満たした → 通した中身に記録し、作業ログで直しの種類（check_fix）が見分けられる。
	if got := f.refsOf(t); got.Verified != fixPending || got.Pending != "" {
		t.Fatalf("fix refs = %+v", got)
	}
	if got := f.text(t, `SELECT json_extract(after, '$.kind') || ' ' || json_extract(after, '$.files[0]') FROM activity WHERE action = 'conflict_fix_passed'`); got != "check_fix a_test.go" {
		t.Fatalf("log = %q", got)
	}
}

// 満たしていない・判断できない → 通らなかった中身に記録し、理由を作業ログ conflict_fix_rejected に残す。承認は取り消さない（反映の段が次に承認待ちへ戻す）。
func TestJ5CheckFix_NotMetAndUncertainRecordRejectedWithTheReason(t *testing.T) {
	t.Parallel()
	for _, verdict := range []string{"not_met", "uncertain"} {
		f := newCheckFixReflectFixture(t, "PATCH-BODY")
		f.seedAnswer(t, "2026-09-26T00:00:00.000Z")
		f.setVerdict(verdict)
		f.verify(t)
		if got := f.refsOf(t); got.Rejected != fixPending || got.Pending != "" || got.Verified != "" {
			t.Fatalf("%s: fix refs = %+v", verdict, got)
		}
		if got := f.text(t, `SELECT json_extract(after, '$.kind') || ' ' || json_extract(after, '$.verdict') || ' ' || json_extract(after, '$.reason') FROM activity WHERE action = 'conflict_fix_rejected'`); !strings.HasPrefix(got, "check_fix "+verdict+" ") || len(got) < len("check_fix "+verdict+" ")+2 {
			t.Fatalf("%s: log = %q", verdict, got)
		}
		if f.opStateOf(t) != "approved" {
			t.Fatalf("%s: operation = %s", verdict, f.opStateOf(t))
		}
	}
}

// 差分の上限: ちょうど上限の差分は確かめに回って「満たした」が通る。1 バイト超えれば切れ、「満たした」は通らず判断できないになる。
func TestJ5CheckFix_DiffLimitBoundary(t *testing.T) {
	t.Parallel()
	probe := newCheckFixReflectFixture(t, "x")
	probe.cmp.set(fixPassed, fixPending, withFiles(ahead(commit(fixPending, "fix the tests", fixPassed)), UpstreamFile{Filename: "a_test.go", Patch: "x"}))
	base, _ := formatCheckFixDiff(HeadChange{Kind: HeadChangeFixCommits,
		Commits:    []HeadChangeCommit{{SHA: fixPending, Subject: "fix the tests", Role: CommitRolePRChange}},
		FixCommits: []FixCommit{{SHA: fixPending, Subject: "fix the tests", Files: []ConflictFixFile{{Filename: "a_test.go", Patch: "x"}}}}})
	exact := strings.Repeat("x", maxPullRequestDiffBytes-len(base)+1)
	for name, tc := range map[string]struct {
		patch   string
		verdict J5Verdict
	}{"exactly the limit": {exact, J5VerdictMet}, "one byte over": {exact + "x", J5VerdictUncertain}} {
		f := newCheckFixReflectFixture(t, tc.patch)
		f.seedAnswer(t, "2026-09-26T00:00:00.000Z")
		f.setVerdict("met")
		f.verify(t)
		var got string
		if f.refsOf(t).Verified == fixPending {
			got = "met"
		} else if f.refsOf(t).Rejected == fixPending {
			got = "uncertain"
		}
		if got != string(tc.verdict) {
			t.Fatalf("%s: result = %q, want %s", name, got, tc.verdict)
		}
	}
}

var _ = sql.ErrNoRows

// 前の実行で直して push 済みのコミットがあるまま、回答付きの上げ直しの順番を待っている（古い実行の記録は閉じた）間は、承認を取り消さない。
// 記録が無ければ、同じ状況でも承認待ちへ戻す。
func TestReleaseCheckFix_PendingRestartAfterTheRunEndedKeepsTheApproval(t *testing.T) {
	t.Parallel()
	for _, withRecord := range []bool{true, false} {
		f := newFixCheckFixture(t)
		f.checkFixMove(f.head, "h1", "PATCH")
		f.moveHeadTo("h1")
		// 開いていて回答済み（文つきの「直す」）の問い。回答の時刻は承認より後で、これが「直す」の記録でもある。
		f.sql(t, `INSERT INTO operation_question (operation_id, contract_run_id, reason, options, raised_at, wait_key, answer_option, answer_text, answered_at, answered_by, answered_channel, answered_verification)
			VALUES (1, (SELECT id FROM contract_run LIMIT 1), 'r', '[]', ?, 'k', ?, 'テストを直して', ?, 'owner', 'cli', 'tty_confirm')`,
			checkFixAnswerAfter, map[bool]string{true: "fix", false: "retry"}[withRecord], checkFixAnswerAfter)
		f.sql(t, `UPDATE contract_run SET ended_at = '2026-09-26T00:00:00.000Z'`)
		item := f.one(t)
		if withRecord && item.Result == ExecutionResultHeadChanged {
			t.Fatalf("with a fix record: item = %+v, the approval must be kept", item)
		}
		if !withRecord && item.Result != ExecutionResultHeadChanged {
			t.Fatalf("without a fix record: item = %+v, want head_changed", item)
		}
	}
}

// 「直す」の記録が、終わった古い契約の実行に結び付いていても、同じ反映の操作に新しい契約の実行があれば、記録は数える（記録は操作で数える）。
// 新しい実行で普通のコミットが足された先頭は、確かめ待ちになり、承認は保たれる。
func TestReleaseCheckFix_RecordOfAnEndedRunCountsForANewRunOfTheSameOperation(t *testing.T) {
	t.Parallel()
	f := newFixCheckFixture(t)
	f.seed(t, checkFixAnswerAfter) // 記録は、いまある契約の実行（古い実行）に結び付く
	f.sql(t, `UPDATE contract_run SET ended_at = '2026-09-26T00:00:00.000Z', external_run_id = external_run_id || '-old'`)
	f.sql(t, `INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, task_id, state, summary, kind, operation_id, content_ref, land_ref, land_delivered, max_budget_usd, started_at, observed_at)
		SELECT challenge_id, connector_id, replace(external_run_id, '-old', ''), start_run_id, task_id, 'waiting', summary, kind, operation_id, content_ref, land_ref, land_delivered, max_budget_usd, started_at, observed_at FROM contract_run WHERE ended_at IS NOT NULL`)
	f.checkFixMove(f.head, "h1", "PATCH")
	f.moveHeadTo("h1")
	item := f.one(t)
	var pending sql.NullString
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT fix_pending_ref FROM contract_run WHERE ended_at IS NULL`).Scan(&pending)
	}); err != nil {
		t.Fatal(err)
	}
	if item.Result != ExecutionResultWaitingFixCheck || f.opState(t) != "approved" || pending.String != "h1" {
		t.Fatalf("item = %+v op = %s pending = %q", item, f.opState(t), pending.String)
	}
}

// 見分けで差分を読めなかった理由は、承認待ちへ戻す試行の記録の詳細に残る。
func TestReleaseCheckFix_UndeterminableDetailIsRecorded(t *testing.T) {
	t.Parallel()
	f := newFixCheckFixture(t)
	f.seed(t, checkFixAnswerAfter)
	f.cmp.set(f.head, "h1", withFiles(ahead(commit("h1", "fix", f.head)), UpstreamFile{Filename: "a", Patch: "P"}))
	f.cmp.set("main", "h1", ahead(commit(f.head, "fix", "p0"), commit("h1", "fix", f.head)))
	f.cmp.set(f.head, "h1", func() UpstreamComparison {
		c := withFiles(ahead(commit("h1", "fix", f.head)), UpstreamFile{Filename: "a", Patch: "P"})
		c.FilesTruncated = true
		return c
	}())
	f.cmp.errs[[2]string{f.head, "h1"}] = nil
	f.cmp.set(f.head, "h1", ahead(commit("h1", "fix", f.head)))
	f.cmp.errs[[2]string{f.head, "h1"}] = context.DeadlineExceeded
	f.moveHeadTo("h1")
	if item := f.one(t); item.Result != ExecutionResultHeadChanged {
		t.Fatalf("item = %+v", item)
	}
	if got := f.text(t, `SELECT detail FROM operation_execution WHERE result = 'head_changed'`); !strings.Contains(got, "cannot be sent to the fix check") {
		t.Fatalf("detail = %q", got)
	}
}
