package cli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// SV の仮決めを直すコマンド（docs/features/supervisor-provisional-decisions.md の「直す（S2）」）を、実ストアに対して CLI の入口から確かめる。

// pdWorkspaceIn は pdWorkspace の課題 C-1 を状態 status にしたワークスペース（直せるのは done・withdrawn）。
func pdWorkspaceIn(t *testing.T, n int, status string) string {
	t.Helper()
	ws := pdWorkspace(t, n)
	coretest.SetChallengeStatus(t, ws, 1, status)
	return ws
}

func pdCorrectArgs(ws, id, text string, extra ...string) []string {
	return append([]string{"provisional", "correct", id, "--text", text, "--workspace", ws, "--json", "--relayed", "--session", "sess-1", "--quote", "違う"}, extra...)
}

// pdCorrect は --relayed で直し、終了コード 0 を確かめて、`provisional_decision` の下の値を返す。
func pdCorrect(t *testing.T, ws, id, text string) map[string]any {
	t.Helper()
	code, stdout, stderr := runCLIRaw(t, pdCorrectArgs(ws, id, text)...)
	if code != 0 {
		t.Fatalf("provisional correct %s: exit=%d stderr=%q", id, code, stderr)
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || len(doc) != 1 || doc["provisional_decision"] == nil {
		t.Fatalf("stdout = %q (%v), want one object under the key provisional_decision", stdout, err)
	}
	return doc["provisional_decision"]
}

func logLineCount(t *testing.T, ws string) int {
	t.Helper()
	return len(runJSON(t, ws, "log")["activities"].([]any))
}

func challengeCountOf(t *testing.T, ws string) int {
	t.Helper()
	return len(runJSON(t, ws, "list")["challenges"].([]any))
}

func pdElement(t *testing.T, ws, id string) map[string]any {
	t.Helper()
	for _, e := range pdList(t, ws, "--all") {
		if e["id"] == id {
			return e
		}
	}
	t.Fatalf("%s is not in list --all", id)
	return nil
}

// 取り下げた課題の仮決めを --relayed で直すと、--all の要素の status・直しの文・方式・会話の識別・発言の要旨・effect none が決まった値になる。
// 課題は取り下げのまま、課題の数も変わらない。
func TestProvisionalCorrect_RelayedOnAWithdrawnChallengeRecordsOnly(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "withdrawn")
	challenges := challengeCountOf(t, ws)
	pdCorrect(t, ws, "PD-1", "正しくは B")
	e := pdElement(t, ws, "PD-1")
	if e["status"] != "corrected" || e["correction_text"] != "正しくは B" || e["confirmed_method"] != "relayed" || e["confirmed_route"] != "cli" ||
		e["confirmed_session"] != "sess-1" || e["confirmed_quote"] != "違う" || e["confirmed_at"] == nil ||
		e["correction_effect"] != "none" || e["correction_challenge_id"] != nil {
		t.Errorf("element = %v, want a corrected decision with the relayed record and effect none", e)
	}
	if got := runJSON(t, ws, "show", "C-1")["challenge"].(map[string]any)["status"]; got != "withdrawn" {
		t.Errorf("challenge status = %v, want withdrawn", got)
	}
	if got := challengeCountOf(t, ws); got != challenges {
		t.Errorf("challenges = %d, want %d", got, challenges)
	}
}

// 直すと provisional_pending が 1 減り、直した仮決めは既定の一覧から外れる。作業ログに provisional_correct の 1 行が増える。
func TestProvisionalCorrect_DecrementsPendingAndWritesOneLogLine(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 2, "withdrawn")
	if got := runJSON(t, ws, "status")["provisional_pending"]; got != float64(2) {
		t.Fatalf("provisional_pending = %v, want 2", got)
	}
	lines := logLineCount(t, ws)
	pdCorrect(t, ws, "PD-1", "直し")
	if got := runJSON(t, ws, "status")["provisional_pending"]; got != float64(1) {
		t.Errorf("provisional_pending = %v, want 1", got)
	}
	if def := pdList(t, ws); len(def) != 1 || def[0]["id"] != "PD-2" {
		t.Errorf("list = %v, want PD-2 only", def)
	}
	if got := logLineCount(t, ws); got != lines+1 {
		t.Errorf("log lines = %d, want %d", got, lines+1)
	}
	found := 0
	for _, a := range runJSON(t, ws, "log")["activities"].([]any) {
		m := a.(map[string]any)
		if m["entity"] == "provisional_decision" && m["action"] == "provisional_correct" {
			found++
		}
	}
	if found != 1 {
		t.Errorf("provisional_correct lines = %d, want 1", found)
	}
}

// 完了した課題の仮決めを直すと、effect new_challenge と作った課題の ID が --all に出て、その課題が show で読める（題名・未分類）。
// 元の課題は完了のまま。
func TestProvisionalCorrect_DoneChallengeCreatesAChallengeShownInTheList(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "done")
	challenges := challengeCountOf(t, ws)
	pdCorrect(t, ws, "PD-1", "通知はまとめて出す")
	e := pdElement(t, ws, "PD-1")
	nid, _ := e["correction_challenge_id"].(string)
	if e["correction_effect"] != "new_challenge" || nid == "" || nid == "C-1" {
		t.Fatalf("element = %v, want effect new_challenge and the new challenge's ID", e)
	}
	n := runJSON(t, ws, "show", nid)["challenge"].(map[string]any)
	if n["status"] != "unclassified" || n["title"] != "tの直し（PD-1）" || !strings.HasPrefix(n["description"].(string), "通知はまとめて出す") {
		t.Errorf("new challenge = %v, want unclassified, titled tの直し（PD-1） and starting with the correction text", n)
	}
	if got := runJSON(t, ws, "show", "C-1")["challenge"].(map[string]any)["status"]; got != "done" {
		t.Errorf("original status = %v, want done", got)
	}
	if got := challengeCountOf(t, ws); got != challenges+1 {
		t.Errorf("challenges = %d, want %d", got, challenges+1)
	}
}

// correct --json の出力は、直後の list --all --json の同じ仮決めの要素と同じ値になる（取り下げ・完了の両方）。
func TestProvisionalCorrect_JSONEqualsTheListElement(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"withdrawn", "done"} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			ws := pdWorkspaceIn(t, 1, status)
			got := pdCorrect(t, ws, "PD-1", "直し\n二行目")
			if want := pdElement(t, ws, "PD-1"); !reflect.DeepEqual(got, want) {
				t.Errorf("correct output = %v, want the list element %v", got, want)
			}
		})
	}
}

// 同じ完了した課題の仮決め 2 件を順に直すと、新しい課題が 2 件でき、correction_challenge_id が別になる。
func TestProvisionalCorrect_TwoDecisionsOfADoneChallengeCreateTwoChallenges(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 2, "done")
	challenges := challengeCountOf(t, ws)
	pdCorrect(t, ws, "PD-1", "直し 1")
	pdCorrect(t, ws, "PD-2", "直し 2")
	if got := challengeCountOf(t, ws); got != challenges+2 {
		t.Errorf("challenges = %d, want %d", got, challenges+2)
	}
	a, b := pdElement(t, ws, "PD-1")["correction_challenge_id"], pdElement(t, ws, "PD-2")["correction_challenge_id"]
	if a == nil || b == nil || a == b {
		t.Errorf("correction_challenge_id = %v, %v; want two different challenges", a, b)
	}
}

// テキストの出力は「PD-n corrected <effect> [C-k]」の 1 行。
func TestProvisionalCorrect_TextOutput(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 2, "done")
	code, stdout, stderr := runCLIRaw(t, "provisional", "correct", "PD-1", "--text", "直し", "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
	if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "PD-1\tcorrected\tnew_challenge\tC-") || strings.Count(stdout, "\n") != 1 {
		t.Errorf("exit=%d stdout=%q stderr=%q, want one line PD-1<TAB>corrected<TAB>new_challenge<TAB>C-<n>", code, stdout, stderr)
	}
	ws = pdWorkspaceIn(t, 1, "withdrawn")
	code, stdout, _ = runCLIRaw(t, "provisional", "correct", "PD-1", "--text", "直し", "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
	if code != 0 || stdout != "PD-1\tcorrected\tnone\n" {
		t.Errorf("exit=%d stdout=%q, want PD-1<TAB>corrected<TAB>none", code, stdout)
	}
}

// 直しの文を取る前後で、仮決め・課題の状態・課題の数・作業ログの行数がどれも変わらないことを確かめるための写し。
type pdSnapshot struct {
	list       []map[string]any
	status     any
	challenges int
	logLines   int
}

func snapshotOf(t *testing.T, ws string) pdSnapshot {
	t.Helper()
	return pdSnapshot{
		list:       pdList(t, ws, "--all"),
		status:     runJSON(t, ws, "show", "C-1")["challenge"].(map[string]any)["status"],
		challenges: challengeCountOf(t, ws),
		logLines:   logLineCount(t, ws),
	}
}

func assertSnapshotUnchanged(t *testing.T, ws string, before pdSnapshot) {
	t.Helper()
	if after := snapshotOf(t, ws); !reflect.DeepEqual(after, before) {
		t.Errorf("state changed:\nbefore = %+v\nafter  = %+v", before, after)
	}
}

// 端末での本人確認も --relayed も無い（標準入力が端末でない）correct は、confirm が同じ条件で返すのと同じ誤りのコードで終わり、何も変わらない。
func TestProvisionalCorrect_WithoutTerminalOrRelayedFailsWithTheSameCodeAsConfirm(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "done")
	before := snapshotOf(t, ws)
	confirmExit, confirmCode := errorCodeOfRun(t, "provisional", "confirm", "PD-1", "--workspace", ws)
	correctExit, correctCode := errorCodeOfRun(t, "provisional", "correct", "PD-1", "--text", "直し", "--workspace", ws)
	if confirmCode != string(CodeTTYRequired) {
		t.Fatalf("confirm without a terminal: code=%q, want %s", confirmCode, CodeTTYRequired)
	}
	if correctExit != confirmExit || correctCode != confirmCode {
		t.Errorf("correct: exit=%d code=%q; confirm: exit=%d code=%q; want the same", correctExit, correctCode, confirmExit, confirmCode)
	}
	assertSnapshotUnchanged(t, ws, before)
}

// --relayed で --session か --quote が無い（空白だけを含む）correct は使い方の誤りで、何も変わらない。
func TestProvisionalCorrect_RelayedWithoutSessionOrQuoteIsAUsageError(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "done")
	before := snapshotOf(t, ws)
	for name, extra := range map[string][]string{
		"session 無し":    {"--relayed", "--quote", "q"},
		"quote 無し":      {"--relayed", "--session", "s"},
		"どちらも無し":        {"--relayed"},
		"空白だけの session": {"--relayed", "--session", "  ", "--quote", "q"},
		"空白だけの quote":   {"--relayed", "--session", "s", "--quote", " "},
	} {
		code, errCode := errorCodeOfRun(t, append([]string{"provisional", "correct", "PD-1", "--text", "直し", "--workspace", ws}, extra...)...)
		if code == 0 || errCode != string(CodeUsageError) {
			t.Errorf("%s: exit=%d code=%q, want a %s failure", name, code, errCode, CodeUsageError)
		}
	}
	assertSnapshotUnchanged(t, ws, before)
}

// --text が無い、または空白だけの correct は誤りで、何も変わらない。
func TestProvisionalCorrect_MissingOrBlankTextFailsAndChangesNothing(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "done")
	before := snapshotOf(t, ws)
	code, errCode := errorCodeOfRun(t, "provisional", "correct", "PD-1", "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
	if code == 0 || errCode != string(CodeUsageError) {
		t.Errorf("no --text: exit=%d code=%q, want a %s failure", code, errCode, CodeUsageError)
	}
	for _, text := range []string{"", "  ", "\n\t "} {
		code, errCode := errorCodeOfRun(t, "provisional", "correct", "PD-1", "--text", text, "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
		if code == 0 || errCode != string(CodeValidationFailed) {
			t.Errorf("--text %q: exit=%d code=%q, want a failure", text, code, errCode)
		}
	}
	assertSnapshotUnchanged(t, ws, before)
}

// 確かめ済み・直し済みの仮決めに correct すると誤りで、状態・確かめた時刻・直しの文・作業ログの行数は変わらない。
func TestProvisionalCorrect_ConfirmedOrCorrectedFailsAndChangesNothing(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 2, "withdrawn")
	pdConfirmRelayed(t, ws, "PD-1")
	pdCorrect(t, ws, "PD-2", "最初の直し")
	before := snapshotOf(t, ws)
	for _, id := range []string{"PD-1", "PD-2"} {
		code, errCode := errorCodeOfRun(t, "provisional", "correct", id, "--text", "もう一度", "--workspace", ws, "--relayed", "--session", "s2", "--quote", "q2")
		if code == 0 || errCode != string(CodeInvalidTransition) {
			t.Errorf("%s: exit=%d code=%q, want a %s failure", id, code, errCode, CodeInvalidTransition)
		}
	}
	assertSnapshotUnchanged(t, ws, before)
	if e := pdElement(t, ws, "PD-2"); e["correction_text"] != "最初の直し" {
		t.Errorf("correction_text = %v, want the first correction kept", e["correction_text"])
	}
}

// 在らない ID（形の不正な ID も）への correct は「見つからない」の誤りで終わる。
func TestProvisionalCorrect_UnknownIDIsNotFound(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "done")
	before := snapshotOf(t, ws)
	for _, id := range []string{"PD-999", "PD-0", "pd-1", "C-1", "1"} {
		code, errCode := errorCodeOfRun(t, "provisional", "correct", id, "--text", "直し", "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
		if code == 0 || errCode != string(CodeNotFound) {
			t.Errorf("%s: exit=%d code=%q, want %s", id, code, errCode, CodeNotFound)
		}
	}
	assertSnapshotUnchanged(t, ws, before)
}

// 完了でも取り下げでもない課題の仮決めは、この版では誤りで何も変えない（分類済へ戻す道は別のタスク）。
func TestProvisionalCorrect_UnfinishedChallengeFailsAndChangesNothing(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"unclassified", "classified", "awaiting_plan_approval", "in_progress", "verifying", "awaiting_completion_approval", "awaiting_human"} {
		ws := pdWorkspaceIn(t, 1, status)
		before := snapshotOf(t, ws)
		code, errCode := errorCodeOfRun(t, "provisional", "correct", "PD-1", "--text", "直し", "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
		if code == 0 || errCode != string(CodeInvalidTransition) {
			t.Errorf("%s: exit=%d code=%q, want a %s failure", status, code, errCode, CodeInvalidTransition)
		}
		assertSnapshotUnchanged(t, ws, before)
	}
}

// 完了した課題の仮決めの直しで、新しい課題の作成の書き込みが失敗すると、誤りで終わり、仮決めは pending のまま・課題の数・作業ログの行数は変わらない。
func TestProvisionalCorrect_AFailedChallengeWriteChangesNothing(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "done")
	before := snapshotOf(t, ws)
	coretest.Exec(t, ws, `CREATE TRIGGER inject BEFORE INSERT ON challenge BEGIN SELECT RAISE(ABORT, 'injected'); END`)
	code, _, stderr := runCLIRaw(t, pdCorrectArgs(ws, "PD-1", "直し")...)
	if code == 0 || !strings.Contains(stderr, "injected") {
		t.Errorf("exit=%d stderr=%q, want a failure from the injected write error", code, stderr)
	}
	assertSnapshotUnchanged(t, ws, before)
	if e := pdElement(t, ws, "PD-1"); e["status"] != "pending" || e["correction_text"] != nil {
		t.Errorf("element = %v, want pending without a correction", e)
	}
}

// 端末での本人確認（確認入力は仮決めの ID）を通した correct で直り、要約に問い・決めたこと・直しの文・後の操作が出る。
func TestProvisionalCorrect_TerminalConfirmationCorrects(t *testing.T) {
	ws := pdWorkspaceIn(t, 1, "done")
	code, ptyOut, stdout, stderr := runConfirmedChild(t, []string{"provisional", "correct", "PD-1", "--text", "通知はまとめて出す", "--workspace", ws, "--json"}, "PD-1")
	if code != 0 {
		t.Fatalf("exit=%d pty=%q stdout=%q stderr=%q, want 0", code, ptyOut, stdout, stderr)
	}
	for _, want := range []string{"問い1", "決めたこと1", "通知はまとめて出す", "tの直し（PD-1）"} {
		if !strings.Contains(ptyOut, want) {
			t.Errorf("confirmation summary = %q, want it to show %q", ptyOut, want)
		}
	}
	e := pdElement(t, ws, "PD-1")
	if e["status"] != "corrected" || e["confirmed_method"] != "tty_confirm" || e["confirmed_route"] != "cli" || e["confirmed_session"] != nil || e["correction_effect"] != "new_challenge" {
		t.Errorf("element = %v, want corrected via cli/tty_confirm with effect new_challenge", e)
	}
}

// 確認入力が仮決めの ID と違えば成立せず、何も変わらない。
func TestProvisionalCorrect_WrongConfirmationInputChangesNothing(t *testing.T) {
	ws := pdWorkspaceIn(t, 1, "done")
	before := snapshotOf(t, ws)
	code, _, _, _ := runConfirmedChild(t, []string{"provisional", "correct", "PD-1", "--text", "直し", "--workspace", ws, "--json"}, "PD-2")
	if code == 0 {
		t.Fatal("exit=0, want a failure for a mismatched confirmation")
	}
	assertSnapshotUnchanged(t, ws, before)
}
