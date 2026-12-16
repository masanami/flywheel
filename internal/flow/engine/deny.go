package engine

import (
	"encoding/json"
	"os/exec"
	"strings"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// llm ステップの claude に渡す、gh pr merge と既定ブランチへの git push の拒否。コマンドの形で当てる柵で、
// 別の形（gh api・git -C・git -c・command git・env・引数の無い git push・名前の一部だけを引用符で囲む形など）は抜けられる。
// 作業ブランチへの push は拒否しない。
//
// internal/invoker にも同じ定義がある（flow は invoker を import しない）。形を変えるときは両方を直す
// （両側の一致は internal/cli/deny_rules_test.go が確かめる）。

const denyPRMerge = "Bash(gh pr merge:*)"

// denySkillTool は、skills を書いたステップの起動に足す拒否（利用者の環境のスキルを呼ばせない。disallowedTools の値には入れず、起動の側が足す）。
const denySkillTool = "Skill"

// mayMergePR は gh pr merge を許すステップか。ステップの宣言 allow_pr_merge で決める。
//
// 移行の間だけ: 宣言を足す前に始めた run（記録した定義にキーが無い）と、出どころの記録が無い古い run の
// merge を止めないよう、キーが無く、出どころがシステムか記録無しで（contract.go の definitionOf と同じ解釈）、
// フローが ticket か ticket-light で、ステップが merge なら許す。
func mayMergePR(st *runstate.State, step *workflow.Step) bool {
	if step.AllowPRMergeSet {
		return step.AllowPRMerge
	}
	if st.Definition != nil && st.Definition.Source != runstate.DefinitionBuiltin {
		return false
	}
	return (st.Workflow.ID == "ticket" || st.Workflow.ID == "ticket-light") && step.ID == "merge"
}

// disallowedTools は --disallowedTools の値。defaultBranch は既定ブランチ（分からなければ空）。
func disallowedTools(st *runstate.State, step *workflow.Step, defaultBranch string) []string {
	var rules []string
	if !mayMergePR(st, step) {
		rules = append(rules, denyPRMerge)
	}
	if mustNotPush(step) {
		rules = append(rules, denyAnyPush...)
	}
	return append(rules, PushDenyRules(defaultBranch)...)
}

// stepPromotionFix は reflect・reflect-codex の、昇格前の検査が落ちたときの直しのステップの名前。
// 名前で決めるので、変えると拒否が外れる。同梱の定義にこの名前のステップがあることは internal/flow/assets の試験が確かめる。
const stepPromotionFix = "promotion-fix"

// denyAnyPush は、どのブランチへの git push も拒否する指定。
var denyAnyPush = []string{"Bash(git push)", "Bash(git push *)"}

// mustNotPush は、どのブランチへも git push させないステップか。昇格前の検査が落ちたときの直しは、直した先頭を検査が通った後に
// フローが push する。検査していない先頭を、直すステップが push させない。Claude の子（disallowedTools）と Codex の柵（probeCodexFence）の両方がこれを使う。
func mustNotPush(step *workflow.Step) bool { return step.ID == stepPromotionFix }

// PushDenyRules は既定ブランチへの git push を拒否する指定。main は常に拒否し、既定ブランチが別ならそれも拒否する。
// 既定ブランチが分からない（空・指定の区切りや引用符と紛れる文字を含む）ときは main と master を拒否する。
func PushDenyRules(defaultBranch string) []string {
	branches := []string{"main"}
	switch {
	case defaultBranch == "" || strings.ContainsAny(defaultBranch, "(),*'\" "):
		branches = append(branches, "master")
	case defaultBranch != "main":
		branches = append(branches, defaultBranch)
	}
	// 既定ブランチを含むまとめての push。
	rules := []string{"Bash(git push *--all*)", "Bash(git push *--branches*)", "Bash(git push *--mirror*)"}
	add := func(pattern string) {
		rules = append(rules, "Bash(git push "+pattern+")", "Bash(git push "+pattern+" *)")
	}
	for _, b := range branches {
		for _, ref := range []string{b, "refs/heads/" + b} {
			for _, q := range []string{"", "'", `"`} {
				add("* " + q + ref + q)
				add("* " + q + "+" + ref + q)
				add("*:" + ref + q)
			}
		}
	}
	return rules
}

// defaultBranch は守る既定ブランチ: resolve の出力の default_branch（取れる run では）、無ければ dir の
// origin/HEAD が指すブランチ。どちらも分からなければ空（PushDenyRules が main と master にする）。ネットワークには出ない。
func (e *Engine) defaultBranch(u *runstate.Unit, dir string) string {
	if raw, ok := u.Outputs["resolve"]; ok {
		var r struct {
			DefaultBranch string `json:"default_branch"`
		}
		if json.Unmarshal(raw, &r) == nil && r.DefaultBranch != "" {
			return r.DefaultBranch
		}
	}
	cmd := exec.Command(e.gitBin(), "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	cmd.Dir = dir
	cmd.Env = e.claudeEnv()
	out, err := cmd.Output()
	name, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/remotes/origin/")
	if err != nil || !ok {
		return ""
	}
	return name
}
