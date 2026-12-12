package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは approve・reject・answer のうち、端末を開く前（core.Verify を
// 呼ぶ前）に決着する経路を in-process の run(...) で検証する。端末を要する
// 経路（成功・tty_required・confirmation_mismatch・conflict 等）は疑似端末を
// 使う approval_process_test.go が担う。

// --- --hold-release（#13 の先取りをしないための CLI 側の入力規則） ---

func TestRunApprove_HoldReleaseOnPlanApprovalIsUsageError(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	runJSON(t, ws, "classify", id, "--priority", "P0")
	planPath := filepath.Join(t.TempDir(), "plan.txt")
	if err := os.WriteFile(planPath, []byte("x"), 0o644); err != nil {
		t.Fatalf("write plan file: %v", err)
	}
	runJSON(t, ws, "plan", id, "--file", planPath)

	requireErrorCode(t, []string{"approve", id, "--hold-release", "--workspace", ws}, 2, CodeUsageError)

	show := runJSON(t, ws, "show", id)
	c := show["challenge"].(map[string]any)
	// create=1 -> classify=2 -> plan=3。usage_error はここから変わらない。
	if c["status"] != "awaiting_plan_approval" || c["version"] != float64(3) {
		t.Errorf("challenge changed despite usage_error: %+v", c)
	}
}

// --hold-release on a completion-pending challenge (T14) now succeeds (#13);
// see TestApprove_Success_CompletionApprovalWithHoldRelease in
// approval_process_test.go for the end-to-end (terminal-backed) coverage.

// --- OP-ID への --hold-release は usage_error（#13） ---

func TestRunApprove_HoldReleaseOnOperationIDIsUsageError(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t", "--done-criteria", "it works")
	id := created["challenge"].(map[string]any)["id"].(string)
	op := runJSON(t, ws, "op", "add", id, "--kind", "release", "--summary", "s")
	opID := op["operation"].(map[string]any)["id"].(string)

	requireErrorCode(t, []string{"approve", opID, "--hold-release", "--workspace", ws}, 2, CodeUsageError)

	show := runJSON(t, ws, "show", id)
	m := findOperation(t, show, opID)
	if m["state"] != "pending" || m["version"] != float64(1) {
		t.Errorf("operation changed despite usage_error: %+v", m)
	}
}

// TestRunApprove_HoldReleaseOnMissingOperationIDIsUsageError は self-review 指摘の
// 再発防止: `--hold-release` を不可逆操作の ID に付けたときの usage_error は
// 「入力規則の違反」であり、対象の状態に依存してはならない（以前は
// PrepareOperationApproval の後に判定していたため、存在しない OP-ID では
// not_found が先に返り、終了コードが 2 ではなく 1 になっていた。承認・差し戻し
// 済みの OP-ID では invalid_transition が先に返っていた）。
func TestRunApprove_HoldReleaseOnMissingOperationIDIsUsageError(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	requireErrorCode(t, []string{"approve", "OP-999", "--hold-release", "--workspace", ws}, 2, CodeUsageError)
}

// findOperation は show の出力から opID の不可逆操作を取り出す。見つからなければ
// テストを失敗させる（self-review 指摘: 一致する要素が無いと 1 度も評価されない
// ループでは、対象が消えた・ID の表記が変わった場合に検査が黙って素通りする）。
func findOperation(t *testing.T, show map[string]any, opID string) map[string]any {
	t.Helper()
	ops, ok := show["operations"].([]any)
	if !ok {
		t.Fatalf("show output has no operations array: %+v", show)
	}
	for _, o := range ops {
		m := o.(map[string]any)
		if m["id"] == opID {
			return m
		}
	}
	t.Fatalf("operation %s not found in show output: %+v", opID, ops)
	return nil
}

// --- 存在しない不可逆操作の ID（#13） ---

func TestRunApprove_NotFoundForMissingOperationID(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	requireErrorCode(t, []string{"approve", "OP-999", "--workspace", ws}, 1, CodeNotFound)
}

func TestRunReject_NotFoundForMissingOperationID(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	requireErrorCode(t, []string{"reject", "OP-999", "--reason", "r", "--workspace", ws}, 1, CodeNotFound)
}

// --- AC-48: 理由が空の reject は validation_failed（端末を開く前に決着する） ---

func TestRunReject_EmptyReasonIsValidationFailed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	runJSON(t, ws, "classify", id, "--priority", "P0")
	planPath := filepath.Join(t.TempDir(), "plan.txt")
	if err := os.WriteFile(planPath, []byte("x"), 0o644); err != nil {
		t.Fatalf("write plan file: %v", err)
	}
	runJSON(t, ws, "plan", id, "--file", planPath)

	requireErrorCode(t, []string{"reject", id, "--reason", "   ", "--workspace", ws}, 1, CodeValidationFailed)
}

// --- 対象の ID が存在しない／終端状態（端末を開く前に決着する） ---

func TestRunApprove_NotFoundForMissingID(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	requireErrorCode(t, []string{"approve", "C-999", "--workspace", ws}, 1, CodeNotFound)
}

func TestRunAnswer_WrongStateIsInvalidTransition(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)

	requireErrorCode(t, []string{"answer", id, "--answer", "a", "--workspace", ws}, 1, CodeInvalidTransition)
}

// --- 要約テキストの組み立て（純粋関数の単体テスト） ---

func TestApprovalSummaryText_PlanIncludesBodyAndVersion(t *testing.T) {
	t.Parallel()
	p := &core.ApprovalPreview{
		ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindPlan,
		PlanVersion: 2, PlanBody: "do the thing",
	}
	got := approvalSummaryText(p, core.ApprovalDecisionApproved, false, nil)
	for _, want := range []string{"C-1", "t", "計画", "do the thing", "2"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary = %q, want it to contain %q", got, want)
		}
	}
	if strings.Contains(got, "理由") {
		t.Errorf("summary = %q, must not contain a reason line for approve", got)
	}
}

// 完了の検証が PR のマージ可否を確かめられないまま完了確認待ちへ進めた課題は、完了確認の要約に
// 「マージ可否は未確認」と出す。確かめられた課題には出さない（#629）。
func TestApprovalSummaryText_CompletionShowsMergeabilityUnconfirmed(t *testing.T) {
	for _, tc := range []struct {
		name        string
		unconfirmed bool
	}{
		{"unconfirmed", true},
		{"confirmed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &core.ApprovalPreview{
				ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindCompletion,
				DoneCriteria: "it works", MergeabilityUnconfirmed: tc.unconfirmed,
			}
			got := approvalSummaryText(p, core.ApprovalDecisionApproved, false, nil)
			has := strings.Contains(got, "PR のマージ可否: マージ可否は未確認")
			if has != tc.unconfirmed {
				t.Errorf("summary = %q, contains the unconfirmed line = %v, want %v", got, has, tc.unconfirmed)
			}
		})
	}
}

func TestApprovalSummaryText_CompletionIncludesDoneCriteria(t *testing.T) {
	t.Parallel()
	p := &core.ApprovalPreview{
		ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindCompletion,
		DoneCriteria: "it works",
	}
	got := approvalSummaryText(p, core.ApprovalDecisionApproved, false, nil)
	for _, want := range []string{"C-1", "t", "完了", "it works"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary = %q, want it to contain %q", got, want)
		}
	}
}

// #451: 検証が「本番反映で満たされる見込み」と区分した条件は、完了確認の要約に並ぶ。この操作で本番反映が
// 承認されるときだけ「満たされる」と書き、承認されない（--hold-release・差し戻し・release が無い）ときは
// 満たされないまま残ることを示す。条件が無ければ見出しも出ない。
func TestApprovalSummaryText_CompletionListsTheConditionsSatisfiedByTheRelease(t *testing.T) {
	t.Parallel()
	const releasing = "承認で main マージされると満たされる条件:\n  - A が取り込まれている\n  - B\n"
	const notReleasing = "main マージで満たされる見込みの条件（この操作では main マージが承認されないため、満たされないまま残る）:\n  - A が取り込まれている\n  - B\n"
	p := &core.ApprovalPreview{
		ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindCompletion,
		DoneCriteria: "it works", ConditionsAfterRelease: []string{"A が取り込まれている", "B"},
		PendingReleases: []core.IrreversibleOperation{{ID: "OP-1", Kind: core.OperationKindRelease, Summary: "s"}},
	}
	reason := "r"
	for _, tc := range []struct {
		name        string
		decision    core.ApprovalDecision
		holdRelease bool
		reason      *string
		want        string
	}{
		{"approve releases", core.ApprovalDecisionApproved, false, nil, releasing},
		{"hold-release", core.ApprovalDecisionApproved, true, nil, notReleasing},
		{"reject", core.ApprovalDecisionRejected, false, &reason, notReleasing},
	} {
		if got := approvalSummaryText(p, tc.decision, tc.holdRelease, tc.reason); !strings.Contains(got, tc.want) {
			t.Errorf("%s: summary = %q, want %q", tc.name, got, tc.want)
		}
	}
	noRelease := *p
	noRelease.PendingReleases = nil
	if got := approvalSummaryText(&noRelease, core.ApprovalDecisionApproved, false, nil); !strings.Contains(got, notReleasing) {
		t.Errorf("no release: summary = %q, want %q", got, notReleasing)
	}
	// 承認済みで未実行の release があれば、この操作で承認されなくても「満たされないまま残る」とは書かない。
	const approvedRelease = "承認済みの main マージが走れば満たされる条件:\n  - A が取り込まれている\n  - B\n"
	withApproved := *p
	withApproved.PendingReleases = nil
	withApproved.HasApprovedRelease = true
	if got := approvalSummaryText(&withApproved, core.ApprovalDecisionApproved, false, nil); !strings.Contains(got, approvedRelease) || strings.Contains(got, "満たされないまま残る") {
		t.Errorf("approved release: summary = %q, want %q", got, approvedRelease)
	}
	withApproved.PendingReleases = p.PendingReleases
	if got := approvalSummaryText(&withApproved, core.ApprovalDecisionApproved, true, nil); !strings.Contains(got, approvedRelease) || strings.Contains(got, "満たされないまま残る") {
		t.Errorf("approved release + hold-release: summary = %q, want %q", got, approvedRelease)
	}
	if got := approvalSummaryText(&withApproved, core.ApprovalDecisionApproved, false, nil); !strings.Contains(got, releasing) {
		t.Errorf("approved release + approving a pending one: summary = %q, want %q", got, releasing)
	}
	noRelease.ConditionsAfterRelease = nil
	if got := approvalSummaryText(&noRelease, core.ApprovalDecisionApproved, false, nil); strings.Contains(got, "main マージで満たされる") || strings.Contains(got, "main マージされると満たされる") {
		t.Errorf("summary = %q, must not show the heading without conditions", got)
	}
}

func TestApprovalSummaryText_RejectIncludesReason(t *testing.T) {
	t.Parallel()
	p := &core.ApprovalPreview{ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindPlan, PlanVersion: 1, PlanBody: "x"}
	reason := "not ready"
	got := approvalSummaryText(p, core.ApprovalDecisionRejected, false, &reason)
	if !strings.Contains(got, reason) {
		t.Errorf("summary = %q, want it to contain the reason %q", got, reason)
	}
}

// TestApprovalSummaryText_UnknownKindDoesNotLabelAsPlanOrCompletion は
// self-review 指摘の再発防止（ラウンド2）: PrepareApproval は現状 plan／
// completion の2値しか返さないが、ApprovalKind 自体は release を含む3値の
// 閉集合。未知の Kind を確信を持った誤ったラベル（「計画」）で見せてしまうと、
// 人間が何を承認しているかを誤認したまま確認入力を打ちかねない
// （runApprove の --hold-release 判定が同じ3値目を理由に fail-closed に
// 拒否しているのと非対称だった）。
func TestApprovalSummaryText_UnknownKindDoesNotLabelAsPlanOrCompletion(t *testing.T) {
	t.Parallel()
	p := &core.ApprovalPreview{ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindRelease}
	got := approvalSummaryText(p, core.ApprovalDecisionApproved, false, nil)
	if strings.Contains(got, "種類:  計画") || strings.Contains(got, "種類:  完了") {
		t.Errorf("summary = %q, must not confidently mislabel an unknown kind as plan/completion", got)
	}
}

func TestAnswerSummaryText_IncludesQuestionAndAnswer(t *testing.T) {
	t.Parallel()
	p := &core.AnswerPreview{ChallengeID: "C-1", Title: "t", Question: "why?", Answer: "because"}
	got := answerSummaryText(p, false)
	for _, want := range []string{"C-1", "t", "why?", "because"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary = %q, want it to contain %q", got, want)
		}
	}
}

// --- 計画の承認の要約: 取り込み元の Issue の範囲（docs/features/partial-source-issue-scope.md 「承認の画面での見せ方」） ---

func sourceScopePlanPreview(hasSource bool, scope *string) *core.ApprovalPreview {
	return &core.ApprovalPreview{
		ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindPlan, PlanVersion: 1, PlanBody: "do the thing",
		HasSourceBinding: hasSource, PlanSourceIssueScope: scope,
	}
}

// AC-10def133: 取り込み元の対応がある課題で partial の計画なら「一部だけ」の行を 1 行出す。
func TestApprovalSummaryText_PlanPartialShowsTheKeepOpenLine(t *testing.T) {
	t.Parallel()
	partial := "partial"
	got := approvalSummaryText(sourceScopePlanPreview(true, &partial), core.ApprovalDecisionApproved, false, nil)
	const line = "取り込み元の Issue: 一部だけ（PR は Refs で参照するだけで、Issue を閉じない。閉じるかは人が決める）"
	if n := strings.Count(got, line+"\n"); n != 1 {
		t.Errorf("the partial line appears %d times, want once:\n%s", n, got)
	}
	if strings.Contains(got, "取り込み元の Issue: 全部") {
		t.Errorf("summary has the whole line for a partial plan:\n%s", got)
	}
}

// AC-89f6f29a: 取り込み元の対応がある課題で whole・null・省略の計画なら「全部」の行を 1 行出す。
func TestApprovalSummaryText_PlanWholeNullAndOmittedShowTheWholeLine(t *testing.T) {
	t.Parallel()
	whole := "whole"
	for _, tc := range []struct {
		name  string
		scope *string
	}{
		{"whole", &whole},
		{"null・省略", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := approvalSummaryText(sourceScopePlanPreview(true, tc.scope), core.ApprovalDecisionApproved, false, nil)
			const line = "取り込み元の Issue: 全部（PR が反映先へ入ると Issue が閉じる）"
			if n := strings.Count(got, line+"\n"); n != 1 {
				t.Errorf("the whole line appears %d times, want once:\n%s", n, got)
			}
			if strings.Contains(got, "取り込み元の Issue: 一部だけ") {
				t.Errorf("summary has the partial line for a %s plan:\n%s", tc.name, got)
			}
		})
	}
}

// AC-81bbfaf1: 取り込み元の対応が無い課題では「取り込み元の Issue:」の行を出さない（partial の計画でも）。
func TestApprovalSummaryText_PlanWithoutASourceShowsNoSourceIssueLine(t *testing.T) {
	t.Parallel()
	partial, whole := "partial", "whole"
	for _, scope := range []*string{&partial, &whole, nil} {
		got := approvalSummaryText(sourceScopePlanPreview(false, scope), core.ApprovalDecisionApproved, false, nil)
		if strings.Contains(got, "取り込み元の Issue:") {
			t.Errorf("summary has a source issue line for a challenge without a source binding:\n%s", got)
		}
	}
}
