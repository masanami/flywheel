package core

import (
	"context"
	"strings"
	"testing"
)

// このファイルは、接続ツールの run が予算の上限の関門で待つときの扱い（専用の問い・スーパーバイザーが上げて続ける・
// 回答の読み替え）を、実ストア・偽の ContractClient で確かめる。

func budgetWait(suggested float64) ContractLaunchOutput {
	return contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
		st.RequestedAction = &ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "budget", QuestionTitle: "予算の上限を引き上げるか", Options: []string{"raise", "abort"},
			Budget: &ContractBudgetStop{Step: "commit", SpentUSD: 2.56, LimitUSD: 2, SuggestedUSD: suggested, RunSpentUSD: 12.5, RunLimitUSD: 40, StepCapped: true}}
	})
}

func newBudgetGateFixture(t *testing.T, supervisor bool, suggested float64) *contractFixture {
	t.Helper()
	f := newContractFixture(t)
	f.agent.Supervisor = supervisor
	f.client.startOut = contractOut(ContractStateRunning, nil, nil)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{budgetWait(suggested)}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	return f
}

func (f *contractFixture) pollWithSupervisor(t *testing.T) {
	t.Helper()
	if _, err := f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client,
		CycleID: f.cycle(t, 300), Reconcile: f.branches, Judgment: &fakeJudgmentInvoker{}}); err != nil {
		t.Fatalf("PollContractRuns: %v", err)
	}
}

func (f *contractFixture) openQuestion(t *testing.T) string {
	t.Helper()
	d := f.detail(t, f.cid)
	for _, h := range d.Holds {
		if h.Open() {
			return h.Question
		}
	}
	t.Fatalf("no open hold: status=%s holds=%+v", d.Status, d.Holds)
	return ""
}

func (f *contractFixture) answerHold(t *testing.T, answer string) {
	t.Helper()
	fixedActor(t, "alice")
	prev, err := f.s.PrepareAnswerHold(context.Background(), f.cid, "", answer, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: f.cid, ExpectedVersion: prev.Version, Answer: answer},
		verifiedAttestationForTest(t, f.cid)); err != nil {
		t.Fatal(err)
	}
}

func lastResume(t *testing.T, f *contractFixture) string {
	t.Helper()
	if len(f.client.resumes) == 0 {
		t.Fatal("resume was not called")
	}
	return strings.Join(f.client.resumes[len(f.client.resumes)-1], " ")
}

const raiseActivities = `SELECT COUNT(*) FROM activity WHERE action = 'raise_step_budget'`

func TestContractBudgetGate_SupervisorRaisesWithinTheBudgetOnce(t *testing.T) {
	f := newBudgetGateFixture(t, true, 6)
	f.pollWithSupervisor(t)
	if got := lastResume(t, f); !strings.Contains(got, "raise\n6") {
		t.Fatalf("resume = %q, want the answer raise with 6", got)
	}
	if st := f.status(t, f.cid); st != StatusInProgress {
		t.Fatalf("status = %s, want in_progress without a hold", st)
	}
	if n := f.count(t, raiseActivities+` AND actor = 'supervisor'`); n != 1 {
		t.Fatalf("raise activities = %d, want 1", n)
	}
	// run の上限額（中止の判定の値）は、始めたときの 5 USD から、タスクの枠の残りまで広がる。
	if n := f.count(t, `SELECT max_budget_usd FROM contract_run`); n <= usdToMicros(5) {
		t.Fatalf("max_budget_usd = %d, want above the amount at the start", n)
	}
	// 上げる前の上限額を超えた費用でも、続けた run は中止しない。
	cost := 5.5
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &cost, nil)}
	f.pollWithSupervisor(t)
	if len(f.client.cancels) != 0 {
		t.Fatalf("cancels = %v, want none after the raise", f.client.cancels)
	}
	// 同じ実行の同じステップがまた止まったら、オーナーへ上げる。
	f.client.queue = []ContractLaunchOutput{budgetWait(12)}
	f.pollWithSupervisor(t)
	if len(f.client.resumes) != 1 {
		t.Fatalf("resumes = %d, want 1", len(f.client.resumes))
	}
	if q := f.openQuestion(t); !strings.Contains(q, "commit") {
		t.Fatalf("question = %q", q)
	}
}

// AC-9d1ec532
func TestContractBudgetGate_OwnerIsAskedWithTheAmounts(t *testing.T) {
	for name, c := range map[string]struct {
		supervisor bool
		suggested  float64
		overBudget bool
	}{
		"without the supervisor":    {false, 6, false},
		"over the challenge budget": {true, 1000, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBudgetGateFixture(t, c.supervisor, c.suggested)
			f.pollWithSupervisor(t)
			if len(f.client.resumes) != 0 || len(f.client.cancels) != 0 {
				t.Fatalf("resumes=%v cancels=%v, want none", f.client.resumes, f.client.cancels)
			}

			wantSourceTitle(t, f.s, "予算の上限を引き上げるか")
			q := f.openQuestion(t)
			for _, want := range []string{"commit", "使った額: 2.56 USD", "ステップの上限: 2 USD", budgetRaiseLabel(c.suggested), "やめる"} {
				if !strings.Contains(q, want) {
					t.Errorf("question lacks %q: %s", want, q)
				}
			}
			if got := strings.Contains(q, "flywheel budget"); got != c.overBudget {
				t.Errorf("mentions flywheel budget = %v, want %v: %s", got, c.overBudget, q)
			}
			options := f.queryString(t, `SELECT options FROM hold`)
			if !strings.Contains(options.String, budgetRaiseLabel(c.suggested)) || !strings.Contains(options.String, "やめる") {
				t.Errorf("options = %s", options.String)
			}
		})
	}
}

func TestContractBudgetGate_OwnerAnswerRaisesAndContinues(t *testing.T) {
	f := newBudgetGateFixture(t, false, 6)
	f.poll(t)
	f.answerHold(t, "上限を 7.5 USD に上げて続ける")
	f.client.queue = []ContractLaunchOutput{budgetWait(6)}
	f.poll(t)
	if got := lastResume(t, f); !strings.Contains(got, "raise\n7.5") {
		t.Fatalf("resume = %q", got)
	}
	if n := f.count(t, raiseActivities+` AND actor = 'alice'`); n != 1 {
		t.Fatalf("raise activities = %d, want 1", n)
	}
}

// 読めない回答・枠の残りを超える額・止まった上限以下の額は送らず、理由を添えて問い直す。
func TestContractBudgetGate_UnusableAnswerAsksAgainWithoutResume(t *testing.T) {
	for _, answer := range []string{"はい", "上限を 1000 USD に上げて続ける", "上限を 2 USD に上げて続ける"} {
		t.Run(answer, func(t *testing.T) {
			f := newBudgetGateFixture(t, false, 6)
			f.poll(t)
			f.answerHold(t, answer)
			f.client.queue = []ContractLaunchOutput{budgetWait(6)}
			f.poll(t)
			if len(f.client.resumes) != 0 {
				t.Fatalf("resumes = %v, want none", f.client.resumes)
			}
			if q := f.openQuestion(t); !strings.Contains(q, "直前の回答は接続ツールへ送っていない") {
				t.Fatalf("question = %q", q)
			}
			if n := f.count(t, raiseActivities); n != 0 {
				t.Fatalf("raise activities = %d, want 0", n)
			}
		})
	}
}

func TestContractBudgetGate_AbortEndsTheRunAndSaysSo(t *testing.T) {
	f := newBudgetGateFixture(t, false, 6)
	f.poll(t)
	f.answerHold(t, "やめる")
	f.client.resumeOut = contractOut(ContractStateFailed, nil, nil)
	f.poll(t)
	if got := lastResume(t, f); !strings.Contains(got, "abort") {
		t.Fatalf("resume = %q", got)
	}
	if q := f.openQuestion(t); !strings.Contains(q, "予算の上限の関門で「やめる」") {
		t.Fatalf("question = %q", q)
	}
}

// 選択肢を選んだ回答は選択肢の見出しと添え書きに分かれて渡るが、予算の上限の関門の読み替えは分ける前と同じ結果になる。
func TestContractBudgetGate_ChosenOptionAnswerKeepsTheReading(t *testing.T) {
	t.Run("raise option without a note raises", func(t *testing.T) {
		f := newBudgetGateFixture(t, false, 6)
		f.poll(t)
		f.answerChosenOption(t, "o1", "")
		f.client.queue = []ContractLaunchOutput{budgetWait(6)}
		f.poll(t)
		if got := lastResume(t, f); !strings.Contains(got, "raise\n6") {
			t.Fatalf("resume = %q, want raise with 6", got)
		}
	})
	t.Run("raise option with a note is unreadable as before and asks again without resume", func(t *testing.T) {
		f := newBudgetGateFixture(t, false, 6)
		f.poll(t)
		f.answerChosenOption(t, "o1", "様子を見て")
		f.client.queue = []ContractLaunchOutput{budgetWait(6)}
		f.poll(t)
		if len(f.client.resumes) != 0 {
			t.Fatalf("resumes = %v, want none", f.client.resumes)
		}
	})
	t.Run("abort option ends the run", func(t *testing.T) {
		f := newBudgetGateFixture(t, false, 6)
		f.poll(t)
		f.answerChosenOption(t, "o2", "")
		f.client.resumeOut = contractOut(ContractStateFailed, nil, nil)
		f.poll(t)
		if got := lastResume(t, f); !strings.Contains(got, "abort") {
			t.Fatalf("resume = %q, want abort", got)
		}
	})
}
