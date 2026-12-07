package core

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 出力の型を足したのに一覧へ足し忘れると、実物の API の試験（make schema-real）がその型を確かめないまま通る。
// core のコードが OutputSchema へ入れる関数が、すべて一覧に現れることを確かめる。
func TestOutputSchemasCoverEveryCallSite(t *testing.T) {
	catalog, err := os.ReadFile("output_schemas.go")
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	assigned := regexp.MustCompile(`\bOutputSchema:\s+(\w+)\(`)
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range assigned.FindAllSubmatch(src, -1) {
			seen++
			// j2ExpandOutputSchemaFor・j5OutputSchemaForExpected は、引数なしの形の名前を含む。
			if !strings.Contains(string(catalog), string(m[1])+"(") {
				t.Errorf("%s passes %s() as an output schema, but OutputSchemas() does not list it", f, m[1])
			}
		}
	}
	if seen == 0 {
		t.Fatal("no OutputSchema call site found; the pattern is stale")
	}
}
