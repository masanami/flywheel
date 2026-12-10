package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

func contentHashOut(content string) ContractLaunchOutput {
	return contractOut(ContractStateRunning, nil, func(st *ContractStatus) {
		st.Definition = &ContractDefinition{Source: FlowDefinitionSourceBuiltin, SHA256: strings.Repeat("a", 64), ContentSHA256: content}
	})
}

// AC-e64b39bf: 契約の出力に definition.content_sha256 があれば、同じ値を contract_run.definition_content_sha256 へ写す。
// 後の読みに欄が無い・値が壊れているときは、記録を消さない。
func TestContractContentHash_IsCopiedToTheContractRun(t *testing.T) {
	t.Parallel()
	f := newFlowContractFixture(t, "")
	sum := strings.Repeat("e", 64)
	f.client.startOut = contentHashOut(sum)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		return f.queryString(t, `SELECT definition_content_sha256 FROM contract_run`).String
	}
	if got := read(); got != sum {
		t.Fatalf("definition_content_sha256 = %q, want %q", got, sum)
	}
	f.client.queue = []ContractLaunchOutput{contentHashOut(""), contentHashOut("not-a-hash"), contractOut(ContractStateRunning, nil, nil)}
	for range 3 {
		f.poll(t)
	}
	if got := read(); got != sum {
		t.Errorf("definition_content_sha256 after reads without it = %q, want %q", got, sum)
	}
	if got := f.queryString(t, `SELECT definition_source || '|' || definition_sha256 FROM contract_run`).String; got != "builtin|"+strings.Repeat("a", 64) {
		t.Errorf("definition columns = %q", got)
	}
}

// AC-888cd88d: 契約の出力に definition.content_sha256 が無ければ、列は NULL。ほかの 2 列はこれまでどおり写す。
func TestContractContentHash_IsNullWithoutTheField(t *testing.T) {
	t.Parallel()
	for name, out := range map[string]ContractLaunchOutput{
		"definition without content_sha256": contentHashOut(""),
		"no definition":                     contractOut(ContractStateRunning, nil, nil),
		"broken value":                      contentHashOut(strings.Repeat("Z", 64)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFlowContractFixture(t, "")
			f.client.startOut = out
			if _, err := f.start(t); err != nil {
				t.Fatal(err)
			}
			if got := f.queryString(t, `SELECT definition_content_sha256 FROM contract_run`); got.Valid {
				t.Errorf("definition_content_sha256 = %q, want NULL", got.String)
			}
		})
	}
}

// 版 65・66 の書き出し（contract_run に definition_content_sha256 が無い）は、その列を NULL として読み込める。
func TestContractContentHash_ImportOfOlderExportsReadsTheColumnAsNull(t *testing.T) {
	t.Parallel()
	src, ws := newWorkspaceStore(t)
	coretest.FillAllTables(t, ws)
	data, _, err := src.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{65, 66} {
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		doc["schema_version"] = version
		tables := doc["tables"].(map[string]any)
		rows := tables["contract_run"].([]any)
		if len(rows) == 0 {
			t.Fatal("the filled store has no contract_run rows")
		}
		for _, r := range rows {
			delete(r.(map[string]any), "definition_content_sha256")
		}
		if version == 65 {
			delete(tables, "request_document")
			delete(doc["sequences"].(map[string]any), "request_document")
		}
		legacy, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		dst, _ := newWorkspaceStore(t)
		if got, err := dst.Import(context.Background(), legacy); err != nil || got != version {
			t.Fatalf("version %d: Import = %d, %v", version, got, err)
		}
		if n := countRows(t, dst, `SELECT COUNT(*) FROM contract_run`); n != int64(len(rows)) {
			t.Errorf("version %d: contract_run rows = %d, want %d", version, n, len(rows))
		}
		if n := countRows(t, dst, `SELECT COUNT(*) FROM contract_run WHERE definition_content_sha256 IS NOT NULL`); n != 0 {
			t.Errorf("version %d: rows with a content hash = %d, want 0", version, n)
		}
	}
}

// 版 65・66 の書き出しの contract_run に null の行があれば、読み込みは ErrValidation で返す（列を補う処理で panic しない）。
func TestContractContentHash_ImportOfAnOlderExportWithANullRowIsInvalid(t *testing.T) {
	t.Parallel()
	src, _ := newWorkspaceStore(t)
	data, _, err := src.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{65, 66} {
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		doc["schema_version"] = version
		tables := doc["tables"].(map[string]any)
		tables["contract_run"] = []any{nil}
		if version == 65 {
			delete(tables, "request_document")
			delete(doc["sequences"].(map[string]any), "request_document")
		}
		legacy, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		dst, _ := newWorkspaceStore(t)
		if _, err := dst.Import(context.Background(), legacy); !errors.Is(err, ErrValidation) {
			t.Errorf("version %d: Import err = %v, want ErrValidation", version, err)
		}
	}
}
