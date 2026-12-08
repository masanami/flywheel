package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #1212: 計画を作る判断点の入力「対象リポジトリと操作の宣言」は、リポジトリごとに読めるクローンの場所を
// 絶対パスで渡す（worktree のスロットは元のクローン、clone のスロットは先頭のクローン）。クローンが
// まだ無いリポジトリは「なし」と書き、場所を推測させない。
func TestJ2Declaration_ReadableClonePerRepo(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	for _, rel := range []string{".flywheel/repos/wt-base", ".flywheel/repos/clone-a"} {
		if err := os.MkdirAll(filepath.Join(ws, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	conn := &ConnectorsDeclaration{Repos: []ConnectorRepo{
		{Name: "wt", Remote: "o/wt", DefaultBranch: "main", Slots: ConnectorRepoSlots{Provider: "worktree", Base: ".flywheel/repos/wt-base", Count: 2}},
		{Name: "cl", Remote: "o/cl", DefaultBranch: "main", Slots: ConnectorRepoSlots{Provider: "clone", Paths: []string{".flywheel/repos/clone-a", ".flywheel/repos/clone-b"}}},
		{Name: "missing", Remote: "o/missing", DefaultBranch: "main", Slots: ConnectorRepoSlots{Provider: "clone", Paths: []string{".flywheel/repos/not-yet"}}},
	}}
	out := formatJ2DeclarationSection(ws, conn, false, defaultAgentDeclaration(), nil)

	cloneLine := func(repo string) string {
		t.Helper()
		_, after, ok := strings.Cut(out, "リポジトリ: "+repo+"（")
		if !ok {
			t.Fatalf("repo %s is missing in\n%s", repo, out)
		}
		for _, l := range strings.Split(after, "\n") {
			if strings.HasPrefix(l, "  読めるクローン: ") {
				return strings.TrimPrefix(l, "  読めるクローン: ")
			}
			if strings.HasPrefix(l, "リポジトリ: ") {
				break
			}
		}
		t.Fatalf("repo %s has no clone line in\n%s", repo, out)
		return ""
	}
	for repo, want := range map[string]string{
		"wt": filepath.Join(ws, ".flywheel/repos/wt-base"),
		"cl": filepath.Join(ws, ".flywheel/repos/clone-a"),
	} {
		if got := cloneLine(repo); !strings.HasPrefix(got, want+"（") {
			t.Errorf("repo %s: clone line = %q, want it to start with %q", repo, got, want)
		}
	}
	if got := cloneLine("missing"); !strings.HasPrefix(got, "なし") || strings.Contains(got, "not-yet") {
		t.Errorf("missing clone: line = %q, want なし without the path", got)
	}
}
