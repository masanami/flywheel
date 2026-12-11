package workflow

import (
	"strings"
	"testing"
)

// 規則 7 の例外（internal/flow/README.md「規則 7 の例外」）: with.forbid_default_base がリテラルの true の land に限り、
// with.approved_ref を、直前の llm のステップの出力（$steps.<id>.<欄>）から受けてよい。

const reviewedLandBase = `schema: harness.workflow/v1
id: w
inputs:
  head: { type: string, required: true }
limits:
  again: 2
  budget_usd: 5
steps:
  review:
    kind: llm
    prompt: prompts/p.md
    output: schemas/reviewed.json
    budget_usd: 1
    on:
      approve: land
      reject: { done: rejected }
  land:
    kind: pull-request
    action: land
    with: { pr: 7, base: integration/x, approved_ref: $steps.review.reviewed_head, forbid_default_base: true }
    on:
      landed: { done: landed }
      behind: { done: behind }
      mismatch: { goto: review, limit: again, exhausted: { fail: mismatch } }
      blocked: { done: blocked }
      closed: { fail: closed }
      merged_other: { fail: merged_other }
      base_changed: { fail: base_changed }
      not_confirmed: { fail: not_confirmed }
`

const reviewedRef = "approved_ref: $steps.review.reviewed_head"

func TestRule7ExceptionAcceptsTheReviewedHeadOfThePrecedingLLMStep(t *testing.T) {
	if err := check(t, reviewedLandBase); err != nil {
		t.Fatalf("a land with forbid_default_base: true reading the head of the preceding llm step: %v", err)
	}
}

// rejectsRule7 は定義が規則 7 の誤り（want を含む行に "rule 7" がある）で検査を通らないことを確かめる。
func rejectsRule7(t *testing.T, yaml, want string) {
	t.Helper()
	for _, line := range problemLines(t, check(t, yaml)) {
		if strings.Contains(line, want) && strings.Contains(line, "rule 7") {
			return
		}
	}
	t.Fatalf("no rule 7 problem containing %q: %v", want, check(t, yaml))
}

const mustReadEdge = "steps.land.with.approved_ref: a step that lands the pull request must read it as $edge.<name>"

func TestRule7RejectsTheStepOutputWithoutForbidDefaultBase(t *testing.T) {
	rejectsRule7(t, replaceOnce(t, reviewedLandBase, ", forbid_default_base: true", ""), mustReadEdge)
}

func TestRule7RejectsTheStepOutputWithForbidDefaultBaseFalse(t *testing.T) {
	rejectsRule7(t, replaceOnce(t, reviewedLandBase, "forbid_default_base: true", "forbid_default_base: false"), mustReadEdge)
}

func TestRule7RejectsTheStepOutputWhenForbidDefaultBaseIsAReference(t *testing.T) {
	for name, ref := range map[string]string{"inputs": "$inputs.head", "steps": "$steps.review.flag"} {
		t.Run(name, func(t *testing.T) {
			rejectsRule7(t, replaceOnce(t, reviewedLandBase, "forbid_default_base: true", "forbid_default_base: "+ref), mustReadEdge)
		})
	}
	// 文字列の "true" もリテラルの true ではない。
	t.Run("a string", func(t *testing.T) {
		rejectsRule7(t, replaceOnce(t, reviewedLandBase, "forbid_default_base: true", `forbid_default_base: "true"`), mustReadEdge)
	})
}

func TestRule7ExceptionRejectsTheOutputOfAStepThatIsNotLLM(t *testing.T) {
	// どちらも、land へ入る遷移はその（llm でない）ステップからだけにする。
	for name, c := range map[string]struct{ step, ref string }{
		"command": {`  mid:
    kind: command
    run: tool
    output: schemas/out.json
    on: { ok: land, bad: { done: bad } }
`, "$steps.mid.detail.name"},
		"pull-request": {`  mid:
    kind: pull-request
    action: push
    with: { pr: 7, base: integration/x }
    on:
      pushed: land
      unchanged: land
      rejected: { fail: rejected }
      unavailable: { fail: unavailable }
`, "$steps.mid.head_sha"},
	} {
		t.Run(name, func(t *testing.T) {
			y := replaceOnce(t, reviewedLandBase, "      approve: land\n", "      approve: mid\n")
			y = replaceOnce(t, y, reviewedRef, "approved_ref: "+c.ref)
			y = replaceOnce(t, y, "  land:\n    kind", c.step+"  land:\n    kind")
			rejectsRule7(t, y, `step "mid" is not of kind llm`)
		})
	}
}

func TestRule7ExceptionRejectsAnotherWayIntoTheLandStep(t *testing.T) {
	// review は必ず成功しているので参照の検査は通り、規則 7 だけが落とす。
	t.Run("a command step", func(t *testing.T) {
		y := replaceOnce(t, reviewedLandBase, "      reject: { done: rejected }\n", `      reject: mid
  mid:
    kind: command
    run: tool
    output: schemas/out.json
    on: { ok: land, bad: { done: bad } }
`)
		rejectsRule7(t, y, `steps.mid.on.ok: the transition into "land"`)
	})
	t.Run("a gate", func(t *testing.T) {
		y := replaceOnce(t, reviewedLandBase, "      reject: { done: rejected }\n", `      reject: { gate: ask }
  ask:
    kind: gate
    type: input
    decider: human
    requested_action: decide
    inputs: [go]
    on: { go: land }
`)
		rejectsRule7(t, y, `steps.ask.on.go: the transition into "land"`)
	})
	t.Run("the land step itself", func(t *testing.T) {
		y := replaceOnce(t, reviewedLandBase, "      behind: { done: behind }\n", "      behind: { goto: land, limit: again, exhausted: { done: behind } }\n")
		rejectsRule7(t, y, `steps.land.on.behind: the transition into "land"`)
	})
}

func TestRule7ExceptionRejectsALiteralOrAnInput(t *testing.T) {
	for name, ref := range map[string]string{"literal": `"abc"`, "inputs": "$inputs.head"} {
		t.Run(name, func(t *testing.T) {
			rejectsRule7(t, replaceOnce(t, reviewedLandBase, reviewedRef, "approved_ref: "+ref), mustReadEdge)
		})
	}
}

// 例外の段でも、いまの形（ゲートの解決から $edge で受ける）はそのまま通り、$gate.approved_ref を入れる段以外へは渡せない。
func TestRule7ExceptionStepStillAcceptsTheGateForm(t *testing.T) {
	y := replaceOnce(t, landBase, "approved_ref: $edge.approved_ref }", "approved_ref: $edge.approved_ref, forbid_default_base: true }")
	if err := check(t, y); err != nil {
		t.Fatal(err)
	}
}

// forbid_default_base は真偽値で、真偽値のリテラルを書けるのは land のこの入力だけ（ほかの with はいままでどおり拒否する）。
func TestBooleanLiteralIsOnlyForForbidDefaultBase(t *testing.T) {
	rejects := func(yaml, want string) {
		t.Helper()
		if err := check(t, yaml); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want %q", err, want)
		}
	}
	rejects(replaceOnce(t, reviewedLandBase, "    budget_usd: 1\n", "    budget_usd: 1\n    with: { forbid_default_base: true }\n"),
		"steps.review.with.forbid_default_base: literal must be a string or an integer (got bool)")
	rejects(replaceOnce(t, reviewedLandBase, "pr: 7,", "pr: true,"), "literal must be a string or an integer (got bool)")
	rejects(replaceOnce(t, reviewedLandBase, "forbid_default_base: true", "forbid_default_base: 1"), "takes forbid_default_base as boolean, not integer")
}
