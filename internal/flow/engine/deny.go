package engine

import (
	"os/exec"
	"strings"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// llm ステップの claude に渡す、gh pr merge と既定ブランチへの git push の拒否。コマンドの形で当てる柵で、
// 別の形（gh api・git -C・引数の無い git push など）は抜けられる。作業ブランチへの push は拒否しない。
//
// internal/invoker にも同じ定義がある（flow は invoker を import しない）。形を変えるときは両方を直す。

const denyPRMerge = "Bash(gh pr merge:*)"

// mayMergePR は gh pr merge を許すステップか。組み込みの ticket・ticket-light の merge だけ
// （この定義では、宛先が統合ブランチのときにしか merge へ来ない。ワークスペースの定義ではそれが保証されない）。
func mayMergePR(st *runstate.State, step *workflow.Step) bool {
	if st.Definition == nil || st.Definition.Source != runstate.DefinitionBuiltin {
		return false
	}
	return (st.Workflow.ID == "ticket" || st.Workflow.ID == "ticket-light") && step.ID == "merge"
}

// disallowedTools は --disallowedTools の値。branches は push を拒否するブランチ。
func disallowedTools(st *runstate.State, step *workflow.Step, branches []string) []string {
	var rules []string
	if !mayMergePR(st, step) {
		rules = append(rules, denyPRMerge)
	}
	// 既定ブランチを含むまとめての push。
	rules = append(rules, "Bash(git push *--all*)", "Bash(git push *--branches*)", "Bash(git push *--mirror*)")
	for _, b := range branches {
		for _, ref := range []string{"* " + b, "* +" + b, "* refs/heads/" + b, "* +refs/heads/" + b, "*:" + b, "*:refs/heads/" + b} {
			rules = append(rules, "Bash(git push "+ref+")", "Bash(git push "+ref+" *)")
		}
	}
	return rules
}

// protectedBranches は push を拒否するブランチ: main と、dir の origin/HEAD が指す既定ブランチ。
// origin/HEAD が読めなければ main と master。ネットワークには出ない。
func (e *Engine) protectedBranches(dir string) []string {
	cmd := exec.Command(e.gitBin(), "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	cmd.Dir = dir
	cmd.Env = e.claudeEnv()
	out, err := cmd.Output()
	name, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/remotes/origin/")
	// 丸括弧とカンマは指定の区切りと紛れるので、含む名前は並べない。
	if err != nil || !ok || name == "" || strings.ContainsAny(name, "(),*") {
		return []string{"main", "master"}
	}
	if name == "main" {
		return []string{"main"}
	}
	return []string{"main", name}
}
