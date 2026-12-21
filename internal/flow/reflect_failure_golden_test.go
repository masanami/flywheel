package flow

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 失敗で終わる実行の契約の出力（failedReflectCases の 6 件の実出力）を internal/flow/testdata/failed_contract/<ケース名>.json に固定する。
// internal/cli/reflect_failure_chain_test.go が同じファイルを入力に、invoker の読み取りと core の記録まで通す。
// 書き直すとき: FLYWHEEL_UPDATE_GOLDEN=1 go test ./internal/flow/ -run TestFailedReflectContractOutputsMatchTheGolden

var (
	goldenTimeRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$`)
	goldenHexRE  = regexp.MustCompile(`\b(?:[0-9a-f]{64}|[0-9a-f]{40})\b`)
)

// normalizeContractForGolden は、実行ごとに変わる値を安定した固定値へ置き換える（置き換えの規則はここだけ）。
//   - 欄 run_id → "RUN-ID"。時刻（RFC 3339）の文字列 → "TIME"。文字列の中の 40 桁・64 桁の 16 進（SHA・ハッシュ）→ "HASH"。
//   - ステップの seq（記録の通し番号）→ 0。費用（cost_usd）の数 → 0。
//   - 欄 graph（フローの定義の形。実行によらず、定義を変えるたびに揺れる）は落とす。
//
// failure は置き換えない（reason・step_summary・output_tail をそのまま固定する）。
func normalizeContractForGolden(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			switch {
			case k == "graph":
				continue
			case k == "failure":
				out[k] = e
			case k == "run_id" && e != nil:
				out[k] = "RUN-ID"
			case k == "seq" || k == "cost_usd":
				if _, ok := e.(float64); ok {
					out[k] = 0
				} else {
					out[k] = e
				}
			default:
				out[k] = normalizeContractForGolden(e)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalizeContractForGolden(e)
		}
		return out
	case string:
		if goldenTimeRE.MatchString(x) {
			return "TIME"
		}
		return goldenHexRE.ReplaceAllString(x, "HASH")
	}
	return v
}

func goldenName(caseName string) string {
	return strings.ReplaceAll(caseName, "/", "_") + ".json"
}

func TestFailedReflectContractOutputsMatchTheGolden(t *testing.T) {
	for _, c := range failedReflectCases() {
		t.Run(c.name, func(t *testing.T) {
			f, id := c.run(t)
			d := waitEnd(f, id)
			if d.State != "failed" {
				t.Fatalf("state = %s, want failed", d.State)
			}
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			var generic any
			if err := json.Unmarshal(raw, &generic); err != nil {
				t.Fatal(err)
			}
			got, err := json.MarshalIndent(normalizeContractForGolden(generic), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			if strings.Contains(string(got), f.repo) {
				t.Errorf("the normalized output still holds a run-specific path %s", f.repo)
			}
			path := filepath.Join("testdata", "failed_contract", goldenName(c.name))
			if os.Getenv("FLYWHEEL_UPDATE_GOLDEN") == "1" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("no golden (FLYWHEEL_UPDATE_GOLDEN=1 で作る): %v", err)
			}
			if !bytes.Equal(want, got) {
				t.Errorf("the contract output differs from %s (FLYWHEEL_UPDATE_GOLDEN=1 で書き直す)\n--- golden\n%s\n--- got\n%s", path, want, got)
			}
		})
	}
}
