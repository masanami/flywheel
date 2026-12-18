package core

// docs/features/plan-flow-selection.md（S1 の宣言の印 plan と、計画での絞り込み）の試験。実ストアと一時ディレクトリの宣言で行う。

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// planFlowConnectors は form: flow の委譲先 1 つ（標準・重い・自作の 3 操作）を持つ宣言の JSON。plan には各操作の `plan` キーの文字列
// （例: `, "plan": false`。空なら省略）を渡す。
func planFlowConnectors(std, heavy, custom string) string {
	op := func(id, flow, plan string) string {
		return `{"id": "` + id + `", "flow": "` + flow + `", "interactive": false, "child_may_decide": true, "artifacts": "pr"` + plan + `}`
	}
	return `{"version": 1, "human_question_kinds": [],
  "connectors": [{"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [` +
		op("impl", "impl", std) + "," + op("impl-heavy", "impl-heavy", heavy) + "," + op("mine", "mine", custom) + `]}],
  "repos": [{"name": "flow-repo", "remote": "o/flow", "default_branch": "main", "connector": "tool", "slots": {"provider": "clone", "paths": ["slot1"]}}]}`
}

func parsePlanFlowDecl(t *testing.T, src string) *ConnectorsDeclaration {
	t.Helper()
	decl, err := parseConnectorsDeclaration([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := decl.validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	return decl
}

// 宣言の plan: 省略・true・false は読め、省略は候補。真偽値以外・null・form: flow 以外の委譲先の plan・全部 false は宣言の誤り。操作 0 件は読める。
func TestLoadConnectorsDeclaration_PlanKey(t *testing.T) {
	t.Parallel()
	flowDecl := func(ops string) string {
		return `{"version": 1, "connectors": [{"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [` + ops + `]}],
 "repos": [{"name": "r", "remote": "o/r", "default_branch": "main", "connector": "tool"}]}`
	}
	op := func(id, plan string) string {
		return `{"id": "` + id + `", "flow": "impl", "interactive": false` + plan + `}`
	}
	t.Run("省略・true・false を読む", func(t *testing.T) {
		t.Parallel()
		decl := parsePlanFlowDecl(t, flowDecl(op("a", "")+","+op("b", `, "plan": true`)+","+op("c", `, "plan": false`)))
		ops := decl.Connectors[0].Operations
		for i, want := range []bool{true, true, false} {
			if got := ops[i].IsPlanCandidate(); got != want {
				t.Errorf("operation %s IsPlanCandidate = %v, want %v", ops[i].ID, got, want)
			}
		}
		if ops[0].Plan != nil {
			t.Errorf("omitted plan = %v, want nil", *ops[0].Plan)
		}
	})
	for name, plan := range map[string]string{"文字列": `"yes"`, "数": `0`, "null": `null`, "配列": `[true]`} {
		plan := plan
		t.Run("真偽値以外は誤り: "+name, func(t *testing.T) {
			t.Parallel()
			decl, err := parseConnectorsDeclaration([]byte(flowDecl(op("a", `, "plan": `+plan))))
			if err == nil {
				err = decl.validate()
			}
			if err == nil {
				t.Fatal("want an error")
			}
		})
	}
	t.Run("form: flow 以外の委譲先の plan は誤り", func(t *testing.T) {
		t.Parallel()
		for _, plan := range []string{"true", "false"} {
			src := `{"version": 1, "connectors": [{"id": "p", "form": "plugin", "permission_mode": "auto", "operations": [
 {"id": "impl", "invocation": "/x:impl {issue_number}", "interactive": false, "plan": ` + plan + `}]}],
 "repos": [{"name": "r", "remote": "o/r", "default_branch": "main", "connector": "p"}]}`
			decl, err := parseConnectorsDeclaration([]byte(src))
			if err == nil {
				err = decl.validate()
			}
			if !errors.Is(err, ErrConfigInvalid) || !strings.Contains(err.Error(), "plan") {
				t.Errorf("plan %s on a plugin connector: err = %v, want config_invalid mentioning plan", plan, err)
			}
		}
	})
	t.Run("操作を持つのに全部 false は config_invalid", func(t *testing.T) {
		t.Parallel()
		decl, err := parseConnectorsDeclaration([]byte(flowDecl(op("a", `, "plan": false`) + "," + op("b", `, "plan": false`))))
		if err == nil {
			err = decl.validate()
		}
		if !errors.Is(err, ErrConfigInvalid) {
			t.Fatalf("err = %v, want config_invalid", err)
		}
	})
	t.Run("操作 0 件は読める", func(t *testing.T) {
		t.Parallel()
		parsePlanFlowDecl(t, flowDecl(""))
	})
	t.Run("一部が false なら読める", func(t *testing.T) {
		t.Parallel()
		parsePlanFlowDecl(t, flowDecl(op("a", `, "plan": false`)+","+op("b", "")))
	})
}

// 新しい計画・作り直し・タスクの追加が使う入力の組み立て（formatJ2DeclarationSection）は plan が false の操作を出さない。印の無い宣言ではこれまでと同じ。
func TestJ2DeclarationSection_OmitsOperationsOutsideThePlanCandidates(t *testing.T) {
	t.Parallel()
	agent := defaultAgentDeclaration()
	ids := func(section string) []string {
		var got []string
		for _, l := range strings.Split(section, "\n") {
			if strings.HasPrefix(l, "    - id: ") {
				got = append(got, strings.SplitN(strings.TrimPrefix(l, "    - id: "), "｜", 2)[0])
			}
		}
		return got
	}
	all := formatJ2DeclarationSection(t.TempDir(), parsePlanFlowDecl(t, planFlowConnectors("", "", "")), false, agent, nil)
	if got := strings.Join(ids(all), ","); got != "impl,impl-heavy,mine" {
		t.Errorf("no marks: candidates = %s, want impl,impl-heavy,mine", got)
	}
	two := formatJ2DeclarationSection(t.TempDir(), parsePlanFlowDecl(t, planFlowConnectors("", `, "plan": true`, `, "plan": false`)), false, agent, nil)
	if got := strings.Join(ids(two), ","); got != "impl,impl-heavy" {
		t.Errorf("two selected: candidates = %s, want impl,impl-heavy", got)
	}
	one := formatJ2DeclarationSection(t.TempDir(), parsePlanFlowDecl(t, planFlowConnectors("", `, "plan": false`, `, "plan": false`)), false, agent, nil)
	if got := strings.Join(ids(one), ","); got != "impl" {
		t.Errorf("one selected: candidates = %s, want impl", got)
	}
}

// 新しい計画の出力の検査（PlanOnly）は plan が false の操作を宣言に無い操作と同じく不正にする。PlanOnly を立てない検査（承認済みの計画の検査し直し）は通す。
func TestValidateJ2Output_PlanOnlyRejectsOperationsOutsideTheCandidates(t *testing.T) {
	t.Parallel()
	conn := parsePlanFlowDecl(t, planFlowConnectors("", `, "plan": false`, ""))
	out := func(op string) []byte {
		return j2PlanOutput(func(m map[string]any) {
			a := j2TestTask("a", "flow-repo", op)
			a["flow_reason"] = "理由"
			m["tasks"] = []any{a}
		})
	}
	base := j2ValidationContext{Agent: defaultAgentDeclaration(), Conn: conn}
	planOnly := base
	planOnly.PlanOnly = true

	if _, reason := validateJ2OutputReason(out("impl-heavy"), planOnly); !strings.Contains(reason, "operation is not declared for the repo") {
		t.Errorf("PlanOnly with a plan:false operation: reason = %q, want the same reason as an undeclared operation", reason)
	}
	if _, reason := validateJ2OutputReason(out("not-declared"), planOnly); !strings.Contains(reason, "operation is not declared for the repo") {
		t.Errorf("PlanOnly with an undeclared operation: reason = %q", reason)
	}
	for _, op := range []string{"impl", "mine"} {
		if _, reason := validateJ2OutputReason(out(op), planOnly); reason != "" {
			t.Errorf("PlanOnly with candidate %s: reason = %q, want valid", op, reason)
		}
	}
	// 承認済みの計画の検査し直し（PlanOnly なし・flow_reason を求めない）は、plan が false の操作が宣言に在ることだけを見る。
	recheck := base
	recheck.SkipFlowReason, recheck.SkipRunLimit = true, true
	if _, reason := validateJ2OutputReason(out("impl-heavy"), recheck); reason != "" {
		t.Errorf("recheck of an approved plan with a plan:false operation: reason = %q, want valid", reason)
	}
}

// 足すタスクの出力の検査も同じ（PlanOnly は出力の確定だけが立てる。回答の段の検査し直しは立てない）。
func TestValidateJ2ExpandOutput_PlanOnlyRejectsOperationsOutsideTheCandidates(t *testing.T) {
	t.Parallel()
	conn := parsePlanFlowDecl(t, planFlowConnectors("", `, "plan": false`, ""))
	add := func(op string) []byte {
		task := j2TestTask("new", "flow-repo", op)
		task["flow_reason"] = "理由"
		task["budget_impl_usd"], task["budget_review_usd"] = 2.0, 1.0
		b, err := json.Marshal(map[string]any{"verdict": "add", "tasks": []any{task}, "question": nil})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	vc := j2ExpandValidationContext{
		Agent: defaultAgentDeclaration(), Conn: conn,
		TakenKeys: map[string]bool{"old": true}, DepKeys: map[string]bool{"old": true}, Repos: []string{"flow-repo"},
	}
	recheck := vc
	recheck.SkipFlowReason = true
	vc.PlanOnly = true
	if _, reason := validateJ2ExpandOutputReason(add("impl-heavy"), vc); !strings.Contains(reason, "operation is not declared for the repo") {
		t.Errorf("PlanOnly add with a plan:false operation: reason = %q", reason)
	}
	if _, reason := validateJ2ExpandOutputReason(add("impl"), vc); reason != "" {
		t.Errorf("PlanOnly add with a candidate: reason = %q, want valid", reason)
	}
	if _, reason := validateJ2ExpandOutputReason(add("impl-heavy"), recheck); reason != "" {
		t.Errorf("recheck of a held addition with a plan:false operation: reason = %q, want valid", reason)
	}
}

// フローの一覧の「使用中」「計画で選べる」は plan が false の操作からは付けない。同じフローを指す操作の 1 つでも候補なら付ける。
func TestListFlows_UsageIgnoresOperationsOutsideThePlanCandidates(t *testing.T) {
	t.Parallel()
	s := flowStore(t)
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.Workspace(), ".flywheel", "connectors.json"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sys := entry("impl", "builtin", "builtin", true)
	heavy := entry("impl-heavy", "builtin", "builtin", true)
	mine := entry("mine", "workspace", "new", true)
	reader := &fakeFlowReader{list: FlowListOutput{Result: RunResultSucceeded, Flows: []FlowListEntry{heavy, mine, sys}}}
	list := func() *FlowList {
		t.Helper()
		l, err := s.ListFlows(context.Background(), reader)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}

	write(planFlowConnectors("", `, "plan": false`, `, "plan": false`))
	l := list()
	if got := usageOf(l, "impl").State; got != FlowUsageInUse {
		t.Errorf("impl (selected) = %q, want in use", got)
	}
	for _, name := range []string{"impl-heavy", "mine"} {
		if got := usageOf(l, name); got != (FlowUsage{State: FlowUsageNone}) {
			t.Errorf("%s (removed from the selection) = %+v, want no mark", name, got)
		}
	}
	// 印の無い宣言ではこれまでと同じ（3 つとも印が付く）。
	write(planFlowConnectors("", "", ""))
	l = list()
	if usageOf(l, "impl-heavy").State != FlowUsageInUse || usageOf(l, "mine").State != FlowUsageSelectable {
		t.Errorf("no marks: impl-heavy=%+v mine=%+v, want in use / selectable", usageOf(l, "impl-heavy"), usageOf(l, "mine"))
	}
	// 同じフローを指す操作が 2 つあり、片方だけ外れているときは付く。
	write(`{"version": 1, "human_question_kinds": [],
  "connectors": [{"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [
   {"id": "a", "flow": "impl", "interactive": false, "plan": false},
   {"id": "b", "flow": "impl", "interactive": false}]}],
  "repos": [{"name": "r", "remote": "o/r", "default_branch": "main", "connector": "tool", "slots": {"provider": "clone", "paths": ["slot1"]}}]}`)
	if got := usageOf(list(), "impl").State; got != FlowUsageInUse {
		t.Errorf("impl with one remaining candidate operation = %q, want in use", got)
	}
}
