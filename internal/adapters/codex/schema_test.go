package codex

import (
	"encoding/json"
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
