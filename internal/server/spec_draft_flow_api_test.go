package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// フローが書き出す形の spec_questions（facts の値。JSON の配列の文字列）から、下書きづくりの終わりの処理（状態の確認 PollContractRuns が
// 読んだ facts の読み取り・検査・保留づくり）と API の応答（GET /api/v1/questions）までを、同じ実ストアで通す
// （docs/features/spec-draft-questions.md の完了条件 6）。保留・見出し・説明・読む文・使わなかった理由は、手で入れず製品のコードが作った値を確かめる。
// 手で置くのは、終わりの処理が読む前提（下書きづくりを始めた直後の記録。coretest.InsertRunningSpecDraft）と、契約・元のクローンの偽だけ。
// 1 件目はフローの試験が書き出した値（internal/core/spec_draft_owner_text_test.go の flowFactsQuestions と同じ形）、
// 2 件目は読む文の選択肢の数が全文と合わない問い（読む文だけが使われない）。
const flowFactsQuestions = `[` +
	`{"options":[{"label":"A"},{"label":"B"}],"owner_text":{"now":"いまは待ちの処理だけ止められる","options":[{"decision_change":"いまは待ちだけ止める決まりを、実行中も止める決まりに変える","effect":"実行中の処理もすぐ止まる","name":"実行中も止める"},{"decision_change":null,"effect":"待ちの処理だけ止まる","name":"待ちだけ止める"}],"recommended_reason":"すぐ止めたいという要望のため","why":"取り消しの効く範囲が決まっていない"},"question":"どうするか","reason":"理由","recommended":1,"title":"取り消しの効く範囲"},` +
	`{"options":[{"label":"C"},{"label":"D"}],"owner_text":{"now":"いまは全部残す","options":[{"decision_change":null,"effect":"全部残る","name":"全部残す"}],"recommended_reason":"後で調べられるため","why":"記録の残し方が決まっていない"},"question":"記録はどう残すか","reason":"全文の理由","recommended":2,"title":"記録の残し方"}` +
	`]`

const flowConnectorsJSON = `{
  "version": 1,
  "connectors": [{"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [{"id": "impl", "flow": "ticket"}]}],
  "repos": [{"name": "flow-wt", "remote": "o/wt", "default_branch": "main", "connector": "tool", "slots": {"provider": "worktree", "base": "w1", "count": 1}}]
}`

// flowStatusClient は状態の確認が、フローの出力の形の facts を返す契約の偽。
type flowStatusClient struct{ facts string }

func (c flowStatusClient) Status(context.Context, core.ContractLaunchInput) (core.ContractLaunchOutput, error) {
	return core.ContractLaunchOutput{Result: core.RunResultSucceeded, RawOutput: []byte(`{}`), Status: &core.ContractStatus{
		ContractVersion: 1, RunID: "ext-1", State: core.ContractStateSucceeded, Summary: "done", Facts: map[string]string{"spec_questions": c.facts}}}, nil
}
func (flowStatusClient) Start(context.Context, core.ContractLaunchInput) (core.ContractLaunchOutput, error) {
	return core.ContractLaunchOutput{}, errors.New("unexpected start")
}
func (flowStatusClient) Resume(context.Context, core.ContractLaunchInput) (core.ContractLaunchOutput, error) {
	return core.ContractLaunchOutput{}, errors.New("unexpected resume")
}
func (flowStatusClient) Cancel(context.Context, core.ContractLaunchInput) (core.ContractLaunchOutput, error) {
	return core.ContractLaunchOutput{}, errors.New("unexpected cancel")
}
func (flowStatusClient) CheckFlow(context.Context, core.ContractLaunchInput) (core.FlowCheckOutput, error) {
	return core.FlowCheckOutput{}, errors.New("unexpected check")
}

// cleanGit は元のクローンに変わっているパスが無い、元のクローンの偽。
type cleanGit struct{}

func (cleanGit) Inspect(context.Context, core.SlotTree) (core.SlotTreeState, error) {
	return core.SlotTreeState{}, errors.New("unexpected inspect")
}
func (cleanGit) EnsureWorktree(context.Context, core.WorktreeRequest) (bool, error) {
	return false, errors.New("unexpected ensure")
}
func (cleanGit) SwitchTree(context.Context, core.SlotTree, core.SlotSwitch) error {
	return errors.New("unexpected switch")
}
func (cleanGit) ChangedPaths(context.Context, core.SlotTree) ([]string, error) { return nil, nil }

// finishSpecDraftWithFlowFacts は、分類済の課題 1 件に下書きづくりを始めた直後の記録を置き、フローの facts を返す契約の偽で
// 状態の確認を 1 回回して、終わりの処理（問いの保留づくり）を製品のコードで通す。
func finishSpecDraftWithFlowFacts(t *testing.T, facts string) string {
	t.Helper()
	ws := initWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "connectors.json"), []byte(flowConnectorsJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ch, err := st.CreateChallenge(ctx, core.ChannelCLI, core.CreateInput{Title: "t", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClassifyChallenge(ctx, core.ChannelCLI, ch.ID, core.ClassifyInput{Priority: "P1"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	coretest.InsertRunningSpecDraft(t, ws, 1, "tool", "flow-wt", "ext-1", "# 下書き\n\n## 受入基準\n- [ ] 下書きの基準\n")

	st, err = core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	st.SetFlowExecutable("/flywheel-test-never-run") // 契約の偽が受けるので、実際には起動しない
	agent, err := core.LoadAgentDeclaration(ws)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := core.LoadConnectorsDeclaration(ws)
	if err != nil {
		t.Fatal(err)
	}
	cycle, err := st.BeginCycle(ctx, core.BeginCycleInput{Trigger: "run", BudgetUSD: 100})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PollContractRuns(ctx, core.ContractPollInput{AgentDecl: agent, ConnDecl: conn, Client: flowStatusClient{facts: facts}, Git: cleanGit{}, CycleID: cycle.ID}); err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestQuestionsAPI_FlowShapedSpecQuestionsReachTheResponse(t *testing.T) {
	t.Parallel()
	ws := finishSpecDraftWithFlowFacts(t, flowFactsQuestions)

	ln, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(ln, []core.FleetWorkspace{{Name: "w", Path: ws}})
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve() }()
	t.Cleanup(func() {
		_ = srv.Shutdown()
		if err := <-errc; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	port := ln.Addr().(*net.TCPAddr).Port
	req, err := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(port)+"/api/v1/questions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = fmt.Sprintf("127.0.0.1:%d", port)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, raw)
	}
	var body struct {
		Questions []map[string]any `json:"questions"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Questions) != 1 {
		t.Fatalf("questions = %d: %s", len(body.Questions), raw)
	}
	q := body.Questions[0]

	const wantTitle = "取り消しの効く範囲（ほか1問）"
	if q["question_title"] != wantTitle {
		t.Errorf("question_title = %v, want %q", q["question_title"], wantTitle)
	}
	if n, _ := q["spec_draft_questions"].(float64); n != 2 {
		t.Errorf("spec_draft_questions = %v, want 2", q["spec_draft_questions"])
	}
	ex, _ := q["explanation"].(map[string]any)
	if ex == nil {
		t.Fatalf("explanation missing: %v", q)
	}
	if ex["title"] != wantTitle || ex["happened"] != "仕様の下書きに、あなたに決めてほしい点が 2 件残りました。" {
		t.Errorf("explanation = %v", ex)
	}
	var labels []string
	for _, o := range ex["options"].([]any) {
		om := o.(map[string]any)
		labels = append(labels, om["label"].(string))
		if e, _ := om["effect"].(string); e == "" {
			t.Errorf("effect of %v is empty", om["id"])
		}
	}
	if !reflect.DeepEqual(labels, []string{"推奨のまま進める", "いまの下書きで計画へ進む", "仕様の文書なしで計画する"}) {
		t.Errorf("explanation option labels = %v", labels)
	}

	sq, _ := q["spec_questions"].([]any)
	if len(sq) != 2 {
		t.Fatalf("spec_questions = %v", q["spec_questions"])
	}
	first, second := sq[0].(map[string]any), sq[1].(map[string]any)

	// 1 件目: 全文・題名・読む文（decision_change を含む）。使わなかった理由は null。
	if first["question"] != "どうするか" || first["reason"] != "理由" || first["title"] != "取り消しの効く範囲" || first["recommended"] != float64(1) {
		t.Errorf("first = %v", first)
	}
	if v, ok := first["owner_text_unused_reason"]; !ok || v != nil {
		t.Errorf("first owner_text_unused_reason = %v (present %v), want null", v, ok)
	}
	ot, _ := first["owner_text"].(map[string]any)
	if ot == nil || ot["why"] != "取り消しの効く範囲が決まっていない" || ot["now"] != "いまは待ちの処理だけ止められる" || ot["recommended_reason"] != "すぐ止めたいという要望のため" {
		t.Fatalf("first owner_text = %v", first["owner_text"])
	}
	oo := ot["options"].([]any)
	o0, o1 := oo[0].(map[string]any), oo[1].(map[string]any)
	if o0["name"] != "実行中も止める" || o0["effect"] != "実行中の処理もすぐ止まる" || o0["decision_change"] != "いまは待ちだけ止める決まりを、実行中も止める決まりに変える" {
		t.Errorf("owner_text option 0 = %v", o0)
	}
	if o1["name"] != "待ちだけ止める" || o1["effect"] != "待ちの処理だけ止まる" || o1["decision_change"] != nil {
		t.Errorf("owner_text option 1 = %v", o1)
	}

	// 2 件目: 読む文が合わないので owner_text だけ null。使わなかった理由と全文は返る。
	if v, ok := second["owner_text"]; !ok || v != nil {
		t.Errorf("second owner_text = %v (present %v), want null", v, ok)
	}
	if r, _ := second["owner_text_unused_reason"].(string); r == "" {
		t.Errorf("second owner_text_unused_reason = %v, want a reason", second["owner_text_unused_reason"])
	}
	if second["question"] != "記録はどう残すか" || second["reason"] != "全文の理由" || second["title"] != "記録の残し方" || second["recommended"] != float64(2) {
		t.Errorf("second = %v", second)
	}
	opts, _ := second["options"].([]any)
	if len(opts) != 2 || opts[0].(map[string]any)["label"] != "C" || opts[1].(map[string]any)["label"] != "D" {
		t.Errorf("second options = %v", second["options"])
	}
}
