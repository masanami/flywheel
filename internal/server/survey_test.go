package server

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

const (
	surveyPath     = "/api/v1/workspaces/w/challenges/C-1/survey"
	surveyShowPath = "/api/v1/workspaces/w/challenges/C-1"
)

func surveyOf(t *testing.T, port int) map[string]any {
	t.Helper()
	code, body := apiGet(t, port, surveyShowPath)
	if code != 200 {
		t.Fatalf("show: %d %s", code, body)
	}
	m := decodeMap(t, body)
	s, ok := m["survey"]
	if !ok {
		t.Fatalf("the detail has no survey key: %s", body)
	}
	if s == nil {
		return nil
	}
	return s.(map[string]any)
}

// AC-e0f8b0d5・AC-0589e4c8・AC-acf64c17・AC-3f8c27f2: 答えは 1 回の POST で保存され、課題の詳細に出る。課題の版は変わらず、
// 読んだ版のまま続けて完了を承認できる。答えを保存していない課題も承認できる（別の試験）。
func TestSurveySavesWithoutChangingTheVersionAndApprovalStillAccepted(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	version := currentVersion(t, port)
	if s := surveyOf(t, port); s != nil {
		t.Fatalf("survey before answering = %v, want null", s)
	}

	code, body := apiPost(t, port, surveyPath, `{"answer":"poor","reason":"hard_to_use"}`)
	if code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	res := decodeMap(t, body)["survey"].(map[string]any)
	if res["answer"] != "poor" || res["reason"] != "hard_to_use" {
		t.Errorf("response = %s", body)
	}
	if s := surveyOf(t, port); s["answer"] != "poor" || s["reason"] != "hard_to_use" {
		t.Errorf("shown = %v", s)
	}
	// 「普通」へ変えるときは、画面が選んでいる理由を一緒に送る。省略した理由は null。
	if code, body := apiPost(t, port, surveyPath, `{"answer":"fair","reason":"hard_to_use"}`); code != 200 {
		t.Fatalf("fair: %d %s", code, body)
	}
	if code, body := apiPost(t, port, surveyPath, `{"answer":"good"}`); code != 200 || !strings.Contains(body, `"reason":null`) {
		t.Fatalf("good: %d %s", code, body)
	}
	d := showApprovals(t, ws)
	if d.Version != version || d.Status != core.StatusAwaitingCompletionApproval || currentVersion(t, port) != version {
		t.Errorf("challenge changed: version %d (was %d), status %s", d.Version, version, d.Status)
	}
	// 読んだ版のまま承認できる。
	if code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(version)+`}`); code != 200 {
		t.Fatalf("approve after answering: %d %s", code, body)
	}
	if d := showApprovals(t, ws); d.Status != core.StatusDone || d.Survey == nil || d.Survey.Answer != core.SurveyGood {
		t.Errorf("after approval: status %s survey %+v", d.Status, d.Survey)
	}
	// 完了した後も、答えを変えられる。
	if code, body := apiPost(t, port, surveyPath, `{"answer":"fair","reason":"too_much"}`); code != 200 {
		t.Fatalf("change after done: %d %s", code, body)
	}
}

func TestSurveyApprovalWithoutAnyAnswerStillWorks(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	if code, body := apiPost(t, port, approvePath, `{"version":`+strconv.Itoa(currentVersion(t, port))+`}`); code != 200 {
		t.Fatalf("approve: %d %s", code, body)
	}
}

// AC-46bddf07・AC-882d17a1: 値の誤りは 400、ほかの状態は断られ、課題が無ければ 404。何も保存されない。
func TestSurveyRefusals(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	if code, body := apiPost(t, port, surveyPath, `{"answer":"fair","reason":"too_much"}`); code != 200 {
		t.Fatalf("seed: %d %s", code, body)
	}
	for name, body := range map[string]string{
		"知らない答え":    `{"answer":"great","reason":null}`,
		"知らない理由":    `{"answer":"poor","reason":"boring"}`,
		"良いと理由":     `{"answer":"good","reason":"too_much"}`,
		"自由な文":      `{"answer":"poor","reason":null,"comment":"x"}`,
		"答えが無い":     `{"reason":null}`,
		"後ろに続き":     `{"answer":"poor"}{}`,
		"理由が文字列でない": `{"answer":"poor","reason":1}`,
	} {
		code, res := apiPost(t, port, surveyPath, body)
		if code != 400 || errCode(t, res) != CodeValidationFailed {
			t.Errorf("%s: %d %s, want 400 validation_failed", name, code, res)
		}
	}
	if s := surveyOf(t, port); s["answer"] != "fair" || s["reason"] != "too_much" {
		t.Errorf("the previous answer did not stay: %v", s)
	}
	if code, res := apiPost(t, port, "/api/v1/workspaces/w/challenges/C-99/survey", `{"answer":"good"}`); code != 404 || errCode(t, res) != CodeNotFound {
		t.Errorf("missing challenge: %d %s", code, res)
	}
	if code, _ := apiGet(t, port, surveyPath); code != 404 {
		t.Errorf("GET survey = %d, want 404", code)
	}
	if code, res := post(t, port, surveyPath, "", `{"answer":"good"}`); code != 403 {
		t.Errorf("without CSRF = %d %s", code, res)
	}
}

func TestSurveyIsRefusedInOtherStatesAndLeavesNothing(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	code, res := apiPost(t, port, surveyPath, `{"answer":"good"}`)
	if code != 409 || errCode(t, res) != CodeInvalidTransition {
		t.Fatalf("awaiting_plan_approval: %d %s", code, res)
	}
	if s := surveyOf(t, port); s != nil {
		t.Errorf("survey = %v, want null", s)
	}
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	logs, err := st.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range logs {
		if a.Action == core.ActivityActionSurvey {
			t.Errorf("a survey log was written: %+v", a)
		}
	}
}

// AC-2016cd24: 答えの無い完了した課題を足しても、答えを保存しても、あなた待ちの API の応答は変わらない。
func TestSurveyDoesNotChangeTheNeedsHumanResponse(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	_, before := apiGet(t, port, "/api/v1/needs-human")
	if !strings.Contains(before, "C-1") {
		t.Fatalf("the awaiting challenge is not listed: %s", before)
	}

	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "done one", DoneCriteria: "c"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	coretest.SetChallengeStatus(t, ws, 2, "done")
	_, withDone := apiGet(t, port, "/api/v1/needs-human")
	if withDone != before {
		t.Errorf("adding an unanswered done challenge changed the response:\n%s\n%s", before, withDone)
	}
	if code, body := apiPost(t, port, "/api/v1/workspaces/w/challenges/C-2/survey", `{"answer":"poor","reason":"too_much"}`); code != 200 {
		t.Fatalf("answer on the done challenge: %d %s", code, body)
	}
	if code, body := apiPost(t, port, surveyPath, `{"answer":"fair"}`); code != 200 {
		t.Fatalf("answer: %d %s", code, body)
	}
	if _, after := apiGet(t, port, "/api/v1/needs-human"); after != before {
		t.Errorf("answering changed the response:\n%s\n%s", before, after)
	}
}

// 差し戻した課題の答えは残り、次の完了確認の画面（詳細の応答）にも出る（AC-5607dbd6）。
func TestSurveySurvivesAReturnedCompletion(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	if code, body := apiPost(t, port, surveyPath, `{"answer":"poor","reason":"wrong_direction"}`); code != 200 {
		t.Fatalf("answer: %d %s", code, body)
	}
	if code, body := apiPost(t, port, "/api/v1/workspaces/w/challenges/C-1/reject", `{"version":`+strconv.Itoa(currentVersion(t, port))+`,"reason":"やり直し"}`); code != 200 {
		t.Fatalf("reject: %d %s", code, body)
	}
	if d := showApprovals(t, ws); d.Status == core.StatusAwaitingCompletionApproval {
		t.Fatalf("not returned: %s", d.Status)
	}
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_completion_approval")
	if s := surveyOf(t, port); s == nil || s["answer"] != "poor" || s["reason"] != "wrong_direction" {
		t.Errorf("survey after returning = %v", s)
	}
}
