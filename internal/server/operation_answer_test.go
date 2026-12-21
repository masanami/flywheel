package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

// 上げる途中の問い（操作の問い）への、画面からの回答の口（POST …/operations/{id}/answer）。実ストアで確かめ、反映の段の起動は差し替える。

// operationQuestionWorkspace は、完了の課題 C-1 に、承認済みの反映の操作と回答待ちの問いを置く。
func operationQuestionWorkspace(t *testing.T) (ws, opID string) {
	t.Helper()
	ws = initWorkspace(t)
	if _, err := openStore(t, ws).CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "課題 1", DoneCriteria: "d"}); err != nil {
		t.Fatal(err)
	}
	return ws, coretest.InsertOperationQuestion(t, ws, 1, "検査が落ちた", "")
}

func opAnswerPath(opID string) string {
	return "/api/v1/workspaces/w/operations/" + opID + "/answer"
}

func openQuestionOf(t *testing.T, ws string) core.OperationQuestion {
	t.Helper()
	d, err := openStore(t, ws).GetChallenge(context.Background(), "C-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.OperationQuestions) != 1 {
		t.Fatalf("questions = %d", len(d.OperationQuestions))
	}
	return d.OperationQuestions[0]
}

func TestOperationAnswer_RecordsOnceOverUIAndStartsOnlyTheReleaseStage(t *testing.T) {
	ws, op := operationQuestionWorkspace(t)
	c, r := &startRecorder{launch: CycleLaunch{Started: true}}, &releaseRecorder{}
	port := noticeServer(t, ws, c, r)
	q := openQuestionOf(t, ws)
	body := `{"option":"fix","question_id":` + strconv.FormatInt(q.ID, 10) + `,"text":"試験を直して"}`
	code, res := apiPost(t, port, opAnswerPath(op), body)
	if code != http.StatusOK {
		t.Fatalf("answer = %d %s", code, res)
	}
	var doc view.OperationAnswerUIResponse
	if err := json.Unmarshal([]byte(res), &doc); err != nil {
		t.Fatal(err)
	}
	a := doc.Question.Answer
	if a == nil || a.Option != "fix" || a.Text != "試験を直して" || a.Channel != "ui" || a.Verification != "none" {
		t.Errorf("answer = %+v", a)
	}
	if !doc.Release.Started || doc.Release.ChallengeID != "C-1" || atomic.LoadInt32(&r.calls) != 1 || r.challenge != "C-1" {
		t.Errorf("release = %+v calls=%d challenge=%q", doc.Release, r.calls, r.challenge)
	}
	if atomic.LoadInt32(&c.calls) != 0 {
		t.Errorf("cycle started %d times", c.calls)
	}
	got := openQuestionOf(t, ws)
	if got.Answer == nil || got.Answer.Option != "fix" || got.Answer.Channel != "ui" {
		t.Errorf("stored = %+v", got.Answer)
	}
	// 2 回目（同じ問いへの二重送信）は断り、回答を書き換えない。反映の段も起動しない。
	code, res = apiPost(t, port, opAnswerPath(op), `{"option":"abort","question_id":`+strconv.FormatInt(q.ID, 10)+`}`)
	if code != http.StatusBadRequest || !strings.Contains(res, "validation_failed") {
		t.Errorf("second answer = %d %s", code, res)
	}
	if again := openQuestionOf(t, ws); again.Answer.Option != "fix" || atomic.LoadInt32(&r.calls) != 1 {
		t.Errorf("after second: %+v calls=%d", again.Answer, r.calls)
	}
}

func TestOperationAnswer_RefusesWithoutTokenUnknownOptionRetryWithoutTextAndStaleQuestion(t *testing.T) {
	ws, op := operationQuestionWorkspace(t)
	c, r := &startRecorder{}, &releaseRecorder{}
	port := noticeServer(t, ws, c, r)
	q := openQuestionOf(t, ws)
	qid := strconv.FormatInt(q.ID, 10)

	// 本人確認の無い要求（CSRF の値なし）は core に届く前に断る。
	resp, err := http.Post("http://127.0.0.1:"+strconv.Itoa(port)+opAnswerPath(op), "application/json", strings.NewReader(`{"option":"fix","question_id":`+qid+`}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("no token = %d", resp.StatusCode)
	}
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"unknown option":      {`{"option":"land","question_id":` + qid + `}`, http.StatusBadRequest},
		"retry without text":  {`{"option":"retry","question_id":` + qid + `,"text":"  "}`, http.StatusBadRequest},
		"stale question":      {`{"option":"fix","question_id":` + strconv.FormatInt(q.ID+99, 10) + `}`, http.StatusConflict},
		"unknown body key":    {`{"option":"fix","question_id":` + qid + `,"x":1}`, http.StatusBadRequest},
		"not an operation id": {`{"option":"fix","question_id":` + qid + `}`, http.StatusNotFound},
	} {
		path := opAnswerPath(op)
		if name == "not an operation id" {
			path = opAnswerPath("OP-999")
		}
		if code, res := apiPost(t, port, path, tc.body); code != tc.want {
			t.Errorf("%s = %d %s, want %d", name, code, res, tc.want)
		}
	}
	if got := openQuestionOf(t, ws); got.Answer != nil || atomic.LoadInt32(&r.calls) != 0 {
		t.Errorf("a refused request recorded %+v / started %d", got.Answer, r.calls)
	}
}

func TestOperationAnswer_TheQuestionLeavesTheStatusWaitingList(t *testing.T) {
	ws, op := operationQuestionWorkspace(t)
	port := noticeServer(t, ws, &startRecorder{}, &releaseRecorder{})
	q := openQuestionOf(t, ws)
	count := func() int {
		nh := mustJSON(t, port, "/api/v1/workspaces/w/status")["needs_human"].(map[string]any)
		qs, _ := nh["operation_questions"].([]any)
		return len(qs)
	}
	if count() != 1 {
		t.Fatal("the question is not listed before the answer")
	}
	// 状況の口が返す形（画面の入力）: 課題の題名・理由・選択肢（識別・名前・効果）つきで、承認の行（operations）には出ない。
	nh := mustJSON(t, port, "/api/v1/workspaces/w/status")["needs_human"].(map[string]any)
	oq := nh["operation_questions"].([]any)[0].(map[string]any)
	opts := oq["options"].([]any)
	if oq["challenge_title"] != "課題 1" || oq["reason"] != "検査が落ちた" || oq["operation_id"] != op || len(opts) != 3 {
		t.Errorf("question = %v", oq)
	}
	for _, o := range opts {
		m := o.(map[string]any)
		if m["id"] == "" || m["label"] == "" || m["effect"] == "" {
			t.Errorf("option = %v", m)
		}
	}
	if ops, _ := nh["operations"].([]any); len(ops) != 0 {
		t.Errorf("the question also appears as an approval row: %v", ops)
	}
	if code, res := apiPost(t, port, opAnswerPath(op), `{"option":"rerun","question_id":`+strconv.FormatInt(q.ID, 10)+`}`); code != 200 {
		t.Fatalf("answer = %d %s", code, res)
	}
	if count() != 0 {
		t.Error("the answered question is still listed")
	}
}

// 終わった依頼の問い（回答を付けて上げ直す・やめる）: 必須の文が空なら記録せず断り、文があれば記録する。
func TestOperationAnswer_RetryNeedsTheText(t *testing.T) {
	ws := initWorkspace(t)
	if _, err := openStore(t, ws).CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "課題 1", DoneCriteria: "d"}); err != nil {
		t.Fatal(err)
	}
	op := coretest.InsertOperationQuestion(t, ws, 1, "衝突を直せずに終わった",
		`[{"id":"retry","label":"回答を付けて上げ直す","effect":"回答の文を渡して上げ直す"},{"id":"abort","label":"やめる","effect":"中止する"}]`)
	r := &releaseRecorder{}
	port := noticeServer(t, ws, &startRecorder{}, r)
	qid := strconv.FormatInt(openQuestionOf(t, ws).ID, 10)
	if code, res := apiPost(t, port, opAnswerPath(op), `{"option":"retry","question_id":`+qid+`,"text":"  "}`); code != http.StatusBadRequest {
		t.Fatalf("empty text = %d %s", code, res)
	}
	if got := openQuestionOf(t, ws); got.Answer != nil {
		t.Fatalf("recorded without text: %+v", got.Answer)
	}
	if code, res := apiPost(t, port, opAnswerPath(op), `{"option":"retry","question_id":`+qid+`,"text":"main を取り込んで直して"}`); code != http.StatusOK {
		t.Fatalf("retry = %d %s", code, res)
	}
	if got := openQuestionOf(t, ws); got.Answer == nil || got.Answer.Option != "retry" || got.Answer.Text != "main を取り込んで直して" || atomic.LoadInt32(&r.calls) != 1 {
		t.Errorf("stored = %+v calls=%d", got.Answer, r.calls)
	}
}

func TestOperationAnswer_RefusesAMissingQuestionID(t *testing.T) {
	ws, op := operationQuestionWorkspace(t)
	port := noticeServer(t, ws, &startRecorder{}, &releaseRecorder{})
	for _, body := range []string{`{"option":"fix"}`, `{"option":"fix","question_id":0}`, `{"option":"fix","question_id":null}`} {
		if code, res := apiPost(t, port, opAnswerPath(op), body); code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", body, code, res)
		}
	}
	if openQuestionOf(t, ws).Answer != nil {
		t.Error("recorded without question_id")
	}
}

func TestOperationAnswer_AbortIsRecordedOnce(t *testing.T) {
	ws, op := operationQuestionWorkspace(t)
	r := &releaseRecorder{}
	port := noticeServer(t, ws, &startRecorder{}, r)
	qid := strconv.FormatInt(openQuestionOf(t, ws).ID, 10)
	if code, res := apiPost(t, port, opAnswerPath(op), `{"option":"abort","question_id":`+qid+`}`); code != http.StatusOK {
		t.Fatalf("abort = %d %s", code, res)
	}
	if got := openQuestionOf(t, ws); got.Answer == nil || got.Answer.Option != "abort" || got.Answer.Channel != "ui" || atomic.LoadInt32(&r.calls) != 1 {
		t.Errorf("stored = %+v calls=%d", got.Answer, r.calls)
	}
}
