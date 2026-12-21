package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// prepareSchema adapts Flywheel's original output schema to Codex's strict
// structured-output subset. The original schema is separately compiled and
// remains the authority for acceptance (including conditional constraints).
type preparedSchema struct {
	wire     json.RawMessage
	original map[string]any
	compiled *jsonschema.Schema
}

type noExternalSchema struct{}

func (noExternalSchema) Load(url string) (any, error) {
	return nil, fmt.Errorf("external schema reference not allowed: %s", url)
}

func prepareSchema(raw json.RawMessage) (*preparedSchema, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	orig, ok := doc.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("output schema must be an object")
	}
	comp := jsonschema.NewCompiler()
	comp.UseLoader(noExternalSchema{})
	const url = "https://flywheel.invalid/codex-output.json"
	if err := comp.AddResource(url, doc); err != nil {
		return nil, err
	}
	full, err := comp.Compile(url)
	if err != nil {
		return nil, err
	}
	wire, err := schemaSubset(orig)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	return &preparedSchema{wire: encoded, original: orig, compiled: full}, nil
}

func schemaSubset(src map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range src {
		switch k {
		case "$schema", "if", "then", "else", "allOf", "not", "dependentRequired", "dependentSchemas", "default", "uniqueItems":
			// Unsupported constraints are still checked against the original.
		case "properties", "$defs", "definitions":
			nodes, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s must be an object", k)
			}
			built := map[string]any{}
			required := requiredNames(src)
			names := make([]string, 0, len(nodes))
			for name, n := range nodes {
				child, ok := n.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("unsupported property schema %q", name)
				}
				sub, err := schemaSubset(child)
				if err != nil {
					return nil, err
				}
				if k == "properties" {
					names = append(names, name)
					if !required[name] && (name == "question_title" && len(child) == 1 && child["description"] != nil || name == "request_decision_changed" && len(child) == 0) {
						// 型を問わない任意の見出しは、strict の生成時には各候補に型が必要。
						// 受信時は元のスキーマで検査し、文字列以外の扱いは呼び出し側に任せる。
						sub = map[string]any{"anyOf": []any{
							map[string]any{"type": "string"}, map[string]any{"type": "number"}, map[string]any{"type": "boolean"},
							map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, map[string]any{"type": "null"},
						}}
						if child["description"] != nil {
							sub["description"] = child["description"]
						}
					} else if !required[name] {
						sub = map[string]any{"anyOf": []any{sub, map[string]any{"type": "null"}}}
					}
				}
				built[name] = sub
			}
			out[k] = built
			if k == "properties" {
				if src["additionalProperties"] != false {
					return nil, fmt.Errorf("codex structured output requires a closed object schema")
				}
				sort.Strings(names)
				out["required"] = names
			}
		case "required":
			// emitted from properties
		case "items":
			if child, ok := v.(map[string]any); ok {
				sub, err := schemaSubset(child)
				if err != nil {
					return nil, err
				}
				out[k] = sub
			} else {
				out[k] = v
			}
		case "anyOf", "oneOf":
			branches, ok := v.([]any)
			if !ok {
				return nil, fmt.Errorf("%s must be an array", k)
			}
			arr := []any{}
			for _, b := range branches {
				ch, ok := b.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("unsupported schema branch")
				}
				sub, err := schemaSubset(ch)
				if err != nil {
					return nil, err
				}
				arr = append(arr, sub)
			}
			out["anyOf"] = arr // full validation preserves oneOf exclusivity
		default:
			out[k] = v
		}
	}
	return out, nil
}
func requiredNames(schema map[string]any) map[string]bool {
	m := map[string]bool{}
	if values, ok := schema["required"].([]any); ok {
		for _, v := range values {
			if name, ok := v.(string); ok {
				m[name] = true
			}
		}
	}
	return m
}

func (s *preparedSchema) normalizeAndCheck(text string) (string, error) {
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(text)))
	if err != nil {
		return "", err
	}
	// Codex requires every key; null stands for an absent optional value.
	// Keep required nulls intact, so the original validation cannot be bypassed.
	pruneOptionalNulls(s.original, v)
	if err := s.compiled.Validate(v); err != nil {
		return "", err
	}
	raw, err := json.Marshal(v)
	return string(raw), err
}
func pruneOptionalNulls(schema map[string]any, value any) {
	switch data := value.(type) {
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		req := requiredNames(schema)
		for k, v := range data {
			child, ok := props[k].(map[string]any)
			if !ok {
				continue
			}
			if v == nil && !req[k] {
				delete(data, k)
				continue
			}
			pruneOptionalNulls(child, v)
		}
	case []any:
		if child, ok := schema["items"].(map[string]any); ok {
			for _, v := range data {
				pruneOptionalNulls(child, v)
			}
		}
	}
}
