package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ポジションのファイルの優先度の節の読み出し。ファイルの中身は架空のもの。

func prioritiesWorkspace(t *testing.T, agentJSON string, files map[string]string) *Store {
	t.Helper()
	st := newStoreForTest(t)
	ws := st.Workspace()
	if agentJSON != "" {
		if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(agentJSON), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		p := filepath.Join(ws, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

const prioPosition = "# ポジション: 例\n\n## 1. 担当\n\n本文\n\n## 5. 優先度の判定規則（P0〜P2）\n\n- **P0**: 壊れているもの\n- **P1**: 重点\n\n### 補足\n\n- P2: 半年以内に困るもの\n\n## 6. 関係\n\n別の節\n"

func TestReadPriorities_FindsSectionByHeadingWordAndStopsAtSameLevel(t *testing.T) {
	st := prioritiesWorkspace(t, `{"position_file": "positions/example.md"}`, map[string]string{"positions/example.md": prioPosition})
	got, err := st.ReadPriorities()
	if err != nil {
		t.Fatal(err)
	}
	if got.State != PrioritiesOK {
		t.Fatalf("State = %q, want ok", got.State)
	}
	if got.Heading != "5. 優先度の判定規則（P0〜P2）" {
		t.Errorf("Heading = %q", got.Heading)
	}
	if !strings.Contains(got.Body, "- **P0**: 壊れているもの") || !strings.Contains(got.Body, "### 補足") || !strings.Contains(got.Body, "P2: 半年以内") {
		t.Errorf("Body = %q, want the section including its subsection", got.Body)
	}
	if strings.Contains(got.Body, "別の節") || strings.Contains(got.Body, "6. 関係") {
		t.Errorf("Body = %q, must stop at the next same-level heading", got.Body)
	}
}

func TestReadPriorities_IgnoresHeadingsInsideCodeFences(t *testing.T) {
	body := "## 例\n\n```\n## 優先度（コードの中）\n```\n\n## 優先度\n\n- P3: 本物\n"
	st := prioritiesWorkspace(t, `{"position_file": "p.md"}`, map[string]string{"p.md": body})
	got, err := st.ReadPriorities()
	if err != nil {
		t.Fatal(err)
	}
	if got.State != PrioritiesOK || got.Heading != "優先度" || !strings.Contains(got.Body, "P3: 本物") {
		t.Errorf("got %+v", got)
	}
}

func TestReadPriorities_NoSectionOrEmptySection(t *testing.T) {
	for name, body := range map[string]string{
		"no heading": "## 1. 担当\n\n本文\n",
		"empty":      "## 優先度\n\n## 次\n\n本文\n",
	} {
		st := prioritiesWorkspace(t, `{"position_file": "p.md"}`, map[string]string{"p.md": body})
		got, err := st.ReadPriorities()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.State != PrioritiesNoSection || got.Body != "" {
			t.Errorf("%s: got %+v, want no_section", name, got)
		}
	}
}

func TestReadPriorities_UnreadableIsAStateNotAnError(t *testing.T) {
	cases := map[string]*Store{
		"no agent.json":     prioritiesWorkspace(t, "", nil),
		"no position_file":  prioritiesWorkspace(t, `{"cycle_budget_usd": 10}`, nil),
		"missing file":      prioritiesWorkspace(t, `{"position_file": "nope.md"}`, nil),
		"directory":         prioritiesWorkspace(t, `{"position_file": "positions"}`, map[string]string{"positions/a.md": "x"}),
		"broken agent.json": prioritiesWorkspace(t, `{`, nil),
	}
	for name, st := range cases {
		got, err := st.ReadPriorities()
		if err != nil {
			t.Fatalf("%s: err = %v, want nil", name, err)
		}
		if got.State != PrioritiesUnreadable || got.Body != "" || got.Heading != "" {
			t.Errorf("%s: got %+v, want unreadable", name, got)
		}
	}
}

// ワークスペースの外にある読めるファイル（優先度の節あり）は、相対パスでもリンクでも読めない扱いになる。
func TestReadPriorities_FileOutsideWorkspaceIsUnreadable(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("## 優先度\n\n- P0: 外\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := prioritiesWorkspace(t, "", nil)
	ws := st.Workspace()
	rel, err := filepath.Rel(ws, outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, "link.md")); err != nil {
		t.Fatal(err)
	}
	for name, pf := range map[string]string{"relative": rel, "symlink": "link.md"} {
		if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(`{"position_file": "`+pf+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := st.ReadPriorities()
		if err != nil || got.State != PrioritiesUnreadable || got.Body != "" {
			t.Errorf("%s: got %+v err=%v, want unreadable", name, got, err)
		}
	}
}

func TestReadPriorities_EscapesControlCharacters(t *testing.T) {
	st := prioritiesWorkspace(t, `{"position_file": "p.md"}`, map[string]string{"p.md": "## 優先度\n\n- P0: a\x1b[31mb\n"})
	got, _ := st.ReadPriorities()
	if strings.ContainsRune(got.Body, 0x1b) {
		t.Errorf("Body = %q, want ESC escaped", got.Body)
	}
}
