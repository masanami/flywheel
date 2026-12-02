package core

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
)

// このファイルは、form: flow の委譲先の「人がターミナルで答える関門」の保留と、オーナーの回答で関門を解く経路を、
// 実ストア・偽の ContractClient で検証する。

func terminalGateAction() *ContractRequestedAction {
	return &ContractRequestedAction{Kind: "approve", Decider: "human", ResolvableBy: "terminal",
		Text: "GATE-TEXT [gate design-deviation, unit main]", Options: []string{"follow-decision", "abort"}}
}

// ownerGateFixture は、flow の実行が人の関門で待ち、保留が立った状態を作る。
func ownerGateFixture(t *testing.T) *contractFixture {
	t.Helper()
	fixedActor(t, "alice")
	f := newFlowContractFixture(t, "")
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{waitingOut(terminalGateAction(), nil)}
	if reps := f.poll(t); len(reps) != 1 || !reps[0].Held {
		t.Fatalf("report = %+v, want held", reps)
	}
	return f
}

func (f *contractFixture) openHoldID(t *testing.T) string {
	t.Helper()
	return f.queryString(t, `SELECT 'H-' || MAX(id) FROM hold`).String
}

// 保留の問いは、解くコマンドを具体的に示し、回答でも解けることを案内する。
func TestOwnerGate_HoldQuestionShowsTheApproveCommand(t *testing.T) {
	t.Parallel()
	f := ownerGateFixture(t)
	q := f.lastQuestion(t)
	want := "flywheel flow approve --workspace " + shellQuote(f.s.workspace) + " --input <follow-decision|abort> [--note <添え書き>] ext-1"
	for _, s := range []string{"接続ツールの出力（text）: GATE-TEXT", want, "選択肢を選んで回答", "オーナーだけ"} {
		if !strings.Contains(q, s) {
			t.Errorf("question lacks %q:\n%s", s, q)
		}
	}
	if strings.Contains(q, "接続ツールの外のターミナル") || strings.Contains(q, "端末") {
		t.Errorf("question = %q", q)
	}
}

// 選択肢を選んだ回答は、次の周で契約のコマンド（flow approve --owner-hold）になる。入力と添え書きは引数に載せない。
func TestOwnerGate_AnswerWithAnOptionRunsTheOwnerHoldApprove(t *testing.T) {
	f := ownerGateFixture(t)
	hold := f.openHoldID(t)
	if _, _, err := answerWith(t, f.s, f.cid, "理由は X", "o1", false); err != nil {
		t.Fatal(err)
	}
	var got *OwnerGateAnswer
	var gotErr error
	// 契約のコマンドが動いている間は、ストアから回答を読める（cli の flow approve --owner-hold が読む）。
	f.client.onResume = func() { got, gotErr = f.s.LoadOwnerGateAnswer(context.Background(), hold, "ext-1") }
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	if len(f.client.resumes) != 1 {
		t.Fatalf("resumes = %v, want one", f.client.resumes)
	}
	cmd := f.client.resumes[0]
	if cmd[0] != flowTestExe || cmd[1] != "flow" || cmd[2] != "approve" || cmd[len(cmd)-1] != "ext-1" {
		t.Fatalf("command = %q", cmd)
	}
	if argAfter(t, cmd, "--owner-hold") != hold || argAfter(t, cmd, "--permission-mode") != "auto" || !strings.HasPrefix(argAfter(t, cmd, "--delegated-run"), "R-") {
		t.Fatalf("command = %q", cmd)
	}
	if slices.Contains(cmd, "--input") || slices.Contains(cmd, "--note") {
		t.Fatalf("command = %q, must not carry the answer", cmd)
	}
	if gotErr != nil {
		t.Fatalf("LoadOwnerGateAnswer during the command: %v", gotErr)
	}
	if got.HoldID != hold || got.Input != "follow-decision" || got.Note != "理由は X" || got.By != "alice" || got.RaisedAt.IsZero() {
		t.Fatalf("answer = %+v", got)
	}
	// 一度渡した回答は、もう読めず、次の周でも送らない。
	if _, err := f.s.LoadOwnerGateAnswer(context.Background(), hold, "ext-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want not found", err)
	}
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, nil, nil)}
	f.poll(t)
	if len(f.client.resumes) != 1 {
		t.Fatalf("resumes = %v, want one", f.client.resumes)
	}
}

// 画面のボタンの回答（添え書き無し）でも解ける。
func TestOwnerGate_ScreenAnswerAlsoResolves(t *testing.T) {
	f := ownerGateFixture(t)
	d := f.detail(t, f.cid)
	h := d.Holds[len(d.Holds)-1]
	if _, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: f.cid, ExpectedVersion: d.Version, Option: "o2",
		HoldID: h.HoldID, HoldCheck: holdCheckValue(h.Question, h.Options, h.OptionRequired)}, uiAttestationForTest(t, f.cid)); err != nil {
		t.Fatal(err)
	}
	var got *OwnerGateAnswer
	f.client.onResume = func() { got, _ = f.s.LoadOwnerGateAnswer(context.Background(), h.HoldID, "ext-1") }
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	if got == nil || got.Input != "abort" || got.Note != "" {
		t.Fatalf("answer = %+v", got)
	}
}

// 関門が解けなかった（同じ待ちが返った）ときは、その理由が分かる新しい保留を立てる。同じ回答は送り直さない。
func TestOwnerGate_StillWaitingRaisesANewHoldWithTheReason(t *testing.T) {
	f := ownerGateFixture(t)
	if _, _, err := answerWith(t, f.s, f.cid, "", "o1", false); err != nil {
		t.Fatal(err)
	}
	f.client.resumeOut = contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
		st.RequestedAction, st.Summary = terminalGateAction(), "REFUSED-REASON"
	})
	reps := f.poll(t)
	if len(reps) != 1 || !reps[0].Held || !strings.Contains(f.lastQuestion(t), "REFUSED-REASON") {
		t.Fatalf("report = %+v question = %q", reps, f.lastQuestion(t))
	}
	if n := f.count(t, `SELECT COUNT(*) FROM hold`); n != 2 {
		t.Fatalf("holds = %d, want 2", n)
	}
}

// 選択肢でない自由な文の回答は関門の入力にしない（状態を読み直すだけ）。選択肢の文そのままの回答は入力にする。
func TestOwnerGate_OnlyAChosenOptionResolves(t *testing.T) {
	for answer, want := range map[string]int{"ターミナルで解いた": 0, "follow-decision にはしない": 0, " abort ": 1} {
		t.Run(answer, func(t *testing.T) {
			f := ownerGateFixture(t)
			if _, _, err := answerWith(t, f.s, f.cid, answer, "", false); err != nil {
				t.Fatal(err)
			}
			f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
			f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, nil, nil)}
			f.poll(t)
			if len(f.client.resumes) != want {
				t.Fatalf("resumes = %v, want %d", f.client.resumes, want)
			}
		})
	}
}

// この保留に答えられるのはオーナーだけ: スーパーバイザーが有効で判断点を呼べる周でも、呼ばずにオーナーの保留にし、
// 次の周もスーパーバイザー待ちにしない。
func TestOwnerGate_SupervisorDoesNotTakeTheHold(t *testing.T) {
	t.Parallel()
	f := newFlowContractFixture(t, "")
	f.agent.Supervisor = true
	f.waitFor(t, *terminalGateAction())
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
	reps := f.pollSV(t, r)
	if len(reps) != 1 || !reps[0].Held {
		t.Fatalf("report = %+v, want held", reps)
	}
	f.pollSV(t, r)
	if len(r.svSeen) != 0 || len(f.client.resumes) != 0 {
		t.Errorf("SV calls = %d resumes = %v, want none", len(r.svSeen), f.client.resumes)
	}
	for _, col := range []string{"supervisor_state", "stop_kind", "answered_at"} {
		if got := f.queryString(t, `SELECT `+col+` FROM hold`); got.Valid {
			t.Errorf("%s = %q, want NULL", col, got.String)
		}
	}
}

// 経路がオーナーのものでない回答（invoker・supervisor）は、関門の回答として読まない。
func TestOwnerGate_NonOwnerAnswerIsRejected(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]string{
		"supervisor": `answered_by = 'supervisor', answered_channel = 'invoker', answered_verification = 'none'`,
		"invoker":    `answered_by = 'alice', answered_channel = 'invoker', answered_verification = 'none'`,
		"no channel": `answered_by = 'alice', answered_channel = NULL`,
	} {
		t.Run(name, func(t *testing.T) {
			f := ownerGateFixture(t)
			hold := f.openHoldID(t)
			if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
				if _, err := tx.Exec(`UPDATE hold SET answer = 'abort', answer_option = 'o2', answered_at = raised_at, ` + set); err != nil {
					return err
				}
				_, err := tx.Exec(`UPDATE challenge SET status = 'in_progress'`) // 回答の後の課題の状態
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.s.LoadOwnerGateAnswer(context.Background(), hold, "ext-1"); !errors.Is(err, ErrVerificationRejected) {
				t.Errorf("err = %v, want verification rejected", err)
			}
		})
	}
}

// 回答していない保留・別の実行・存在しない保留は読めない。
func TestOwnerGate_UnansweredOrUnrelatedHoldIsNotReadable(t *testing.T) {
	t.Parallel()
	f := ownerGateFixture(t)
	hold := f.openHoldID(t)
	for _, c := range [][2]string{{hold, "ext-1"}, {hold, "ext-other"}, {"H-999", "ext-1"}, {"nonsense", "ext-1"}} {
		if _, err := f.s.LoadOwnerGateAnswer(context.Background(), c[0], c[1]); !errors.Is(err, ErrNotFound) {
			t.Errorf("LoadOwnerGateAnswer(%q, %q) = %v, want not found", c[0], c[1], err)
		}
	}
}

// 回答した後でも、課題を止める保留が開いてタスクを進めてよくない間は、関門の回答を読ませない（契約のコマンドを直に呼んでも進まない）。
func TestOwnerGate_NotReadableWhileTheTaskMayNotProceed(t *testing.T) {
	f := ownerGateFixture(t)
	hold := f.openHoldID(t)
	if _, _, err := answerWith(t, f.s, f.cid, "", "o2", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.LoadOwnerGateAnswer(context.Background(), hold, "ext-1"); err != nil {
		t.Fatalf("before the other hold: %v", err)
	}
	if _, err := f.s.transition(context.Background(), ChannelCLI, f.cid, OpHold, func(ctx context.Context, tc *transitionCtx) error {
		return insertHoldStop(ctx, tc, "課題を止める問い", HoldOptionsInput{})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.LoadOwnerGateAnswer(context.Background(), hold, "ext-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want not found", err)
	}
}

// 報告内の提案は説明として保留へ届くが、実際に選べる入力は契約の options だけ。
func TestOwnerGate_ReportIsDisplayedWithoutCreatingOptions(t *testing.T) {
	f := newFlowContractFixture(t, "")
	ra := terminalGateAction()
	report := "対象外のテストを直すか確認してください。\n\n> 案A: 今回直す。\n> 案B: 別タスクにする。\n> 推奨: 案A。再発防止のため。"
	ra.Text = report + "\n\n操作の説明: follow-decision で指示を返す、abort で中止。"
	f.waitFor(t, *ra)
	if reps := f.poll(t); len(reps) != 1 || !reps[0].Held {
		t.Fatalf("report = %+v, want held", reps)
	}
	d := f.detail(t, f.cid)
	h := d.Holds[len(d.Holds)-1]
	if !strings.Contains(h.Question, report) || !strings.Contains(h.Question, "具体的な指示が要るときは、選ぶ操作と添え書きにする指示を対話で伝えて回答する") {
		t.Fatalf("question = %q", h.Question)
	}
	if len(h.Options) != 2 || h.Options[0].Label != "follow-decision" || h.Options[1].Label != "abort" {
		t.Fatalf("options = %+v", h.Options)
	}
	// AI の提案をそのまま答えても、勝手に関門の入力へ変換されない。
	if input, _, ok := ownerGateInput("案A", nil, h.Options, ra.Options); ok {
		t.Errorf("report proposal became gate input %q", input)
	}
}
