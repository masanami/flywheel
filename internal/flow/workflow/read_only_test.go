package workflow

import (
	"strings"
	"testing"
)

// read_only: true は llm のステップにだけ書け、読み取った値を持つ（書かないステップは false）。
func TestReadOnlyIsReadOnAnLLMStep(t *testing.T) {
	path, scripts := setup(t, "w", effortsMutate(t, "    effort: $efforts.light\n", "    effort: $efforts.light\n    read_only: true\n"))
	wf, err := LoadAndValidate(path, Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatalf("read_only on an llm step must be valid: %v", err)
	}
	if !wf.Step("a").ReadOnly {
		t.Error("step a ReadOnly = false, want true")
	}
	if wf.Step("b").ReadOnly {
		t.Error("step b ReadOnly = true, want false")
	}
}

// read_only: false は書いても検査を通り、値は false。
func TestReadOnlyFalseIsValid(t *testing.T) {
	path, scripts := setup(t, "w", effortsMutate(t, "    effort: $efforts.light\n", "    effort: $efforts.light\n    read_only: false\n"))
	wf, err := LoadAndValidate(path, Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatalf("read_only: false must be valid: %v", err)
	}
	if wf.Step("a").ReadOnly {
		t.Error("step a ReadOnly = true, want false")
	}
}

// AC-6a2200f6・AC-0c4c297c: llm 以外のステップに書く・値が真偽値でない定義は検査の誤りになる。
func TestReadOnlyRejects(t *testing.T) {
	for _, c := range []struct {
		name     string
		old, new string
		want     string
	}{
		{"on a command step", "    run: tool\n", "    run: tool\n    read_only: true\n", "read_only is only allowed on an llm step"},
		{"on a command step with false", "    run: tool\n", "    run: tool\n    read_only: false\n", "read_only is only allowed on an llm step"},
		{"string value", "    effort: $efforts.light\n", "    effort: $efforts.light\n    read_only: \"yes\"\n", "read_only must be true or false"},
		{"quoted true", "    effort: $efforts.light\n", "    effort: $efforts.light\n    read_only: \"true\"\n", "read_only must be true or false"},
		{"number value", "    effort: $efforts.light\n", "    effort: $efforts.light\n    read_only: 1\n", "read_only must be true or false"},
		{"list value", "    effort: $efforts.light\n", "    effort: $efforts.light\n    read_only: [true]\n", "read_only must be true or false"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := check(t, effortsMutate(t, c.old, c.new))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
			if strings.Contains(c.name, "command step") && strings.Contains(err.Error(), "unknown key") {
				t.Errorf("the read_only key is reported twice: %v", err)
			}
		})
	}
}
