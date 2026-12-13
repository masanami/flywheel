package core

import (
	"strings"
	"testing"
)

// このファイルは、計画を作る判断点（J2）の入力と計画の本文での ticket-v2 の表示（AC-5c61d228）と、
// ticket・ticket-light の表示が変わらないこと（AC-deec31a8）を検証する。

const j2TicketV2ConnectorsJSON = `{
  "version": 1,
  "connectors": [
    {"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [
      {"id": "impl", "flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
      {"id": "light", "flow": "ticket-light", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
      {"id": "next", "flow": "ticket-v2", "interactive": false, "child_may_decide": true, "artifacts": "pr"}
    ]}
  ],
  "repos": [
    {"name": "flow-repo", "remote": "o/flow", "default_branch": "main", "connector": "tool"}
  ]
}`

func j2TicketV2Context(t *testing.T) j2ValidationContext {
	t.Helper()
	decl, err := parseConnectorsDeclaration([]byte(j2TicketV2ConnectorsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if err := decl.validate(); err != nil {
		t.Fatal(err)
	}
	return j2ValidationContext{Agent: defaultAgentDeclaration(), Conn: decl}
}

// ticket-v2 は「標準の実装（新しい並び・開発中）（ticket-v2）」と表示され、ticket・ticket-light の表示は変わらない。
func TestJ2TicketV2_DisplayNameInInputAndPlanBody(t *testing.T) {
	t.Parallel()
	const v2Label = "標準の実装（新しい並び・開発中）（ticket-v2）"
	for flow, want := range map[string]string{
		"ticket-v2":    v2Label,
		"ticket":       "標準の実装（ticket）",
		"ticket-light": "簡略な実装（ticket-light）",
	} {
		if got := flowLabel(flow); got != want {
			t.Errorf("flowLabel(%s) = %q, want %q", flow, got, want)
		}
	}
	vc := j2TicketV2Context(t)
	section := formatJ2DeclarationSection(t.TempDir(), vc.Conn, false, vc.Agent, nil)
	for op, suffix := range map[string]string{
		"next":  "｜フロー: " + v2Label,
		"impl":  "｜フロー: 標準の実装（ticket）",
		"light": "｜フロー: 簡略な実装（ticket-light）",
	} {
		found := false
		for _, l := range strings.Split(section, "\n") {
			if strings.Contains(l, "- id: "+op) && strings.HasSuffix(l, suffix) {
				found = true
			}
		}
		if !found {
			t.Errorf("operation %s: no line ends with %q in\n%s", op, suffix, section)
		}
	}
	out := j2PlanOutput(func(m map[string]any) {
		a := j2TestTask("a", "flow-repo", "next")
		a["flow_reason"] = "新しい並びを試す"
		a["budget_impl_usd"], a["budget_review_usd"] = 2.0, 1.0
		m["tasks"] = []any{a}
		m["uses_integration"] = true
	})
	v, reason := validateJ2OutputReason(out, vc)
	if reason != "" {
		t.Fatal(reason)
	}
	body := formatJ2PlanBody(v)
	if want := "   - 操作: next\n   - フロー: " + v2Label + "\n   - フローを選んだ理由: 新しい並びを試す\n"; !strings.Contains(body, want) {
		t.Errorf("plan body lacks %q:\n%s", want, body)
	}
}

// ticket-light-v2（簡易フローの新しい定義。flywheel#1932）は「簡略な実装（Codex のレビュー・マージ前の確かめなし）（ticket-light-v2）」と表示され、
// ticket-light の表示は変わらない。
func TestJ2TicketLightV2_DisplayName(t *testing.T) {
	t.Parallel()
	for flow, want := range map[string]string{
		"ticket-light-v2": "簡略な実装（Codex のレビュー・マージ前の確かめなし）（ticket-light-v2）",
		"ticket-light":    "簡略な実装（ticket-light）",
	} {
		if got := flowLabel(flow); got != want {
			t.Errorf("flowLabel(%s) = %q, want %q", flow, got, want)
		}
	}
}
