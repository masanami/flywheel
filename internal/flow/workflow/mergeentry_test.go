package workflow

import (
	"strings"
	"testing"
)

// 規則（c-85）: allow_pr_merge: true の llm のステップへ入る遷移は、$steps.<id>.base_kind を値にする select の integration の分岐からだけ。

func init() {
	schemas["target.json"] = `{"type":"object","required":["outcome","base_kind"],"properties":{
		"outcome":{"type":"string","enum":["ok","bad"]},
		"base_kind":{"type":"string","enum":["integration","default"]},
		"other_kind":{"type":"string","enum":["integration","default"]}}}`
}

// mergeEntryBase は、宛先の種類を値にする select の integration の分岐だけから、allow_pr_merge: true の llm のステップ merge へ入る定義。
const mergeEntryBase = `schema: harness.workflow/v1
id: w
limits:
  budget_usd: 5
steps:
  resolve:
    kind: command
    run: tool
    output: schemas/target.json
    on:
      ok: route
      bad: { fail: bad }
  route:
    kind: select
    value: $steps.resolve.base_kind
    on: { integration: merge, default: human }
  merge:
    kind: llm
    prompt: prompts/p.md
    allow_pr_merge: true
    output: schemas/out.json
    budget_usd: 1
    on:
      ok: { done: merged }
      bad: { fail: bad }
  human:
    kind: gate
    type: input
    decider: human
    requested_action: a person merges
    inputs: [merged, stop]
    on:
      merged: { done: merged_by_human }
      stop: { fail: stopped }
`

func mergeEntryMutate(t *testing.T, old, repl string) string {
	t.Helper()
	if n := strings.Count(mergeEntryBase, old); n != 1 {
		t.Fatalf("fragment %q occurs %d times in mergeEntryBase; a mutation must change exactly one place", old, n)
	}
	return strings.Replace(mergeEntryBase, old, repl, 1)
}

// AC-3442668d: 入る遷移が宛先の種類を値にする select の integration の分岐だけの定義は、この規則では誤りにならない。
func TestMergeEntryFromIntegrationBranchOnlyIsValid(t *testing.T) {
	if err := check(t, mergeEntryBase); err != nil {
		t.Fatalf("a definition entered only from the integration branch must be valid: %v", err)
	}
}

// AC-30bf9575: 値の $steps.<id>.base_kind の <id> は resolve でなくてもよく、段の種類も問わない。
func TestMergeEntryAcceptsAnyStepForTheBaseKind(t *testing.T) {
	t.Run("a step that is not named resolve", func(t *testing.T) {
		y := strings.NewReplacer("resolve", "inspect").Replace(mergeEntryBase)
		if err := check(t, y); err != nil {
			t.Fatalf("err = %v, want valid", err)
		}
	})
	t.Run("a step of another kind", func(t *testing.T) {
		// 値を読む段を llm にする（種類を問わない）。
		y := strings.Replace(mergeEntryBase, "  resolve:\n    kind: command\n    run: tool\n    output: schemas/target.json\n",
			"  resolve:\n    kind: llm\n    prompt: prompts/p.md\n    output: schemas/target.json\n    budget_usd: 1\n", 1)
		if y == mergeEntryBase {
			t.Fatal("fixture did not change")
		}
		if err := check(t, y); err != nil {
			t.Fatalf("err = %v, want valid", err)
		}
	})
}

// AC-def5f3b5・AC-5f549fdd: default の分岐から入る遷移は誤り。誤りの文にステップの名前・出どころの select の ID・分岐のキーが入る。
func TestMergeEntryFromDefaultBranchIsRejected(t *testing.T) {
	err := check(t, mergeEntryBase)
	if err != nil {
		t.Fatalf("base: %v", err)
	}
	y := mergeEntryMutate(t, "on: { integration: merge, default: human }", "on: { integration: human, default: merge }")
	err = check(t, y)
	if err == nil {
		t.Fatal("entering from the default branch must be rejected")
	}
	for _, want := range []string{`"merge"`, "steps.route.on.default", "allow_pr_merge"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	}
}

// AC-ac6f359a: 同じ select の integration と default の両方が同じ段へ向く定義は誤り（default からも入る）。
func TestMergeEntryFromBothBranchesIsRejected(t *testing.T) {
	y := mergeEntryMutate(t, "on: { integration: merge, default: human }", "on: { integration: merge, default: merge }")
	err := check(t, y)
	if err == nil {
		t.Fatal("entering from both branches must be rejected")
	}
	for _, want := range []string{`"merge"`, "steps.route.on.default"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "steps.route.on.integration") {
		t.Errorf("err = %v, the integration branch is allowed and must not be reported", err)
	}
}

// AC-c638a53a: ゲートから直に入る遷移は誤り。
func TestMergeEntryFromAGateIsRejected(t *testing.T) {
	y := mergeEntryMutate(t, "      merged: { done: merged_by_human }\n", "      merged: merge\n")
	err := check(t, y)
	if err == nil {
		t.Fatal("entering from a gate must be rejected")
	}
	for _, want := range []string{`"merge"`, "steps.human.on.merged"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	}
}

// ほかのステップ（select でないもの）から入る遷移は誤り。integration の分岐があっても、1 本でも別の遷移があれば誤り。
func TestMergeEntryFromAnotherStepIsRejected(t *testing.T) {
	t.Run("a command step", func(t *testing.T) {
		y := mergeEntryMutate(t, "      ok: route\n      bad: { fail: bad }\n  route:", "      ok: merge\n      bad: { fail: bad }\n  route:")
		err := check(t, y)
		if err == nil || !strings.Contains(err.Error(), "steps.resolve.on.ok") || !strings.Contains(err.Error(), `"merge"`) {
			t.Fatalf("err = %v, want it to name step merge and steps.resolve.on.ok", err)
		}
	})
	t.Run("alongside the integration branch", func(t *testing.T) {
		// resolve からも merge へ入り、route の integration の分岐からも入る。route は到達しないが、検査は入る遷移を数える。
		y := mergeEntryMutate(t, "      ok: route\n", "      ok: merge\n")
		err := check(t, y)
		if err == nil || !strings.Contains(err.Error(), "steps.resolve.on.ok") {
			t.Fatalf("err = %v, want it to name steps.resolve.on.ok", err)
		}
	})
}

// 値が $steps.<id>.base_kind でない select の integration の分岐から入る遷移は誤り（形を見る）。
func TestMergeEntryFromASelectOnAnotherFieldIsRejected(t *testing.T) {
	y := mergeEntryMutate(t, "value: $steps.resolve.base_kind", "value: $steps.resolve.other_kind")
	err := check(t, y)
	if err == nil || !strings.Contains(err.Error(), "steps.route.on.integration") || !strings.Contains(err.Error(), `"merge"`) {
		t.Fatalf("err = %v, want it to name step merge and steps.route.on.integration", err)
	}
}

// AC-ad69e250: 入る遷移が 1 本も無い定義は誤り。誤りの文にステップの名前と、入る遷移が無いことが入る。
func TestMergeEntryWithNoIncomingTransitionIsRejected(t *testing.T) {
	t.Run("the first step", func(t *testing.T) {
		y := `schema: harness.workflow/v1
id: w
limits:
  budget_usd: 5
steps:
  merge:
    kind: llm
    prompt: prompts/p.md
    allow_pr_merge: true
    output: schemas/out.json
    budget_usd: 1
    on:
      ok: { done: merged }
      bad: { fail: bad }
`
		err := check(t, y)
		if err == nil {
			t.Fatal("a first step with allow_pr_merge: true must be rejected")
		}
		for _, want := range []string{`"merge"`, "no transition"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want it to contain %q", err, want)
			}
		}
	})
	t.Run("the first step with only an integration branch looping back to it", func(t *testing.T) {
		// 最初の段は遷移なしで入る。integration の分岐から戻る遷移があっても、実行の始まりが宛先の確かめを通らない。
		y := `schema: harness.workflow/v1
id: w
limits:
  budget_usd: 5
steps:
  merge:
    kind: llm
    prompt: prompts/p.md
    allow_pr_merge: true
    output: schemas/target.json
    budget_usd: 1
    on:
      ok: route
      bad: { fail: bad }
  route:
    kind: select
    value: $steps.merge.base_kind
    on: { integration: merge, default: { done: stopped } }
`
		err := check(t, y)
		if err == nil || !strings.Contains(err.Error(), `"merge"`) || !strings.Contains(err.Error(), "first step") {
			t.Fatalf("err = %v, want it to name step merge as the first step", err)
		}
	})
	t.Run("a step nothing leads to", func(t *testing.T) {
		y := mergeEntryMutate(t, "on: { integration: merge, default: human }", "on: { integration: human, default: human }")
		err := check(t, y)
		if err == nil || !strings.Contains(err.Error(), `"merge"`) || !strings.Contains(err.Error(), "no transition") {
			t.Fatalf("err = %v, want it to name step merge and say no transition enters it", err)
		}
	})
}

// allow_pr_merge が偽・無しの段には、この規則を当てない。
func TestMergeEntryRuleSkipsStepsWithoutAllowPRMerge(t *testing.T) {
	for name, y := range map[string]string{
		"absent": mergeEntryMutate(t, "    allow_pr_merge: true\n", ""),
		"false":  mergeEntryMutate(t, "allow_pr_merge: true", "allow_pr_merge: false"),
	} {
		t.Run(name, func(t *testing.T) {
			// 入る遷移を default の分岐にしても、この規則は何も言わない。
			y = strings.Replace(y, "on: { integration: merge, default: human }", "on: { integration: human, default: merge }", 1)
			if err := check(t, y); err != nil {
				t.Fatalf("err = %v, want valid", err)
			}
		})
	}
}

// integration の分岐は、ステップへの遷移（integration: merge）でも goto（integration: { goto: merge, with: … }）でもよい。
// 見るのは select の値の形と分岐のキーだけ（境界 (b)）。
func TestMergeEntryFromIntegrationBranchWrittenAsGotoIsValid(t *testing.T) {
	y := mergeEntryMutate(t, "on: { integration: merge, default: human }", "on: { integration: { goto: merge }, default: human }")
	if err := check(t, y); err != nil {
		t.Fatalf("a goto from the integration branch must be valid: %v", err)
	}
	// default の分岐が goto でも、入る遷移なら誤り。
	y = mergeEntryMutate(t, "on: { integration: merge, default: human }", "on: { integration: human, default: { goto: merge } }")
	err := check(t, y)
	if err == nil || !strings.Contains(err.Error(), "steps.route.on.default") {
		t.Fatalf("err = %v, want it to name steps.route.on.default", err)
	}
}

// 上書きの付け替えで到達できなくなったステップ（skipped_steps）は、入る遷移が無くても誤りにしない（reachability と同じ扱い）。
func TestMergeEntryRuleSkipsStepsAnOverrideMadeUnreachable(t *testing.T) {
	y := strings.Replace(mergeEntryBase, "steps:\n", "overridable:\n  routes:\n    route.integration: [merge, human]\n  skips: [merge]\nsteps:\n", 1)
	if err := check(t, y); err != nil {
		t.Fatalf("base with overridable: %v", err)
	}
	wf, err := loadRoutes2(t, y, "w", "steps:\n  route: { on: { integration: human } }\n")
	if err != nil {
		t.Fatalf("an override that leaves the allow_pr_merge step unreachable must be valid: %v", err)
	}
	if strings.Join(wf.SkippedSteps, ",") != "merge" {
		t.Fatalf("skipped_steps = %v, want [merge]", wf.SkippedSteps)
	}
}
