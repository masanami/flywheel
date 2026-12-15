package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

const questionOrigin = "http://localhost:8800"

func questionHandler(t *testing.T, ws string, others ...core.FleetWorkspace) (http.Handler, *startRecorder) {
	t.Helper()
	fleet := NewFleet(append([]core.FleetWorkspace{{Name: "w", Path: ws}}, others...))
	t.Cleanup(fleet.Close)
	r := &startRecorder{launch: CycleLaunch{Started: true}}
	return newHandler(8800, fleet, nil, nil, nil, eventsConfig{}, r.start, nil), r
}

type questionRow struct {
	view.Question
	TitleValue json.RawMessage `json:"question_title"`
	Awaiting   *bool           `json:"awaiting_human"`
}

func readQuestions(t *testing.T, h http.Handler) []questionRow {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", questionOrigin+"/api/v1/questions", nil))
	var doc struct {
		Questions []questionRow `json:"questions"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &doc) != nil || len(doc.Questions) == 0 {
		t.Fatalf("GET %d %s", w.Code, w.Body.String())
	}
	for _, q := range doc.Questions {
		if q.TitleValue == nil || q.Awaiting == nil {
			t.Fatalf("missing question_title or awaiting_human: %s", w.Body.String())
		}
	}
	return doc.Questions
}

func TestQuestionsHandlerDistinctQuestionTitles(t *testing.T) {
	ws := initWorkspace(t)
	st := openStore(t, ws)
	prefix := strings.Repeat("共通の背景です。", 50)
	titles := []string{"お知らせを表示するか", "履歴を保存するか"}
	for i, suffix := range []string{"表示時間は数秒です。", "履歴は翌日も読めます。"} {
		coretest.InsertChallenge(t, ws, "課題")
		_, err := st.HoldChallenge(t.Context(), core.ChannelCLI, fmt.Sprintf("C-%d", i+1), core.HoldInput{Question: prefix + suffix, QuestionTitle: titles[i]})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	h, _ := questionHandler(t, ws)
	qs := readQuestions(t, h)
	if len(qs) != 2 {
		t.Fatal(qs)
	}
	for i, q := range qs {
		if q.HoldID != fmt.Sprintf("H-%d", i+1) || string(q.TitleValue) != `"`+titles[i]+`"` {
			t.Fatal(q)
		}
	}
}

// AC-856e4186、AC-30a12e13、AC-05d29a73、AC-38a7f4e1
func TestQuestionsHandlerQuestionTitle(t *testing.T) {
	ctx := context.Background()
	ws := initWorkspace(t)
	coretest.InsertChallenge(t, ws, "課題名")
	st := openStore(t, ws)
	in := core.HoldInput{QuestionTitle: "表示するか", Question: strings.Repeat("背景です。", 50) + "\n末尾"}
	if _, err := st.HoldChallenge(ctx, core.ChannelCLI, "C-1", in); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	legacy := coretest.LegacyQuestionWorkspace(t, 73)
	if _, err := core.MigrateWorkspace(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	h, _ := questionHandler(t, ws, core.FleetWorkspace{Name: "old", Path: legacy})
	qs := readQuestions(t, h)
	if len(qs) != 2 {
		t.Fatal(qs)
	}
	for _, q := range qs {
		if q.Workspace == "old" {
			if string(q.TitleValue) != "null" || q.Question.Question != "未回答" {
				t.Fatal(q)
			}
		} else if q.Title != "課題名" || q.Question.Question != in.Question || string(q.TitleValue) != `"表示するか"` || !*q.Awaiting {
			t.Fatal(q)
		}
	}
}

// AC-dbd3265b、AC-692bc9e7
func TestQuestionsHandlerAwaitingHuman(t *testing.T) {
	ws := twoTaskHoldsWorkspace(t)
	now := time.Now().UTC()
	for i, state := range []string{"pending", "escalated"} {
		at := now.Add(time.Duration(-30+25*i) * time.Minute).Format("2006-01-02T15:04:05.000Z")
		coretest.Exec(t, ws, "UPDATE hold SET supervisor_state=?,stop_kind='verify_uncertain',raised_at=? WHERE id=?", state, at, i+1)
	}
	h, _ := questionHandler(t, ws)
	for _, tc := range []struct {
		decl  string
		first bool
	}{
		{"", false},
		{`{"version":1,"autonomy":"standard"}`, false},
		{`{"version":1,"autonomy":"cautious"}`, true},
		{`{"version":1,"autonomy":"delegated"}`, false},
		{`{"version":1,"supervisor":false}`, true},
	} {
		if tc.decl != "" {
			writeAgentJSON(t, ws, tc.decl)
		}
		qs := readQuestions(t, h)
		if len(qs) != 2 || qs[0].HoldID != "H-1" || qs[1].HoldID != "H-2" || *qs[0].Awaiting != tc.first || !*qs[1].Awaiting {
			t.Fatalf("%s: %+v", tc.decl, qs)
		}
	}
}

func answerQuestion(t *testing.T, h http.Handler, check string) *httptest.ResponseRecorder {
	t.Helper()
	index := httptest.NewRecorder()
	h.ServeHTTP(index, httptest.NewRequest("GET", questionOrigin+"/", nil))
	cookies := index.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing CSRF cookie")
	}
	body, _ := json.Marshal(map[string]string{"check": check, "option": "o1"})
	req := httptest.NewRequest("POST", questionOrigin+holdAnswerPath, strings.NewReader(string(body)))
	req.AddCookie(cookies[0])
	req.Header.Set(CSRFHeader, cookies[0].Value)
	req.Header.Set("Origin", questionOrigin)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// AC-eb8d47a9、AC-a690e260、AC-e36460aa、AC-92ae420c、AC-4c610382
func TestQuestionTitleAnswerCheck(t *testing.T) {
	const opts = `[{"id":"o1","label":"はい","description":"進める"},{"id":"o2","label":"いいえ","description":"戻す"}]`
	for _, tc := range []struct {
		name, change string
		status       int
	}{
		{"title", "question_title='通知を出すか'", 200},
		{"body", "question='新しい本文'", 409},
		{"description", "options=replace(options,'進める','続ける')", 409},
		{"required", "option_required=1", 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := answerWorkspace(t)
			other := answerWorkspace(t)
			h, r := questionHandler(t, ws, core.FleetWorkspace{Name: "z", Path: other})
			readQuestions(t, h)
			coretest.Exec(t, ws, "UPDATE hold SET options=?,question_title='表示するか' WHERE id=1", opts)
			before := readQuestions(t, h)[0]
			if before.Workspace != "w" || before.HoldID != "H-1" || before.Check == "" || string(before.TitleValue) != `"表示するか"` {
				t.Fatal(before)
			}
			coretest.Exec(t, ws, "UPDATE hold SET "+tc.change+" WHERE id=1")
			after := readQuestions(t, h)[0]
			if len(after.Options) != 2 || after.Options[0].ID != "o1" || after.Options[0].Button == nil || !*after.Options[0].Button || (after.Check == before.Check) != (tc.status == 200) {
				t.Fatal(after)
			}
			if tc.name == "title" && string(after.TitleValue) != `"通知を出すか"` {
				t.Fatal(after)
			}
			w := answerQuestion(t, h, before.Check)
			if w.Code != tc.status {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			got := holdState(t, ws, "C-1")
			if tc.status == 200 {
				if got.Answer == nil || *got.Answer != "はい" || got.AnswerOption == nil || *got.AnswerOption != "o1" {
					t.Fatal(got)
				}
			} else if got.Answer != nil || got.AnswerOption != nil || r.calls != 0 {
				t.Fatalf("%+v calls=%d", got, r.calls)
			}
			if holdState(t, other, "C-1").Answer != nil || holdState(t, ws, "C-2").Answer != nil {
				t.Fatal("answered a different hold")
			}
		})
	}
}

func TestQuestionsHandlerAwaitingHumanMatchesWorkspace(t *testing.T) {
	standard, cautious := twoTaskHoldsWorkspace(t), twoTaskHoldsWorkspace(t)
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	for _, ws := range []string{standard, cautious} {
		coretest.Exec(t, ws, "UPDATE hold SET supervisor_state='pending',stop_kind='verify_uncertain',raised_at=?", at)
	}
	writeAgentJSON(t, standard, `{"version":1,"autonomy":"standard"}`)
	writeAgentJSON(t, cautious, `{"version":1,"autonomy":"cautious"}`)
	h, _ := questionHandler(t, standard, core.FleetWorkspace{Name: "a", Path: cautious})
	qs := readQuestions(t, h)
	if len(qs) != 4 {
		t.Fatal(qs)
	}
	for i, name := range []string{"a", "a", "w", "w"} {
		if qs[i].Workspace != name || qs[i].HoldID != []string{"H-1", "H-2"}[i%2] || *qs[i].Awaiting != (name == "a") {
			t.Fatalf("position %d: %+v", i, qs[i])
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", questionOrigin+"/api/v1/needs-human", nil))
	var doc view.NeedsHumanResponse
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &doc) != nil || len(doc.Workspaces) != 2 {
		t.Fatalf("needs-human: %s", w.Body.String())
	}
	for _, ws := range doc.Workspaces {
		if (len(ws.NeedsHuman.Challenges) == 1) != (ws.Name == "a") {
			t.Fatalf("needs-human: %+v", ws)
		}
	}
}

func TestQuestionsHandlerEscalatedQuestionTitle(t *testing.T) {
	ws := twoTaskHoldsWorkspace(t)
	h, _ := questionHandler(t, ws)
	coretest.Exec(t, ws, "UPDATE hold SET question_title=?,stop_kind='verify_uncertain',supervisor_state='pending' WHERE id=1", "実機の結果を合格とするか")
	for _, escalated := range []bool{false, true} {
		if escalated {
			coretest.Exec(t, ws, "UPDATE hold SET supervisor_state='escalated' WHERE id=1")
		}
		found := false
		for _, q := range readQuestions(t, h) {
			if q.HoldID == "H-1" {
				found = true
				if *q.Awaiting != escalated || string(q.TitleValue) != `"実機の結果を合格とするか"` {
					t.Fatal(q)
				}
			}
		}
		if !found {
			t.Fatal("missing H-1")
		}
	}
}
