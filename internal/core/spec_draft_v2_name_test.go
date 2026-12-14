package core

import "testing"

// AC-bb6f26e4: コネクタの操作の flow に spec-draft-v2 は書けない（予約の名前）。
// AC-66835065: 下書きづくりが起動するフローの名前は spec-draft のまま。
func TestSpecDraftV2IsReservedAndTheDefaultFlowIsUnchanged(t *testing.T) {
	t.Parallel()
	if validFlowOperationName("spec-draft-v2") {
		t.Error("spec-draft-v2 must be a reserved flow name")
	}
	if !validFlowOperationName("impl-heavy") {
		t.Error("impl-heavy must stay usable")
	}
	if SpecDraftFlowName != "spec-draft" {
		t.Errorf("SpecDraftFlowName = %q, want spec-draft", SpecDraftFlowName)
	}
}
