package flow

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
)

// 下書きづくりのフロー spec-draft-v2 を、組み込みの定義のまま偽の claude で走らせる試験。
// 試験の名前の後ろの識別子は docs/features/spec-draft-v2.md の受入基準に対応する。

func (f *fixture) specV2Inputs() []string {
	f.t.Helper()
	brief := filepath.Join(f.root, "brief")
	repo := filepath.Join(f.root, "repo")
	for _, d := range []string{brief, repo} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			f.t.Fatal(err)
		}
	}
	return []string{"draft_file=C-1.md", "brief_file=" + filepath.Join(brief, "b.md"), "brief_dir=" + brief, "repo_dir=" + repo, "challenge_id=C-1"}
}

func (f *fixture) startSpecV2(budget float64) (contractDoc, string, int) {
	f.t.Helper()
	env, out, errb := f.env()
	code := Start(env, StartOptions{Name: SpecDraftV2Flow, Inputs: f.specV2Inputs(), PermissionMode: "auto", DelegatedRun: "R-v2", BudgetUSD: budget})
	return decodeDoc(f.t, out.String()), errb.String(), code
}

func (f *fixture) respondSpecV2() {
	f.respond(1, claudeStructured(map[string]any{"outcome": "ok", "summary": "書いた"}, 1))
	f.respond(2, claudeStructured(map[string]any{"outcome": "ok", "summary": "批評した", "questions": []any{}}, 1))
}

func (f *fixture) runSpecV2() string {
	f.t.Helper()
	f.respondSpecV2()
	d, errOut, code := f.startSpecV2(0)
	if code != ExitOK || d.RunID == nil {
		f.t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
	}
	f.waitState(*d.RunID, "succeeded")
	f.waitRunnerExit(*d.RunID)
	return *d.RunID
}

// AC-4cb9ad0d・AC-10ddd98f・AC-544d0a6c・AC-646e0b9a: critique にだけ、spec-critic・spec-fixer の組み込みの定義が --agents で渡る。
func TestSpecDraftV2PassesTheTwoAgentsToCritiqueOnly(t *testing.T) {
	f := newFixture(t, "5.3.0")
	id := f.runSpecV2()
	if got := f.claudeCalls(); got != 2 {
		t.Fatalf("claude calls = %d, want 2", got)
	}
	if a := f.claudeArgvForStep(id, "write"); slices.Contains(a, "--agents") {
		t.Errorf("write got --agents: %v", a)
	}
	critique := f.claudeArgvForStep(id, "critique")
	if got := agentKeys(t, critique); !slices.Equal(got, []string{"spec-critic", "spec-fixer"}) {
		t.Fatalf("critique --agents keys = %v", got)
	}
	for name, def := range agentsOf(t, critique) {
		if def.Prompt != systemAgentBody(t, name) {
			t.Errorf("%s is not the built-in definition", name)
		}
	}
	for n := 1; n <= 2; n++ {
		for _, a := range f.claudeArgv(n) {
			if strings.Contains(a, "claude-harness:") {
				t.Errorf("call %d has a claude-harness: reference: %.80s", n, a)
			}
		}
	}
}

// placeSpecV2Copy は、組み込みの spec-draft-v2 の定義と 2 つの指示文を、ワークスペースの .flywheel/flows/ へそのまま写す。
// 組み込みのフローは共有の agents/ を見ない（土台の決まり）ので、定義を差し替えるにはフローの写しを置く。
func (f *fixture) placeSpecV2Copy(critiquePrompt string) {
	f.t.Helper()
	for src, dst := range map[string]string{
		"workflows/spec-draft-v2.yaml":                "spec-draft-v2.yaml",
		"workflows/prompts/spec-draft-v2-write.md":    "prompts/spec-draft-v2-write.md",
		"workflows/prompts/spec-draft-v2-critique.md": "prompts/spec-draft-v2-critique.md",
	} {
		b, err := fs.ReadFile(assets.FS, src)
		if err != nil {
			f.t.Fatal(err)
		}
		if critiquePrompt != "" && strings.HasSuffix(dst, "critique.md") {
			b = []byte(critiquePrompt)
		}
		writeFile(f.t, filepath.Join(FlowsDir(f.ws), dst), string(b), 0o644)
	}
}

// AC-ac8e3c37: ワークスペースの同じ名前の定義が、組み込みの定義より先に渡る（フローの写しを置いた場合）。
// 仕様の文面にはフローの写しという条件が無いが、土台（docs/features/subagent-definitions.md）は「組み込みのフローはシステムの定義だけを使い、
// ワークスペースの agents/ は見ない」と決めているので、差し替えるにはフローの写しも置く。この前提の追加は PR の説明の「仕様への指摘」に書き、S2・S3 へ引き継ぐ。
func TestSpecDraftV2WorkspaceAgentReplacesTheBuiltIn(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.placeSpecV2Copy("")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "agents", "spec-critic.md"), agentDef("spec-critic", "ws critic", "WS-CRITIC-BODY\n"), 0o644)
	id := f.runSpecV2()
	got := agentsOf(t, f.claudeArgvForStep(id, "critique"))
	if got["spec-critic"].Prompt != "WS-CRITIC-BODY\n" {
		t.Errorf("spec-critic = %+v, want the workspace definition", got["spec-critic"])
	}
	if got["spec-fixer"].Prompt != systemAgentBody(t, "spec-fixer") {
		t.Error("spec-fixer must stay the built-in definition")
	}
}

// AC-fef7fe24 は【未達（土台の決まりに従った）】: 仕様は「誤りを返し、どのステップも起動しない」だが、土台（docs/features/subagent-definitions.md）は
// 「当面は知らせにし、誤りにして止めない」と決めている。この試験は土台の決まり（名前と指示文の場所を名指しする「知らせ」になり、
// その名前だけが --agents に載らず、実行は始まる）を固定するもので、AC-fef7fe24 を満たした証拠ではない。PR の説明の「仕様への指摘」と対応表で未達と書く。
func TestSpecDraftV2UnknownMentionIsANoticeAndIsNotPassed(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.placeSpecV2Copy("批評は @spec-critic と @no-such-agent に任せる。\n")
	code, doc := f.checkJSON("spec-draft-v2")
	d := doc.Definitions[0]
	if code != ExitOK || !d.OK || len(d.Problems) != 0 {
		t.Fatalf("exit %d ok %v problems %+v", code, d.OK, d.Problems)
	}
	if !hasNotice(d, filepath.Join(FlowsDir(f.ws), "prompts", "spec-draft-v2-critique.md"), 1, "@no-such-agent") {
		t.Errorf("notices = %+v", d.Notices)
	}
	id := f.runSpecV2()
	if got := agentKeys(t, f.claudeArgvForStep(id, "critique")); !slices.Equal(got, []string{"spec-critic"}) {
		t.Errorf("critique --agents keys = %v, want only spec-critic", got)
	}
}

// AC-913b5452: 上限額が足りずに止まると、実行は失敗で終わる（spec-draft と同じ）。
func TestSpecDraftV2FailsWhenTheBudgetRunsOut(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.respondSpecV2()
	d, errOut, code := f.startSpecV2(0.1)
	if d.RunID == nil {
		t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
	}
	got := f.waitState(*d.RunID, "failed")
	f.waitRunnerExit(*d.RunID)
	// 起動の失敗・step_error など、予算と関係のない理由の失敗では通らないよう、止まった理由が上限額であることまで確かめる。
	if got.Steps == nil || len(*got.Steps) == 0 {
		t.Fatalf("no steps (%s)", got.Summary)
	}
	last := (*got.Steps)[len(*got.Steps)-1]
	if last.Step != "write" || last.Outcome == nil || *last.Outcome != "budget_exhausted" {
		t.Errorf("last step = %+v, want write with budget_exhausted", last)
	}
}

// AC-42bd220f・AC-913b5452: spec-draft-v2 は下書きづくりのフローとして扱われ、予算の上限で止まったら失敗で終える。
func TestSpecDraftV2IsASpecDraftFlow(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{"spec-draft-v2": true, "spec-draft": true, "spec-draft-codex": true, "spec-draft-v3": false, "impl-heavy": false} {
		if got := IsSpecDraftFlow(name); got != want {
			t.Errorf("IsSpecDraftFlow(%q) = %v, want %v", name, got, want)
		}
	}
	if !failsOnBudget(SpecDraftV2Flow) {
		t.Error("spec-draft-v2 must fail when the budget runs out")
	}
}
