package codex

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStructuredSchemaKeepsOriginalValidation(t *testing.T) {
	p, err := prepareSchema(json.RawMessage(`{
		"type":"object","additionalProperties":false,
		"properties":{"outcome":{"type":"string","enum":["yes","no"]},"reason":{"type":"string"}},
		"required":["outcome"],
		"if":{"properties":{"outcome":{"const":"yes"}}},"then":{"required":["reason"]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(p.wire, &wire); err != nil {
		t.Fatal(err)
	}
	if _, ok := wire["if"]; ok {
		t.Fatal("unsupported conditional sent")
	}
	if len(wire["required"].([]any)) != 2 {
		t.Fatal("strict schema must require all keys")
	}
	got, err := p.normalizeAndCheck(`{"outcome":"no","reason":null}`)
	if err != nil || got != `{"outcome":"no"}` {
		t.Fatalf("got %s, %v", got, err)
	}
	if _, err := p.normalizeAndCheck(`{"outcome":"yes","reason":null}`); err == nil {
		t.Fatal("original conditional validation was lost")
	}
	if _, err := p.normalizeAndCheck(`{"outcome":"yes","reason":"ok"}`); err != nil {
		t.Fatal(err)
	}
}

// Codex の strict な構造化出力は uniqueItems を 400 で断るので写さず、元のスキーマでの確かめで守る。
func TestPrepareSchemaDropsUniqueItemsButStillChecksIt(t *testing.T) {
	s, err := prepareSchema(json.RawMessage(`{"type":"object","additionalProperties":false,"required":["ids"],"properties":{"ids":{"type":"array","uniqueItems":true,"items":{"type":"string"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(s.wire), "uniqueItems") {
		t.Errorf("wire schema still has uniqueItems: %s", s.wire)
	}
	if _, err := s.normalizeAndCheck(`{"ids":["a","a"]}`); err == nil {
		t.Error("duplicate items passed the original schema check")
	}
}

func TestOptionalQuestionTitleWireTypes(t *testing.T) {
	p, err := prepareSchema(json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"question_title":{"description":"短い判断内容"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Properties map[string]struct {
			AnyOf []struct {
				Type string `json:"type"`
			} `json:"anyOf"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(p.wire, &wire); err != nil {
		t.Fatal(err)
	}
	types := map[string]bool{}
	for _, branch := range wire.Properties["question_title"].AnyOf {
		types[branch.Type] = true
	}
	for _, typ := range []string{"string", "number", "array", "null"} {
		if !types[typ] {
			t.Errorf("missing %s in %s", typ, p.wire)
		}
	}
	for _, value := range []string{`"やり直すか"`, "123", `["案"]`, "null", `{"unexpected":true}`} {
		if _, err := p.normalizeAndCheck(`{"question_title":` + value + `}`); err != nil {
			t.Error(err)
		}
	}
}
