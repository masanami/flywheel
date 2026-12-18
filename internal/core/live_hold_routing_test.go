package core

// 保留（止まり）を誰に渡すかを決める各所が、サイクルの始めの宣言（渡された値）ではなく、保留を作る時点に読み直した宣言で決めること
// （docs/features/settings-apply-to-running-cycle.md §自走のモード）。どの試験も、渡す宣言と宣言のファイルのモードを食い違わせ、
// 入力を組み立てた後（本番では、長い実行の間）にファイルを書き換える。両方向（控えめ→標準・標準→控えめ）を見る。

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

type holdRoutingCase struct {
	name        string
	startCaut   bool   // サイクルの始めの値（渡す宣言）は控えめか
	file        string // 保留を作る時点の宣言のファイル
	wantPending bool
}

var holdRoutingCases = []holdRoutingCase{
	{"cautious to standard", true, `{"autonomy":"standard"}`, true},
	{"standard to cautious", false, `{"autonomy":"cautious"}`, false},
}

func (c holdRoutingCase) apply(d *AgentDeclaration) {
	d.Supervisor = !c.startCaut
	d.Autonomy = ""
	if c.startCaut {
		d.Autonomy = AutonomyCautious
	}
}

// wantHoldState は、いちばん新しい保留の止まり方が kind で、スーパーバイザー待ち（pending）かが want であることを確かめる。
func wantHoldState(t *testing.T, s *Store, kind string, wantPending bool) {
	t.Helper()
	got := lastHoldStopOf(t, s)
	want := kind + "/<null>"
	if wantPending {
		want = kind + "/pending"
	}
	if got != want {
		t.Errorf("stop_kind/supervisor_state = %s, want %s", got, want)
	}
}

// 判断点の連続失敗の上限の保留（J1。J2・J5・J10 も同じ関数）。
func TestHoldRoutingLive_JudgmentFailureLimit(t *testing.T) {
	t.Parallel()
	for _, c := range holdRoutingCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			decl := newAgentDeclForJ1Test(t, s, "pos")
			c.apply(decl)
			if _, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "t"}); err != nil {
				t.Fatal(err)
			}
			inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultErrored}}
			for i := 0; i < decl.FailureLimit; i++ {
				autoJ1Once(t, s, decl, inv)
			}
			writeAgentJSONAt(t, s.Workspace(), c.file)
			autoJ1Once(t, s, decl, inv)
			wantHoldState(t, s, "judgment_failed", c.wantPending)
		})
	}
}

// 委譲の差し戻しの上限の保留（holdForReworkLimit）。
func TestHoldRoutingLive_DelegationReworkLimit(t *testing.T) {
	t.Parallel()
	for _, c := range holdRoutingCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newJ5Fixture(t, "impl")
			f.delegateToVerifying(t, "C-1")
			f.agent.ReworkLimit = 2
			f.notMetRound(t, "C-1")
			f.runDelegation(t, "C-1")
			f.notMetRound(t, "C-1")
			c.apply(f.agent)
			dIn := f.delegateFixture.input(f.cycle(t, 300), nil)
			writeAgentJSONAt(t, f.s.Workspace(), c.file)
			res, err := f.s.RunDelegation(context.Background(), dIn)
			if err != nil || len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedReworkLimit {
				t.Fatalf("res = %+v, err = %v, want one rework_limit", res, err)
			}
			wantHoldState(t, f.s, "rework_limit", c.wantPending)
		})
	}
}

// 昇格前の検査の記録が待っても届かない課題の保留（holdPromotionGateStale）。
func TestHoldRoutingLive_PromotionGateStale(t *testing.T) {
	t.Parallel()
	for _, c := range holdRoutingCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newPromoFixture(t, true, promoPass(promoHeadA), promoHeadB)
			c.apply(f.agent)
			f.assertWaits(t)
			f.promoRead(t, promoPass(promoHeadA))
			in := f.j5.input(f.j5.cycle(t, 300), &f.id)
			writeAgentJSONAt(t, f.s.Workspace(), c.file)
			if _, err := f.s.VerifyAutoJ5(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			wantHoldState(t, f.s, "delegate_stopped", c.wantPending)
		})
	}
}

// 回収された契約の start を保留にする掃き出し（holdUnrecordedContractStops）。
func TestHoldRoutingLive_UnrecordedContractStops(t *testing.T) {
	t.Parallel()
	for _, c := range holdRoutingCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newContractFixture(t)
			sid, _ := newLowercaseUUIDv4()
			runID, err := f.s.beginContractRun(context.Background(), 1, nil, nil, sid, usdToMicros(5), true)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := updateRunEnd(context.Background(), tx, runID, updateRunEndInput{EndedAt: f.s.currentTime(), Result: RunResultInterrupted})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			c.apply(f.agent)
			writeAgentJSONAt(t, f.s.Workspace(), c.file)
			if n, err := f.s.holdUnrecordedContractStops(context.Background(), f.agent); err != nil || n != 1 {
				t.Fatalf("held = %d, err = %v, want 1", n, err)
			}
			if got := lastHoldStopOf(t, f.s); !strings.HasSuffix(got, "/pending") != !c.wantPending {
				t.Errorf("stop_kind/supervisor_state = %s, want pending = %v", got, c.wantPending)
			}
		})
	}
}

// 契約のレビュー待ちへの返しの上限の保留（contract_delegate_after.go の差し戻しの上限）。
func TestHoldRoutingLive_ContractReworkLimit(t *testing.T) {
	t.Parallel()
	for _, c := range holdRoutingCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newReviewFlowFixture(t)
			f.agent.ReworkLimit = 1
			f.toVerifying(t)
			if _, err := f.s.VerifyAutoJ5(context.Background(), f.j5.input(f.cycle(t, 300), &f.cid)); err != nil {
				t.Fatal(err)
			}
			c.apply(f.agent)
			in := ContractPollInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client, CycleID: f.cycle(t, 300), Reconcile: f.branches}
			writeAgentJSONAt(t, f.s.Workspace(), c.file)
			if _, err := f.s.PollContractRuns(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			wantHoldState(t, f.s, "rework_limit", c.wantPending)
		})
	}
}

// 契約の start の最中に run が回収されたときの保留（StartContractDelegation の結果の止まり）。start の呼び出しの間にモードを変える。
func TestHoldRoutingLive_ContractStartReclaimedDuringStart(t *testing.T) {
	t.Parallel()
	for _, c := range holdRoutingCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newContractFixture(t)
			c.apply(f.agent)
			rc := &reclaimingClient{fakeContractClient: f.client}
			rc.onStart = func() {
				err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
					var id int64
					if err := tx.QueryRow(`SELECT id FROM run WHERE ended_at IS NULL`).Scan(&id); err != nil {
						return err
					}
					_, err := updateRunEnd(context.Background(), tx, id, updateRunEndInput{EndedAt: f.s.currentTime(), Result: RunResultInterrupted})
					return err
				})
				if err != nil {
					t.Fatalf("reclaim: %v", err)
				}
				writeAgentJSONAt(t, f.s.Workspace(), c.file)
			}
			rep, err := f.s.StartContractDelegation(context.Background(), ContractStartInput{
				ChallengeID: f.cid, ConnectorID: "tool", AgentDecl: f.pinned(), ConnDecl: f.conn, Client: rc,
				CycleID: f.cycle(t, 300), MaxBudgetUSD: 5,
			})
			if err != nil || !rep.Held {
				t.Fatalf("report = %+v, err = %v, want held", rep, err)
			}
			if got := lastHoldStopOf(t, f.s); strings.HasSuffix(got, "/pending") != c.wantPending {
				t.Errorf("stop_kind/supervisor_state = %s, want pending = %v", got, c.wantPending)
			}
		})
	}
}

// 照合のやり直しの時点で報告が宣言の検査を通らなくなっていた課題の保留（retryReconciliation）。
func TestHoldRoutingLive_ReconcileRetryUnretriableReport(t *testing.T) {
	t.Parallel()
	for _, c := range holdRoutingCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newReconFixture(t, "impl")
			c.apply(f.agent)
			f.branches.err = errFakeGH
			if _, err := f.run(t, nil); err != nil {
				t.Fatal(err)
			}
			if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec(`UPDATE run SET output = '{"outcome":"broken"}' WHERE id = 2`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			in := f.input(f.cycle(t, 300), nil)
			writeAgentJSONAt(t, f.s.Workspace(), c.file)
			if _, err := f.s.RunDelegation(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			wantHoldState(t, f.s, "artifact_missing", c.wantPending)
		})
	}
}

// タスクの検証の出力の形式の失敗が上限に達した保留（holdTaskJ5FormatLimit）。判断点を呼んでいる間にモードを変える。
func TestHoldRoutingLive_TaskVerifyFormatLimit(t *testing.T) {
	t.Parallel()
	for _, c := range holdRoutingCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newTaskVerifyFixture(t)
			c.apply(f.agent)
			f.j5.j5.result = JudgmentLaunchOutput{Result: RunResultInvalidOutput}
			if _, err := f.verifyTasks(t, nil); err != nil {
				t.Fatal(err)
			}
			prev := f.j5.j5.onInvoke
			f.j5.j5.onInvoke = func(in JudgmentLaunchInput) {
				if prev != nil {
					prev(in)
				}
				writeAgentJSONAt(t, f.s.Workspace(), c.file)
			}
			if _, err := f.verifyTasks(t, nil); err != nil {
				t.Fatal(err)
			}
			wantHoldState(t, f.s, "judgment_failed", c.wantPending)
		})
	}
}
