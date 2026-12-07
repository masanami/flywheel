package invoker

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// claude の構造化出力は最上位の allOf・anyOf・oneOf を拒む（API Error: 400 tools.N.custom.input_schema:
// input_schema does not support oneOf, allOf, or anyOf at the top level）。J5 の出力の型は最上位に allOf と
// if/then を持つので、claude へ渡す前に外す。入れ子のものと、ほかのキーは残す。
func TestClaudeWireSchema_StripsTopLevelCompositionOnly(t *testing.T) {
	raw := []byte(`{"type":"object","properties":{"a":{"anyOf":[{"type":"string"},{"type":"null"}]}},"required":["a"],"additionalProperties":false,"allOf":[{"if":{},"then":{}}],"anyOf":[{}],"oneOf":[{}],"not":{},"if":{"properties":{}},"then":{"required":["a"]},"else":{}}`)
	var got map[string]any
	if err := json.Unmarshal([]byte(claudeWireSchema(raw)), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"allOf", "anyOf", "oneOf", "not", "if", "then", "else"} {
		if _, ok := got[k]; ok {
			t.Errorf("top-level %s left", k)
		}
	}
	for _, k := range []string{"type", "properties", "required", "additionalProperties"} {
		if _, ok := got[k]; !ok {
			t.Errorf("%s dropped", k)
		}
	}
	a := got["properties"].(map[string]any)["a"].(map[string]any)
	if _, ok := a["anyOf"]; !ok {
		t.Errorf("nested anyOf dropped: %v", a)
	}
}

func TestClaudeWireSchema_UnchangedWhenNothingToStripOrUnreadable(t *testing.T) {
	for _, raw := range []string{`{"type":"object","properties":{}}`, `not json`, `[]`, ``} {
		if got := claudeWireSchema([]byte(raw)); got != raw {
			t.Errorf("%q -> %q", raw, got)
		}
	}
}

// 判断の呼び出しと委譲の引数の --json-schema は、最上位の合成を外した形になる。
func TestBuildArgs_JSONSchemaHasNoTopLevelComposition(t *testing.T) {
	schema := []byte(`{"type":"object","properties":{},"additionalProperties":false,"allOf":[{"if":{},"then":{}}]}`)
	check := func(name string, args []string) {
		t.Helper()
		for i, a := range args {
			if a == "--json-schema" {
				var doc map[string]any
				if err := json.Unmarshal([]byte(args[i+1]), &doc); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if _, ok := doc["allOf"]; ok {
					t.Errorf("%s: allOf left: %s", name, args[i+1])
				}
				return
			}
		}
		t.Fatalf("%s: --json-schema missing", name)
	}
	check("judgment", buildArgs(core.JudgmentLaunchInput{SessionID: "s", OutputSchema: schema, MaxBudgetUSD: 1}))
	check("delegate", buildDelegateArgs(core.DelegateLaunchInput{SessionID: "s", OutputSchema: schema, MaxBudgetUSD: 1}))
}

// #1576: 印の付いた欄は、プロバイダへ渡す型で値の制約を持たない（任意の欄の不備で出力の全体を拒まない）。
func TestRelaxAdvisorySchema_StripsOnlyTheValueConstraintsOfMarkedProperties(t *testing.T) {
	t.Parallel()
	in := []byte(`{"type":"object","required":["verdict"],"additionalProperties":false,"properties":{
		"verdict":{"type":"string","enum":["a"]},
		"brief":{"type":["object","null"],"x-flywheel-advisory":true,"required":["t"],"additionalProperties":false,
			"properties":{"t":{"type":"string","maxLength":1,"enum":["x"],"description":"d"}}}}}`)
	var got, want any
	if err := json.Unmarshal([]byte(claudeWireSchema(in)), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"type":"object","required":["verdict"],"additionalProperties":false,"properties":{
		"verdict":{"type":"string","enum":["a"]},
		"brief":{"type":["object","null"],"additionalProperties":false,"properties":{"t":{"type":"string","description":"d"}}}}}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wire = %v, want %v", got, want)
	}
}
