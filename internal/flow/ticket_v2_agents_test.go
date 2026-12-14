package flow

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var ticketV2Agents = []string{"attestation-verifier", "claim-advocate", "code-reviewer", "design-deviation-verifier", "design-reviewer", "finding-verifier", "pr-comment-classifier"}

// agentKeys は、起動の引数の --agents の鍵（無ければ nil）。
func agentKeys(t *testing.T, argv []string) []string {
	t.Helper()
	var keys []string
	for k := range agentsOf(t, argv) {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// ticket-v2 の self-review（3 回目の起動）と implement（2 回目）の --agents の鍵。
// AC-ed1ff0f1・AC-3b7208bd
func TestTicketV2RunPassesTheMentionedAgentsToSelfReviewAndImplement(t *testing.T) {
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	f.reviewWait(f.startV2())
	if got, want := agentKeys(t, f.claudeArgv(3)), []string{"code-reviewer", "design-reviewer", "finding-verifier"}; !slices.Equal(got, want) {
		t.Errorf("self-review --agents keys = %v, want %v", got, want)
	}
	if got, want := agentKeys(t, f.claudeArgv(2)), []string{"attestation-verifier", "design-deviation-verifier"}; !slices.Equal(got, want) {
		t.Errorf("implement --agents keys = %v, want %v", got, want)
	}
	for name, body := range agentsOf(t, f.claudeArgv(3)) {
		if body.Prompt != systemAgentBody(t, name) {
			t.Errorf("self-review --agents %s is not the system definition", name)
		}
	}
}

// AC-73f74d18: flywheel flow check ticket-v2 は終了コード 0 で通る。
// AC-1956958c: いまの組み込みのフロー（ticket-v2 を含む）は検査を通り notices は空。
func TestCheckTicketV2PassesWithNoNotices(t *testing.T) {
	f := newFixture(t, "5.3.0")
	if code, doc := f.checkJSON("impl-heavy"); code != ExitOK || len(doc.Definitions) != 1 || !doc.Definitions[0].OK || len(doc.Definitions[0].Notices) != 0 {
		t.Errorf("exit %d: %+v", code, doc)
	}
	found := false
	for _, n := range embeddedNames() {
		found = found || n == "impl-heavy"
	}
	if !found {
		t.Error("embeddedNames lacks ticket-v2")
	}
}

// AC-a3ef3c79・AC-42aad6f5: ticket-v2 の複製の agents/ と origin/agents/ に、7 つの定義が、システムの定義とバイト単位で同じに写る。
// AC-fcc52ae9: 何も変えずに検査にかけると通り、notices は空。
func TestTicketV2CopyCarriesTheAgentDefinitions(t *testing.T) {
	f := newFixture(t, "5.3.0")
	name, dir := f.editCopy(nil)
	want := map[string]string{}
	for _, a := range ticketV2Agents {
		want[a+".md"] = systemAgentFile(t, a)
	}
	for _, sub := range []string{"agents", filepath.Join("origin", "agents")} {
		if got := filesUnder(t, filepath.Join(dir, sub)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", sub, keysOfStrings(got), keysOfStrings(want))
		}
	}
	if d := f.checkName(name); !d.OK || len(d.Notices) != 0 {
		t.Errorf("ok %v problems %+v notices %+v", d.OK, d.Problems, d.Notices)
	}
}

// AC-e66ac723・AC-65c440a9: 複製の agents/code-reviewer.md を書き換えると、その複製の実行の self-review の --agents の値と content_sha256 が変わる。
func TestTicketV2CopyRewrittenReviewerReachesTheRunAndTheHash(t *testing.T) {
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	name, dir := f.editCopy(nil)
	before := f.workspaceContentSHA(name)
	const body = "書き換えた中身（試験用）\n"
	writeFile(t, filepath.Join(dir, "agents", "code-reviewer.md"), agentDef("code-reviewer", "rewritten reviewer", body), 0o644)
	if after := f.workspaceContentSHA(name); after == before {
		t.Errorf("content_sha256 did not change: %s", after)
	}
	f.checkPasses(name)
	f.reviewWait(f.startV2Named(name))
	got := agentsOf(t, f.claudeArgv(3))
	if got["code-reviewer"].Prompt != strings.TrimSpace(body) && got["code-reviewer"].Prompt != body {
		t.Errorf("code-reviewer --agents prompt = %q, want the rewritten body", got["code-reviewer"].Prompt)
	}
	if got["design-reviewer"].Prompt != systemAgentBody(t, "design-reviewer") {
		t.Errorf("design-reviewer was not carried unchanged")
	}
}

// AC-19b9dfa4: いまの標準（ticket）の実行の起動の引数に --agents が無い。
func TestTicketRunDoesNotPassAgents(t *testing.T) {
	for step, argv := range stepArgv(t, false) {
		if slices.Contains(argv, "--agents") {
			t.Errorf("ticket %s has --agents: %v", step, argv)
		}
	}
}

// AC-46e6751b・AC-fbc3a5ae: respond（5 回目の起動）の --agents の鍵は pr-comment-classifier と claim-advocate の 2 つだけで、定義はシステムのもの。
// respond が pushed を返して quality が通ったあと、レビュー待ちへ戻るまでにレビューのステップ（self-review）は始まらない。
func TestTicketV2RespondRunPassesOnlyTheClassifierAndTheAdvocateAndSkipsSelfReview(t *testing.T) {
	t.Parallel()
	f, id := v2ToReview(t)
	selfReviewsBefore := countStarted(f.lightEvents(id).started, "self-review")
	before := f.originHead()
	f.setPR("OPEN", before, "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "pushed", "summary": "直した", "human_question": ""}, 0.5))
	writeFile(t, filepath.Join(f.fdir, "responses", "5.run"),
		"echo responded > respond.txt && git add respond.txt && git commit -q -m 'fix: respond' && git push -q origin HEAD:"+f.branch+"\n", 0o644)
	f.respondByResume(id)
	f.reviewWait(id)
	if got, want := agentKeys(t, f.claudeArgv(5)), []string{"claim-advocate", "pr-comment-classifier"}; !slices.Equal(got, want) {
		t.Errorf("respond --agents keys = %v, want %v", got, want)
	}
	for name, body := range agentsOf(t, f.claudeArgv(5)) {
		if body.Prompt != systemAgentBody(t, name) {
			t.Errorf("respond --agents %s is not the system definition", name)
		}
	}
	if n := countStarted(f.lightEvents(id).started, "self-review"); n != selfReviewsBefore {
		t.Errorf("self-review started %d times, want %d (none after respond)", n, selfReviewsBefore)
	}
}

func countStarted(started []string, step string) int {
	n := 0
	for _, s := range started {
		if s == step {
			n++
		}
	}
	return n
}
