package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 自走のモード（agent.json の autonomy）。宣言の読み込み・supervisor からの読み替え・モードごとの振る舞いの区別。

func loadDeclFromJSON(t *testing.T, content string) (*AgentDeclaration, error) {
	t.Helper()
	return LoadAgentDeclaration(writeAgentJSON(t, content))
}

// AC-fdcea3b0・AC-d51ff61d・読み替え: autonomy が優先し、無ければ supervisor、どちらも無ければ標準。
func TestAutonomyDeclaration_ModeDerivation(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, json string
		mode       AutonomyMode
		uses       bool
		isDefault  bool
	}{
		{"どちらも無い", `{}`, AutonomyStandard, true, true},
		{"supervisor が偽", `{"supervisor": false}`, AutonomyCautious, false, false},
		{"supervisor が真", `{"supervisor": true}`, AutonomyStandard, true, false},
		{"autonomy が標準で supervisor が偽（autonomy が優先）", `{"autonomy": "standard", "supervisor": false}`, AutonomyStandard, true, false},
		{"autonomy が控えめで supervisor が真", `{"autonomy": "cautious", "supervisor": true}`, AutonomyCautious, false, false},
		{"autonomy が控えめ", `{"autonomy": "cautious"}`, AutonomyCautious, false, false},
		{"autonomy が任せる", `{"autonomy": "delegated"}`, AutonomyDelegated, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d, err := loadDeclFromJSON(t, c.json)
			if err != nil {
				t.Fatal(err)
			}
			if d.Mode() != c.mode || d.UsesSupervisor() != c.uses || d.AutonomyIsDefault() != c.isDefault {
				t.Errorf("mode = %s uses = %v default = %v, want %s %v %v", d.Mode(), d.UsesSupervisor(), d.AutonomyIsDefault(), c.mode, c.uses, c.isDefault)
			}
		})
	}
	var none *AgentDeclaration
	if !none.UsesSupervisor() || none.Mode() != AutonomyStandard {
		t.Error("宣言が無い（nil）ときは標準")
	}
}

// AC-7ba0c9da: autonomy が "bold"・1・null のとき、読み込みは config_invalid で、文に 3 つの値が並ぶ。
func TestAutonomyDeclaration_InvalidValueIsConfigInvalid(t *testing.T) {
	t.Parallel()
	for _, v := range []string{`"bold"`, `1`, `null`, `"Cautious"`, `true`, `""`} {
		_, err := loadDeclFromJSON(t, `{"autonomy": `+v+`}`)
		if !errors.Is(err, ErrConfigInvalid) || !strings.Contains(err.Error(), "autonomy: must be one of cautious, standard, delegated") {
			t.Errorf("autonomy %s: err = %v, want config_invalid with the accepted values", v, err)
		}
	}
}

// AC-af3f6460: autonomy が正しくても、supervisor が真偽値でなければ誤り。
func TestAutonomyDeclaration_SupervisorStillMustBeABoolean(t *testing.T) {
	t.Parallel()
	_, err := loadDeclFromJSON(t, `{"autonomy": "cautious", "supervisor": "yes"}`)
	if !errors.Is(err, ErrConfigInvalid) || !strings.Contains(err.Error(), "supervisor: must be a boolean") {
		t.Errorf("err = %v, want supervisor: must be a boolean", err)
	}
}

// AC-80de0c63: autonomy も supervisor も無い宣言を読み込んでも agent.json のバイト列は変わらない。
func TestAutonomyDeclaration_LoadDoesNotRewriteTheFile(t *testing.T) {
	t.Parallel()
	const src = "{\n  \"version\": 1,\n  \"auto_cycle\": true\n}\n"
	base := writeAgentJSON(t, src)
	if _, err := LoadAgentDeclaration(base); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(agentFilePath(base))
	if err != nil || string(b) != src {
		t.Errorf("agent.json = %q (err %v), want unchanged", b, err)
	}
}

var allAutonomyModes = []AutonomyMode{AutonomyCautious, AutonomyStandard, AutonomyDelegated}

func declWithMode(f *j5Fixture, m AutonomyMode) *AgentDeclaration {
	d := *f.agent
	d.Autonomy = m
	return &d
}

func overviewIDs(t *testing.T, s *Store, d *AgentDeclaration) (needsHuman, checking map[string]bool) {
	t.Helper()
	ov, err := s.GetOverviewFor(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	needsHuman, checking = map[string]bool{}, map[string]bool{}
	for _, c := range ov.NeedsHumanChallenges {
		needsHuman[c.ID] = true
	}
	for _, c := range ov.SupervisorCheckingChallenges {
		checking[c.ID] = true
	}
	return
}

// AC-cc86cce7・AC-86e6dd6b・AC-6981d833・AC-59305154・AC-9c6450ad の土台: 止まり方つきの保留は、控えめだけスーパーバイザー待ちにならず
// （人の一覧に出る）、標準・任せるはスーパーバイザー待ち（確認中に出て、人の一覧に出ない）になる。
func TestAutonomyMode_StopHoldIsPendingOnlyOutsideCautious(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		for _, kind := range []StopKind{StopKindVerifyUncertain, StopKindReworkLimit, StopKindUpstreamUnreadable} {
			t.Run(string(m)+"/"+string(kind), func(t *testing.T) {
				t.Parallel()
				f := newJ5Fixture(t, "impl")
				d := declWithMode(f, m)
				id, err := holdViaEntrance(t, f.s, StatusVerifying, HoldKindHuman, stopHoldOptions(kind, d))
				if err != nil {
					t.Fatal(err)
				}
				_, state := holdColumns(t, f.s, id)
				needs, checking := overviewIDs(t, f.s, d)
				if m == AutonomyCautious {
					if state.Valid || !needs[id] || checking[id] {
						t.Errorf("控えめ: state = %v needs_human = %v checking = %v, want NULL, true, false", state, needs[id], checking[id])
					}
					return
				}
				if state.String != string(SupervisorStatePending) || needs[id] || !checking[id] {
					t.Errorf("%s: state = %v needs_human = %v checking = %v, want pending, false, true", m, state, needs[id], checking[id])
				}
			})
		}
	}
}

// AC-fcdc01e1・AC-30031d1c・AC-b9e7e3dc: 標準で作ったスーパーバイザー待ちの保留は、控えめへ変えた後は人の一覧に出て、行は pending のまま、標準へ戻すとまた確認中。
func TestAutonomyMode_SwitchingReadsPendingHoldsWithoutRewritingThem(t *testing.T) {
	t.Parallel()
	f := newJ5Fixture(t, "impl")
	std, cau := declWithMode(f, AutonomyStandard), declWithMode(f, AutonomyCautious)
	id, err := holdViaEntrance(t, f.s, StatusVerifying, HoldKindHuman, stopHoldOptions(StopKindVerifyUncertain, std))
	if err != nil {
		t.Fatal(err)
	}
	if needs, checking := overviewIDs(t, f.s, std); needs[id] || !checking[id] {
		t.Fatalf("標準: needs_human = %v checking = %v", needs[id], checking[id])
	}
	if needs, checking := overviewIDs(t, f.s, cau); !needs[id] || checking[id] {
		t.Errorf("控えめへ変えた後: needs_human = %v checking = %v, want true, false", needs[id], checking[id])
	}
	if _, state := holdColumns(t, f.s, id); state.String != string(SupervisorStatePending) {
		t.Errorf("supervisor_state = %q, want pending", state.String)
	}
	if needs, checking := overviewIDs(t, f.s, std); needs[id] || !checking[id] {
		t.Errorf("標準へ戻した後: needs_human = %v checking = %v, want false, true", needs[id], checking[id])
	}
}

// AC-980bd17d: agent.json を控えめから標準へ書き換えた後に新しく始めたサイクルでは、止まり方つきの保留がスーパーバイザー待ちになる。
// サイクルを 2 回、宣言を読み直しながら実際に回し、スーパーバイザーの段が skipped から動く側へ変わることと、
// 2 回目のサイクルの前後で作った保留の state が NULL から pending へ変わることを見る。
func TestAutonomyMode_RewritingTheFileTakesEffectInTheNextCycle(t *testing.T) {
	t.Parallel()
	f := newJ5Fixture(t, "brief")
	// 動いているサイクルは、止まりを誰に渡すかを、ストアのワークスペースの宣言を読み直して決める。
	base := f.s.Workspace()
	var calls []JudgmentPoint
	runCycle := func(content string) (skipped bool, holdID string) {
		t.Helper()
		in := f.cycleInput(cycleS2Invoker("met", &calls))
		// 入力を組み立てる補助が宣言のファイルへモードを置くので、その後に、この試験が確かめる宣言を置く。
		writeAgentJSONAt(t, base, content)
		d, err := LoadAgentDeclaration(base)
		if err != nil {
			t.Fatal(err)
		}
		agent := *f.agent
		agent.Autonomy, agent.Supervisor = d.Autonomy, d.Supervisor
		in.AgentDecl = &agent
		in.OnBegin = func(string) {
			id, err := holdViaEntrance(t, f.s, StatusVerifying, HoldKindHuman, stopHoldOptions(StopKindVerifyUncertain, d))
			if err != nil {
				t.Fatal(err)
			}
			holdID = id
		}
		res, err := f.s.RunCycle(context.Background(), in)
		if err != nil {
			t.Fatalf("RunCycle: %v", err)
		}
		for _, p := range res.Phases {
			if p.Phase == CyclePhaseSupervise {
				return p.Skipped, holdID
			}
		}
		t.Fatal("スーパーバイザーの段が結果に無い")
		return
	}
	skipped1, id1 := runCycle(`{"autonomy": "cautious"}`)
	skipped2, id2 := runCycle(`{"autonomy": "standard"}`)
	if !skipped1 || skipped2 {
		t.Errorf("スーパーバイザーの段の skipped = %v（控えめ）→ %v（標準へ書き換えた後）, want true → false", skipped1, skipped2)
	}
	if _, s1 := holdColumns(t, f.s, id1); s1.Valid {
		t.Errorf("控えめのサイクルで作った保留 state = %v, want NULL", s1)
	}
	if _, s2 := holdColumns(t, f.s, id2); !s2.Valid {
		t.Errorf("標準へ書き換えた後のサイクルで作った保留 state = %v, want スーパーバイザー待ち（NULL でない。段が動いた後なので pending 以外の処理済みの値もありうる）", s2)
	}
}

// AC-81ff2ec1・AC-fd145c60・AC-464ce3b6: サイクルのスーパーバイザーの段は、控えめでは skipped、標準・任せるでは待ちの保留を判断点へ渡す。
func TestAutonomyMode_SuperviseStage(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			f := newSVFixture(t)
			f.pendingHold(t, StopKindFactsUnmet)
			f.agent.Autonomy = m
			f.inv.result = svResult(nil)
			res := f.stage(t)
			if m == AutonomyCautious {
				if !res.Skipped || len(f.inputs) != 0 {
					t.Errorf("skipped = %v calls = %d, want true, 0", res.Skipped, len(f.inputs))
				}
				return
			}
			if res.Skipped || len(f.inputs) != 1 || res.SuperviseProcessed != 1 {
				t.Errorf("skipped = %v calls = %d processed = %d, want false, 1, 1", res.Skipped, len(f.inputs), res.SuperviseProcessed)
			}
		})
	}
}

// AC-2b22c395・AC-df2e9920: release の経路（canRouteToSupervisor）は、控えめでは SV へ渡さず、標準・任せるでは判断の呼び出しがあれば渡す。
func TestAutonomyMode_CanRouteToSupervisor(t *testing.T) {
	t.Parallel()
	j := &countingJudgmentInvoker{}
	for _, m := range allAutonomyModes {
		d := &AgentDeclaration{Supervisor: true, Autonomy: m}
		if got, want := canRouteToSupervisor(j, d), m != AutonomyCautious; got != want {
			t.Errorf("%s: canRouteToSupervisor = %v, want %v", m, got, want)
		}
		if canRouteToSupervisor(nil, d) {
			t.Errorf("%s: 判断の呼び出しが無いのに渡す", m)
		}
	}
}

// AC-76c45070・AC-fdb8c3f3・AC-990bd2b1: 委譲先からの問い（子の問い）は、控えめでは判断点 SV を呼ばず保留になり、標準・任せるでは SV に渡される。
func TestAutonomyMode_ChildQuestionRouting(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			f := childReportFixture(t)
			f.agent.Autonomy = m
			id := f.newInProgress(t, "t", "P1", planSpec(nil))
			f.deleg.result = minorQuestionsOut()
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
			f.runWithSV(t, r, id)
			if m == AutonomyCautious {
				if len(r.svSeen) != 0 || f.holdCount(t) != 1 {
					t.Errorf("SV calls = %d holds = %d, want 0 and 1", len(r.svSeen), f.holdCount(t))
				}
				return
			}
			if len(r.svSeen) != 1 {
				t.Errorf("SV calls = %d, want 1", len(r.svSeen))
			}
		})
	}
}

// AC-12e8b76b・AC-49d47c8b: 下書きの問いは、控えめでは SV を通さず、標準・任せるでは SV に渡される。
func TestAutonomyMode_SpecDraftQuestionRouting(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			f := newSPQFixture(t)
			f.agent.Autonomy = m
			f.poll(t)
			if m == AutonomyCautious {
				f.requireCalls(t, 0)
				f.requireNoSuperviseTrace(t)
				f.requireQuestionHold(t, 2)
				return
			}
			f.requireCalls(t, 1)
		})
	}
}

// AC-2b22c395・AC-758c2a32・AC-df2e9920: release の経路の委譲先からの問いは、控えめではオーナーの保留へ写り（SV を呼ばない）、標準・任せるでは SV に渡される。
func TestAutonomyMode_ReleasePathChildQuestion(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			f := continueFixture(t, continueWaitAction())
			f.agent.Autonomy = m
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("respond|.flywheel/flow/runs/ext-1/events.jsonl"))}}
			f.pollSV(t, r)
			if m == AutonomyCautious {
				if len(r.svSeen) != 0 || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
					t.Errorf("SV calls = %d holds = %d, want 0 and 1", len(r.svSeen), f.count(t, `SELECT COUNT(*) FROM hold`))
				}
				if got := f.hold(t, "stop_kind"); got != "child_question" {
					t.Errorf("stop_kind = %q, want child_question", got)
				}
				if f.queryString(t, `SELECT supervisor_state FROM hold`).Valid {
					t.Error("supervisor_state is set, want NULL")
				}
				return
			}
			if len(r.svSeen) != 1 {
				t.Errorf("SV calls = %d, want 1", len(r.svSeen))
			}
		})
	}
}

// AC-9c6450ad: 上流を読めない保留は、控えめではスーパーバイザー待ちにならず、標準・任せるではなる。
func TestAutonomyMode_UpstreamUnreadableHold(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			f := newIgLandFixture(t)
			f.agent.Autonomy = m
			f.landed(t)
			f.checks.err = errors.New("boom")
			f.succeed(t)
			f.succeed(t)
			f.succeed(t)
			want := "upstream_unreadable/pending"
			if m == AutonomyCautious {
				want = "upstream_unreadable/NULL"
			}
			if got := f.text(t, `SELECT stop_kind || '/' || COALESCE(supervisor_state, 'NULL') FROM hold`); got != want {
				t.Errorf("hold = %q, want %q", got, want)
			}
		})
	}
}

// AC-59305154: やり直しの上限の保留は、控えめではスーパーバイザー待ちにならず、標準・任せるではなる。
func TestAutonomyMode_ReworkLimitHold(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			f := newTaskVerifyFixture(t)
			f.j5.agent.ReworkLimit = 1
			f.j5.agent.Autonomy = m
			f.setVerdict("not_met")
			if _, err := f.verifyTasks(t, nil); err != nil {
				t.Fatal(err)
			}
			want := "rework_limit/pending"
			if m == AutonomyCautious {
				want = "rework_limit/NULL"
			}
			if got := f.text(t, `SELECT stop_kind || '/' || COALESCE(supervisor_state, 'NULL') FROM hold WHERE challenge_id = 1`); got != want {
				t.Errorf("hold = %q, want %q", got, want)
			}
		})
	}
}

// AC-57ed39a2: 控えめでも、サイクルの完了の検証が「満たした」とした課題は、人の承認なしで完了になる。
func TestAutonomyMode_CautiousStillCompletesWithoutApproval(t *testing.T) {
	t.Parallel()
	f := newAutoCompletionFixture(t)
	f.agent.Autonomy = AutonomyCautious
	if _, err := f.s.VerifyAutoJ5(context.Background(), f.autoInput(t)); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, f.cid); got != StatusDone {
		t.Fatalf("status = %s, want done", got)
	}
}

// AC-a786003b・AC-d41e0b95・AC-0d690a11・AC-20600e42・AC-419da60d: main マージ以外の不可逆操作と予算の増額は、どのモードでも本人確認の無い承認では成立しない。
// 承認の要求は最新の版を渡し、拒否の理由が版の食い違い（ErrConflict）でなく本人確認の拒否（ErrVerificationRejected）であることまで確かめる。
func TestAutonomyMode_IrreversibleOperationsAndBudgetNeedAHuman(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		for _, kind := range []OperationKind{OperationKindDelete, OperationKindExternalSend, OperationKindOther} {
			t.Run(string(m)+"/"+string(kind), func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				s := newStoreForTest(t)
				fixedActor(t, "alice")
				// モードは宣言（agent.json）で効かせる。承認・予算の口が core の中で宣言を読んでも、同じモードが見える。
				if err := os.MkdirAll(filepath.Dir(agentFilePath(s.Workspace())), 0o755); err != nil {
					t.Fatal(err)
				}
				writeAgentJSONAt(t, s.Workspace(), `{"autonomy": "`+string(m)+`"}`)
				decl, err := LoadAgentDeclaration(s.Workspace())
				if err != nil || decl.Mode() != m {
					t.Fatalf("宣言のモード = %v (err %v), want %s", decl, err, m)
				}
				c := createAndAdvance(t, s, StatusAwaitingHuman)
				op, err := s.CreateOperation(ctx, ChannelCLI, OperationInput{ChallengeID: c.ID, Kind: string(kind), Summary: "x"})
				if err != nil {
					t.Fatal(err)
				}
				cur, err := s.GetChallenge(ctx, c.ID)
				if err != nil {
					t.Fatal(err)
				}
				req := OperationApprovalRequest{OperationID: op.ID, ExpectedVersion: op.Version, ExpectedChallengeVersion: cur.Version, Decision: ApprovalDecisionApproved}
				// 本人確認なし（none）の組は作れず、空の承認も通らない。
				if _, err := Verify(ChannelCLI, &fakeVerifier{method: VerificationNone, actor: "sv"}, "s", op.ID); !errors.Is(err, ErrVerificationRejected) {
					t.Fatalf("Verify(none) err = %v, want ErrVerificationRejected", err)
				}
				if _, _, err := s.ExecuteOperationApproval(ctx, req, Attestation{}); !errors.Is(err, ErrVerificationRejected) {
					t.Fatalf("ExecuteOperationApproval err = %v, want ErrVerificationRejected", err)
				}
				got, err := s.GetOperation(ctx, op.ID, nil)
				if err != nil || got.Operation.State != "pending" {
					t.Errorf("operation = %+v (err %v), want still pending", got, err)
				}
				ov, err := s.GetOverviewFor(ctx, decl)
				if err != nil {
					t.Fatal(err)
				}
				var challengeListed, opListed bool
				for _, x := range ov.NeedsHumanChallenges {
					challengeListed = challengeListed || x.ID == c.ID
				}
				for _, x := range ov.NeedsHumanOperations {
					opListed = opListed || x.ID == op.ID
				}
				if !challengeListed || !opListed {
					t.Errorf("承認待ちの課題が人の一覧に出ない: 課題 = %v 操作 = %v", challengeListed, opListed)
				}
			})
		}
		t.Run(string(m)+"/budget", func(t *testing.T) {
			t.Parallel()
			f := newDelegateFixture(t)
			f.agent.Autonomy = m
			id := f.newInProgress(t, "two", "P2", twoTaskSpec(3, 2, 4, 5))
			before := f.budgetOf(t, id)
			req := f.limitRequest(t, id, 99)
			if _, err := Verify(ChannelCLI, &fakeVerifier{method: VerificationNone, actor: "sv"}, "s", id); !errors.Is(err, ErrVerificationRejected) {
				t.Fatalf("Verify(none) err = %v, want ErrVerificationRejected", err)
			}
			if _, err := f.s.ExecuteBudget(context.Background(), req, Attestation{}); !errors.Is(err, ErrVerificationRejected) {
				t.Fatalf("ExecuteBudget err = %v, want ErrVerificationRejected", err)
			}
			if after := f.budgetOf(t, id); after.LimitUSD != before.LimitUSD {
				t.Errorf("limit = %v, want unchanged %v", after.LimitUSD, before.LimitUSD)
			}
		})
	}
}

// AC-97ec26c9: 任せるでも、計画の承認待ちの課題は人の一覧に出る（S1 は SV に承認の手を足さない）。
func TestAutonomyMode_PlanApprovalWaitingIsNeedsHumanInEveryMode(t *testing.T) {
	t.Parallel()
	for _, m := range allAutonomyModes {
		s := newStoreForTest(t)
		c := createAndAdvance(t, s, StatusAwaitingPlanApproval)
		if needs, checking := overviewIDs(t, s, &AgentDeclaration{Supervisor: true, Autonomy: m}); !needs[c.ID] || checking[c.ID] {
			t.Errorf("%s: needs_human = %v checking = %v, want true, false", m, needs[c.ID], checking[c.ID])
		}
	}
}

type settingsAct struct {
	Action        string
	Before, After map[string]any
}

func settingsActs(t *testing.T, s *Store) ([]settingsAct, error) {
	t.Helper()
	all, err := s.ListActivities(context.Background(), nil)
	if err != nil {
		return nil, err
	}
	var out []settingsAct
	for _, a := range all {
		if a.Entity != "settings" {
			continue
		}
		e := settingsAct{Action: a.Action}
		if err := json.Unmarshal(a.Before, &e.Before); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(a.After, &e.After); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out, nil
}

func autonomyUpdate(t *testing.T, s *Store, m AutonomyMode) *SettingsUpdateResult {
	t.Helper()
	res, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{Autonomy: &m}, settingsAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// AC-6935dcfe・AC-81e21691・AC-dcaecdec・AC-30feed20: autonomy だけを差し替え、ほかのキーの値・順・書式は保ち、作業ログに前後の値と会話の識別・要旨を残す。
func TestUpdateSettings_AutonomyReplacesOnlyAutonomy(t *testing.T) {
	t.Parallel()
	const src = "{\n  \"version\": 1,\n  \"autonomy\": \"standard\",\n    \"cycle_budget_usd\": 100,\n  \"auto_cycle\": true\n}\n"
	s := settingsStore(t, src)
	res := autonomyUpdate(t, s, AutonomyCautious)
	want := strings.Replace(src, `"standard"`, `"cautious"`, 1)
	if got := agentFileText(t, s); got != want {
		t.Errorf("agent.json = %q, want %q", got, want)
	}
	if len(res.Changed) != 1 || res.Changed[0] != "autonomy" {
		t.Errorf("changed = %v", res.Changed)
	}
	acts, err := settingsActs(t, s)
	if err != nil || len(acts) != 1 || acts[0].Action != ActivityActionSettingsEdit {
		t.Fatalf("activities = %+v (err %v)", acts, err)
	}
	if acts[0].Before["autonomy"] != "standard" || acts[0].After["autonomy"] != "cautious" {
		t.Errorf("before = %v after = %v", acts[0].Before, acts[0].After)
	}
	if acts[0].After["relay_quote"] != "quote" || acts[0].After["relay_session"] != "sess" {
		t.Errorf("after = %v, want the relayed session and quote", acts[0].After)
	}
}

// AC-672afc24・AC-b08207d2: autonomy が無いときは欄を足す。任せるも書ける。
func TestUpdateSettings_AutonomyIsAddedWhenAbsent(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	autonomyUpdate(t, s, AutonomyCautious)
	if got := agentFileText(t, s); !strings.Contains(got, `"autonomy": "cautious"`) || strings.Contains(got, "supervisor") {
		t.Errorf("agent.json = %q, want autonomy added and no supervisor", got)
	}
	autonomyUpdate2 := func(m AutonomyMode) {
		if _, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{Autonomy: &m}, settingsAtt(t)); err != nil {
			t.Fatal(err)
		}
	}
	autonomyUpdate2(AutonomyDelegated)
	if got := agentFileText(t, s); !strings.Contains(got, `"autonomy": "delegated"`) {
		t.Errorf("agent.json = %q, want delegated", got)
	}
}

// AC-ad010bb4・AC-df178be9・AC-8a167575・AC-936c9c08: supervisor が書いてあれば同じ書き換えでモードと食い違わない値へ揃え、作業ログの前後にも入れる。
func TestUpdateSettings_AutonomyAlignsSupervisorWhenWritten(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, "{\n  \"supervisor\": true,\n  \"auto_cycle\": true\n}\n")
	res := autonomyUpdate(t, s, AutonomyCautious)
	if got := agentFileText(t, s); got != "{\n  \"supervisor\": false,\n  \"auto_cycle\": true,\n  \"autonomy\": \"cautious\"\n}\n" {
		t.Errorf("agent.json = %q", got)
	}
	if !slices.Contains(res.Changed, "supervisor") || !slices.Contains(res.Changed, "autonomy") {
		t.Errorf("changed = %v", res.Changed)
	}
	acts, _ := settingsActs(t, s)
	if len(acts) != 1 || acts[0].Before["supervisor"] != true || acts[0].After["supervisor"] != false ||
		acts[0].Before["autonomy"] != "standard" { // 読み替えた値が前の値
		t.Fatalf("activities = %+v", acts)
	}
	// 任せるへ変えると supervisor は true へ戻る。
	autonomyUpdate(t, s, AutonomyDelegated)
	if got := agentFileText(t, s); !strings.Contains(got, `"supervisor": true`) || !strings.Contains(got, `"autonomy": "delegated"`) {
		t.Errorf("agent.json = %q", got)
	}
}

// AC-d0216d4e: 明示した同じ値なら changed は空で、ファイルも作業ログも変わらない。autonomy が無く読み替えと同じ値なら欄を足す。
func TestUpdateSettings_AutonomySameValueIsNoOpButMaterializesInferredMode(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, "{\n  \"autonomy\": \"cautious\"\n}\n")
	before := agentFileText(t, s)
	res := autonomyUpdate(t, s, AutonomyCautious)
	acts, _ := settingsActs(t, s)
	if len(res.Changed) != 0 || agentFileText(t, s) != before || len(acts) != 0 {
		t.Errorf("changed = %v acts = %d, want none", res.Changed, len(acts))
	}
	s2 := settingsStore(t, "{\n  \"auto_cycle\": true\n}\n")
	res = autonomyUpdate(t, s2, AutonomyStandard) // 既定の標準と同じ値
	if len(res.Changed) != 1 || !strings.Contains(agentFileText(t, s2), `"autonomy": "standard"`) {
		t.Errorf("changed = %v agent.json = %q", res.Changed, agentFileText(t, s2))
	}
}

// AC-066d9829: 受け付けない値は validation で、ファイルも作業ログも変えない。
func TestUpdateSettings_AutonomyRejectsInvalidValue(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, settingsAgentSrc)
	bad := AutonomyMode("bold")
	_, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{Autonomy: &bad}, settingsAtt(t))
	acts, _ := settingsActs(t, s)
	if !errors.Is(err, ErrValidation) || agentFileText(t, s) != settingsAgentSrc || len(acts) != 0 {
		t.Errorf("err = %v acts = %d", err, len(acts))
	}
}
