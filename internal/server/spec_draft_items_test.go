package server

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 下書きの問いの保留へ、画面の口で問いごとの答え（items）を送る。docs/features/spec-draft-questions.md の「データと API」の表。

func allActivityCount(t *testing.T, ws string) int {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	all, err := st.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return len(all)
}

// 保留・問いごとの答え・作業ログの全行。断った送信の前後で同じであることの確かめに使う。
func holdStateDump(t *testing.T, ws string) string {
	t.Helper()
	return coretest.DumpTables(t, ws, "hold", "spec_draft", "plan_answer", "activity")
}

func itemsBody(check, option, items string) string {
	return `{"check":"` + check + `","option":"` + option + `","items":` + items + `}`
}

// 番号のとおりに答え、items に無い問いはおすすめ。全問の items・一部の items のどれも 1 回の送信で記録される。
func TestHoldAnswerItems_RecordsTheChosenAnswers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items string
		want  [2]string
	}{
		{"全問おすすめの items", `[{"question":1,"choice":2},{"question":2,"choice":1}]`, [2]string{"a2", "b1"}},
		{"全問を違う答えに", `[{"question":1,"choice":1},{"question":2,"choice":2}]`, [2]string{"a1", "b2"}},
		{"一部だけ違う答え", `[{"question":2,"choice":2}]`, [2]string{"a2", "b2"}},
		{"順不同", `[{"question":2,"choice":2},{"question":1,"choice":1}]`, [2]string{"a1", "b2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := specHoldWorkspace(t)
			port, _ := recordingServer(t, ws, CycleLaunch{Started: true})
			check, _ := readHold(t, port, "H-1")
			code, body := apiPost(t, port, holdAnswerPath, itemsBody(check, "answer", tc.items))
			if code != http.StatusOK {
				t.Fatalf("answer = %d %s", code, body)
			}
			got := specDraftOf(t, ws).Answers
			if len(got) != 2 || got[0].Answer != tc.want[0] || got[1].Answer != tc.want[1] || got[0].By != "owner" {
				t.Errorf("answers = %+v, want %v", got, tc.want)
			}
			if h := holdState(t, ws, "C-1"); h.Open() {
				t.Error("the hold is still open")
			}
		})
	}
}

// 違う答えを含めたときの知らせは、「すべておすすめで進める」の代わりに、どの問いを違う答えにしたかを出す。
func TestHoldAnswerItems_NoticeNamesTheChangedQuestions(t *testing.T) {
	ws := specHoldWorkspace(t)
	port, _ := recordingServer(t, ws, CycleLaunch{Started: true})
	check, _ := readHold(t, port, "H-1")
	code, body := apiPost(t, port, holdAnswerPath, itemsBody(check, "answer", `[{"question":1,"choice":1},{"question":2,"choice":1}]`))
	if code != http.StatusOK {
		t.Fatalf("answer = %d %s", code, body)
	}
	if !strings.Contains(body, "おすすめと違う答え（Q1）") || strings.Contains(body, "すべておすすめで進める") {
		t.Errorf("notice = %s", body)
	}
	if h := holdState(t, ws, "C-1"); h.Answer == nil || !strings.HasPrefix(*h.Answer, "問いに答えた（推奨と違う答え: Q1）") {
		t.Errorf("recorded answer = %v", h.Answer)
	}
}

// 表の断る本文はどれも、状態コードのとおりに断り、保留・答え・作業ログは変わらない。
func TestHoldAnswerItems_RejectionsChangeNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		option string
		items  string
		want   int
	}{
		{"空の items", "answer", `[]`, http.StatusBadRequest},
		{"無い問いの番号", "answer", `[{"question":3,"choice":1}]`, http.StatusBadRequest},
		{"0 の問いの番号", "answer", `[{"question":0,"choice":1}]`, http.StatusBadRequest},
		{"無い選択肢の番号", "answer", `[{"question":1,"choice":3}]`, http.StatusBadRequest},
		{"0 の選択肢の番号", "answer", `[{"question":1,"choice":0}]`, http.StatusBadRequest},
		{"同じ問いの重複", "answer", `[{"question":1,"choice":1},{"question":1,"choice":2}]`, http.StatusBadRequest},
		{"選択肢が無い", "answer", `[{"question":1}]`, http.StatusBadRequest},
		{"選択肢が null", "answer", `[{"question":1,"choice":null}]`, http.StatusBadRequest},
		{"文の答え", "answer", `[{"question":1,"text":"自由な答え"}]`, http.StatusBadRequest},
		{"文字の選択肢の番号", "answer", `[{"question":1,"choice":"1"}]`, http.StatusBadRequest},
		{"answer でない選択肢 skip", "skip", `[{"question":1,"choice":1}]`, http.StatusBadRequest},
		{"answer でない選択肢 proceed", "proceed", `[{"question":1,"choice":1}]`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := specHoldWorkspace(t)
			port, r := recordingServer(t, ws, CycleLaunch{Started: true})
			check, _ := readHold(t, port, "H-1")
			before := allActivityCount(t, ws)
			code, body := apiPost(t, port, holdAnswerPath, itemsBody(check, tc.option, tc.items))
			if code != tc.want {
				t.Fatalf("answer = %d %s, want %d", code, body, tc.want)
			}
			if !holdState(t, ws, "C-1").Open() || len(specDraftOf(t, ws).Answers) != 0 {
				t.Error("the hold or the answers changed")
			}
			if after := allActivityCount(t, ws); after != before {
				t.Errorf("activity log changed: %d -> %d", before, after)
			}
			if n := atomic.LoadInt32(&r.calls); n != 0 {
				t.Errorf("cycle starts = %d, want 0", n)
			}
		})
	}
}

// items の省略はおすすめで答える。items: null は形の誤りで 400。項目に知らないキーがあっても 400。
func TestHoldAnswerItems_OmittedAndUnknownKeys(t *testing.T) {
	ws := specHoldWorkspace(t)
	port, _ := recordingServer(t, ws, CycleLaunch{})
	check, _ := readHold(t, port, "H-1")
	code, _ := apiPost(t, port, holdAnswerPath, `{"check":"`+check+`","option":"answer","items":[{"question":1,"choice":1,"text":"x"}]}`)
	if code != http.StatusBadRequest {
		t.Errorf("unknown key in an item = %d", code)
	}
	if code, _ := apiPost(t, port, holdAnswerPath, itemsBody(check, "answer", "null")); code != http.StatusBadRequest {
		t.Errorf("items null = %d, want 400", code)
	}
	if code, body := postAnswer(t, port, holdAnswerPath, check, "answer"); code != http.StatusOK {
		t.Fatalf("omitted items = %d %s", code, body)
	}
}

// 下書きの問いの保留でない保留に items を付けると、400 で断り、何も記録しない。
func TestHoldAnswerItems_NotASpecDraftHold(t *testing.T) {
	ws := answerWorkspace(t)
	port, _ := recordingServer(t, ws, CycleLaunch{Started: true})
	check, _ := readHold(t, port, "H-1")
	before := allActivityCount(t, ws)
	dump := holdStateDump(t, ws)
	code, body := apiPost(t, port, holdAnswerPath, itemsBody(check, "a", `[{"question":1,"choice":1}]`))
	if code != http.StatusBadRequest {
		t.Fatalf("answer = %d %s", code, body)
	}
	if got := holdStateDump(t, ws); got != dump {
		t.Error("stored rows changed")
	}
	if !holdState(t, ws, "C-1").Open() || allActivityCount(t, ws) != before {
		t.Error("something was recorded")
	}
}

// 照合の値が合わない（問いの中身が変わった）ときは 409 で、何も記録しない。閉じた保留も 409。
func TestHoldAnswerItems_StaleCheckAndClosedHoldAre409(t *testing.T) {
	ws := specHoldWorkspace(t)
	port, _ := recordingServer(t, ws, CycleLaunch{Started: true})
	check, _ := readHold(t, port, "H-1")
	before := allActivityCount(t, ws)
	dump := holdStateDump(t, ws)
	if code, _ := apiPost(t, port, holdAnswerPath, itemsBody("stale", "answer", `[{"question":1,"choice":1}]`)); code != http.StatusConflict {
		t.Errorf("stale check = %d", code)
	}
	if got := holdStateDump(t, ws); got != dump {
		t.Error("stale check changed stored rows")
	}
	if !holdState(t, ws, "C-1").Open() || allActivityCount(t, ws) != before {
		t.Error("something was recorded")
	}
	if code, body := apiPost(t, port, holdAnswerPath, itemsBody(check, "answer", `[{"question":1,"choice":1}]`)); code != http.StatusOK {
		t.Fatalf("answer = %d %s", code, body)
	}
	closed := holdStateDump(t, ws)
	closedActivities := allActivityCount(t, ws)
	if code, _ := apiPost(t, port, holdAnswerPath, itemsBody(check, "answer", `[{"question":1,"choice":2}]`)); code != http.StatusConflict {
		t.Errorf("closed hold = %d, want 409", code)
	}
	if got := holdStateDump(t, ws); got != closed {
		t.Errorf("closed hold: stored rows changed:\nbefore:\n%s\nafter:\n%s", closed, got)
	}
	if n := allActivityCount(t, ws); n != closedActivities {
		t.Errorf("closed hold: activity log %d -> %d", closedActivities, n)
	}
	if got := specDraftOf(t, ws).Answers; len(got) != 2 || got[0].Answer != "a1" {
		t.Errorf("answers = %+v", got)
	}
}

// 選択肢を持たない保留に items を付けても、403 でなく 400 で断る。
func TestHoldAnswerItems_HoldWithoutOptionsIs400(t *testing.T) {
	ws := initWorkspace(t)
	if _, err := openStore(t, ws).CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "課題 1", DoneCriteria: "d"}); err != nil {
		t.Fatal(err)
	}
	coretest.InsertHoldWithOptions(t, ws, 1, "選択肢なし", "unclassified", "2026-11-22T00:00:02.000Z", "", "")
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_human")
	port, _ := recordingServer(t, ws, CycleLaunch{})
	check, _ := readHold(t, port, "H-1")
	if code, body := apiPost(t, port, holdAnswerPath, itemsBody(check, "a", `[{"question":1,"choice":1}]`)); code != http.StatusBadRequest {
		t.Fatalf("answer = %d %s, want 400", code, body)
	}
}
