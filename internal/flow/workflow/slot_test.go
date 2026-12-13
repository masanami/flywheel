package workflow

import (
	"strings"
	"testing"
)

// slot: <名前> は command と llm のステップに書け、読み取った値を持つ（書かないステップは空。#1968）。
func TestSlotIsReadOnCommandAndLLMSteps(t *testing.T) {
	src := effortsMutate(t, "    effort: $efforts.light\n", "    effort: $efforts.light\n    slot: heavy-check\n")
	src = strings.Replace(src, "    run: tool\n", "    run: tool\n    slot: build-1\n", 1)
	path, scripts := setup(t, "w", src)
	wf, err := LoadAndValidate(path, Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatalf("slot on a command and an llm step must be valid: %v", err)
	}
	got := map[string]bool{}
	for _, s := range wf.Steps {
		if s.Slot != "" {
			got[s.Kind+":"+s.Slot] = true
		}
	}
	if !got["llm:heavy-check"] || !got["command:build-1"] || len(got) != 2 {
		t.Fatalf("slots read = %v", got)
	}
}

// 名前の形に合わない値は検査の誤りになる。
func TestSlotRejectsAnInvalidName(t *testing.T) {
	for _, v := range []string{"Heavy", "a b", "-x", "[a]", `""`} {
		err := check(t, effortsMutate(t, "    effort: $efforts.light\n", "    effort: $efforts.light\n    slot: "+v+"\n"))
		if err == nil || !strings.Contains(err.Error(), "slot") {
			t.Errorf("slot: %s: err = %v, want an error about slot", v, err)
		}
	}
}
