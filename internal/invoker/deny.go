package invoker

import "strings"

// disallowedMergeAndPushTools は、委譲の子の gh pr merge と、既定ブランチへの git push を拒否する指定。
// コマンドの形で当てる柵で、別の形（gh api・git -C・git -c・command git・env・引数の無い git push・
// 名前の一部だけを引用符で囲む形など）は抜けられる。作業ブランチへの push は拒否しない。
func disallowedMergeAndPushTools(defaultBranch string) []string {
	return append([]string{"Bash(gh pr merge:*)"}, PushDenyRules(defaultBranch)...)
}

// PushDenyRules は既定ブランチへの git push を拒否する指定。main は常に拒否し、宣言の既定ブランチが別ならそれも拒否する。
// 既定ブランチが分からない（空・指定の区切りや引用符と紛れる文字を含む）ときは main と master を拒否する。
//
// internal/flow/engine にも同じ定義がある（flow は invoker を import しない）。形を変えるときは両方を直す
// （両側の一致は internal/cli/deny_rules_test.go が確かめる）。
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
