package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// SV の仮決めのコマンド（docs/features/supervisor-provisional-decisions.md の S1）を、実ストアに対して CLI の入口から確かめる。
// 本人確認つきの経路は、疑似端末の子プロセスと、--relayed（端末なし）の 2 つで通す。

// pdWorkspace は課題 C-1 と、その未確認の仮決め n 件（PD-1 から。記録の時刻は昇順）を持つワークスペース。種類は answer。
func pdWorkspace(t *testing.T, n int) string {
	t.Helper()
	ws := initializedWorkspace(t)
	createForCase(t, ws)
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	for i := 1; i <= n; i++ {
		coretest.SeedProvisionalDecision(t, ws, cyc, 1, "answer", `["問い`+pdItoa(i)+`"]`, "決めたこと"+pdItoa(i), "2026-01-01T00:"+twoDigits(i/60)+":"+twoDigits(i%60)+".000Z")
	}
	return ws
}

func pdItoa(i int) string { return strconv.Itoa(i) }

func twoDigits(i int) string { return fmt.Sprintf("%02d", i) }

// pdList は `provisional list [args…] --json` を実行して、配列をそのまま返す（終了コード 0 と、最上位が配列であることを確かめる）。
func pdList(t *testing.T, ws string, args ...string) []map[string]any {
	t.Helper()
	full := append(append([]string{"provisional", "list"}, args...), "--workspace", ws, "--json")
	code, stdout, stderr := runCLIRaw(t, full...)
	if code != 0 || stderr != "" {
		t.Fatalf("args=%v exit=%d stderr=%q, want 0 and empty stderr", full, code, stderr)
	}
	if !strings.HasPrefix(stdout, "[") || !strings.HasSuffix(stdout, "]\n") {
		t.Fatalf("stdout is not a top-level JSON array: %q", stdout)
	}
	out := []map[string]any{}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("stdout is not a JSON array of objects: %v (%q)", err, stdout)
	}
	return out
}

func sortedKeysOf(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func pdConfirmRelayed(t *testing.T, ws, id string) {
	t.Helper()
	code, _, stderr := runCLIRaw(t, "provisional", "confirm", id, "--workspace", ws, "--json", "--relayed", "--session", "sess-1", "--quote", "認める")
	if code != 0 {
		t.Fatalf("provisional confirm %s: exit=%d stderr=%q", id, code, stderr)
	}
}

// AC-2056e633: 仮決めを記録する移行の前にあった（手 answer・結果 executed の）対処の記録は、一覧に現れない。
func TestProvisionalList_ActionsRecordedBeforeTheTableAreNotListed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	createForCase(t, ws)
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.InsertSupervisorActionWithQuestions(t, ws, cyc, 1, "executed", `[{"question":"q","answer":"a","basis":[]}]`, "2026-01-01T00:00:01.000Z")
	if got := pdList(t, ws); len(got) != 0 {
		t.Errorf("list = %v, want an empty array (nothing is made from past actions)", got)
	}
	if got := pdList(t, ws, "--all"); len(got) != 0 {
		t.Errorf("list --all = %v, want an empty array", got)
	}
}

// AC-968a809d・AC-f59878bd・AC-1a5c3669: 一覧の各要素は決めたキーだけを持ち、元の対処の記録の ID・順番（answer は数、ほかは null）・
// タスク（無ければ null）・問い（文字列の配列）・根拠を持つ。
func TestProvisionalList_JSONElementHasTheFixedKeys(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	createForCase(t, ws)
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.SeedProvisionalDecision(t, ws, cyc, 1, "answer", `["問い a"]`, "答え", "2026-01-01T00:00:01.000Z")
	coretest.SeedProvisionalDecision(t, ws, cyc, 1, "proceed", `["問い x","問い y"]`, "進めた", "2026-01-01T00:00:02.000Z")
	coretest.SeedProvisionalDecision(t, ws, cyc, 1, "split_followup", `["条件"]`, "回した", "2026-01-01T00:00:03.000Z")
	coretest.SeedProvisionalDecision(t, ws, cyc, 1, "replan", `["調べた内容"]`, "作り直す", "2026-01-01T00:00:04.000Z")
	got := pdList(t, ws)
	if len(got) != 4 {
		t.Fatalf("list = %v, want 4 decisions", got)
	}
	wantKeys := []string{"alternatives", "basis", "by_recommendation", "challenge_id", "challenge_status", "challenge_title", "decision", "id", "kind", "question_index", "questions", "reason", "recorded_at", "review_class", "summary", "supervisor_action_id", "task_id"}
	kinds := []string{"answer", "proceed", "split_followup", "replan"}
	for i, e := range got {
		if !reflect.DeepEqual(sortedKeysOf(e), wantKeys) {
			t.Errorf("element %d keys = %v, want %v", i, sortedKeysOf(e), wantKeys)
		}
		// AC-5523a7e1: by_recommendation は真偽値（推奨と同じ答えとして受けた答えでない仮決めは偽）。
		if by, ok := e["by_recommendation"].(bool); !ok || by {
			t.Errorf("element %d by_recommendation = %v, want the boolean false", i, e["by_recommendation"])
		}
		if e["kind"] != kinds[i] || e["challenge_id"] != "C-1" || e["challenge_title"] != "t" || e["task_id"] != nil {
			t.Errorf("element %d = %v, want kind %s on C-1 (title t) without a task", i, e, kinds[i])
		}
		if id, ok := e["supervisor_action_id"].(float64); !ok || id < 1 {
			t.Errorf("element %d supervisor_action_id = %v, want a positive number", i, e["supervisor_action_id"])
		}
		qs, ok := e["questions"].([]any)
		if !ok || len(qs) == 0 {
			t.Errorf("element %d questions = %v, want an array of strings", i, e["questions"])
		}
		if _, ok := e["basis"].([]any); !ok {
			t.Errorf("element %d basis = %v, want an array", i, e["basis"])
		}
		if kinds[i] == "answer" {
			if e["question_index"] != float64(0) {
				t.Errorf("element %d question_index = %v, want 0", i, e["question_index"])
			}
		} else if e["question_index"] != nil {
			t.Errorf("element %d question_index = %v, want null for %s", i, e["question_index"], kinds[i])
		}
	}
	if qs := got[1]["questions"].([]any); len(qs) != 2 || qs[0] != "問い x" || qs[1] != "問い y" {
		t.Errorf("proceed questions = %v, want both remaining questions", qs)
	}
}

// AC-034222c5: 未確認を記録した順（古い順）に返す。
func TestProvisionalList_JSONIsOldestFirst(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 5)
	got := pdList(t, ws)
	for i, e := range got {
		if want := "PD-" + pdItoa(i+1); e["id"] != want {
			t.Errorf("element %d id = %v, want %s", i, e["id"], want)
		}
	}
	for i := 1; i < len(got); i++ {
		a, _ := time.Parse(time.RFC3339Nano, got[i-1]["recorded_at"].(string))
		b, _ := time.Parse(time.RFC3339Nano, got[i]["recorded_at"].(string))
		if !a.Before(b) {
			t.Errorf("recorded_at not ascending at %d: %v then %v", i, got[i-1]["recorded_at"], got[i]["recorded_at"])
		}
	}
}

// AC-c3bdcf4c: 未確認が 25 件あるとき、25 件を返す（件数で切らない）。
func TestProvisionalList_Returns25WhenThereAre25(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 25)
	if got := pdList(t, ws); len(got) != 25 {
		t.Errorf("list = %d elements, want 25", len(got))
	}
}

// AC-84b61bed: 未確認が無いとき、空の配列を返し、終了コードは 0（テキストの出力は空）。
func TestProvisionalList_EmptyIsAnEmptyArrayAndExitZero(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	full := []string{"provisional", "list", "--workspace", ws, "--json"}
	code, stdout, stderr := runCLIRaw(t, full...)
	if code != 0 || stdout != "[]\n" || stderr != "" {
		t.Errorf("exit=%d stdout=%q stderr=%q, want 0, \"[]\\n\" and empty stderr", code, stdout, stderr)
	}
	code, stdout, _ = runCLIRaw(t, "provisional", "list", "--workspace", ws)
	if code != 0 || stdout != "" {
		t.Errorf("text: exit=%d stdout=%q, want 0 and nothing", code, stdout)
	}
}

// AC-c386b66e・AC-c1ca3846: 既定は確かめ済みを含めない。--all は確かめ済みを status・confirmed_at・confirmed_route とともに含め、
// 未確認では確かめに関する値が null。
func TestProvisionalList_DefaultExcludesConfirmedAndAllIncludesIt(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 3)
	pdConfirmRelayed(t, ws, "PD-2")
	def := pdList(t, ws)
	if len(def) != 2 || def[0]["id"] != "PD-1" || def[1]["id"] != "PD-3" {
		t.Errorf("default list = %v, want PD-1 and PD-3 only", def)
	}
	all := pdList(t, ws, "--all")
	if len(all) != 3 {
		t.Fatalf("--all list = %v, want 3", all)
	}
	wantKeys := []string{"alternatives", "basis", "by_recommendation", "challenge_id", "challenge_status", "challenge_title", "confirmed_at", "confirmed_method", "confirmed_quote", "confirmed_route", "confirmed_session",
		"correction_challenge_id", "correction_effect", "correction_text",
		"decision", "id", "kind", "question_index", "questions", "reason", "recorded_at", "review_class", "status", "summary", "supervisor_action_id", "task_id"}
	for _, e := range all {
		if !reflect.DeepEqual(sortedKeysOf(e), wantKeys) {
			t.Errorf("--all element keys = %v, want %v", sortedKeysOf(e), wantKeys)
		}
		if _, ok := e["by_recommendation"].(bool); !ok { // AC-5523a7e1
			t.Errorf("--all element by_recommendation = %v, want a boolean", e["by_recommendation"])
		}
	}
	c := all[1]
	if c["id"] != "PD-2" || c["status"] != "confirmed" || c["confirmed_route"] != "cli" || c["confirmed_at"] == nil {
		t.Errorf("confirmed element = %v, want PD-2 confirmed via cli with confirmed_at", c)
	}
	for _, i := range []int{0, 2} {
		e := all[i]
		if e["status"] != "pending" || e["confirmed_at"] != nil || e["confirmed_route"] != nil || e["confirmed_method"] != nil || e["confirmed_session"] != nil || e["confirmed_quote"] != nil ||
			e["correction_text"] != nil || e["correction_effect"] != nil || e["correction_challenge_id"] != nil {
			t.Errorf("pending element = %v, want status pending and null confirmation values", e)
		}
	}
}

// AC-1f6a7491: status --json は未確認の件数を provisional_pending に持つ（無ければ 0）。
func TestStatus_JSONHasProvisionalPending(t *testing.T) {
	t.Parallel()
	empty := initializedWorkspace(t)
	if got := runJSON(t, empty, "status")["provisional_pending"]; got != float64(0) {
		t.Errorf("provisional_pending without decisions = %v, want 0", got)
	}
	ws := pdWorkspace(t, 2)
	if got := runJSON(t, ws, "status")["provisional_pending"]; got != float64(2) {
		t.Errorf("provisional_pending = %v, want 2", got)
	}
	pdConfirmRelayed(t, ws, "PD-1")
	if got := runJSON(t, ws, "status")["provisional_pending"]; got != float64(1) {
		t.Errorf("provisional_pending after confirming one = %v, want 1", got)
	}
}

// AC-2cb4d259: 未確認の仮決めがあっても、status のあなた待ち（needs_human）は、仮決めが無いときと同じ。
func TestStatus_ProvisionalDoesNotChangeTheNeedsHumanSection(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	id := createPlannedForCase(t, ws) // 計画の承認待ち（あなた待ちに出る課題）
	before := runJSON(t, ws, "status")["needs_human"]
	if ch := before.(map[string]any)["challenges"].([]any); len(ch) != 1 || ch[0].(map[string]any)["id"] != id {
		t.Fatalf("needs_human.challenges = %v, want %s waiting", ch, id)
	}
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.SeedProvisionalDecision(t, ws, cyc, challengeIDToInternalID(t, id), "answer", `["問い"]`, "答え", "2026-01-01T00:00:01.000Z")
	after := runJSON(t, ws, "status")
	if !reflect.DeepEqual(after["needs_human"], before) {
		t.Errorf("needs_human changed with a pending provisional decision:\nbefore = %v\nafter  = %v", before, after["needs_human"])
	}
	if after["provisional_pending"] != float64(1) {
		t.Errorf("provisional_pending = %v, want 1", after["provisional_pending"])
	}
}

// status のテキストは、未確認が 1 件以上のときだけ件数の行を足す（無いときは出さない）。
func TestStatusText_ShowsTheProvisionalLineOnlyWhenThereArePendingDecisions(t *testing.T) {
	t.Parallel()
	_, empty, _ := runCLIRaw(t, "status", "--workspace", initializedWorkspace(t))
	if strings.Contains(empty, "未確認の仮決め") {
		t.Errorf("status without decisions mentions provisional decisions:\n%s", empty)
	}
	_, got, _ := runCLIRaw(t, "status", "--workspace", pdWorkspace(t, 2))
	if !strings.Contains(got, "未確認の仮決め: 2 件（flywheel provisional list）") {
		t.Errorf("status = %q, want the pending provisional decisions line", got)
	}
}

// AC-d52a8f6d（と AC-dc794602 の取り下げ側）: 課題を取り下げても、未確認の仮決めは一覧に pending のまま残る。
func TestProvisionalList_KeepsPendingAfterWithdraw(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 2)
	code, _, stderr := runCLIRaw(t, "withdraw", "C-1", "--reason", "やめる", "--workspace", ws, "--json", "--relayed", "--session", "s", "--quote", "q")
	if code != 0 {
		t.Fatalf("withdraw: exit=%d stderr=%q", code, stderr)
	}
	if got := runJSON(t, ws, "show", "C-1")["challenge"].(map[string]any)["status"]; got != "withdrawn" {
		t.Fatalf("status = %v, want withdrawn", got)
	}
	got := pdList(t, ws, "--all")
	if len(got) != 2 || got[0]["status"] != "pending" || got[1]["status"] != "pending" {
		t.Errorf("list --all = %v, want both decisions still pending", got)
	}
	if def := pdList(t, ws); len(def) != 2 {
		t.Errorf("list = %v, want both decisions", def)
	}
}

// AC-e1a8a57e: 端末での本人確認を通した confirm で、状態が confirmed になり、既定の一覧から外れる（確認入力は仮決めの ID）。
func TestProvisionalConfirm_TerminalConfirmationConfirmsAndRemovesFromList(t *testing.T) {
	ws := pdWorkspace(t, 2)
	code, ptyOut, stdout, stderr := runConfirmedChild(t, []string{"provisional", "confirm", "PD-1", "--workspace", ws, "--json"}, "PD-1")
	if code != 0 {
		t.Fatalf("exit=%d pty=%q stdout=%q stderr=%q, want 0", code, ptyOut, stdout, stderr)
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || len(doc) != 1 {
		t.Fatalf("stdout = %q (%v), want one object under the key provisional_decision", stdout, err)
	}
	out := doc["provisional_decision"]
	if out["id"] != "PD-1" || out["status"] != "confirmed" || out["confirmed_method"] != "tty_confirm" || out["confirmed_route"] != "cli" {
		t.Errorf("provisional_decision = %v, want PD-1 confirmed via cli/tty_confirm", out)
	}
	// 本人確認の前に出す要約に、何についての判断かの問いと、決めたことが入る。
	if !strings.Contains(ptyOut, "問い1") || !strings.Contains(ptyOut, "決めたこと1") {
		t.Errorf("confirmation summary = %q, want the question and the decision shown", ptyOut)
	}
	if def := pdList(t, ws); len(def) != 1 || def[0]["id"] != "PD-2" {
		t.Errorf("list = %v, want PD-2 only", def)
	}
	all := pdList(t, ws, "--all")
	if all[0]["status"] != "confirmed" || all[0]["confirmed_session"] != nil || all[0]["confirmed_quote"] != nil {
		t.Errorf("--all[0] = %v, want confirmed without a session or quote", all[0])
	}
}

// 確認入力が仮決めの ID と違えば成立せず、何も変わらない。
func TestProvisionalConfirm_WrongConfirmationInputChangesNothing(t *testing.T) {
	ws := pdWorkspace(t, 1)
	code, _, _, _ := runConfirmedChild(t, []string{"provisional", "confirm", "PD-1", "--workspace", ws, "--json"}, "PD-2")
	if code == 0 {
		t.Fatal("exit=0, want a failure for a mismatched confirmation")
	}
	if got := pdList(t, ws); len(got) != 1 {
		t.Errorf("list = %v, want PD-1 still pending", got)
	}
}

// AC-e3286dc6・AC-b442b0b7: --relayed で認めると confirmed になり一覧から外れ、--all では方式 relayed・会話の識別・発言の要旨が残る。
func TestProvisionalConfirm_RelayedConfirmsAndRecordsSessionAndQuote(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 2)
	code, stdout, stderr := runCLIRaw(t, "provisional", "confirm", "PD-2", "--workspace", ws, "--json", "--relayed", "--session", "会話-7", "--quote", "それで良い")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, stderr)
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || doc["provisional_decision"]["status"] != "confirmed" {
		t.Errorf("stdout = %q, want a confirmed decision under provisional_decision", stdout)
	}
	if def := pdList(t, ws); len(def) != 1 || def[0]["id"] != "PD-1" {
		t.Errorf("list = %v, want PD-1 only", def)
	}
	c := pdList(t, ws, "--all")[1]
	if c["confirmed_method"] != "relayed" || c["confirmed_session"] != "会話-7" || c["confirmed_quote"] != "それで良い" || c["confirmed_route"] != "cli" {
		t.Errorf("confirmed element = %v, want relayed via cli with the session and quote", c)
	}
}

func errorCodeOfRun(t *testing.T, args ...string) (int, string) {
	t.Helper()
	full := append(append([]string{}, args...), "--json")
	var stdout, stderr bytes.Buffer
	code := runWithLookPath(full, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
	var doc struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stderr.Bytes(), &doc); err != nil {
		t.Fatalf("args=%v stderr is not an error envelope: %v (%q)", args, err, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("args=%v stdout = %q, want empty on failure", args, stdout.String())
	}
	return code, doc.Error.Code
}

// AC-d172d0d2: 端末での本人確認も --relayed も無い（標準入力が端末でない）confirm は、answer が同じ条件で返すのと同じ誤りのコードで終わり、
// 仮決めは pending のまま。
func TestProvisionalConfirm_WithoutTerminalOrRelayedFailsWithTheSameCodeAsAnswer(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 1)
	id := createWithStatusForCase(t, ws, "verifying")
	runJSON(t, ws, "verify", id, "--result", "uncertain", "--question", "q")
	answerExit, answerCode := errorCodeOfRun(t, "answer", id, "--answer", "a", "--workspace", ws)
	confirmExit, confirmCode := errorCodeOfRun(t, "provisional", "confirm", "PD-1", "--workspace", ws)
	if answerCode != string(CodeTTYRequired) {
		t.Fatalf("answer without a terminal: exit=%d code=%q, want %s", answerExit, answerCode, CodeTTYRequired)
	}
	if confirmExit != answerExit || confirmCode != answerCode {
		t.Errorf("confirm: exit=%d code=%q; answer: exit=%d code=%q; want the same", confirmExit, confirmCode, answerExit, answerCode)
	}
	if got := pdList(t, ws); len(got) != 1 || got[0]["id"] != "PD-1" {
		t.Errorf("list = %v, want PD-1 still pending", got)
	}
}

// AC-637ba12a: --relayed で --session か --quote が無い（空白だけを含む）confirm は誤りで、仮決めの状態は変わらない。
func TestProvisionalConfirm_RelayedWithoutSessionOrQuoteIsAUsageError(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 1)
	for name, extra := range map[string][]string{
		"session 無し":    {"--relayed", "--quote", "q"},
		"quote 無し":      {"--relayed", "--session", "s"},
		"どちらも無し":        {"--relayed"},
		"空白だけの session": {"--relayed", "--session", "  ", "--quote", "q"},
		"空白だけの quote":   {"--relayed", "--session", "s", "--quote", " "},
	} {
		code, errCode := errorCodeOfRun(t, append([]string{"provisional", "confirm", "PD-1", "--workspace", ws}, extra...)...)
		if code == 0 || errCode != string(CodeUsageError) {
			t.Errorf("%s: exit=%d code=%q, want a %s failure", name, code, errCode, CodeUsageError)
		}
	}
	if got := pdList(t, ws); len(got) != 1 {
		t.Errorf("list = %v, want PD-1 still pending", got)
	}
}

// AC-fd0e0612: 確かめ済みの仮決めに confirm すると誤りで、確かめた時刻と作業ログの行数は変わらない。
func TestProvisionalConfirm_AlreadyConfirmedFailsAndKeepsConfirmedAtAndLogCount(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 1)
	pdConfirmRelayed(t, ws, "PD-1")
	before := pdList(t, ws, "--all")[0]["confirmed_at"]
	logLines := len(runJSON(t, ws, "log")["activities"].([]any))
	code, errCode := errorCodeOfRun(t, "provisional", "confirm", "PD-1", "--workspace", ws, "--relayed", "--session", "s2", "--quote", "q2")
	if code == 0 || errCode != string(CodeInvalidTransition) {
		t.Errorf("exit=%d code=%q, want a %s failure", code, errCode, CodeInvalidTransition)
	}
	after := pdList(t, ws, "--all")[0]
	if after["confirmed_at"] != before || after["confirmed_session"] != "sess-1" {
		t.Errorf("confirmed_at = %v (was %v) session = %v, want the first confirmation kept", after["confirmed_at"], before, after["confirmed_session"])
	}
	if got := len(runJSON(t, ws, "log")["activities"].([]any)); got != logLines {
		t.Errorf("log lines = %d, want %d", got, logLines)
	}
}

// AC-3ce49002: 在らない ID への confirm は「見つからない」の誤りで終わる（形の不正な ID も）。
func TestProvisionalConfirm_UnknownIDIsNotFound(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 1)
	for _, id := range []string{"PD-999", "PD-0", "pd-1", "C-1", "1"} {
		code, errCode := errorCodeOfRun(t, "provisional", "confirm", id, "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
		if code == 0 || errCode != string(CodeNotFound) {
			t.Errorf("%s: exit=%d code=%q, want %s", id, code, errCode, CodeNotFound)
		}
	}
	if got := pdList(t, ws); len(got) != 1 {
		t.Errorf("list = %v, want PD-1 still pending", got)
	}
}
