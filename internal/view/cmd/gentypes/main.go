// gentypes は internal/view の型から TypeScript の型（web/src/api/types.gen.ts）を書き出す。
// 生成専用・テスト専用で、本番のバイナリには含めない。標準ライブラリだけを使う。
//
// 使い方: go run ./internal/view/cmd/gentypes [<書き出し先>]
// 書き出し先を省くと web/src/api/types.gen.ts（実行時の作業ディレクトリからの相対）へ書く。
// ふつうは go generate ./internal/view で呼ぶ。-h・--help は使い方を標準出力に出して終わる。
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	"github.com/masanami/flywheel/internal/view"
)

// roots は生成の起点。CLI と同じ形の既存の応答（status・list・show・runs。`log` は画面が読まないので外した。#1659）と、
// server が定めた fleet の応答（workspaces）・SSE の通知（workspace_changed）。
// server が新しく定める応答の型は、それを足すチケットが view に型を置いてからここへ足す。
var roots = []reflect.Type{
	reflect.TypeOf(view.StatusResponse{}),
	reflect.TypeOf(view.ListResponse{}),
	reflect.TypeOf(view.ShowResponse{}),
	reflect.TypeOf(view.RunsResponse{}),
	reflect.TypeOf(view.WorkspaceList{}),
	reflect.TypeOf(view.WorkspaceChanged{}),
	reflect.TypeOf(view.ListCardResponse{}),
	reflect.TypeOf(view.ShowCardResponse{}),
	reflect.TypeOf(view.NeedsHumanResponse{}),
	reflect.TypeOf(view.QuestionsResponse{}),
	reflect.TypeOf(view.RunReportResponse{}),
	reflect.TypeOf(view.ApprovalSummaryResponse{}),
	reflect.TypeOf(view.ChallengeSpecResponse{}),
	reflect.TypeOf(view.CycleStatus{}),
	reflect.TypeOf(view.CycleScopeRequest{}),
	reflect.TypeOf(view.CycleStarted{}),
	reflect.TypeOf(view.CycleStart{}),
	reflect.TypeOf(view.ReleaseOnlyStart{}),
	reflect.TypeOf(view.TreeResponse{}),
	reflect.TypeOf(view.FlowMetricsResponse{}),
	reflect.TypeOf(view.BeforeStartMetricsResponse{}),
	reflect.TypeOf(view.SettingsResponse{}),
	reflect.TypeOf(view.SettingsUpdateRequest{}),
	reflect.TypeOf(view.SettingsUpdateResponse{}),
	reflect.TypeOf(view.PrioritiesResponse{}),
	reflect.TypeOf(view.ChatResponse{}),
	reflect.TypeOf(view.ChatRuntimeInfo{}),
	reflect.TypeOf(view.ChatPostRequest{}),
	reflect.TypeOf(view.ChatWaitingRequest{}),
	reflect.TypeOf(view.ChatPostResponse{}),
	reflect.TypeOf(view.ChatCompactRequest{}),
	reflect.TypeOf(view.ChatCompactResponse{}),
	reflect.TypeOf(view.ChatPromptAnswerRequest{}),
	reflect.TypeOf(view.ChatSessionsResponse{}),
	reflect.TypeOf(view.ChatTranscriptResponse{}),
	reflect.TypeOf(view.InitResponse{}),
	reflect.TypeOf(view.SupervisorAction{}),
	reflect.TypeOf(view.SupervisePhase{}),
	reflect.TypeOf(view.HoldAnswerRequest{}),
	reflect.TypeOf(view.HoldAnswerRequestItem{}),
	reflect.TypeOf(view.HoldAnswerResponse{}),
	reflect.TypeOf(view.OperationAnswerUIRequest{}),
	reflect.TypeOf(view.OperationAnswerUIResponse{}),
	reflect.TypeOf(view.IngestRequest{}),
	reflect.TypeOf(view.RejectRequest{}),
	reflect.TypeOf(view.RejectResponse{}),
	reflect.TypeOf(view.PassRequest{}),
	reflect.TypeOf(view.PassResponse{}),
	reflect.TypeOf(view.SurveyRequest{}),
	reflect.TypeOf(view.SurveyResponse{}),
	reflect.TypeOf(view.OperationNotice{}),
	reflect.TypeOf(view.IngestAcceptedResponse{}),
	reflect.TypeOf(view.CycleStopRequest{}),
	reflect.TypeOf(view.CycleStopResponse{}),
	reflect.TypeOf(view.GoalAddRequest{}),
	reflect.TypeOf(view.GoalResponse{}),
	reflect.TypeOf(view.GoalEditRequest{}),
	reflect.TypeOf(view.GoalWithdrawRequest{}),
	reflect.TypeOf(view.NoticesResponse{}),
	reflect.TypeOf(view.ProvisionalDecisionResponse{}),
	reflect.TypeOf(view.ProvisionalDecisionsResponse{}),
	reflect.TypeOf(view.ProvisionalDecisionsAllResponse{}),
	reflect.TypeOf(view.ProvisionalConfirmRequest{}),
	reflect.TypeOf(view.ProvisionalConfirmResponse{}),
	reflect.TypeOf(view.ProvisionalCorrectRequest{}),
	reflect.TypeOf(view.GoalListResponse{}),
	reflect.TypeOf(view.FlowListResponse{}),
	reflect.TypeOf(view.FlowDetailResponse{}),
	reflect.TypeOf(view.FlowCopyResponse{}),
	reflect.TypeOf(view.BenchmarkSetListResponse{}),
	reflect.TypeOf(view.BenchmarkStatusResponse{}),
	reflect.TypeOf(view.BenchmarkResultsResponse{}),
	reflect.TypeOf(view.FlowSaveResponse{}),
}

const header = "// このファイルは生成物。編集しない。`go generate ./internal/view` で書き出す。\n" +
	"// 正本は internal/view の構造体（json タグ）と、view.ClosedSets（core の閉集合の値と、view の承認の見出し）。\n"

const defaultOut = "web/src/api/types.gen.ts"

const usage = `使い方: go run ./internal/view/cmd/gentypes [<書き出し先>]

internal/view の型から TypeScript の型を書き出す。
書き出し先を省くと ` + defaultOut + `（実行時の作業ディレクトリからの相対）へ書く。
ふつうは go generate ./internal/view で呼ぶ。
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run は args（os.Args[1:]）を生成より前に検査し、終了コードを返す。
// -h・--help は使い方を stdout へ出して 0。ほかの - で始まる引数と 2 つ以上の引数は使い方を stderr へ出して 2。
// どれもファイルを書かない。
func run(args []string, stdout, stderr io.Writer) int {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			_, _ = fmt.Fprint(stdout, usage)
			return 0
		}
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			_, _ = fmt.Fprintf(stderr, "gentypes: unknown flag: %s\n%s", a, usage)
			return 2
		}
	}
	if len(args) > 1 {
		_, _ = fmt.Fprintf(stderr, "gentypes: 引数が多すぎる（書き出し先は 1 つだけ）: %d 個\n%s", len(args), usage)
		return 2
	}
	out := defaultOut
	if len(args) == 1 {
		out = args[0]
	}
	src, err := generateAll()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "gentypes:", err)
		return 1
	}
	if err := os.WriteFile(out, src, 0o644); err != nil {
		_, _ = fmt.Fprintln(stderr, "gentypes:", err)
		return 1
	}
	return 0
}

// generateAll は roots の型と閉集合の一覧を合わせた生成物の全体を返す。
func generateAll() ([]byte, error) {
	src, err := Generate(roots)
	if err != nil {
		return nil, err
	}
	return appendClosedSets(src, view.ClosedSets()), nil
}

type generator struct {
	seen  map[reflect.Type]bool
	order []reflect.Type
}

// Generate は roots から到達できる構造体を TypeScript の interface として書き出す。
// 出力は決定的（起点の順に深さ優先で、先に見つけた型から並べる）。
func Generate(rootTypes []reflect.Type) ([]byte, error) {
	g := &generator{seen: map[reflect.Type]bool{}}
	var buf bytes.Buffer
	buf.WriteString(header)
	for _, r := range rootTypes {
		if err := g.visit(r); err != nil {
			return nil, err
		}
	}
	for _, t := range g.order {
		body, err := g.iface(t)
		if err != nil {
			return nil, err
		}
		buf.WriteString("\n")
		buf.WriteString(body)
	}
	return buf.Bytes(), nil
}

// appendClosedSets は閉集合の値の一覧を定数として末尾へ書き出す。
func appendClosedSets(src []byte, sets []view.ClosedSet) []byte {
	var buf bytes.Buffer
	buf.Write(src)
	for _, cs := range sets {
		buf.WriteString("\nexport const " + cs.Name + " = [\n")
		for _, c := range cs.Codes {
			q, _ := json.Marshal(c)
			fmt.Fprintf(&buf, "  %s,\n", q)
		}
		buf.WriteString("] as const;\n")
	}
	return buf.Bytes()
}

func (g *generator) visit(t reflect.Type) error {
	for t.Kind() == reflect.Ptr || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	if t.Kind() == reflect.Map {
		return g.visit(t.Elem())
	}
	if t.Kind() != reflect.Struct || g.seen[t] {
		return nil
	}
	if t.Name() == "" {
		return fmt.Errorf("無名の構造体は写せない: %s", t)
	}
	g.seen[t] = true
	g.order = append(g.order, t)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if _, _, skip := jsonName(f); skip {
			continue
		}
		if err := g.visit(f.Type); err != nil {
			return err
		}
	}
	return nil
}

// jsonName は json タグからキー名と omitempty を返す。タグが無い・`-` のフィールドは skip。
func jsonName(f reflect.StructField) (name string, omit, skip bool) {
	if !f.IsExported() {
		return "", false, true
	}
	tag, ok := f.Tag.Lookup("json")
	if !ok || tag == "-" {
		return "", false, true
	}
	parts := strings.Split(tag, ",")
	for _, p := range parts[1:] {
		if p == "omitempty" || p == "omitzero" {
			omit = true
		}
	}
	if parts[0] == "" {
		// encoding/json は名前が空なら Go のフィールド名をキーにする。
		return f.Name, omit, false
	}
	return parts[0], omit, false
}

func (g *generator) iface(t reflect.Type) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "export interface %s {\n", t.Name())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, omit, skip := jsonName(f)
		if skip {
			if _, ok := f.Tag.Lookup("json"); f.IsExported() && !ok {
				return "", fmt.Errorf("%s.%s: json タグが無い", t.Name(), f.Name)
			}
			continue
		}
		ts, err := tsType(f.Type)
		if err != nil {
			return "", fmt.Errorf("%s.%s: %w", t.Name(), f.Name, err)
		}
		// 配列が null になりうる欄（Go では nil のスライス）には `ts:"nullable"` を付ける。
		if f.Tag.Get("ts") == "nullable" && !strings.HasSuffix(ts, " | null") {
			ts += " | null"
		}
		opt := ""
		if omit {
			opt = "?"
		}
		fmt.Fprintf(&b, "  %s%s: %s;\n", name, opt, ts)
	}
	b.WriteString("}\n")
	return b.String(), nil
}

var rawMessage = reflect.TypeOf(json.RawMessage(nil))

func tsType(t reflect.Type) (string, error) {
	if t == rawMessage {
		return "unknown", nil
	}
	switch t.Kind() {
	case reflect.Ptr:
		inner, err := tsType(t.Elem())
		if err != nil {
			return "", err
		}
		return inner + " | null", nil
	case reflect.String:
		return "string", nil
	case reflect.Bool:
		return "boolean", nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number", nil
	case reflect.Interface:
		return "unknown", nil
	case reflect.Slice, reflect.Array:
		inner, err := tsType(t.Elem())
		if err != nil {
			return "", err
		}
		if strings.Contains(inner, " ") {
			inner = "(" + inner + ")"
		}
		return inner + "[]", nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return "", fmt.Errorf("キーが文字列でない map は写せない: %s", t)
		}
		inner, err := tsType(t.Elem())
		if err != nil {
			return "", err
		}
		return "Record<string, " + inner + ">", nil
	case reflect.Struct:
		return t.Name(), nil
	}
	return "", fmt.Errorf("写せない型: %s", t)
}
