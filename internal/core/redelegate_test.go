package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const testPRURL = "https://github.com/o/r/pull/9"

// failedContract は、ブランチと作業ツリーを残して failed を返す契約の出力。
func failedContract() ContractLaunchOutput {
	return contractOut(ContractStateFailed, nil, func(st *ContractStatus) {
		st.Artifacts = []ContractArtifact{
			{Kind: "branch", Ref: "fix/task-1-first"},
			{Kind: "other", Ref: "/wt/task-1", Role: "worktree"},
		}
	})
}

// failedFlowRun は、1 回目の委譲が失敗して失敗の保留が開いた課題を作る。
func failedFlowRun(t *testing.T) (*contractFixture, Hold) {
	t.Helper()
	f := newContractFixture(t)
	f.client.startOut = failedContract()
	if _, err := f.start(t); err != nil {
		t.Fatalf("start: %v", err)
	}
	d := f.detail(t, f.cid)
	if len(d.Holds) != 1 {
		t.Fatalf("holds = %+v, want 1", d.Holds)
	}
	return f, d.Holds[0]
}

func (f *contractFixture) answerOption(t *testing.T, option, note string) {
	t.Helper()
	if _, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: f.cid, Option: option, Answer: note, ExpectedVersion: f.detail(t, f.cid).Version,
	}, f.relayedAttestation(t, f.cid)); err != nil {
		t.Fatalf("answer %s: %v", option, err)
	}
}

func TestFailureHold_OffersOptionsAndSaysWhereTheWorkIsLeft(t *testing.T) {
	t.Parallel()
	_, h := failedFlowRun(t)
	var ids []string
	for _, o := range h.Options {
		ids = append(ids, o.ID)
	}
	if want := []string{"redelegate", "replan", "takeover", "stop"}; !slices.Equal(ids, want) || h.OptionRequired {
		t.Errorf("options = %v required=%v, want %v and free text allowed", ids, h.OptionRequired, want)
	}
	for _, want := range []string{"fix/task-1-first", "/wt/task-1"} {
		if !strings.Contains(h.Question, want) {
			t.Errorf("question = %q, want it to name %q", h.Question, want)
		}
	}
}

func TestRedelegation_TaskFileCarriesPreviousRunAndAnswer(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, strings.Replace(contractConnectorsJSON, `"{challenge_id}"]`, `"{challenge_id}", "--task", "{task_file}"]`, 1))
	f.client.startOut = failedContract()
	if _, err := f.start(t); err != nil {
		t.Fatalf("start: %v", err)
	}
	f.answerOption(t, "redelegate", "静かな時間を待たず、1 回目の値を使う")
	// 2 回目は作業ツリーの用意より前で失敗し、ブランチを残さない。3 回目も 1 回目の作業を引き継ぐ。
	f.client.startOut = contractOut(ContractStateFailed, nil, func(st *ContractStatus) { st.RunID = "ext-2" })
	if _, err := f.start(t); err != nil {
		t.Fatalf("second start: %v", err)
	}
	f.answerOption(t, "redelegate", "もう一度")
	f.client.startOut = contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.RunID = "ext-3" })
	rep, err := f.start(t)
	if err != nil {
		t.Fatalf("third start: %v", err)
	}
	b, err := os.ReadFile(runDirPath(f.s.workspace, rep.RunID) + "/" + taskFileName)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## 前の実行と回答", "ext-2", "fix/task-1-first", "/wt/task-1", "静かな時間を待たず、1 回目の値を使う", "もう一度"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("task file does not contain %q:\n%s", want, b)
		}
	}
}

func TestFailureHold_TakenOverTaskIsNotDelegatedAgainAndCanBeMarkedDone(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	ctx := context.Background()
	if _, err := f.s.CompleteTakenOverTask(ctx, ChannelCLI, "T-1", testPRURL, nil); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("mark done before take over: err = %v, want ErrInvalidTransition", err)
	}
	f.answerOption(t, "takeover", "")
	d := f.detail(t, f.cid)
	if d.Status != StatusInProgress || len(d.Tasks) != 1 || !d.Tasks[0].TakenOver {
		t.Fatalf("status=%s tasks=%+v, want in_progress with a taken over task", d.Status, d.Tasks)
	}
	if _, err := f.start(t); !errors.Is(err, ErrValidation) {
		t.Errorf("start of a taken over task: err = %v, want ErrValidation", err)
	}
	if len(f.client.starts) != 1 {
		t.Errorf("starts = %d, want 1", len(f.client.starts))
	}
	if _, err := f.s.CompleteTakenOverTask(ctx, ChannelCLI, "T-1", "not-a-url", nil); !errors.Is(err, ErrValidation) {
		t.Errorf("bad url: err = %v, want ErrValidation", err)
	}
	task, err := f.s.CompleteTakenOverTask(ctx, ChannelCLI, "T-1", testPRURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 手の submit と同じく、タスクは検証中になる（検証が満たさなければ進行中へ戻る）。
	if task.Status != TaskStatusVerifying || task.TakenOver {
		t.Errorf("task = %+v, want verifying and not taken over", task)
	}
	// 課題の完了の検証は飛ばさず、検証中へ進む。検証が読む実行に PR が残る。
	if got := f.status(t, f.cid); got != StatusVerifying {
		t.Errorf("status = %s, want verifying", got)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM run_artifact WHERE kind = 'pr' AND ref = '`+testPRURL+`'`); n != 1 {
		t.Errorf("pr artifacts = %d, want 1", n)
	}
}

func TestFailureHold_StopCancelsTheTask(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	f.answerOption(t, "stop", "")
	if d := f.detail(t, f.cid); d.Tasks[0].Status != TaskStatusCancelled {
		t.Errorf("task status = %s, want cancelled", d.Tasks[0].Status)
	}
}

func TestFailureHold_ReplanOptionReturnsToPlanning(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	f.answerOption(t, "replan", "分け直す")
	if got := f.status(t, f.cid); got != StatusClassified {
		t.Errorf("status = %s, want classified", got)
	}
}

func TestFlowStartArgs_PinPreviousBranch(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	s.SetFlowExecutable("/bin/flywheel")
	c := &Connector{ID: "f", Form: ConnectorFormFlow}
	for _, tc := range []struct {
		branch string
		want   bool
	}{{"fix/task-1-first", true}, {"", false}} {
		args, err := s.contractCommandArgs(c, contractCmdStart, contractFill{ChallengeID: "C-1", TaskID: "T-1", Flow: "ticket", PreviousBranch: tc.branch})
		if err != nil {
			t.Fatal(err)
		}
		got := slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "previous_branch=") })
		if got != tc.want || (tc.want && !slices.Contains(args, "previous_branch="+tc.branch)) {
			t.Errorf("branch %q: args = %v", tc.branch, args)
		}
	}
}

// 統合先を使う課題では、--pr の PR が課題の統合ブランチへマージ済みのときだけ、そのタスクを済みにする（課題の状態は進めない。
// 検証は上げる依頼の後にいつもどおり走る）。マージ済みでない・宛先が違う PR は誤りで、何も変えない。
func TestMarkDone_IntegrationChallengeRequiresPRMergedIntoIntegrationBranch(t *testing.T) {
	t.Parallel()
	const integ = "feat/integration-1"
	for _, tc := range []struct {
		name    string
		url     string
		pr      *UpstreamPullRequest // nil なら上流に無い（404）
		noRef   bool
		wantErr error
	}{
		{name: "merged into the integration branch", url: testPRURL, pr: &UpstreamPullRequest{URL: testPRURL, State: "merged", Base: integ}},
		{name: "not merged yet", url: testPRURL, pr: &UpstreamPullRequest{URL: testPRURL, State: "open", Base: integ}, wantErr: ErrInvalidTransition},
		{name: "closed without merge", url: testPRURL, pr: &UpstreamPullRequest{URL: testPRURL, State: "closed", Base: integ}, wantErr: ErrInvalidTransition},
		{name: "merged into another branch", url: testPRURL, pr: &UpstreamPullRequest{URL: testPRURL, State: "merged", Base: "main"}, wantErr: ErrValidation},
		{name: "unreadable upstream", url: testPRURL, wantErr: ErrUpstreamFetchFailed},
		{name: "integration branch not recorded", url: testPRURL, pr: &UpstreamPullRequest{URL: testPRURL, State: "merged", Base: integ}, noRef: true, wantErr: ErrInvalidTransition},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, _ := failedFlowRun(t)
			f.answerOption(t, "takeover", "")
			ref := "'" + integ + "'"
			if tc.noRef {
				ref = "NULL"
			}
			if _, err := f.exec(`UPDATE challenge SET uses_integration = 1, integration_ref = ` + ref); err != nil {
				t.Fatal(err)
			}
			prs := newFakeBranchSource()
			if tc.pr != nil {
				repo, n, _ := parsePullRequestURL(tc.url)
				prs.pulls[repo+"#"+strconv.Itoa(n)] = *tc.pr
			} else {
				prs.pullErrs["o/r#9"] = errors.New("boom")
			}
			task, err := f.s.CompleteTakenOverTask(context.Background(), ChannelCLI, "T-1", tc.url, prs)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				d := f.detail(t, f.cid)
				if d.Tasks[0].Status != TaskStatusInProgress || !d.Tasks[0].TakenOver || d.Status != StatusInProgress {
					t.Errorf("task = %+v, challenge = %s: the state changed although the PR was refused", d.Tasks[0], d.Status)
				}
				if n := f.count(t, `SELECT COUNT(*) FROM run_artifact WHERE kind = 'pr'`); n != 0 {
					t.Errorf("pr artifacts = %d, want 0", n)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := f.status(t, f.cid); task.Status != TaskStatusDone || got != StatusInProgress {
				t.Errorf("task=%s challenge=%s, want done and in_progress", task.Status, got)
			}
		})
	}
}

// 統合先を使わない課題では、上流を読まずに済みにする（いまの扱いのまま）。
func TestMarkDone_NonIntegrationChallengeDoesNotReadUpstream(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	f.answerOption(t, "takeover", "")
	prs := newFakeBranchSource()
	if _, err := f.s.CompleteTakenOverTask(context.Background(), ChannelCLI, "T-1", testPRURL, prs); err != nil {
		t.Fatal(err)
	}
	if len(prs.callLog()) != 0 {
		t.Errorf("upstream calls = %v, want none", prs.callLog())
	}
}

// 「やめる」で全部のタスクが取りやめになった課題は、起動しないまま黙って止めず、保留の問いを持つ。
func TestFailureHold_StopOfTheOnlyTaskBlocksTheChallenge(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	f.answerOption(t, "stop", "")
	cid, _ := parseChallengeID(f.cid)
	var sel *launchSelection
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		sel, err = selectLaunchTasksOfChallenge(context.Background(), tx, f.s.workspace, f.conn, f.cid, cid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if sel.Blocked == "" || len(sel.Tasks) != 0 {
		t.Errorf("selection = %+v, want blocked without tasks", sel)
	}
}

// 済みのタスクがあり、残りを「やめる」で取りやめた課題も、黙って止めない。
func TestStalledByCancelledTask_DoneAndCancelled(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	f.answerOption(t, "stop", "")
	cid, _ := parseChallengeID(f.cid)
	var q string
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		q, err = stalledByCancelledTask(context.Background(), tx, cid, []Task{{ID: "T-1", Status: TaskStatusDone}, {ID: "T-2", Status: TaskStatusCancelled}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if q == "" {
		t.Error("want a question")
	}
}
