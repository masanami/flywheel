package invoker

import "strings"

// disallowedMergeAndPushTools は、委譲の子の gh pr merge と、既定ブランチへの git push を拒否する指定。
// コマンドの形で当てる柵で、別の形（gh api・git -C・引数の無い git push など）は抜けられる。
// 作業ブランチへの push は拒否しない。main は常に拒否し、宣言の既定ブランチが違えばそれも拒否する。
//
// internal/flow/engine にも同じ定義がある（flow は invoker を import しない）。形を変えるときは両方を直す。
func disallowedMergeAndPushTools(defaultBranch string) []string {
	rules := []string{
		"Bash(gh pr merge:*)",
		// 既定ブランチを含むまとめての push。
		"Bash(git push *--all*)", "Bash(git push *--branches*)", "Bash(git push *--mirror*)",
	}
	branches := []string{"main"}
	// 丸括弧とカンマは指定の区切りと紛れるので、含む名前は並べない。
	if defaultBranch != "" && defaultBranch != "main" && !strings.ContainsAny(defaultBranch, "(),*") {
		branches = append(branches, defaultBranch)
	}
	for _, b := range branches {
		for _, ref := range []string{"* " + b, "* +" + b, "* refs/heads/" + b, "* +refs/heads/" + b, "*:" + b, "*:refs/heads/" + b} {
			rules = append(rules, "Bash(git push "+ref+")", "Bash(git push "+ref+" *)")
		}
	}
	return rules
}
