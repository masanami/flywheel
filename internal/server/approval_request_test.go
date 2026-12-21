package server

import (
	"encoding/json"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 承認の要約の API の approval.plan は、承認を待つ版の依頼の要約と違う点を、そのまま返す（書かれていなければ null。
// 違う点が無いと書かれていれば []）。`approval.plan` の形は、計画を作る判断点の出力の検査を通った記録（task_plan.spec）から作る。
func TestApprovalSummaryPlanReturnsTheRequestSummaryAndDifferences(t *testing.T) {
	for name, tc := range map[string]struct {
		spec        string
		wantSummary string
		wantDiffs   string
	}{
		"written":      {`{"verdict":"plan","request_summary":"困っていて、こうしたい。","request_differences":[{"kind":"missing","text":"入らない点"},{"kind":"hard_to_undo","text":"戻しにくい点"}]}`, `"困っていて、こうしたい。"`, `[{"kind":"missing","text":"入らない点"},{"kind":"hard_to_undo","text":"戻しにくい点"}]`},
		"no differ":    {`{"verdict":"plan","request_summary":"要約","request_differences":[]}`, `"要約"`, `[]`},
		"unwritten":    {`{"verdict":"plan"}`, `null`, `null`},
		"only summary": {`{"verdict":"plan","request_summary":"要約"}`, `"要約"`, `null`},
		"only differ":  {`{"verdict":"plan","request_differences":[{"kind":"added","text":"増えた点"}]}`, `null`, `[{"kind":"added","text":"増えた点"}]`},
	} {
		t.Run(name, func(t *testing.T) {
			ws := initWorkspace(t)
			approvalFixture(t, ws, "awaiting_plan_approval")
			coretest.SetPlanSpec(t, ws, 1, 1, tc.spec)
			port := approvalServer(t, ws)
			code, body := apiGet(t, port, approvalPath)
			if code != 200 {
				t.Fatalf("%d %s", code, body)
			}
			var doc struct {
				Approval struct {
					Plan map[string]json.RawMessage `json:"plan"`
				} `json:"approval"`
			}
			if err := json.Unmarshal([]byte(body), &doc); err != nil {
				t.Fatal(err)
			}
			if got := string(doc.Approval.Plan["request_summary"]); got != tc.wantSummary {
				t.Errorf("request_summary = %s, want %s", got, tc.wantSummary)
			}
			if got := string(doc.Approval.Plan["request_differences"]); got != tc.wantDiffs {
				t.Errorf("request_differences = %s, want %s", got, tc.wantDiffs)
			}
		})
	}
}
