package server

import (
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 完了の承認の API で、見てほしいものをまとめて認めること・見せた組の照らし合わせ・直しが残っている間の断り
// （docs/features/supervisor-provisional-decisions.md の §13・§14）を、HTTP の入口から確かめる。

// pdApprovalFixture は課題 C-1（status）と、未確認の仮決め 4 件を持つワークスペース。PD-1・PD-3 は見てほしいもの、PD-2 は記録だけ、PD-4 は確かめ済み。
func pdApprovalFixture(t *testing.T, status string) string {
	t.Helper()
	ws := initWorkspace(t)
	approvalFixture(t, ws, status)
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	for i := 1; i <= 4; i++ {
		coretest.SeedProvisionalDecision(t, ws, cyc, 1, "answer", `["問い`+strconv.Itoa(i)+`"]`, "決めたこと"+strconv.Itoa(i), "2026-01-01T00:00:0"+strconv.Itoa(i)+".000Z")
	}
	coretest.SetProvisionalReviewClass(t, ws, "PD-1", "review", "SUMMARY-MARKER", "REASON-MARKER", `["ALT-MARKER"]`)
	coretest.SetProvisionalReviewClass(t, ws, "PD-2", "record_only", "", "", "")
	coretest.Exec(t, ws, `UPDATE provisional_decision SET status = 'confirmed', confirmed_at = '2026-01-02T00:00:00.000Z', confirmed_route = 'cli', confirmed_method = 'tty_confirm' WHERE id = 4`)
	return ws
}

func pdStatuses(t *testing.T, ws string) map[string]string {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	all, err := st.ListProvisionalDecisions(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, d := range all {
		s := string(d.Status)
		if d.ConfirmedRoute != nil {
			s += "/" + *d.ConfirmedRoute + "/" + *d.ConfirmedMethod
		}
		out[d.ID] = s
	}
	return out
}

func summaryIDs(t *testing.T, port int) (int, any, string) {
	t.Helper()
	code, body := apiGet(t, port, approvalPath)
	if code != 200 {
		t.Fatalf("summary: %d %s", code, body)
	}
	a := decodeMap(t, body)["approval"].(map[string]any)
	return int(a["version"].(float64)), a["provisional_ids"], body
}

// AC-d9808099（要約）: 完了確認の要約の provisional_ids は、未確認の見てほしいものの ID の組だけ（記録だけ・確かめ済みは入らない）。
// 行の中身（要約・理由・ほかの案）は載せない。計画の承認の要約は空の配列。
func TestApprovalSummaryCarriesOnlyTheIDsOfTheUnconfirmedReviews(t *testing.T) {
	ws := pdApprovalFixture(t, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	_, ids, body := summaryIDs(t, port)
	got, _ := ids.([]any)
	if len(got) != 2 || got[0] != "PD-1" || got[1] != "PD-3" {
		t.Fatalf("provisional_ids = %v, want [PD-1 PD-3]", ids)
	}
	for _, leak := range []string{"SUMMARY-MARKER", "REASON-MARKER", "ALT-MARKER", "決めたこと1"} {
		if strings.Contains(body, leak) {
			t.Errorf("the summary carries the row content %q", leak)
		}
	}

	planWS := pdApprovalFixture(t, "awaiting_plan_approval")
	_, planIDs, _ := summaryIDs(t, approvalServer(t, planWS))
	if got, ok := planIDs.([]any); !ok || len(got) != 0 {
		t.Errorf("plan summary provisional_ids = %#v, want an empty array", planIDs)
	}
}

// AC-015df682・AC-2be01f7d（画面の経路）: 見せた組を添えて完了を承認すると、見てほしいものが経路 ui・方式 none で認めた状態になる。記録だけのものは変わらない。
func TestApproveCompletionConfirmsTheShownReviewsOnRouteUI(t *testing.T) {
	for _, hold := range []bool{false, true} {
		t.Run("hold_release="+strconv.FormatBool(hold), func(t *testing.T) {
			ws := pdApprovalFixture(t, "awaiting_completion_approval")
			port := approvalServer(t, ws)
			v, _, _ := summaryIDs(t, port)
			body := `{"version":` + strconv.Itoa(v) + `,"hold_release":` + strconv.FormatBool(hold) + `,"provisional_ids":["PD-3","PD-1"]}`
			if code, out := apiPost(t, port, approvePath, body); code != 200 {
				t.Fatalf("%d %s", code, out)
			}
			got := pdStatuses(t, ws)
			if got["PD-1"] != "confirmed/ui/none" || got["PD-3"] != "confirmed/ui/none" || got["PD-2"] != "pending" || got["PD-4"] != "confirmed/cli/tty_confirm" {
				t.Errorf("statuses = %v, want PD-1 and PD-3 confirmed via ui/none and the others untouched", got)
			}
			if d := showApprovals(t, ws); d.Status != core.StatusDone {
				t.Errorf("status = %s, want done", d.Status)
			}
		})
	}
}

// AC-d9808099（画面の経路）: 組の無い要求・違う組・知らない ID は 409 conflict で断り、完了も仮決めも変えない。型の違う provisional_ids は 400。
func TestApproveCompletionRefusesAShownSetThatDiffers(t *testing.T) {
	ws := pdApprovalFixture(t, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	v, _, _ := summaryIDs(t, port)
	ver := strconv.Itoa(v)
	before := pdStatuses(t, ws)
	for name, b := range map[string]string{
		"組が無い":    `{"version":` + ver + `,"hold_release":true}`,
		"空の組":     `{"version":` + ver + `,"hold_release":true,"provisional_ids":[]}`,
		"足りない":    `{"version":` + ver + `,"hold_release":true,"provisional_ids":["PD-1"]}`,
		"知らない ID": `{"version":` + ver + `,"hold_release":true,"provisional_ids":["PD-1","PD-3","PD-9"]}`,
		"記録だけを含む": `{"version":` + ver + `,"hold_release":true,"provisional_ids":["PD-1","PD-2","PD-3"]}`,
	} {
		if code, out := apiPost(t, port, approvePath, b); code != 409 || errCode(t, out) != "conflict" {
			t.Errorf("%s: %d %s, want 409 conflict", name, code, out)
		}
	}
	for name, b := range map[string]string{
		"文字列":      `{"version":` + ver + `,"provisional_ids":"PD-1"}`,
		"文字列でない要素": `{"version":` + ver + `,"provisional_ids":[1]}`,
		"オブジェクト":   `{"version":` + ver + `,"provisional_ids":{"PD-1":true}}`,
	} {
		if code, out := apiPost(t, port, approvePath, b); code != 400 || errCode(t, out) != "validation_failed" {
			t.Errorf("%s: %d %s, want 400 validation_failed", name, code, out)
		}
	}
	if d := showApprovals(t, ws); d.Status != core.StatusAwaitingCompletionApproval || d.Version != v {
		t.Errorf("status = %s version = %d, want the challenge unchanged", d.Status, d.Version)
	}
	if after := pdStatuses(t, ws); len(after) != len(before) || after["PD-1"] != before["PD-1"] || after["PD-3"] != before["PD-3"] {
		t.Errorf("statuses = %v, want %v", after, before)
	}
}

// 計画の承認には組の照らし合わせを当てない（組を付けても通り、仮決めは変わらない）。
func TestApprovePlanIgnoresTheProvisionalSet(t *testing.T) {
	ws := pdApprovalFixture(t, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	v := currentVersion(t, port)
	if code, out := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v)+`,"provisional_ids":["PD-9"]}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if got := pdStatuses(t, ws); got["PD-1"] != "pending" || got["PD-3"] != "pending" {
		t.Errorf("statuses = %v, want pending", got)
	}
}

// AC-ed740d11（画面の経路）: 計画にまだ入っていない直しが残る課題の完了の承認は、gh の取得より先に 409 invalid_transition で断る
// （保留つきも同じ）。要約の読み取りは 200 のまま。文に、差し戻せば計画を作り直せることを書く。課題・仮決めは変わらない。
func TestApproveCompletionIsRefusedBeforeUpstreamWhileCorrectionsRemain(t *testing.T) {
	ws := pdApprovalFixture(t, "awaiting_completion_approval")
	addOp(t, ws, "release", "PR1", strp("https://github.com/o/r/pull/1"))
	declareRepoOR(t, ws)
	coretest.Exec(t, ws, `UPDATE provisional_decision SET status = 'corrected', confirmed_at = '2999-01-01T00:00:00.000Z', confirmed_route = 'cli', confirmed_method = 'tty_confirm',
		correction = '直し', correction_effect = 'replan' WHERE id = 1`)
	dir, calls := writeFakeGH(t, ghRoutesPendingFor(1))
	withGHOnPATH(t, dir)
	port := approvalServer(t, ws)
	v := currentVersion(t, port)
	before := calls()
	for _, hold := range []string{"false", "true"} {
		code, out := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v)+`,"hold_release":`+hold+`,"provisional_ids":["PD-3"]}`)
		if code != 409 || errCode(t, out) != "invalid_transition" || !strings.Contains(out, "差し戻すと、直しを入れて計画を作り直せます") {
			t.Errorf("hold_release=%s: %d %s, want 409 invalid_transition that says rejecting replans", hold, code, out)
		}
	}
	if n := calls(); n != before {
		t.Errorf("gh was called %d times by the refused approvals, want none", n-before)
	}
	if d := showApprovals(t, ws); d.Status != core.StatusAwaitingCompletionApproval {
		t.Errorf("status = %s, want unchanged", d.Status)
	}
	if got := pdStatuses(t, ws); got["PD-3"] != "pending" || got["PD-1"] != "corrected/cli/tty_confirm" {
		t.Errorf("statuses = %v, want PD-3 pending and PD-1 corrected", got)
	}
}

// AC-02b521a7（画面の経路）: 計画にまだ入っていない直しが残る課題の完了の差し戻しは、統合先を使わない課題でも分類済（計画の側）へ戻り、
// 知らせは「計画を作り直します。」になる。仮決めは認めた状態にならない。
func TestNotice_CompletionRejectWithCorrectionsReturnsToPlanSide(t *testing.T) {
	ws := pdApprovalFixture(t, "awaiting_completion_approval")
	coretest.InsertApprovedPlan(t, ws, 1, "PLAN-BODY", "") // 統合先を使わない計画
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_completion_approval")
	coretest.Exec(t, ws, `UPDATE provisional_decision SET status = 'corrected', confirmed_at = '2999-01-01T00:00:00.000Z', confirmed_route = 'cli', confirmed_method = 'tty_confirm',
		correction = '直し', correction_effect = 'replan' WHERE id = 1`)
	addUnclassifiedChallenge(t, ws)
	port := noticeServer(t, ws, &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{})
	n, c := postNotice(t, port, rejectPath, rejectBodyJSON(currentVersion(t, port), "直して"))
	if !c.Started || c.Side != string(core.CycleSidePlan) {
		t.Fatalf("cycle = %+v, want started on the plan side", c)
	}
	wantNotice(t, n, "「title」の完了を差し戻しました。", "計画を作り直します。", "")
	if d := showApprovals(t, ws); d.Status != core.StatusClassified {
		t.Errorf("status = %s, want classified", d.Status)
	}
	if got := pdStatuses(t, ws); got["PD-3"] != "pending" {
		t.Errorf("statuses = %v, want PD-3 still pending", got)
	}
}
