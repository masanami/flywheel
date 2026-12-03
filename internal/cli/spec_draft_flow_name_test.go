package cli

import (
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/flow"
)

// core が下書きづくりで起動するフローの名前は、フローの側の定数と同じ（core と flow は互いを import できない）。
func TestSpecDraftFlowNamesMatchBetweenCoreAndFlow(t *testing.T) {
	t.Parallel()
	if core.SpecDraftFlowName != flow.SpecDraftFlow {
		t.Errorf("core.SpecDraftFlowName = %q, flow.SpecDraftFlow = %q", core.SpecDraftFlowName, flow.SpecDraftFlow)
	}
	if core.SpecDraftCodexFlowName != flow.SpecDraftCodexFlow {
		t.Errorf("core.SpecDraftCodexFlowName = %q, flow.SpecDraftCodexFlow = %q", core.SpecDraftCodexFlowName, flow.SpecDraftCodexFlow)
	}
}
