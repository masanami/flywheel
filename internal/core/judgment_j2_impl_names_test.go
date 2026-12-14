package core

import (
	"strings"
	"testing"
)

// このファイルは、計画を作る判断点（J2）の入力と計画の本文での、システムのフローの名前（impl・impl-heavy。flywheel#1867 の前は
// ticket-light-v2・ticket-v2）の表示と、表に無い名前（引退した ticket・ticket-light を含む）は名前だけで出ることを検証する。

const j2TicketV2ConnectorsJSON = `{
  "version": 1,
  "connectors": [
    {"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [
      {"id": "impl", "flow": "impl", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
      {"id": "old", "flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
      {"id": "next", "flow": "impl-heavy", "interactive": false, "child_may_decide": true, "artifacts": "pr"}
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

// impl-heavy は「重い実装（…）（impl-heavy）」、impl は「標準の実装（impl）」と表示され、表に無い名前（引退した ticket）は名前だけで出る。
func TestJ2ImplNames_DisplayNameInInputAndPlanBody(t *testing.T) {
	t.Parallel()
	const v2Label = "重い実装（設計・E2E・受入基準と試験の対応表つき）（impl-heavy）"
	for flow, want := range map[string]string{
		"impl-heavy":   v2Label,
		"impl":         "標準の実装（impl）",
		"ticket":       "ticket",
		"ticket-light": "ticket-light",
	} {
		if got := flowLabel(flow); got != want {
			t.Errorf("flowLabel(%s) = %q, want %q", flow, got, want)
		}
	}
	vc := j2TicketV2Context(t)
	section := formatJ2DeclarationSection(t.TempDir(), vc.Conn, false, vc.Agent, nil)
	for op, suffix := range map[string]string{
		"next": "｜フロー: " + v2Label,
		"impl": "｜フロー: 標準の実装（impl）",
		"old":  "｜フロー: ticket",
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
		a["flow_reason"] = "戻せないものに触る"
		a["budget_impl_usd"], a["budget_review_usd"] = 2.0, 1.0
		m["tasks"] = []any{a}
		m["uses_integration"] = true
	})
	v, reason := validateJ2OutputReason(out, vc)
	if reason != "" {
		t.Fatal(reason)
	}
	body := formatJ2PlanBody(v)
	if want := "   - 操作: next\n   - フロー: " + v2Label + "\n   - フローを選んだ理由: 戻せないものに触る\n"; !strings.Contains(body, want) {
		t.Errorf("plan body lacks %q:\n%s", want, body)
	}
}

// merge-to-default（flywheel#1867 の前は reflect）は「統合ブランチを既定ブランチへ入れる（merge-to-default）」と表示され、
// 古い名前（ticket-light-v2・ticket-v2・ticket-minimal・reflect）は表に無いので名前だけで出る。
func TestJ2RenamedFlows_DisplayName(t *testing.T) {
	t.Parallel()
	for flow, want := range map[string]string{
		"merge-to-default": "統合ブランチを既定ブランチへ入れる（merge-to-default）",
		"impl-minimal":     "最小の実装（impl-minimal）",
		"ticket-light-v2":  "ticket-light-v2",
		"ticket-v2":        "ticket-v2",
		"ticket-minimal":   "ticket-minimal",
		"reflect":          "reflect",
	} {
		if got := flowLabel(flow); got != want {
			t.Errorf("flowLabel(%s) = %q, want %q", flow, got, want)
		}
	}
}
