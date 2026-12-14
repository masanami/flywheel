package assets_test

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 定義を比べる試験が共有する、ステップ・遷移を文字列にする手伝い。

func stepIDs(wf *workflow.Workflow) []string {
	var ids []string
	for _, s := range wf.Steps {
		ids = append(ids, s.ID)
	}
	slices.Sort(ids)
	return ids
}

func bindingText(bs []*workflow.Binding) string {
	var parts []string
	for _, b := range bs {
		v := fmt.Sprintf("%#v", b.Value.Literal)
		if b.Value.Ref != nil {
			v = b.Value.Ref.Raw
		}
		parts = append(parts, b.Name+"="+v)
	}
	return strings.Join(parts, ",")
}

func transitionText(tr *workflow.Transition) string {
	if tr == nil {
		return "<nil>"
	}
	s := fmt.Sprintf("%s|%s|%s|limit=%s|retry=%d|note=%v|interrupted=%s|with=%s", tr.Kind, tr.Target, tr.Reason, tr.Limit, tr.Retry, tr.NoteOptional, tr.Interrupted, bindingText(tr.With))
	if tr.Detail != nil {
		s += "|detail=" + tr.Detail.Raw
	}
	if tr.Exhausted != nil {
		s += "|exhausted=" + transitionText(tr.Exhausted)
	}
	return s
}

// stepText はステップの種類・遷移・with など（model・effort を除く）を 1 つの文字列にする。
func stepText(s *workflow.Step) string {
	var on []string
	for _, e := range s.On {
		on = append(on, e.Outcome+"=>"+transitionText(e.T))
	}
	exit := ""
	for _, e := range s.Exit {
		exit += fmt.Sprintf("%v;", *e)
	}
	return strings.Join([]string{
		"kind=" + s.Kind, "run=" + s.Run, "output=" + s.Output, "outcome_field=" + s.OutcomeField, "timeout=" + s.Timeout.String(),
		"prompt=" + s.Prompt, "agent=" + s.Agent, "addDirs=" + bindingText(s.AddDirs), "session=" + s.Session + ":" + s.SessionFrom,
		fmt.Sprintf("budget=%v", s.BudgetUSD), "gate=" + s.GateType + "/" + s.Decider + "/" + s.RequestedAction + "/" + strings.Join(s.GateInputs, ",") + "/" + s.Observe,
		"contract=" + s.ContractKind, "refresh=" + s.Refresh, "exit=" + exit,
		"with=" + bindingText(s.With), "on=" + strings.Join(on, "\n"),
	}, "\n")
}

// ticket-light-branch.sh（impl と Codex 主体の簡略が使う）: 鍵から feature/<鍵>-light を返し、鍵の形が誤りなら非 0 で終わる。
func TestTicketLightBranchScript(t *testing.T) {
	root := filepath.Join(t.TempDir(), "runtime", "test")
	l, err := assets.Ensure(assets.FS, root)
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(l.WorkflowDir, "scripts", "ticket-light-branch.sh")
	for key, want := range map[string]string{"task-12": `{"outcome":"ok","branch":"feature/task-12-light"}`, "issue-7": `{"outcome":"ok","branch":"feature/issue-7-light"}`} {
		out, err := exec.Command(script, "--key", key).Output()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("key %s: out %q err %v, want %s", key, out, err, want)
		}
	}
	for _, key := range []string{"", "task-", "feature/x", "task-1; rm -rf /", "task-0"} {
		if err := exec.Command(script, "--key", key).Run(); err == nil {
			t.Errorf("key %q was accepted", key)
		}
	}
}
