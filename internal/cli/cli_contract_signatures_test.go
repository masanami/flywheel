package cli

// 既存コマンドの公開引数の期待値。実行結果を検査するテストから独立した契約。
func expectedCLISignatures(group string) map[string][]ifAPISignature {
	switch group {
	case "base":
		return map[string][]ifAPISignature{
			"answer":              {{minPositional: 1, required: contractKeys("answer"), oneOf: nil}},
			"approve":             {{minPositional: 1, required: contractKeys(""), oneOf: nil}, {minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"classify":            {{minPositional: 1, required: contractKeys("priority"), oneOf: nil}},
			"complete-direct":     {{minPositional: 1, required: contractKeys("artifact"), oneOf: nil}},
			"create":              {{minPositional: 0, required: contractKeys("title"), oneOf: nil}},
			"edit":                {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"goal add":            {{minPositional: 0, required: contractKeys("statement"), oneOf: nil}},
			"settings set":        {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"goal link":           {{minPositional: 2, required: contractKeys(""), oneOf: nil}},
			"goal unlink":         {{minPositional: 2, required: contractKeys(""), oneOf: nil}},
			"goal edit":           {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"goal list":           {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"goal withdraw":       {{minPositional: 1, required: contractKeys("reason"), oneOf: nil}},
			"hold":                {{minPositional: 1, required: contractKeys("question"), oneOf: nil}},
			"ingest":              {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"init":                {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"list":                {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"log":                 {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"mark-read":           {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"op add":              {{minPositional: 1, required: contractKeys("kind summary"), oneOf: nil}},
			"plan":                {{minPositional: 1, required: contractKeys(""), oneOf: []string{"file/stdin"}}},
			"priority":            {{minPositional: 2, required: contractKeys(""), oneOf: nil}},
			"provisional confirm": {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"provisional correct": {{minPositional: 1, required: contractKeys("text"), oneOf: nil}},
			"provisional list":    {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"reject":              {{minPositional: 1, required: contractKeys("reason"), oneOf: nil}, {minPositional: 1, required: contractKeys("reason"), oneOf: nil}},
			"show":                {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"status":              {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"submit":              {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"task mark-done":      {{minPositional: 1, required: contractKeys("pr"), oneOf: nil}},
			"task set-flow":       {{minPositional: 1, required: contractKeys("operation reason"), oneOf: nil}},
			"verify":              {{minPositional: 1, required: contractKeys("result"), oneOf: nil}},
			"update":              {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"version":             {{minPositional: 0, required: contractKeys(""), oneOf: nil}},

			"connectors add-flow-operation": {{minPositional: 0, required: contractKeys("connector flow"), oneOf: nil}},
		}
	case "ingest":
		return map[string][]ifAPISignature{
			"bind":      {{minPositional: 2, required: contractKeys(""), oneOf: nil}},
			"ingest":    {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"mark-read": {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"unbind":    {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
		}
	case "auto":
		return map[string][]ifAPISignature{
			"budget":     {{minPositional: 1, required: contractKeys("impl-usd"), oneOf: nil}},
			"classify":   {{minPositional: 0, required: contractKeys("auto"), oneOf: nil}},
			"cycle":      {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"plan":       {{minPositional: 0, required: contractKeys("auto"), oneOf: nil}},
			"run":        {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"runs":       {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"slot clear": {{minPositional: 1, required: contractKeys(""), oneOf: nil}},
			"verify":     {{minPositional: 0, required: contractKeys("auto"), oneOf: nil}},
		}
	case "learning":
		return map[string][]ifAPISignature{
			"benchmark results": {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"dep add":           {{minPositional: 2, required: contractKeys(""), oneOf: nil}},
			"dep rm":            {{minPositional: 2, required: contractKeys(""), oneOf: nil}},
			"improve":           {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"learn":             {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"metrics":           {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"metrics flows":     {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"op exec":           {{minPositional: 0, required: contractKeys(""), oneOf: nil}},
			"withdraw":          {{minPositional: 1, required: contractKeys("reason"), oneOf: nil}},
		}
	default:
		panic("unknown CLI contract group")
	}
}
