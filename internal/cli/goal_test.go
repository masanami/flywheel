package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// goalRun は args を --workspace ws --json 付きで実行し、終了コードと標準出力・標準エラーを返す（失敗してもその場で落とさない）。
func goalRun(t *testing.T, ws string, args ...string) (int, string, string) {
	t.Helper()
	full := append(append([]string{}, args...), "--workspace", ws, "--json")
	var stdout, stderr bytes.Buffer
	code := runWithLookPath(full, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
	return code, stdout.String(), stderr.String()
}

func goalErrCode(t *testing.T, stderr string) string {
	t.Helper()
	var doc struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &doc); err != nil {
		t.Fatalf("stderr is not an error JSON: %v (%q)", err, stderr)
	}
	return doc.Error.Code
}

var relayedGoalFlags = []string{"--relayed", "--session", "s1", "--quote", "オーナーの発言"}

func TestGoalCommands_AddEditWithdrawListViaRelayed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	doc := runJSON(t, ws, append([]string{"goal", "add", "--statement", "依存を減らす", "--due", "2027-03-31"}, relayedGoalFlags...)...)
	g := doc["goal"].(map[string]any)
	wantKeys := []string{"created_at", "due_date", "id", "statement", "status", "updated_at", "withdraw_reason", "withdrawn_at"}
	if !reflect.DeepEqual(keysOf2(doc), []string{"goal"}) || !reflect.DeepEqual(keysOf2(g), wantKeys) {
		t.Errorf("add output = %v / %v", keysOf2(doc), keysOf2(g))
	}
	if g["id"] != "G-1" || g["status"] != "active" || g["due_date"] != "2027-03-31" {
		t.Errorf("goal = %v", g)
	}
	runJSON(t, ws, "goal", "add", "--statement", "二つ目", "--relayed", "--session", "s2", "--quote", "q")
	edited := runJSON(t, ws, append([]string{"goal", "edit", "G-1", "--statement", "直した", "--clear-due"}, relayedGoalFlags...)...)["goal"].(map[string]any)
	if edited["statement"] != "直した" || edited["due_date"] != nil {
		t.Errorf("edited = %v", edited)
	}
	withdrawn := runJSON(t, ws, append([]string{"goal", "withdraw", "G-1", "--reason", "不要"}, relayedGoalFlags...)...)["goal"].(map[string]any)
	if withdrawn["status"] != "withdrawn" || withdrawn["withdraw_reason"] != "不要" {
		t.Errorf("withdrawn = %v", withdrawn)
	}
	list := func(args ...string) []any {
		return runJSON(t, ws, append([]string{"goal", "list"}, args...)...)["goals"].([]any)
	}
	if n := len(list()); n != 1 {
		t.Errorf("default list = %d, want 1 (active only)", n)
	}
	if n := len(list("--status", "all")); n != 2 {
		t.Errorf("--status all = %d, want 2", n)
	}
	// 作業ログに、オーナーの発言つきで残る。
	log := runJSON(t, ws, "log")
	raw, _ := json.Marshal(log)
	for _, want := range []string{"goal_add", "goal_edit", "goal_withdraw", "オーナーの発言"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("log lacks %q", want)
		}
	}
}

func TestGoalCommands_RejectUnverifiedAndBadUsage(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	runJSON(t, ws, append([]string{"goal", "add", "--statement", "x"}, relayedGoalFlags...)...)
	for name, tc := range map[string]struct {
		args []string
		code string
	}{
		"add without --relayed or a terminal": {[]string{"goal", "add", "--statement", "x"}, "tty_required"},
		"relayed without a quote":             {[]string{"goal", "add", "--statement", "x", "--relayed", "--session", "s", "--quote", " "}, "usage_error"},
		"session without --relayed":           {[]string{"goal", "add", "--statement", "x", "--session", "s"}, "usage_error"},
		"edit without anything to change":     {append([]string{"goal", "edit", "G-1"}, relayedGoalFlags...), "usage_error"},
		"edit with --due and --clear-due":     {append([]string{"goal", "edit", "G-1", "--due", "2027-01-01", "--clear-due"}, relayedGoalFlags...), "usage_error"},
		"edit a missing goal":                 {append([]string{"goal", "edit", "G-9", "--statement", "y"}, relayedGoalFlags...), "not_found"},
		"add an impossible date":              {append([]string{"goal", "add", "--statement", "x", "--due", "2027-02-30"}, relayedGoalFlags...), "validation_failed"},
		"withdraw with a blank reason":        {append([]string{"goal", "withdraw", "G-1", "--reason", " "}, relayedGoalFlags...), "validation_failed"},
		"withdraw without --reason":           {append([]string{"goal", "withdraw", "G-1"}, relayedGoalFlags...), "usage_error"},
		"list with an unknown status":         {[]string{"goal", "list", "--status", "bogus"}, "usage_error"},
		"add without --statement":             {append([]string{"goal", "add"}, relayedGoalFlags...), "usage_error"},
		"edit with a malformed ID":            {append([]string{"goal", "edit", "goal-1", "--statement", "y"}, relayedGoalFlags...), "not_found"},
	} {
		code, _, stderr := goalRun(t, ws, tc.args...)
		if code == 0 {
			t.Errorf("%s: exit 0, want failure", name)
			continue
		}
		if got := goalErrCode(t, stderr); got != tc.code {
			t.Errorf("%s: error code = %q, want %q", name, got, tc.code)
		}
	}
	// どの失敗も目標を増やさず、作業ログも足さない。
	if n := len(runJSON(t, ws, "goal", "list", "--status", "all")["goals"].([]any)); n != 1 {
		t.Errorf("goals = %d, want 1", n)
	}
}

func TestGoalCommands_AttachDetachViaRelayedAndShowReadsTheGoals(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	cid := createForCase(t, ws)
	runJSON(t, ws, append([]string{"goal", "add", "--statement", "依存を減らす"}, relayedGoalFlags...)...)
	runJSON(t, ws, append([]string{"goal", "add", "--statement", "やめる目標"}, relayedGoalFlags...)...)
	doc := runJSON(t, ws, append([]string{"goal", "link", cid, "G-1"}, relayedGoalFlags...)...)
	if doc["attached"] != true || doc["challenge_id"] != cid || doc["goal_id"] != "G-1" {
		t.Errorf("attach output = %v", doc)
	}
	// 付けた後に取り下げた目標のつながりは残り、show に出る。
	runJSON(t, ws, append([]string{"goal", "link", cid, "G-2"}, relayedGoalFlags...)...)
	runJSON(t, ws, append([]string{"goal", "withdraw", "G-2", "--reason", "不要"}, relayedGoalFlags...)...)
	goals := runJSON(t, ws, "show", cid)["goals"].([]any)
	if len(goals) != 2 || goals[0].(map[string]any)["id"] != "G-1" || goals[1].(map[string]any)["status"] != "withdrawn" {
		t.Errorf("show goals = %v", goals)
	}
	if doc := runJSON(t, ws, append([]string{"goal", "unlink", cid, "G-1"}, relayedGoalFlags...)...); doc["attached"] != false {
		t.Errorf("detach output = %v", doc)
	}
	if goals := runJSON(t, ws, "show", cid)["goals"].([]any); len(goals) != 1 {
		t.Errorf("show goals after detach = %v", goals)
	}
	// 作業ログ（課題の log）に、オーナーの発言つきで残る。
	raw, _ := json.Marshal(runJSON(t, ws, "log", cid))
	for _, want := range []string{"goal_attach", "goal_detach", "オーナーの発言"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("log lacks %q", want)
		}
	}
}

func TestGoalCommands_AttachRejectsWithdrawnGoalAndUnverifiedCalls(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	cid := createForCase(t, ws)
	runJSON(t, ws, append([]string{"goal", "add", "--statement", "x"}, relayedGoalFlags...)...)
	runJSON(t, ws, append([]string{"goal", "withdraw", "G-1", "--reason", "r"}, relayedGoalFlags...)...)
	runJSON(t, ws, append([]string{"goal", "add", "--statement", "y"}, relayedGoalFlags...)...)
	for name, tc := range map[string]struct {
		args []string
		code string
	}{
		"withdrawn goal":              {append([]string{"goal", "link", cid, "G-1"}, relayedGoalFlags...), "validation_failed"},
		"missing goal":                {append([]string{"goal", "link", cid, "G-9"}, relayedGoalFlags...), "not_found"},
		"missing challenge":           {append([]string{"goal", "link", "C-99", "G-1"}, relayedGoalFlags...), "not_found"},
		"no --relayed or terminal":    {[]string{"goal", "link", cid, "G-2"}, "tty_required"},
		"blank quote":                 {[]string{"goal", "link", cid, "G-2", "--relayed", "--session", "s", "--quote", " "}, "usage_error"},
		"blank session":               {[]string{"goal", "unlink", cid, "G-2", "--relayed", "--session", " ", "--quote", "q"}, "usage_error"},
		"only the challenge is given": {append([]string{"goal", "link", cid}, relayedGoalFlags...), "usage_error"},
	} {
		code, _, stderr := goalRun(t, ws, tc.args...)
		if code == 0 {
			t.Errorf("%s: exit 0, want failure", name)
			continue
		}
		if got := goalErrCode(t, stderr); got != tc.code {
			t.Errorf("%s: error code = %q, want %q", name, got, tc.code)
		}
	}
	if goals := runJSON(t, ws, "show", cid)["goals"].([]any); len(goals) != 0 {
		t.Errorf("rejected calls wrote links: %v", goals)
	}
}
