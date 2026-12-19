package flow

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 最小のフロー ticket-minimal（S6）の定義・指示文・外せない線の確かめ。

func loadSystemFlow(t *testing.T, id string) *workflow.Workflow {
	t.Helper()
	wf, err := workflow.Load(abs(t, "assets/files/workflows/"+id+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return wf
}

func stepByID(wf *workflow.Workflow, id string) *workflow.Step {
	for _, s := range wf.Steps {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func stepIDs(wf *workflow.Workflow) []string {
	var ids []string
	for _, s := range wf.Steps {
		ids = append(ids, s.ID)
	}
	return ids
}

func readSystemFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := fs.ReadFile(assets.FS, "workflows/"+rel)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func limitOf(wf *workflow.Workflow, name string) (float64, bool) {
	for _, l := range wf.Limits {
		if l.Name == name {
			return l.Value, true
		}
	}
	return 0, false
}

// 外せない線: ticket-v2 と ticket-minimal は、PR を作るステップ・contract_kind: review のレビュー待ち・入れるステップ・人のマージを持つ。
func TestTicketV2AndMinimalKeepThePRReviewAndMergeLine(t *testing.T) { // AC-992d493f・AC-ee92573c・AC-624666bc・AC-80f316e9
	t.Parallel()
	for _, id := range []string{"impl-heavy", "impl-minimal"} {
		wf := loadSystemFlow(t, id)
		if s := stepByID(wf, "publish"); s == nil || s.Kind != "pull-request" {
			t.Errorf("%s: publish = %+v, want a pull-request step", id, s)
		}
		if s := stepByID(wf, "review"); s == nil || s.Kind != "gate" || s.ContractKind != "review" {
			t.Errorf("%s: review = %+v, want a gate with contract_kind: review", id, s)
		}
		for _, name := range []string{"land", "merge"} {
			if s := stepByID(wf, name); s == nil || s.Kind != "pull-request" {
				t.Errorf("%s: %s = %+v, want a pull-request step", id, name, s)
			}
		}
		if s := stepByID(wf, "human-merge"); s == nil || s.Kind != "gate" {
			t.Errorf("%s: human-merge = %+v, want a gate step", id, s)
		}
	}
}

// 複製した直後のフローも、外せない線のステップを持つ。
func TestTicketMinimalCopyKeepsThePRReviewAndMergeLine(t *testing.T) { // AC-e96dc9a6
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("impl-minimal", "")
	wf, err := workflow.Load(filepath.Join(dir, "flow.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if s := stepByID(wf, "review"); s == nil || s.ContractKind != "review" {
		t.Errorf("copy: review = %+v, want contract_kind: review", s)
	}
	for _, name := range []string{"publish", "land", "merge", "human-merge"} {
		if stepByID(wf, name) == nil {
			t.Errorf("copy has no %s step", name)
		}
	}
	f.checkPasses(filepath.Base(dir))
	for _, p := range []string{"ticket-minimal-delegate.md", "ticket-minimal-fix.md"} {
		if _, err := os.Stat(filepath.Join(dir, "prompts", p)); err != nil {
			t.Errorf("copy lacks prompts/%s: %v", p, err)
		}
	}
}

// 外せない線のステップを持たない定義も、ほかに誤りが無ければ検査を通る（定義の検査では断らない）。
func TestDefinitionWithoutPRReviewAndMergeStepsPassesCheck(t *testing.T) { // AC-9b3a446a
	t.Parallel()
	for _, layout := range []string{layoutFile, layoutFolder} {
		t.Run(layout, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			f.usPutFlow(layout, "us-bare", usFlowYAML("us-bare", "ticket-minimal-branch"))
			d := f.checkName("us-bare")
			if !d.OK {
				t.Errorf("check = %s", usProblemsText(d))
			}
		})
	}
}

// システムに ticket-minimal があり、ワークスペースに定義を置かずに flow check が 0 で終わる。
func TestTicketMinimalPassesCheckWithoutAWorkspaceDefinition(t *testing.T) { // AC-dc375597
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.checkPasses("impl-minimal")
}

// 入力の名前と型は impl-heavy と同じ（keep_open_issue を除く。S6 で impl-heavy に足した入力で、impl-minimal は受けない）。
func TestTicketMinimalInputsMatchTicketV2(t *testing.T) { // AC-72d521e6
	t.Parallel()
	v2, minimalWF := loadSystemFlow(t, "impl-heavy"), loadSystemFlow(t, "impl-minimal")
	var heavy []*workflow.Input
	for _, in := range v2.Inputs {
		if in.Name != inputKeepOpenIssue {
			heavy = append(heavy, in)
		}
	}
	if len(heavy) != len(minimalWF.Inputs) {
		t.Fatalf("inputs: v2 (without %s) has %d, minimal has %d", inputKeepOpenIssue, len(heavy), len(minimalWF.Inputs))
	}
	for i, in := range heavy {
		m := minimalWF.Inputs[i]
		if in.Name != m.Name || in.Required != m.Required || *in.Type != *m.Type {
			t.Errorf("input %d: v2 %s %v, minimal %s %v", i, in.Name, *in.Type, m.Name, *m.Type)
		}
	}
	if minimalWF.Input(inputKeepOpenIssue) != nil {
		t.Errorf("impl-minimal declares %s", inputKeepOpenIssue)
	}
}

// 持たないステップ・レビュー待ちより前の llm のステップ。
func TestTicketMinimalHasOnlyTheDelegateAndFixLLMStepsBeforeReview(t *testing.T) { // AC-44786f91・AC-a4dcfdfa
	t.Parallel()
	wf := loadSystemFlow(t, "impl-minimal")
	for _, id := range []string{"analyze", "design", "e2e", "self-review", "commit", "linux-ci"} {
		if stepByID(wf, id) != nil {
			t.Errorf("ticket-minimal has a %s step", id)
		}
	}
	ids := stepIDs(wf)
	reviewAt := slices.Index(ids, "review")
	if reviewAt < 0 {
		t.Fatal("no review step")
	}
	var llms []string
	for _, s := range wf.Steps[:reviewAt] {
		if s.Kind == "llm" {
			llms = append(llms, s.ID)
		}
	}
	slices.Sort(llms)
	if want := []string{"delegate", "fix", "sync-resolve"}; !slices.Equal(llms, want) {
		t.Errorf("llm steps before review = %v, want %v", llms, want)
	}
}

// 作業ブランチの名前は feature/<鍵>-minimal。
func TestTicketMinimalBranchStepNamesTheWorkBranch(t *testing.T) { // AC-b42942eb
	t.Parallel()
	wf := loadSystemFlow(t, "impl-minimal")
	b := stepByID(wf, "branch")
	if b == nil || b.Run != "ticket-minimal-branch" {
		t.Fatalf("branch = %+v, want run: ticket-minimal-branch", b)
	}
	script := abs(t, "assets/files/workflows/scripts/ticket-minimal-branch.sh")
	out, err := exec.Command("bash", script, "--key", "task-121").Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"outcome":"ok","branch":"feature/task-121-minimal"}`; strings.TrimSpace(string(out)) != want {
		t.Errorf("branch script printed %q, want %q", out, want)
	}
	if err := exec.Command("bash", script, "--key", "bad key").Run(); err == nil {
		t.Error("branch script accepted a malformed key")
	}
	w := stepByID(wf, "workspace")
	var branch string
	for _, bd := range w.With {
		if bd.Name == "branch" && bd.Value.Ref != nil {
			branch = bd.Value.Ref.Raw
		}
	}
	if branch != "$steps.branch.branch" {
		t.Errorf("workspace branch = %q, want $steps.branch.branch", branch)
	}
}

var skillCall = regexp.MustCompile("(^|[\\s(`「])/[a-z][a-z0-9-]*")

// delegate・fix の指示文は claude-harness: の名前とスキルの呼び出しを含まず、ステップは agent を書かない。
func TestTicketMinimalPromptsAndStepsDoNotNameHarnessAgentsOrSkills(t *testing.T) { // AC-e2ef78a9・AC-1a2ee8c2
	t.Parallel()
	wf := loadSystemFlow(t, "impl-minimal")
	for _, id := range []string{"delegate", "fix"} {
		s := stepByID(wf, id)
		if s == nil || s.Kind != "llm" {
			t.Fatalf("%s = %+v, want an llm step", id, s)
		}
		if s.Agent != "" {
			t.Errorf("%s writes agent: %q", id, s.Agent)
		}
		p := readSystemFile(t, s.Prompt)
		if strings.Contains(p, "claude-harness:") {
			t.Errorf("%s prompt names claude-harness:", id)
		}
		if m := skillCall.FindString(p); m != "" {
			t.Errorf("%s prompt calls a skill: %q", id, m)
		}
	}
	raw, err := os.ReadFile(abs(t, "assets/files/workflows/impl-minimal.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "agent:") || strings.Contains(string(raw), "claude-harness:") {
		t.Error("impl-minimal.yaml writes agent: or claude-harness:")
	}
}

// delegate の指示文が求めること。
func TestTicketMinimalDelegatePromptInstructions(t *testing.T) {
	t.Parallel()
	p := readSystemFile(t, "prompts/ticket-minimal-delegate.md")
	for ac, terms := range map[string][]string{
		"AC-6a5d636c": {"受入基準の試験は必須"},
		"AC-a2571435": {"試験にできない基準は、理由を付けて「人が確かめる」"},
		"AC-1186566c": {"コミットまで行う"},
		"AC-a6a1acf1": {"push・PR の作成をしない"},
		"AC-82ed8de3": {"ブランチを切り替えない"},
	} {
		ok := false
		for _, line := range strings.Split(p, "\n") {
			all := true
			for _, w := range terms {
				all = all && strings.Contains(line, w)
			}
			ok = ok || all
		}
		if !ok {
			t.Errorf("%s: no line of the delegate prompt has all of %q", ac, terms)
		}
	}
	for _, bad := range []string{"コミットまで行わない", "push してよい", "pushしてよい", "ブランチを切り替えてよい"} {
		if strings.Contains(p, bad) {
			t.Errorf("the delegate prompt contains %q", bad)
		}
	}
}

func transitionTargets(s *workflow.Step) []string {
	var out []string
	var add func(tr *workflow.Transition)
	add = func(tr *workflow.Transition) {
		if tr == nil {
			return
		}
		switch tr.Kind {
		case workflow.TStep, workflow.TGoto, workflow.TGate:
			out = append(out, tr.Target)
		}
		add(tr.Exhausted)
	}
	for _, e := range s.On {
		add(e.T)
	}
	return out
}

// reachable は from から、avoid を通らずに行ける id の集合。
func reachable(wf *workflow.Workflow, from, avoid string) map[string]bool {
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		s := stepByID(wf, cur)
		if s == nil {
			continue
		}
		for _, to := range transitionTargets(s) {
			if to == avoid || seen[to] {
				continue
			}
			seen[to] = true
			queue = append(queue, to)
		}
	}
	return seen
}

// 品質ゲート・CI 待ちを通らずに先へ行く道が無い。
func TestTicketMinimalHasNoPathAroundTheQualityGateOrCIWait(t *testing.T) {
	t.Parallel()
	wf := loadSystemFlow(t, "impl-minimal")
	if r := reachable(wf, "delegate", "quality"); r["publish"] { // AC-c1308acf
		t.Error("publish is reachable from delegate without passing quality")
	}
	if r := reachable(wf, "publish", "ci"); r["review"] { // AC-5bf6c37b
		t.Error("review is reachable from publish without passing ci")
	}
	if got := transitionsOf(stepByID(wf, "publish")); got["opened"] != "step:ci" || got["updated"] != "step:ci" {
		t.Errorf("publish transitions = %v, want opened/updated -> ci", got)
	}
	if q := stepByID(wf, "quality"); q.Run != "repo-quality-gate" {
		t.Errorf("quality run = %q", q.Run)
	}
	if c := stepByID(wf, "ci"); c.Run != "pr-ci-wait" {
		t.Errorf("ci run = %q", c.Run)
	}
}

// 品質ゲート・CI 待ちの戻り。
func TestTicketMinimalQualityAndCITransitions(t *testing.T) {
	t.Parallel()
	wf := loadSystemFlow(t, "impl-minimal")
	assertTransitions(t, stepByID(wf, "quality"), map[string]string{ // AC-86ca1183・AC-329445ae・AC-0d74b794
		"pass":       "step:publish",
		"fail":       "goto:fix limit=rework exhausted=(fail:quality_gate_red)",
		"undeclared": "fail:quality_gate_undeclared",
	})
	assertTransitions(t, stepByID(wf, "ci"), map[string]string{ // AC-de9a078e・AC-900a3e2c・AC-5c8eaf51・AC-728cfa99・AC-551a6048・AC-8415f2cc
		"green":      "step:sync-ci",
		"none":       "step:sync-ci",
		"skipped":    "step:sync-ci",
		"red":        "goto:fix limit=rework exhausted=(fail:ci_red)",
		"red_no_log": "gate:ci-pending",
		"timeout":    "retry:1 exhausted=(gate:ci-pending)",
	})
	for _, c := range []struct{ step, outcome, ref string }{
		{"quality", "fail", "$steps.quality.failure_excerpt"},
		{"ci", "red", "$steps.ci.failure_log_excerpt"},
	} {
		found := false
		for _, e := range stepByID(wf, c.step).On {
			if e.Outcome != c.outcome {
				continue
			}
			for _, b := range e.T.With {
				found = found || (b.Name == "failure" && b.Value.Ref != nil && b.Value.Ref.Raw == c.ref)
			}
		}
		if !found {
			t.Errorf("%s %s does not hand a failure excerpt to fix", c.step, c.outcome)
		}
	}
	if v, ok := limitOf(wf, "rework"); !ok || v != 3 { // AC-1e3b3394
		t.Errorf("limits.rework = %v (%v), want 3", v, ok)
	}
}

// レビュー待ちから後のステップと ci-pending・design-deviation は、重い実装の同じ id のステップと、種類・指示文・遷移が同じ。
// 違ってよいのは、レビュー待ちの後の取り込みを検査に通す 4 つの遷移（land-sync・merge-sync の synced と、land-sync-resolve・merge-sync-resolve の resolved）だけ。
// 重い実装はそこから check-route・確かめのステップ（land-sync-resolved・merge-sync-resolved）へ向かい、最小の実装は従来のまま push の段・取り込みの確かめへ向かう
// （最小の実装には、取り込みのコミットが検査を通らない穴が残る。直さない）。確かめの 2 ステップは最小の側に無いので、比べの対象（最小の側の並び）に入らない。
var minimalSyncDifferences = map[string]map[string][2]string{ // ステップ → 結果 → {重い実装, 最小の実装}
	"land-sync":          {"synced": {"step:check-route", "step:land-push"}},
	"merge-sync":         {"synced": {"step:check-route", "step:merge-push"}},
	"land-sync-resolve":  {"resolved": {"step:land-sync-resolved", "step:land-sync"}},
	"merge-sync-resolve": {"resolved": {"step:merge-sync-resolved", "step:merge-sync"}},
	// 重い実装は land-ci を外し、取り込んだ先頭を決めるステップ ci-decide へ送る（ci-wait-once-before-main S1）。最小の実装は変えない。
	"land-push": {"pushed": {"goto:ci-decide with.head=$steps.land-push.head_sha", "step:land-ci"}},
}

// 重い実装が外した、取り込みの後の CI の起動（land-ci・sync-ci）。最小の実装は持ち続ける（impl-minimal は対象の外）。
var minimalOnlySteps = map[string]bool{"land-ci": true, "sync-ci": true}

func TestTicketMinimalSharesTheStepsFromReviewOnWithTicketV2(t *testing.T) { // AC-318ca80d・AC-6a86eb39・AC-bee3d7db
	t.Parallel()
	v2, minimalWF := loadSystemFlow(t, "impl-heavy"), loadSystemFlow(t, "impl-minimal")
	ids := []string{"ci-pending", "design-deviation"}
	ids = append(ids, stepIDs(minimalWF)[slices.Index(stepIDs(minimalWF), "review"):]...)
	if len(ids) < 18 {
		t.Fatalf("compared only %v", ids)
	}
	for _, id := range ids {
		a, b := stepByID(v2, id), stepByID(minimalWF, id)
		if minimalOnlySteps[id] {
			if a != nil || b == nil {
				t.Errorf("%s: v2 %v, minimal %v (want minimal only)", id, a != nil, b != nil)
			}
			continue
		}
		if a == nil || b == nil {
			t.Errorf("%s: v2 %v, minimal %v", id, a != nil, b != nil)
			continue
		}
		if a.Kind != b.Kind {
			t.Errorf("%s: kind v2 %s, minimal %s", id, a.Kind, b.Kind)
		}
		// respond の指示文は ticket-v2-respond.md、merge-review の指示文は ticket-v2-merge-review.md へ、ticket-v2 だけが移した。
		// ticket-minimal は従来の指示文のまま（ticket-respond-continue.md・ticket-merge-review.md。移すかは別の判断）。出力の型と遷移は比べる。
		if id == "merge-review" {
			if a.Prompt != "prompts/ticket-v2-merge-review.md" || b.Prompt != "prompts/ticket-merge-review.md" {
				t.Errorf("merge-review prompts: v2 %q, minimal %q", a.Prompt, b.Prompt)
			}
		} else if id != "respond" && (a.Prompt != b.Prompt || (a.Prompt != "" && readSystemFile(t, a.Prompt) != readSystemFile(t, b.Prompt))) {
			t.Errorf("%s: prompt differs (%q vs %q)", id, a.Prompt, b.Prompt)
		}
		ta, tb := fullTransitionsOf(a), fullTransitionsOf(b)
		if len(ta) != len(tb) {
			t.Errorf("%s: transitions v2 %v, minimal %v", id, ta, tb)
		}
		for k, v := range ta {
			if diff, ok := minimalSyncDifferences[id][k]; ok {
				if v != diff[0] || tb[k] != diff[1] {
					t.Errorf("%s: on %s v2 %q (want %q), minimal %q (want %q)", id, k, v, diff[0], tb[k], diff[1])
				}
				continue
			}
			if tb[k] != v {
				t.Errorf("%s: on %s v2 %q, minimal %q", id, k, v, tb[k])
			}
		}
	}
	// 確かめのステップは重い実装だけが持つ。
	for _, id := range []string{"land-sync-resolved", "merge-sync-resolved"} {
		if stepByID(v2, id) == nil || stepByID(minimalWF, id) != nil {
			t.Errorf("%s: v2 %v, minimal %v (want v2 only)", id, stepByID(v2, id) != nil, stepByID(minimalWF, id) != nil)
		}
	}
}

// fullTransition は transitionString に、遷移の with・detail・interrupted・note の任意を足した文字列。
func fullTransition(tr *workflow.Transition) string {
	if tr == nil {
		return ""
	}
	s := transitionString(tr)
	for _, b := range tr.With {
		raw := ""
		if b.Value.Ref != nil {
			raw = b.Value.Ref.Raw
		} else {
			raw = fmt.Sprintf("%v", b.Value.Literal)
		}
		s += " with." + b.Name + "=" + raw
	}
	if tr.Detail != nil {
		s += " detail=" + tr.Detail.Raw
	}
	if tr.Interrupted != "" {
		s += " interrupted=" + tr.Interrupted
	}
	if tr.NoteOptional {
		s += " note=optional"
	}
	if tr.Exhausted != nil {
		s += " exhausted_full=(" + fullTransition(tr.Exhausted) + ")"
	}
	return s
}

func fullTransitionsOf(step *workflow.Step) map[string]string {
	out := map[string]string{}
	for _, e := range step.On {
		out[e.Outcome] = fullTransition(e.T)
	}
	return out
}
