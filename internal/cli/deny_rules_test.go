package cli

import (
	"slices"
	"testing"

	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/invoker"
)

// 既定ブランチへの git push の拒否は、plugin 形態の委譲（invoker）とフローの llm のステップ（flow/engine）で同じ規則にする
// （flow は invoker を import しないので定義が 2 つある）。分からないときの扱い（main と master）も揃える。
func TestPushDenyRulesMatchBetweenInvokerAndFlow(t *testing.T) {
	for _, def := range []string{"", "main", "master", "trunk", "a(b)", "it's"} {
		a, b := invoker.PushDenyRules(def), engine.PushDenyRules(def)
		if !slices.Equal(a, b) {
			t.Errorf("default %q: invoker %q != flow %q", def, a, b)
		}
	}
	for _, def := range []string{"", "a(b)"} {
		if got := invoker.PushDenyRules(def); !slices.Contains(got, "Bash(git push * master)") || !slices.Contains(got, "Bash(git push * main)") {
			t.Errorf("unknown default %q must deny main and master: %q", def, got)
		}
	}
}
