package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// --- classify ---

func TestRunClassify_SetsPriorityAndReturnsChallengeJSON(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)

	doc := runJSON(t, ws, "classify", id, "--priority", "P1")
	c := doc["challenge"].(map[string]any)
	if c["priority"] != "P1" {
		t.Errorf("priority = %v, want P1", c["priority"])
	}
	if c["status"] != "classified" || c["status_label"] != "分類済" {
		t.Errorf("status/status_label = %v/%v, want classified/分類済", c["status"], c["status_label"])
	}
	if c["version"] != float64(2) {
		t.Errorf("version = %v, want 2", c["version"])
	}
}

func TestRunClassify_InvalidPriorityIsValidationFailed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	requireErrorCode(t, []string{"classify", id, "--priority", "bogus", "--workspace", ws}, 1, CodeValidationFailed)
}

// classify --priority は P0〜P4 を受け、P5 は拒む。
func TestRunClassify_AcceptsP3AndP4_RejectsP5(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	requireErrorCode(t, []string{"classify", id, "--priority", "P5", "--workspace", ws}, 1, CodeValidationFailed)
	for _, p := range []string{"P3", "P4"} {
		c := runJSON(t, ws, "create", "--title", "t-"+p)["challenge"].(map[string]any)["id"].(string)
		doc := runJSON(t, ws, "classify", c, "--priority", p)
		if got := doc["challenge"].(map[string]any)["priority"]; got != p {
			t.Errorf("priority = %v, want %s", got, p)
		}
	}
}

// --- plan ---

func TestRunPlan_FileFlagReadsFileAsBody(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	runJSON(t, ws, "classify", id, "--priority", "P0")

	planPath := filepath.Join(t.TempDir(), "plan.txt")
	if err := os.WriteFile(planPath, []byte("do the thing"), 0o644); err != nil {
		t.Fatalf("write plan file: %v", err)
	}

	doc := runJSON(t, ws, "plan", id, "--file", planPath)
	c := doc["challenge"].(map[string]any)
	if c["status"] != "awaiting_plan_approval" {
		t.Errorf("status = %v, want awaiting_plan_approval", c["status"])
	}
	plan := doc["plan"].(map[string]any)
	if plan["version"] != float64(1) || plan["body"] != "do the thing" {
		t.Errorf("plan = %+v, want version=1 body=%q", plan, "do the thing")
	}
}

func TestRunPlan_StdinReadsStdinAsBody(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	runJSON(t, ws, "classify", id, "--priority", "P0")

	var stdout, stderr bytes.Buffer
	code := runWithLookPath([]string{"plan", id, "--stdin", "--workspace", ws, "--json"}, strings.NewReader("via stdin"), &stdout, &stderr, defaultCommands(), lookPathFor(t))
	if code != 0 {
		t.Fatalf("exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, stdout.String())
	}
	plan := doc["plan"].(map[string]any)
	if plan["body"] != "via stdin" {
		t.Errorf("plan.body = %v, want %q", plan["body"], "via stdin")
	}
}

func TestRunPlan_MissingFileIsUsageErrorAndUnreadableFileIsInternalError(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	runJSON(t, ws, "classify", id, "--priority", "P0")

	requireErrorCode(t, []string{"plan", id, "--file", filepath.Join(t.TempDir(), "missing.txt"), "--workspace", ws}, 2, CodeUsageError)
	// 存在はするが読めない（ディレクトリを指定）場合は引数の誤りではなく
	// 入出力の失敗＝internal_error（終了コードは同じ 2）。
	requireErrorCode(t, []string{"plan", id, "--file", t.TempDir(), "--workspace", ws}, 2, CodeInternalError)
}

// AC-35: 計画の承認待ちの課題に plan を再度行うと、計画の版が1増え、以前の版も show で読める。
func TestRunPlan_RerunBumpsPlanVersionAndShowHasBothVersions(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	runJSON(t, ws, "classify", id, "--priority", "P0")

	var stdout1, stderr1 bytes.Buffer
	if code := runWithLookPath([]string{"plan", id, "--stdin", "--workspace", ws, "--json"}, strings.NewReader("v1"), &stdout1, &stderr1, defaultCommands(), lookPathFor(t)); code != 0 {
		t.Fatalf("plan 1 exit=%d (stderr=%s)", code, stderr1.String())
	}
	var stdout2, stderr2 bytes.Buffer
	if code := runWithLookPath([]string{"plan", id, "--stdin", "--workspace", ws, "--json"}, strings.NewReader("v2"), &stdout2, &stderr2, defaultCommands(), lookPathFor(t)); code != 0 {
		t.Fatalf("plan 2 exit=%d (stderr=%s)", code, stderr2.String())
	}
	var doc2 map[string]any
	if err := json.Unmarshal(stdout2.Bytes(), &doc2); err != nil {
		t.Fatalf("stdout is not valid JSON: %v", err)
	}
	if doc2["plan"].(map[string]any)["version"] != float64(2) {
		t.Errorf("2nd plan version = %v, want 2", doc2["plan"].(map[string]any)["version"])
	}

	show := runJSON(t, ws, "show", id)
	plans, ok := show["plans"].([]any)
	if !ok || len(plans) != 2 {
		t.Fatalf("show.plans = %#v, want 2 entries", show["plans"])
	}
	if plans[0].(map[string]any)["body"] != "v1" || plans[1].(map[string]any)["body"] != "v2" {
		t.Errorf("plans = %+v, want bodies v1, v2 in order", plans)
	}
}

// --- submit ---

func TestRunSubmit_AdvancesToVerifying(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "in_progress")

	doc := runJSON(t, ws, "submit", id)
	c := doc["challenge"].(map[string]any)
	if c["status"] != "verifying" {
		t.Errorf("status = %v, want verifying", c["status"])
	}
}

// --- verify ---

func TestRunVerify_MetAdvancesToAwaitingCompletionApproval(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "verifying")

	doc := runJSON(t, ws, "verify", id, "--result", "met")
	c := doc["challenge"].(map[string]any)
	if c["status"] != "awaiting_completion_approval" {
		t.Errorf("status = %v, want awaiting_completion_approval", c["status"])
	}
}

func TestRunVerify_UncertainWithQuestionAdvancesToAwaitingHuman(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "verifying")

	doc := runJSON(t, ws, "verify", id, "--result", "uncertain", "--question", "why?")
	c := doc["challenge"].(map[string]any)
	if c["status"] != "awaiting_human" {
		t.Errorf("status = %v, want awaiting_human", c["status"])
	}

	show := runJSON(t, ws, "show", id)
	holds := show["holds"].([]any)
	if len(holds) != 1 {
		t.Fatalf("holds = %+v, want 1 entry", holds)
	}
	h := holds[0].(map[string]any)
	if h["question"] != "why?" || h["from_status"] != "verifying" {
		t.Errorf("hold = %+v, want question=why? from_status=verifying", h)
	}
}

func TestRunVerify_InvalidResultIsValidationFailed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "verifying")

	requireErrorCode(t, []string{"verify", id, "--result", "bogus", "--workspace", ws}, 1, CodeValidationFailed)
}

// AC-30: `verify --result met`（または `not_met`）に `--question` を添えると usage_error（終了コード2）。
func TestRunVerify_MetOrNotMetWithQuestionIsUsageError(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "verifying")

	for _, result := range []string{"met", "not_met"} {
		requireErrorCode(t, []string{"verify", id, "--result", result, "--question", "q", "--workspace", ws}, 2, CodeUsageError)
	}
}

// AC-32: 問いの文が空の `verify --result uncertain` は validation_failed（終了コード1）。
func TestRunVerify_UncertainWithoutQuestionIsValidationFailed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "verifying")

	requireErrorCode(t, []string{"verify", id, "--result", "uncertain", "--workspace", ws}, 1, CodeValidationFailed)
	requireErrorCode(t, []string{"verify", id, "--result", "uncertain", "--question", "   ", "--workspace", ws}, 1, CodeValidationFailed)
}

// --- hold ---

func TestRunHold_AdvancesToAwaitingHumanAndRecordsQuestion(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)

	doc := runJSON(t, ws, "hold", id, "--question", "why?")
	c := doc["challenge"].(map[string]any)
	if c["status"] != "awaiting_human" {
		t.Errorf("status = %v, want awaiting_human", c["status"])
	}

	show := runJSON(t, ws, "show", id)
	holds := show["holds"].([]any)
	if len(holds) != 1 || holds[0].(map[string]any)["from_status"] != "unclassified" {
		t.Errorf("holds = %+v, want 1 entry with from_status=unclassified", holds)
	}
}

// AC-31: 問いの文が空の `hold` は validation_failed（終了コード1）。
func TestRunHold_EmptyQuestionIsValidationFailed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)

	requireErrorCode(t, []string{"hold", id, "--workspace", ws}, 1, CodeValidationFailed)
	requireErrorCode(t, []string{"hold", id, "--question", "   ", "--workspace", ws}, 1, CodeValidationFailed)
}

// --- テキスト出力 ---

func TestRunTransitionCommands_TextOutputIsChallengeID(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)

	if got := runText(t, ws, "classify", id, "--priority", "P0"); got != id+"\n" {
		t.Errorf("classify text = %q, want %q", got, id+"\n")
	}

	planPath := filepath.Join(t.TempDir(), "plan.txt")
	if err := os.WriteFile(planPath, []byte("x"), 0o644); err != nil {
		t.Fatalf("write plan file: %v", err)
	}
	if got := runText(t, ws, "plan", id, "--file", planPath); got != id+"\n" {
		t.Errorf("plan text = %q, want %q", got, id+"\n")
	}
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "in_progress")
	if got := runText(t, ws, "submit", id); got != id+"\n" {
		t.Errorf("submit text = %q, want %q", got, id+"\n")
	}
	if got := runText(t, ws, "verify", id, "--result", "met"); got != id+"\n" {
		t.Errorf("verify text = %q, want %q", got, id+"\n")
	}
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "in_progress")
	if got := runText(t, ws, "hold", id, "--question", "why?"); got != id+"\n" {
		t.Errorf("hold text = %q, want %q", got, id+"\n")
	}
}

// --- 5コマンド × 8状態: 遷移表に無い組は invalid_transition（done は terminal_state） ---

// transitionCommandCase は状態機械コマンド 1 つの、not-defined ケースでの実行方法。
// args は *testing.T を受け取り（plan が t.TempDir() に内容のあるファイルを
// 用意するため）、id を対象にしたコマンド引数を返す。
type transitionCommandCase struct {
	name string
	args func(t *testing.T, id string) []string
}

var transitionCommandCases = []transitionCommandCase{
	{"classify", func(_ *testing.T, id string) []string { return []string{"classify", id, "--priority", "P0"} }},
	{"plan", func(t *testing.T, id string) []string {
		path := filepath.Join(t.TempDir(), "plan.txt")
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("write plan file: %v", err)
		}
		return []string{"plan", id, "--file", path}
	}},
	{"submit", func(_ *testing.T, id string) []string { return []string{"submit", id} }},
	{"verify", func(_ *testing.T, id string) []string { return []string{"verify", id, "--result", "met"} }},
	{"hold", func(_ *testing.T, id string) []string { return []string{"hold", id, "--question", "why?"} }},
	// complete-direct（T17。#452）: 対応待ち以外の状態では invalid_transition／terminal_state（対応待ちは遷移表にある組）。
	{"completeDirect", func(_ *testing.T, id string) []string {
		return []string{"complete-direct", id, "--artifact", "https://example.com/1"}
	}},
	// approve・reject・answer（#12）: 対象外の状態では、core.Prepare*（①
	// 読み取り）が端末を開く前に invalid_transition／terminal_state を返す
	// ため、この in-process の枠組み（stdin は空のまま）でも検証できる。
	{"approve", func(_ *testing.T, id string) []string { return []string{"approve", id} }},
	{"reject", func(_ *testing.T, id string) []string { return []string{"reject", id, "--reason", "r"} }},
	// pass（T23。提案の見送り）: 計画の承認待ち以外の課題は core.PreparePass が端末を開く前に断る。
	{"pass", func(_ *testing.T, id string) []string { return []string{"pass", id} }},
	{"answer", func(_ *testing.T, id string) []string { return []string{"answer", id, "--answer", "a"} }},
	// answer --choice（T19。計画の承認待ちの問いへの答え）: 計画の承認待ち以外の課題は invalid_transition／terminal_state。
	{"answerPlan", func(_ *testing.T, id string) []string { return []string{"answer", id, "--choice", "Q1=1"} }},
	// withdraw（M4.5 S4）: 完了・取り下げの課題は core.PrepareWithdraw（①）が端末を開く前に terminal_state を返す。
	{"withdraw", func(_ *testing.T, id string) []string { return []string{"withdraw", id, "--reason", "r"} }},
	// approve --hold-release（T14。#13）: 計画の承認待ちの課題への --hold-release は
	// core.PrepareApproval が端末を開く前に usage_error を返す（runApproveChallenge）ため、
	// この枠組みでも検証できる。ただし、この枠組みは invalid_transition／
	// terminal_state だけを期待するため、計画の承認待ち（usage_error＝終了コード2）は
	// wantExit/wantCode の決定ロジック側で特別扱いする
	// （TestTransitionCommands_UndefinedStatusCombinationsAreRejected を参照）。
	{"approveHoldRelease", func(_ *testing.T, id string) []string { return []string{"approve", id, "--hold-release"} }},
}

// operationByCommand は各コマンドが遷移表で引く操作トークン。可否の期待値は
// この対応だけを持ち、遷移元の集合・終端状態・状態の一覧はすべて core の
// Table／Lookup／IsTerminal／StatusVocabulary から導出する（design-reviewer
// 指摘: CLI 側のテストに遷移表の影を持たない。verify はテストで
// --result met を使うため OpVerifyMet）。
var operationByCommand = map[string]core.Operation{
	"classify":           core.OpClassify,
	"plan":               core.OpPlan,
	"submit":             core.OpSubmit,
	"verify":             core.OpVerifyMet,
	"hold":               core.OpHold,
	"completeDirect":     core.OpCompleteDirect,
	"approve":            core.OpApprove,
	"reject":             core.OpReject,
	"pass":               core.OpPass,
	"answer":             core.OpAnswer,
	"answerPlan":         core.OpAnswerPlan,
	"withdraw":           core.OpWithdraw,
	"approveHoldRelease": core.OpApproveHoldRelease,
}

// TestTransitionCommands_CasesMatchTableOperationsAndRegisteredCommands は #15
// 完了条件「列挙の元は #8 の遷移表のデータと §IF/API のコマンド一覧であること
// （手書きの一覧の取りこぼしを防ぐ）」を、この CLI レベルの列挙が使う 2 つの
// 手書きの表（transitionCommandCases・operationByCommand）について検査する。
//
//  1. transitionCommandCases の名前の集合と operationByCommand のキーの集合が
//     一致する（片方だけに足しても落ちる）。
//  2. operationByCommand の値の集合が、core.Table から導いた操作トークンの集合
//     （OpCreate を除く。create の T1 は起票のテストが担う）と一致する。verify の
//     3 値はいずれも同じ CLI コマンド verify に属し、この列挙は --result met で
//     代表させるため OpVerifyMet に寄せる（3 値ごとの全組は core の AC-24 の
//     列挙が担う）。
//  3. 各ケースが組み立てる引数列が、登録表（defaultCommands()）のコマンドに
//     解決できる。
func TestTransitionCommands_CasesMatchTableOperationsAndRegisteredCommands(t *testing.T) {
	t.Parallel()
	caseNames := map[string]bool{}
	for _, tc := range transitionCommandCases {
		caseNames[tc.name] = true
		argv := tc.args(t, "C-1")
		if _, _, ok := matchCommand(argv, defaultCommands()); !ok {
			t.Errorf("transitionCommandCases %q builds %v, which does not resolve to a registered command", tc.name, argv)
		}
	}
	for name := range operationByCommand {
		if !caseNames[name] {
			t.Errorf("operationByCommand has %q, which has no entry in transitionCommandCases", name)
		}
	}
	for name := range caseNames {
		if _, ok := operationByCommand[name]; !ok {
			t.Errorf("transitionCommandCases has %q, which has no entry in operationByCommand", name)
		}
	}

	wantOps := map[core.Operation]bool{}
	for _, tr := range core.Table {
		if tr.Restricted {
			continue // T18 は専用の core の書き込みだけが使い、CLI のコマンドに対応しない。
		}
		switch tr.Op {
		case core.OpCreate:
			continue
		case core.OpVerifyNotMet, core.OpVerifyUncertain:
			wantOps[core.OpVerifyMet] = true
		default:
			wantOps[tr.Op] = true
		}
	}
	gotOps := map[core.Operation]bool{}
	for _, op := range operationByCommand {
		gotOps[op] = true
	}
	for op := range wantOps {
		if !gotOps[op] {
			t.Errorf("core.Table has operation %q with no entry in operationByCommand", op)
		}
	}
	for op := range gotOps {
		if !wantOps[op] {
			t.Errorf("operationByCommand has operation %q which does not appear in core.Table (stale entry?)", op)
		}
	}
}

func TestTransitionCommands_UndefinedStatusCombinationsAreRejected(t *testing.T) {
	t.Parallel() // 共有の状態（t.Setenv・t.Chdir・パッケージ変数の書き換え）が無いことを確かめた（flywheel#567）
	tested := 0
	for _, tc := range transitionCommandCases {
		op, ok := operationByCommand[tc.name]
		if !ok {
			t.Fatalf("no operation token registered for command %q", tc.name)
		}
		for _, entry := range core.StatusVocabulary {
			st := entry.Code
			status := string(st)
			if _, defined := core.Lookup(st, op); defined {
				continue // 遷移表にある組は別のテストが検証する
			}
			if tc.name == "approveHoldRelease" && st == core.StatusAwaitingPlanApproval {
				// 計画の承認待ちへの --hold-release は usage_error（core の
				// Lookup が判定する invalid_transition ではない。CLI の入力
				// 規則）であり、この汎用枠組み（invalid_transition／
				// terminal_state だけを期待し、計画行を用意しない）では
				// 検証できない。TestRunApprove_HoldReleaseOnPlanApprovalIsUsageError
				// （approval_test.go。計画行つきで usage_error・版不変を検証）が
				// この組を担う。
				continue
			}
			tested++
			t.Run(tc.name+"/"+status, func(t *testing.T) {
				ws := initializedWorkspace(t)
				created := runJSON(t, ws, "create", "--title", "t")
				id := created["challenge"].(map[string]any)["id"].(string)
				coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), status)

				wantCode := CodeInvalidTransition
				wantExit := 1
				if core.IsTerminal(core.Table, core.StatusVocabulary, st) {
					wantCode = CodeTerminalState
				}
				requireErrorCode(t, append(tc.args(t, id), "--workspace", ws), wantExit, wantCode)

				show := runJSON(t, ws, "show", id)
				c := show["challenge"].(map[string]any)
				if c["status"] != status {
					t.Errorf("status changed despite rejection: got %v, want %v", c["status"], status)
				}
				if c["version"] != float64(1) {
					t.Errorf("version changed despite rejection: got %v, want 1", c["version"])
				}
			})
		}
	}
	// 13 コマンド（#13 で approveHoldRelease、M4.5 S4 で withdraw、#452 で completeDirect、T19 で answerPlan、#1575 で pass を追加）× 9 状態 = 117 組のうち、
	// 遷移表にある組（T2=1・T3/T4=2・T7=1・T8=1・T11=6・approve=2〈T5・T13〉・
	// reject=2〈T6・T15〉・answer=1〈T12〉・approveHoldRelease=1〈T14〉・withdraw=7〈T16〉・
	// completeDirect=1〈T17〉・answerPlan=1〈T19〉・pass=1〈T23〉の計 27）と、
	// この汎用枠組みでは検証できない1組（approveHoldRelease/計画の承認待ち。
	// usage_error であり、専用テストが担う）を除いた 89 組を回したことを固定する。
	if tested != 89 {
		t.Fatalf("tested %d undefined (command, status) combinations, want 89", tested)
	}
}

// --- AC-36 (CLI 経由): 進行中の同じ課題に submit と hold を並行実行すると直列化される ---

// このテストは CLI の入口（run）を 2 本同時に叩いた結果が「いずれかの直列化と
// 一致し、失われた変更が無い」ことを見るスモークである。重なり（後発が先発の
// ロック解放まで返らないこと）と最新状態での再検査は、書き込みロックを保持した
// まま止められる core 側の runConcurrentTransition（internal/core/
// transition_exec_test.go）が実証する。AC-36 の根拠は core 側にある。
func TestRun_ConcurrentSubmitAndHold_NoLostUpdateSmoke(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	created := runJSON(t, ws, "create", "--title", "t")
	id := created["challenge"].(map[string]any)["id"].(string)
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "in_progress")

	run1 := func(args []string) (int, map[string]any, string) {
		var stdout, stderr bytes.Buffer
		full := append(append([]string{}, args...), "--workspace", ws, "--json")
		code := runWithLookPath(full, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
		var doc map[string]any
		if code == 0 {
			_ = json.Unmarshal(stdout.Bytes(), &doc)
		}
		return code, doc, stderr.String()
	}

	var wg sync.WaitGroup
	wg.Add(2)
	var submitCode, holdCode int
	var submitDoc, holdDoc map[string]any
	var submitStderr, holdStderr string
	go func() {
		defer wg.Done()
		submitCode, submitDoc, submitStderr = run1([]string{"submit", id})
	}()
	go func() {
		defer wg.Done()
		holdCode, holdDoc, holdStderr = run1([]string{"hold", id, "--question", "why?"})
	}()
	wg.Wait()

	// 両方成功、または一方だけ成功（他方は invalid_transition）のいずれかに
	// 決まり、失われた変更は無い（PD7: 後発は最新状態で再検査される）。
	show := runJSON(t, ws, "show", id)
	finalStatus := show["challenge"].(map[string]any)["status"]

	switch {
	case submitCode == 0 && holdCode == 0:
		// submit 先勝ち: verifying は T11 の遷移元にも含まれるため hold も成功する。
		if submitDoc["challenge"].(map[string]any)["status"] != "verifying" {
			t.Errorf("submit result status = %v, want verifying", submitDoc["challenge"].(map[string]any)["status"])
		}
		if holdDoc["challenge"].(map[string]any)["status"] != "awaiting_human" {
			t.Errorf("hold result status = %v, want awaiting_human", holdDoc["challenge"].(map[string]any)["status"])
		}
		if finalStatus != "awaiting_human" {
			t.Errorf("final status = %v, want awaiting_human", finalStatus)
		}
	case submitCode == 0 && holdCode != 0:
		// submit 先勝ちなら後発の hold は verifying → awaiting_human（T11）で
		// 成功しなければならない。ここへ来るのは直列化後の再検査が遷移表と
		// 食い違っている場合だけ。
		t.Fatalf("hold failed after submit won, but verifying is a valid hold source (T11): hold(code=%d stderr=%s)", holdCode, holdStderr)
	case holdCode == 0 && submitCode != 0:
		if !strings.Contains(submitStderr, string(CodeInvalidTransition)) {
			t.Errorf("submit stderr = %q, want invalid_transition", submitStderr)
		}
		if finalStatus != "awaiting_human" {
			t.Errorf("final status = %v, want awaiting_human", finalStatus)
		}
	default:
		t.Fatalf("both commands failed: submit(code=%d stderr=%s) hold(code=%d stderr=%s)", submitCode, submitStderr, holdCode, holdStderr)
	}
}

// AC-b8237a16、AC-5a678b11、AC-6853ed14、AC-b08e5732、AC-fe99080a、AC-8f3280dd
// AC-114f7faa、AC-03e02466、AC-a50c337a、AC-7d316ea0
func TestManualQuestionTitle(t *testing.T) {
	for _, cmd := range []string{"hold", "verify"} {
		fallback, valid := "この課題をどう進めるか", "保存先を変更するか"
		body, omitted := "作業の進め方を相談したい", "作業の進め方を相談したい"
		if cmd == "verify" {
			fallback, valid = "完了条件を満たしたと判断してよいか", "実機で再確認するか"
			body, omitted = "表示時間を決めてください", "実機の結果を確認したい"
		}
		limit := strings.Repeat("あ", 59) + "𠮷"
		for _, tc := range []struct {
			question, want string
			flag           []string
		}{
			{omitted, fallback, nil}, {fallback, "課題の進め方を決める", nil},
			{body, valid, []string{"--question-title", valid}},
			{body, "再実行するか", []string{"--question-title", "　再実行するか　"}},
			{body, limit, []string{"--question-title", limit}},
			{body, fallback, []string{"--question-title", ""}},
			{body, fallback, []string{"--question-title", "　 "}},
			{body, fallback, []string{"--question-title", "表示を\n続けるか"}},
			{body, fallback, []string{"--question-title", strings.Repeat("あ", 61)}},
			{body, fallback, []string{"--question-title", "　" + body + "　"}},
		} {
			ws := initializedWorkspace(t)
			id := runJSON(t, ws, "create", "--title", "t")["challenge"].(map[string]any)["id"].(string)
			args := []string{cmd, id, "--question", tc.question}
			if cmd == "verify" {
				coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "verifying")
				args = append(args, "--result", "uncertain")
			}
			runJSON(t, ws, append(args, tc.flag...)...)
			s, err := core.OpenWorkspace(ws)
			if err != nil {
				t.Fatal(err)
			}
			hs, err := s.ListUnansweredHolds(t.Context())
			_ = s.Close()
			if err != nil || len(hs) != 1 || hs[0].QuestionTitle == nil || *hs[0].QuestionTitle != tc.want || hs[0].Question != tc.question {
				t.Fatalf("%s %+v: %+v %v", cmd, tc, hs, err)
			}
		}
	}
}
