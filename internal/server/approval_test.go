package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

// approvalFixture は ws に課題 C-1 を作り、status にする。plan のときは計画（本文 "PLAN"）つき。
func approvalFixture(t *testing.T, ws string, status string) {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	if _, err := st.CreateChallenge(ctx, core.ChannelCLI, core.CreateInput{Title: "title", DoneCriteria: "crit"}); err != nil {
		t.Fatal(err)
	}
	if status == "awaiting_plan_approval" {
		coretest.SetChallengeStatus(t, ws, 1, "classified")
		if _, _, err := st.PlanChallenge(ctx, core.ChannelCLI, "C-1", core.PlanInput{Body: "PLAN"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	coretest.SetChallengeStatus(t, ws, 1, status)
}

func addOp(t *testing.T, ws, kind, summary string, ref *string) {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := st.CreateOperation(context.Background(), core.ChannelCLI, core.OperationInput{ChallengeID: "C-1", Kind: kind, Summary: summary, Ref: ref}); err != nil {
		t.Fatal(err)
	}
}

func approvalServer(t *testing.T, ws string) int {
	t.Helper()
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	return port
}

// apiPost は正しい CSRF（cookie とヘッダ）つきで本文を POST する。
func apiPost(t *testing.T, port int, path, body string) (int, string) {
	t.Helper()
	token, _ := fetchToken(t, port)
	req, err := http.NewRequest("POST", "http://127.0.0.1:"+strconv.Itoa(port)+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "flywheel_csrf_" + strconv.Itoa(port), Value: token})
	req.Header.Set(CSRFHeader, token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

const (
	approvalPath = "/api/v1/workspaces/w/challenges/C-1/approval"
	approvePath  = "/api/v1/workspaces/w/challenges/C-1/approve"
)

func errCode(t *testing.T, body string) string {
	t.Helper()
	var doc struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("not JSON: %q", body)
	}
	assertCodeInTable(t, doc.Error.Code)
	return doc.Error.Code
}

func strp(s string) *string { return &s }

func TestApprovalSummaryForPlan(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	code, body := apiGet(t, port, approvalPath)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var doc struct {
		Approval map[string]json.RawMessage `json:"approval"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for k, v := range doc.Approval {
		got[k] = string(v)
	}
	want := map[string]string{
		"challenge_id": `"C-1"`, "title": `"title"`, "kind": `"plan"`, "done_criteria": `null`, "direct_completion": `null`,
		"plan": `{"body":"PLAN","brief":null,"budget_limit_reason":null,"budget_limit_usd":null,"budget_usd":null,"summary":null,"tasks":[],"topics":[],"uses_integration":null,"version":1}`, "releases": `[]`, "other_pending_operations": `[]`, "mergeability_note": `""`,
		"conditions_after_release": `[]`, "conditions_after_release_heading": `"main マージで満たされる見込みの条件（この操作では main マージが承認されないため、満たされないまま残る）:"`,
		"pairs": `[]`, "stages": `{"actual":null,"expected":null,"figure":null,"issues":null,"issues_answer":null,"non_goals":null}`,
		"added_tasks": `[]`, "conflict_fixes": `[]`, "followups": `[]`, "tasks": `[]`, "integration_ref": `null`, "uses_integration": `null`,
		"supervisor_hands_taken": `{}`, "supervisor_questions": `[]`, "completion_brief": `null`,
		"spec_draft_answers": `[]`, "spec_is_draft": `false`, "spec_path": `null`,
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %s, want %s", k, got[k], w)
		}
	}
	if _, ok := got["version"]; !ok || len(got) != len(want)+1 {
		t.Errorf("keys = %v", got)
	}
}

func TestApprovalSummaryForCompletionResolvesHeads(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "PR1", strp("https://github.com/o/r/pull/1/files"))
	addOp(t, ws, "release", "PR2", strp("https://github.com/o/r/pull/2"))
	addOp(t, ws, "release", "tag", strp("v1.0.0"))
	addOp(t, ws, "delete", "rm", nil)
	declareRepoOR(t, ws)
	routes := ghRoutesPendingFor(1)
	// PR 2 の取得は失敗させる（経路を置かない）
	dir, calls := writeFakeGH(t, routes)
	withGHOnPATH(t, dir)
	port := approvalServer(t, ws)

	code, body := apiGet(t, port, approvalPath)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var doc struct {
		Approval struct {
			Kind         string  `json:"kind"`
			DoneCriteria *string `json:"done_criteria"`
			Plan         any     `json:"plan"`
			Releases     []struct {
				ID      string  `json:"id"`
				Summary string  `json:"summary"`
				Ref     *string `json:"ref"`
				HeadSHA *string `json:"head_sha"`
			} `json:"releases"`
			Other []struct {
				ID, Kind, Summary string
			} `json:"other_pending_operations"`
		} `json:"approval"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	a := doc.Approval
	if a.Kind != "completion" || a.DoneCriteria == nil || *a.DoneCriteria != "crit" || a.Plan != nil {
		t.Errorf("approval = %+v", a)
	}
	if len(a.Releases) != 3 {
		t.Fatalf("releases = %+v", a.Releases)
	}
	if h := a.Releases[0].HeadSHA; h == nil || *h != "abc1" {
		t.Errorf("PR1 head = %v", h)
	}
	if a.Releases[1].HeadSHA != nil || a.Releases[2].HeadSHA != nil {
		t.Errorf("failed/non-PR heads must be null: %+v", a.Releases)
	}
	if len(a.Other) != 1 || a.Other[0].Kind != "delete" {
		t.Errorf("other = %+v", a.Other)
	}
	// PR 1（3 回）と PR 2（失敗の 1 回）だけが gh を呼ぶ。非 PR の ref では呼ばない。
	if n := calls(); n != ghCallsPerFetch+1 {
		t.Errorf("gh calls = %d, want %d", n, ghCallsPerFetch+1)
	}
}

func TestApprovalSummaryWithoutGHIs200(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "PR1", strp("https://github.com/o/r/pull/1"))
	t.Setenv("PATH", t.TempDir())
	port := approvalServer(t, ws)
	code, body := apiGet(t, port, approvalPath)
	if code != 200 || !strings.Contains(body, `"head_sha":null`) {
		t.Errorf("%d %s", code, body)
	}
}

func TestApprovalSummaryErrors(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "in_progress")
	port := approvalServer(t, ws)
	if code, body := apiGet(t, port, approvalPath); code != 409 || errCode(t, body) != "invalid_transition" {
		t.Errorf("not awaiting: %d %s", code, body)
	}
	if code, body := apiGet(t, port, "/api/v1/workspaces/w/challenges/C-99/approval"); code != 404 || errCode(t, body) != "not_found" {
		t.Errorf("unknown: %d %s", code, body)
	}
}

func showApprovals(t *testing.T, ws string) core.ChallengeDetail {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	d, err := st.GetChallenge(context.Background(), "C-1")
	if err != nil {
		t.Fatal(err)
	}
	return *d
}

func currentVersion(t *testing.T, port int) int {
	t.Helper()
	_, body := apiGet(t, port, approvalPath)
	var doc struct {
		Approval struct{ Version int } `json:"approval"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Approval.Version
}

func TestApprovePlan(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	v := currentVersion(t, port)
	code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v)+`}`)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"approvals", "card", "challenge", "holds", "operations", "plans", "runs", "source_binding"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("response lacks %q (show --json + card): %s", k, body)
		}
	}
	d := showApprovals(t, ws)
	if d.Status != core.StatusInProgress {
		t.Errorf("status = %s, want in_progress", d.Status)
	}
	if len(d.Approvals) != 1 {
		t.Fatalf("approvals = %+v", d.Approvals)
	}
	ap := d.Approvals[0]
	if ap.Kind != core.ApprovalKindPlan || ap.Decision != core.ApprovalDecisionApproved || ap.Channel != "ui" || ap.Verification != "none" || ap.Actor == "" {
		t.Errorf("approval = %+v", ap)
	}
	// 二度目は状態が対象外
	if code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v+1)+`}`); code != 409 || errCode(t, body) != "invalid_transition" {
		t.Errorf("second: %d %s", code, body)
	}
}

func TestApproveCompletionApprovesReleasesWithHead(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "PR1", strp("https://github.com/o/r/pull/1"))
	addOp(t, ws, "release", "tag", strp("v1"))
	declareRepoOR(t, ws)
	dir, _ := writeFakeGH(t, ghRoutesPendingFor(1))
	withGHOnPATH(t, dir)
	port := approvalServer(t, ws)
	v := currentVersion(t, port)
	code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v)+`,"release_heads":{"OP-1":"abc1","OP-2":null}}`)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	d := showApprovals(t, ws)
	state := map[string]core.OperationState{}
	for _, op := range d.Operations {
		state[op.Summary] = op.State
	}
	// head の取れた release は同時に承認され、取れなかった release は未承認のまま残る。
	if state["PR1"] != core.OperationStateApproved || state["tag"] != core.OperationStatePending {
		t.Errorf("operations = %+v", d.Operations)
	}
	var completion, release int
	for _, a := range d.Approvals {
		switch a.Kind {
		case core.ApprovalKindCompletion:
			completion++
			if a.Channel != "ui" || a.Verification != "none" {
				t.Errorf("approval = %+v", a)
			}
		case core.ApprovalKindRelease:
			release++
		}
	}
	if completion != 1 || release != 1 {
		t.Errorf("approvals = %+v", d.Approvals)
	}
}

func TestApproveConflictAndValidation(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	v := currentVersion(t, port)
	before := showApprovals(t, ws)

	if code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v+5)+`}`); code != 409 || errCode(t, body) != "conflict" {
		t.Errorf("stale: %d %s", code, body)
	}
	for name, b := range map[string]string{
		"missing":   `{}`,
		"null":      `{"version":null}`,
		"string":    `{"version":"1"}`,
		"float":     `{"version":1.5}`,
		"unknown":   `{"version":1,"hold":false}`,
		"hold-type": `{"version":1,"hold_release":"yes"}`,
		"empty":     ``,
		"trailing":  `{"version":1} {"version":1}`,
		"not-json":  `version=1`,
		"array":     `[1]`,
		"too-large": `{"version":99999999999999999999999}`,
	} {
		if code, body := apiPost(t, port, approvePath, b); code != 400 || errCode(t, body) != "validation_failed" {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	after := showApprovals(t, ws)
	if len(after.Approvals) != len(before.Approvals) || after.Status != before.Status || after.Version != before.Version {
		t.Error("rejected requests changed the store")
	}
}

// AC-161: ① の後に別プロセスの `flywheel edit` で版を実際に動かすと、① の版を添えた approve は
// 409・conflict で拒否され、何も承認しない。
func TestApproveConflictAfterRealEditInAnotherProcess(t *testing.T) {
	for _, status := range []string{"awaiting_plan_approval", "awaiting_completion_approval"} {
		t.Run(status, func(t *testing.T) {
			ws := initWorkspace(t)
			approvalFixture(t, ws, status)
			port := approvalServer(t, ws)
			v := currentVersion(t, port) // ①
			cliJSON(t, ws, "edit", "C-1", "--title", "edited in another process")
			if now := currentVersion(t, port); now == v {
				t.Fatalf("flywheel edit が版を動かさなかった: %d", v)
			}
			code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v)+`}`)
			if code != 409 || errCode(t, body) != "conflict" {
				t.Fatalf("approve = %d %s", code, body)
			}
			d := showApprovals(t, ws)
			if len(d.Approvals) != 0 || string(d.Status) != status {
				t.Errorf("何も承認しないはず: status=%s approvals=%+v", d.Status, d.Approvals)
			}
		})
	}
}

func TestApproveRequiresCSRF(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	if code, body := post(t, port, approvePath, "", ""); code != 403 || !strings.Contains(body, "forbidden_origin") {
		t.Errorf("%d %s", code, body)
	}
	if d := showApprovals(t, ws); len(d.Approvals) != 0 {
		t.Error("approved without CSRF")
	}
	if code, _ := apiGet(t, port, approvePath); code != 404 {
		t.Errorf("GET approve = %d, want 404", code)
	}
}

// AC-172〜175: 回答・予算の増額・不可逆操作の単独の承認と差し戻しのエンドポイントは無い。
func TestNoOtherWriteEndpoints(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "rel", strp("v1"))
	port := approvalServer(t, ws)
	for _, p := range []string{
		"/api/v1/workspaces/w/operations/OP-1/reject",
		"/api/v1/workspaces/w/challenges/C-1/answer",
		"/api/v1/workspaces/w/budget",
		"/api/v1/workspaces/w/budget/raise",
		"/api/v1/workspaces/w/operations/OP-1/approve",
		"/api/v1/workspaces/w/challenges/C-1/operations/OP-1/approve",
	} {
		if code, body := apiPost(t, port, p, `{"version":1}`); code != 404 {
			t.Errorf("POST %s = %d %s, want 404", p, code, body)
		}
	}
	d := showApprovals(t, ws)
	if len(d.Approvals) != 0 || d.Operations[0].State != core.OperationStatePending {
		t.Errorf("store changed: %+v", d)
	}
}

// 完了承認画面の値（タスク・フォローアップ・通したコンフリクトの解消・統合先）は、要約と同じ 1 回の応答に入る。
// フォローアップを済みにしても課題の版は進まないが、次の要約には済みにした結果が載る。
func TestApprovalSummaryForCompletionCarriesScreenValues(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var ids []string
	for _, title := range []string{"残り1", "残り2"} {
		f, err := st.CreateFollowup(ctx, core.ChannelCLI, core.FollowupInput{ChallengeID: "C-1", Title: title, Source: core.FollowupSourceLearn})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, f.ID)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	port := approvalServer(t, ws)

	type summary struct {
		Approval struct {
			Version   int                      `json:"version"`
			Followups []struct{ Title string } `json:"followups"`
			Tasks     []any                    `json:"tasks"`
			Fixes     []any                    `json:"conflict_fixes"`
			Ref       *string                  `json:"integration_ref"`
			Uses      *bool                    `json:"uses_integration"`
		} `json:"approval"`
	}
	read := func() summary {
		code, body := apiGet(t, port, approvalPath)
		if code != 200 {
			t.Fatalf("%d %s", code, body)
		}
		var s summary
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := read()
	if len(before.Approval.Followups) != 2 {
		t.Fatalf("followups = %+v, want 2", before.Approval.Followups)
	}
	if before.Approval.Tasks == nil || before.Approval.Fixes == nil {
		t.Errorf("tasks / conflict_fixes must be [] (not null): %+v", before.Approval)
	}

	st, err = core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CompleteFollowups(ctx, core.ChannelCLI, ids[:1], "済み"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	after := read()
	if len(after.Approval.Followups) != 1 || after.Approval.Followups[0].Title != "残り2" {
		t.Errorf("followups after complete = %+v, want only 残り2", after.Approval.Followups)
	}
	if after.Approval.Version != before.Approval.Version {
		t.Errorf("version changed %d -> %d; completing a followup must not bump it", before.Approval.Version, after.Approval.Version)
	}
}

// 計画の承認待ちの要約には、完了承認画面の値は入らない（空配列）。
func TestApprovalSummaryForPlanHasNoScreenValues(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	code, body := apiGet(t, port, approvalPath)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	a := decodeMap(t, body)["approval"].(map[string]any)
	for _, k := range []string{"followups", "tasks", "conflict_fixes"} {
		v, ok := a[k].([]any)
		if !ok || len(v) != 0 {
			t.Errorf("%s = %#v, want []", k, a[k])
		}
	}
}

func TestApprovalSummaryForCompletionShowsAnsweredChildQuestions(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	cycle := coretest.InsertCycle(t, ws, "manual", 0, "2026-11-22T00:00:00.000Z")
	coretest.InsertSupervisorActionWithQuestions(t, ws, cycle, 1, "executed",
		`[{"question":"どちらの形式か","answer":"JSON","basis":[{"path":"docs/a.md","locator":"節"}]}]`, "2026-11-22T00:01:00.000Z")
	// 答えていない（failed）記録の問いは出さない。
	coretest.InsertSupervisorActionWithQuestions(t, ws, cycle, 1, "failed",
		`[{"question":"出さない","answer":"x","basis":[]}]`, "2026-11-22T00:02:00.000Z")
	dir, _ := writeFakeGH(t, ghRoutesPendingFor(1))
	withGHOnPATH(t, dir)
	port := approvalServer(t, ws)

	code, body := apiGet(t, port, approvalPath)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var doc struct {
		Approval struct {
			Questions json.RawMessage `json:"supervisor_questions"`
		} `json:"approval"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	want := `[{"answer":"JSON","basis":[{"locator":"節","path":"docs/a.md"}],"question":"どちらの形式か"}]`
	if string(doc.Approval.Questions) != want {
		t.Errorf("supervisor_questions = %s, want %s", doc.Approval.Questions, want)
	}
}

// declareRepoOR は repos[].remote に o/r を持つ connectors.json を置く（CLI の approve と同じく、宣言に無い
// リポジトリの release は同時に承認しない）。
func declareRepoOR(t *testing.T, ws string) {
	t.Helper()
	const decl = `{"version": 1,
  "connectors": [{"id": "harness", "form": "plugin", "permission_mode": "acceptEdits", "operations": [
    {"id": "impl-op", "invocation": "/h:impl {issue_number}", "interactive": false, "child_may_decide": true, "artifacts": "pr"}]}],
  "repos": [{"name": "r-repo", "remote": "o/r", "default_branch": "main", "connector": "harness"}]}`
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "connectors.json"), []byte(decl), 0o644); err != nil {
		t.Fatal(err)
	}
}

type summaryRelease struct {
	ID                     string  `json:"id"`
	HeadSHA                *string `json:"head_sha"`
	ApprovedWithCompletion bool    `json:"approved_with_completion"`
	ExcludedReason         *string `json:"excluded_reason"`
	ExcludedNote           *string `json:"excluded_note"`
}

func summaryReleases(t *testing.T, port int) (int, []summaryRelease, string) {
	t.Helper()
	code, body := apiGet(t, port, approvalPath)
	if code != 200 {
		t.Fatalf("summary: %d %s", code, body)
	}
	var doc struct {
		Approval struct {
			Version  int              `json:"version"`
			Releases []summaryRelease `json:"releases"`
			Heading  string           `json:"conditions_after_release_heading"`
		} `json:"approval"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Approval.Version, doc.Approval.Releases, doc.Approval.Heading
}

// approveBodyFrom は ① の要約が示した head をそのまま返す ② の本文。
func approveBodyFrom(t *testing.T, version int, rs []summaryRelease) string {
	t.Helper()
	heads := map[string]*string{}
	for _, r := range rs {
		if r.ApprovedWithCompletion {
			heads[r.ID] = r.HeadSHA
		} else {
			heads[r.ID] = nil // 同時に承認されないと示した release は null
		}
	}
	b, err := json.Marshal(map[string]any{"version": version, "release_heads": heads})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 画面の完了確認は、CLI の approve と同じ判定（core.DecideCompletionReleases）で release を外す: 検証の head と
// 異なり取り込みだけと確かめられない・承認を取り消した（merged_unapproved）・宣言に無いリポジトリの release は
// 同時に承認せず未承認のまま残し、① の要約もその判定を示す。
func TestApproveCompletionExcludesReleasesLikeTheCLI(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "ok", strp("https://github.com/o/r/pull/1"))
	addOp(t, ws, "release", "moved", strp("https://github.com/o/r/pull/2"))
	addOp(t, ws, "release", "revoked", strp("https://github.com/o/r/pull/3"))
	addOp(t, ws, "release", "undeclared", strp("https://github.com/x/y/pull/4"))
	declareRepoOR(t, ws)
	// OP-2 は検証の head（old2）と今の head（abc2）が異なる。比較の API の経路は置かない（取り込みだけと確かめられない）。
	runID := coretest.InsertRun(t, ws, coretest.InsertRunInput{
		ChallengeID: 1, Kind: "delegate", ChallengeVersion: 1, SessionID: "22222222-2222-4222-8222-222222222222",
		PID: 1, Host: "h", HeartbeatAt: "2026-10-02T00:00:00.000Z", StartedAt: "2026-10-02T00:00:00.000Z",
		EndedAt: "2026-10-02T00:10:00.000Z", Result: "succeeded", MaxBudgetUSD: 5_000_000, BudgetBucket: "impl",
	})
	coretest.InsertRunArtifact(t, ws, runID, "pr", "https://github.com/o/r/pull/2", "open", "main")
	coretest.SetRunArtifactVerifiedHead(t, ws, runID, "https://github.com/o/r/pull/2", "old2")
	coretest.InsertOperationExecution(t, ws, 3, coretest.ExecutionAttempt{
		StartedAt: "2026-10-22T00:00:00.000Z", EndedAt: "2026-10-22T00:00:01.000Z", Result: "merged_unapproved",
	})
	routes := ghRoutesPendingFor(1)
	for k, v := range ghRoutesPendingFor(2) {
		routes[k] = v
	}
	dir, _ := writeFakeGH(t, routes)
	withGHOnPATH(t, dir)
	port := approvalServer(t, ws)

	v, rs, heading := summaryReleases(t, port)
	want := map[string]string{"OP-1": "", "OP-2": "verified_head_mismatch", "OP-3": "merged_unapproved", "OP-4": "repo_not_declared"}
	if len(rs) != len(want) {
		t.Fatalf("releases = %+v", rs)
	}
	for _, r := range rs {
		got := ""
		if r.ExcludedReason != nil {
			got = *r.ExcludedReason
		}
		if got != want[r.ID] || r.ApprovedWithCompletion != (got == "") || (got != "") != (r.ExcludedNote != nil) {
			t.Errorf("release %s = %+v, want excluded_reason %q", r.ID, r, want[r.ID])
		}
	}
	if heading != view.ConditionsAfterReleaseHeading(view.OutlookReleasing) {
		t.Errorf("heading = %q", heading)
	}
	code, body := apiPost(t, port, approvePath, approveBodyFrom(t, v, rs))
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	d := showApprovals(t, ws)
	for _, op := range d.Operations {
		wantState := core.OperationStatePending
		if op.ID == "OP-1" {
			wantState = core.OperationStateApproved
		}
		if op.State != wantState {
			t.Errorf("operation %s state = %s, want %s", op.ID, op.State, wantState)
		}
		if op.ID == "OP-1" && (op.ApprovedHead == nil || *op.ApprovedHead != "abc1") {
			t.Errorf("OP-1 approved head = %v, want abc1 (the head shown in ①)", op.ApprovedHead)
		}
	}
}

// ② は、① で人が見た head（要求本文の release_heads）と押した時点の head が食い違えば、何も書かず 409 で拒む。
func TestApproveCompletionRefusesWhenTheHeadChangedAfterTheSummary(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "PR1", strp("https://github.com/o/r/pull/1"))
	declareRepoOR(t, ws)
	dir, _ := writeFakeGH(t, ghRoutesPendingFor(1))
	withGHOnPATH(t, dir)
	port := approvalServer(t, ws)
	v := currentVersion(t, port)
	for name, b := range map[string]string{
		"stale head":    `{"version":` + strconv.Itoa(v) + `,"release_heads":{"OP-1":"old1"}}`,
		"missing heads": `{"version":` + strconv.Itoa(v) + `}`,
		"unknown op":    `{"version":` + strconv.Itoa(v) + `,"release_heads":{"OP-1":"abc1","OP-9":"x"}}`,
		// ① で「同時には承認されない」と示した（null）のに、② の判定では承認の対象になる（同じ head のまま判定が変わった）。
		"decision changed": `{"version":` + strconv.Itoa(v) + `,"release_heads":{"OP-1":null}}`,
	} {
		if code, body := apiPost(t, port, approvePath, b); code != 409 || errCode(t, body) != "conflict" {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	d := showApprovals(t, ws)
	if d.Status != core.StatusAwaitingCompletionApproval || len(d.Approvals) != 0 || d.Operations[0].State != core.OperationStatePending {
		t.Errorf("refused approval must write nothing: %+v", d)
	}
}

// 宣言の chat_approvable_operations が release を含まないワークスペースでは、画面の完了確認は release を
// 承認せず（本番反映の保留つき）、① の要約も全部を ui_not_approvable で外して示す。
func TestApproveCompletionHoldsReleasesWhenNotChatApprovable(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "PR1", strp("https://github.com/o/r/pull/1"))
	declareRepoOR(t, ws)
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(`{"chat_approvable_operations": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dir, _ := writeFakeGH(t, ghRoutesPendingFor(1))
	withGHOnPATH(t, dir)
	port := approvalServer(t, ws)
	v, rs, _ := summaryReleases(t, port)
	if len(rs) != 1 || rs[0].ApprovedWithCompletion || rs[0].ExcludedReason == nil || *rs[0].ExcludedReason != "ui_not_approvable" {
		t.Fatalf("releases = %+v", rs)
	}
	if code, body := apiPost(t, port, approvePath, approveBodyFrom(t, v, rs)); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	d := showApprovals(t, ws)
	if d.Status != core.StatusDone || d.Operations[0].State != core.OperationStatePending {
		t.Errorf("status = %s operations = %+v, want done with the release pending", d.Status, d.Operations)
	}
	for _, a := range d.Approvals {
		if a.Kind == core.ApprovalKindRelease {
			t.Errorf("no release approval expected: %+v", a)
		}
	}
}

// 「完了だけ承認」（hold_release）: release を承認してよい宣言でも、main マージを保留して完了だけを承認する（T14）。
func TestApproveCompletionWithHoldReleaseLeavesReleasesPending(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "PR1", strp("https://github.com/o/r/pull/1"))
	declareRepoOR(t, ws)
	dir, _ := writeFakeGH(t, ghRoutesPendingFor(1))
	withGHOnPATH(t, dir)
	port := approvalServer(t, ws)
	v, rs, _ := summaryReleases(t, port)
	if len(rs) != 1 || !rs[0].ApprovedWithCompletion {
		t.Fatalf("releases = %+v, want approved with completion in the summary", rs)
	}
	if code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v)+`,"hold_release":true}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	d := showApprovals(t, ws)
	if d.Status != core.StatusDone || d.Operations[0].State != core.OperationStatePending {
		t.Errorf("status = %s operations = %+v, want done with the release pending", d.Status, d.Operations)
	}
	for _, a := range d.Approvals {
		if a.Kind == core.ApprovalKindRelease {
			t.Errorf("no release approval expected: %+v", a)
		}
	}
}

// 印が付いても、本文の検査は変わらない（版の食い違いは conflict で、何も記録しない）。
func TestApproveWithHoldReleaseChecksVersion(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	v := currentVersion(t, port)
	if code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v+5)+`,"hold_release":true}`); code != 409 || errCode(t, body) != "conflict" {
		t.Fatalf("%d %s, want 409 conflict", code, body)
	}
	if d := showApprovals(t, ws); d.Status != core.StatusAwaitingCompletionApproval {
		t.Errorf("status = %s, want unchanged", d.Status)
	}
}

// 完了確認待ち以外（計画の承認待ち）に付いた hold_release は断り、何も記録しない。
func TestApproveHoldReleaseIsRefusedOutsideCompletion(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	v := currentVersion(t, port)
	if code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(v)+`,"hold_release":true}`); code != 400 || errCode(t, body) != "validation_failed" {
		t.Fatalf("%d %s, want 400 validation_failed", code, body)
	}
	if d := showApprovals(t, ws); d.Status != core.StatusAwaitingPlanApproval {
		t.Errorf("status = %s, want unchanged", d.Status)
	}
}
