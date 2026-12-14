package core

import (
	"strings"
	"testing"
)

const j2TicketMinimalConnectorsJSON = `{
  "version": 1,
  "connectors": [
    {"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [
      {"id": "impl", "flow": "impl", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
      {"id": "min", "flow": "impl-minimal", "interactive": false, "child_may_decide": true, "artifacts": "pr"}
    ]}
  ],
  "repos": [
    {"name": "flow-repo", "remote": "o/flow", "default_branch": "main", "connector": "tool"}
  ]
}`

// AC-d8b5aa11: 委譲先の宣言の操作の flow に impl-minimal（flywheel#1867 の前は ticket-minimal）を並べると、計画を作る判断点（J2）が impl-minimal を選べる。
func TestJ2ImplMinimal_CanBeChosenWhenDeclared(t *testing.T) {
	t.Parallel()
	decl, err := parseConnectorsDeclaration([]byte(j2TicketMinimalConnectorsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if err := decl.validate(); err != nil {
		t.Fatal(err)
	}
	vc := j2ValidationContext{Agent: defaultAgentDeclaration(), Conn: decl}
	out := j2PlanOutput(func(m map[string]any) {
		a := j2TestTask("a", "flow-repo", "min")
		a["flow_reason"] = "小さな課題を最小の並びで進める"
		a["budget_impl_usd"], a["budget_review_usd"] = 2.0, 1.0
		m["tasks"] = []any{a}
	})
	v, reason := validateJ2OutputReason(out, vc)
	if reason != "" {
		t.Fatalf("impl-minimal was refused: %s", reason)
	}
	if got := formatJ2PlanBody(v); !strings.Contains(got, "フロー: 最小の実装（impl-minimal）") {
		t.Errorf("plan body lacks the impl-minimal flow:\n%s", got)
	}
}
