package core

import "testing"

// flywheel#1867: 既定ブランチへ入れるフローは、いまの名前（merge-to-default・merge-to-default-codex）と、名前を変える前の名前
// （reflect・reflect-codex）のどれも、コネクタの操作の flow に書けない。タスクを実装するフローの新しい名前は書ける。
func TestMergeToDefaultNamesAreReservedForOperations(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"merge-to-default", "merge-to-default-codex", "reflect", "reflect-codex"} {
		if validFlowOperationName(name) {
			t.Errorf("%s must be a reserved flow name", name)
		}
	}
	for _, name := range []string{"impl", "impl-heavy", "impl-minimal", "ticket", "ticket-light"} {
		if !validFlowOperationName(name) {
			t.Errorf("%s must stay usable", name)
		}
	}
	if mergeToDefaultFlowName != "merge-to-default" {
		t.Errorf("mergeToDefaultFlowName = %q, want merge-to-default", mergeToDefaultFlowName)
	}
}
