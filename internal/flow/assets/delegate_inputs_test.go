package assets_test

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"gopkg.in/yaml.v3"
)

// 同梱の定義のゲートのうち、逸脱の待ち（design-deviation・implement-deviation）だけが、任せるモードの SV が先に答えてよい入力として
// delegate_inputs: [follow-decision] を持つ（AC-ff6847d7）。review-human をはじめ、ほかの人あてのゲートは持たない（AC-57aa0140）。
func TestBundledDefinitions_DelegateInputsOnTheDeviationGatesOnly(t *testing.T) {
	entries, err := fs.ReadDir(assets.FS, "workflows")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".yaml" {
			continue
		}
		var def struct {
			Steps map[string]struct {
				Kind           string   `yaml:"kind"`
				DelegateInputs []string `yaml:"delegate_inputs"`
			} `yaml:"steps"`
		}
		if err := yaml.Unmarshal(readEmbedded(t, e.Name()), &def); err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		for id, st := range def.Steps {
			isDeviation := id == "design-deviation" || id == "implement-deviation"
			switch {
			case isDeviation:
				counts[id]++
				if len(st.DelegateInputs) != 1 || st.DelegateInputs[0] != "follow-decision" {
					t.Errorf("%s: %s delegate_inputs = %v, want [follow-decision]", e.Name(), id, st.DelegateInputs)
				}
			case len(st.DelegateInputs) > 0:
				t.Errorf("%s: %s must not delegate any input (got %v)", e.Name(), id, st.DelegateInputs)
			}
			if strings.HasPrefix(id, "review-human") && len(st.DelegateInputs) > 0 {
				t.Errorf("%s: %s is a human review gate and must not be delegated", e.Name(), id)
			}
		}
	}
	if counts["design-deviation"] != 5 || counts["implement-deviation"] != 2 {
		t.Errorf("deviation gates found = %v, want design-deviation in 5 definitions and implement-deviation in 2", counts)
	}
}

// AC-74dae3be: implement-deviation で SV が follow-decision を答えると、run は実装の続きのステップ（implement-fix）へ進み、
// 添え書き（$gate.note）が渡る。行き先は解く口（approve）に依らず、定義の遷移で決まる。
func TestBundledDefinitions_ImplementDeviationFollowDecisionGoesToImplementFix(t *testing.T) {
	found := 0
	for _, name := range []string{"impl.yaml", "impl-codex.yaml"} {
		var def struct {
			Steps map[string]struct {
				On map[string]yaml.Node `yaml:"on"`
			} `yaml:"steps"`
		}
		if err := yaml.Unmarshal(readEmbedded(t, name), &def); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		st, ok := def.Steps["implement-deviation"]
		if !ok {
			t.Errorf("%s: implement-deviation が無い", name)
			continue
		}
		found++
		var tr struct {
			Goto string            `yaml:"goto"`
			With map[string]string `yaml:"with"`
		}
		node := st.On["follow-decision"]
		if err := node.Decode(&tr); err != nil {
			t.Errorf("%s: follow-decision: %v", name, err)
			continue
		}
		if tr.Goto != "implement-fix" || tr.With["failure"] != "$gate.note" {
			t.Errorf("%s: follow-decision = %+v, want goto implement-fix with failure=$gate.note", name, tr)
		}
	}
	if found != 2 {
		t.Errorf("implement-deviation found in %d definitions, want 2", found)
	}
}
