package main

import (
	"bytes"
	"encoding/json"
	"github.com/masanami/flywheel/internal/view"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// AC-125: 生成し直した結果とコミット済みの types.gen.ts に差があれば落ちる。
func TestCommittedTypesAreUpToDate(t *testing.T) {
	want, err := generateAll()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "..", "..", "web", "src", "api", "types.gen.ts")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v（`go generate ./internal/view` で生成する）", err)
	}
	if string(got) != string(want) {
		t.Errorf("web/src/api/types.gen.ts が生成結果と違う。`go generate ./internal/view` で生成し直す")
	}
}

type inner struct {
	A int `json:"a"`
}

type sample struct {
	Name    string            `json:"name"`
	Opt     string            `json:"opt,omitempty"`
	Ptr     *string           `json:"ptr"`
	List    []inner           `json:"list"`
	PtrList []*float64        `json:"ptr_list"`
	Nested  *inner            `json:"nested"`
	Raw     any               `json:"raw"`
	RawJSON json.RawMessage   `json:"raw_json"`
	Bare    int               `json:",omitempty"`
	M       map[string]string `json:"m"`
	Dash    string            `json:"-"`
}

func TestGenerateMapsTagsPointersSlicesNested(t *testing.T) {
	src, err := Generate([]reflect.Type{reflect.TypeOf(sample{})})
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	for _, want := range []string{
		"export interface sample {",
		"  name: string;",
		"  opt?: string;",
		"  ptr: string | null;",
		"  list: inner[];",
		"  ptr_list: (number | null)[];",
		"  nested: inner | null;",
		"  raw: unknown;",
		"  raw_json: unknown;",
		"  Bare?: number;",
		"  m: Record<string, string>;",
		"export interface inner {\n  a: number;",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("出力に %q が無い:\n%s", want, s)
		}
	}
	if strings.Contains(s, "  -:") || strings.Contains(s, "Dash") {
		t.Errorf("タグの無い・`-` のフィールドが出ている:\n%s", s)
	}
}

func TestGenerateRejectsExportedFieldWithoutTag(t *testing.T) {
	type bad struct{ X int }
	if _, err := Generate([]reflect.Type{reflect.TypeOf(bad{})}); err == nil {
		t.Error("json タグの無い公開フィールドはエラーにする")
	}
}

func TestRootsCoverCLIResponses(t *testing.T) {
	var names []string
	for _, r := range roots {
		names = append(names, r.Name())
	}
	for _, w := range []string{"StatusResponse", "ListResponse", "ShowResponse", "RunsResponse"} {
		found := false
		for _, n := range names {
			found = found || n == w
		}
		if !found {
			t.Errorf("%s が生成の起点に無い", w)
		}
	}
}

// 閉集合の値の一覧が、view.ClosedSets のすべての値を順序どおりに生成物へ出す。
func TestGenerateAllWritesClosedSets(t *testing.T) {
	src, err := generateAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, cs := range view.ClosedSets() {
		if len(cs.Codes) == 0 {
			t.Errorf("%s が空", cs.Name)
		}
		want := "export const " + cs.Name + " = [\n"
		for _, c := range cs.Codes {
			want += "  \"" + c + "\",\n"
		}
		want += "] as const;\n"
		if !strings.Contains(string(src), want) {
			t.Errorf("生成物に次のブロックが無い:\n%s", want)
		}
	}
}

func TestGenerateNullableSliceTag(t *testing.T) {
	type withNull struct {
		A []string `json:"a" ts:"nullable"`
		B []string `json:"b"`
		C *string  `json:"c" ts:"nullable"`
	}
	src, err := Generate([]reflect.Type{reflect.TypeOf(withNull{})})
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	for _, want := range []string{"  a: string[] | null;", "  b: string[];", "  c: string | null;"} {
		if !strings.Contains(s, want) {
			t.Errorf("出力に %q が無い:\n%s", want, s)
		}
	}
	if strings.Contains(s, "| null | null") {
		t.Errorf("null が重なっている:\n%s", s)
	}
}

func runIn(t *testing.T, args ...string) (code int, stdout, stderr string, dir string) {
	t.Helper()
	dir = t.TempDir()
	t.Chdir(dir)
	var so, se bytes.Buffer
	code = run(args, &so, &se)
	return code, so.String(), se.String(), dir
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRunHelpPrintsUsageToStdoutWithoutFiles(t *testing.T) {
	for _, flagArg := range []string{"-h", "--help"} {
		code, so, se, dir := runIn(t, flagArg)
		if code != 0 || !strings.Contains(so, "使い方") || se != "" || countFiles(t, dir) != 0 {
			t.Errorf("%s: code=%d stdout=%q stderr=%q files=%d", flagArg, code, so, se, countFiles(t, dir))
		}
	}
	code, so, _, dir := runIn(t, "a.ts", "--help")
	if code != 0 || !strings.Contains(so, "使い方") || countFiles(t, dir) != 0 {
		t.Errorf("a.ts --help: code=%d stdout=%q", code, so)
	}
}

func TestRunRejectsUnknownFlagsAndExtraArgsWithoutFiles(t *testing.T) {
	for _, args := range [][]string{{"-x"}, {"-"}, {"a.ts", "b.ts"}, {"a.ts", "-x"}} {
		code, so, se, dir := runIn(t, args...)
		if code == 0 || so != "" || !strings.Contains(se, "使い方") || countFiles(t, dir) != 0 {
			t.Errorf("%v: code=%d stdout=%q stderr=%q files=%d", args, code, so, se, countFiles(t, dir))
		}
	}
}

func TestRunWritesGeneratedOutputToGivenPathAndDefault(t *testing.T) {
	want, err := generateAll()
	if err != nil {
		t.Fatal(err)
	}
	code, _, _, dir := runIn(t, "out.ts")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	got, err := os.ReadFile(filepath.Join(dir, "out.ts"))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("out.ts differs (err=%v)", err)
	}

	dir = t.TempDir()
	t.Chdir(dir)
	if err := os.MkdirAll(filepath.Join("web", "src", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	var so, se bytes.Buffer
	if code := run(nil, &so, &se); code != 0 {
		t.Fatalf("default: code=%d stderr=%q", code, se.String())
	}
	got, err = os.ReadFile(filepath.Join(dir, "web", "src", "api", "types.gen.ts"))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("default output differs (err=%v)", err)
	}
}

func TestChatWaitingTypes(t *testing.T) {
	src, err := generateAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`export interface ChatWaitingRequest {
  returned?: boolean;
  waiting: ChatWaitingItem[] | null;
}`,
		`export interface ChatWaitingItem {
  challenge_id: string | null;
  challenge_title: string | null;
  key: string;
  kind_label: string;
}`} {
		if !strings.Contains(string(src), want) {
			t.Errorf("missing %s", want)
		}
	}
}
