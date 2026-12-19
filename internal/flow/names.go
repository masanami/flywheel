package flow

import "slices"

// システムのフローの古い名前（flywheel#1867）。名前を変えた・引退したシステムのフローの、古い名前 → いまの名前の対応は
// この表だけに持つ。古い名前は、ワークスペースに同じ名前の定義が無いときだけ読み替える（置いた定義が先）。
//
// 読み替える所: 始める（flow start）・確かめる（flow check）・読む（flow list の runs_as・flow show）・書き出す（flow export）・
// 複製する（flow copy の元）・用途（purpose。系統の名前）・派生元（derived_from.name）。
// 読み替えない所: 動いている実行の再開（記録した定義のパスとハッシュで開き直す。実行の記録の名前は古いまま）と、
// 実績の集計（core が記録したフローの名前と版のハッシュで数える）。

// renamedBuiltins は古い名前 → いまの名前。引退したフロー（ticket・ticket-light と、Codex 主体の 4 本）は、置き換わったフローの名前へ読み替える。
// Codex 主体の 4 本は、主の AI に関わらず Codex で動いていたので、Codex 主体の形（impl-codex・impl-heavy-codex）へ読み替える。
var renamedBuiltins = map[string]string{
	"ticket-codex":                     "impl-heavy-codex", // 引退
	"ticket-codex-claude-review":       "impl-heavy-codex", // 引退
	"ticket-light-codex":               "impl-codex",       // 引退
	"ticket-light-codex-claude-review": "impl-codex",       // 引退
	"ticket-light-v2":                  "impl",
	"ticket-light":                     "impl", // 引退。impl に置き換わる
	"ticket-v2":                        "impl-heavy",
	"ticket":                           "impl-heavy", // 引退。impl-heavy に置き換わる
	"ticket-minimal":                   "impl-minimal",
	"reflect":                          "merge-to-default",
	"reflect-codex":                    "merge-to-default-codex",
}

// currentBuiltinName は、システムのフローの古い名前ならいまの名前を、そうでなければ name をそのまま返す。
func currentBuiltinName(name string) string {
	if n, ok := renamedBuiltins[name]; ok {
		return n
	}
	return name
}

// renamedFrom は、name がシステムのフローの古い名前なら、いまの名前と真を返す。
func renamedFrom(name string) (string, bool) {
	n, ok := renamedBuiltins[name]
	return n, ok
}

// renamedFromNames は、いまの名前 name へ読み替わる古い名前の一覧（昇順）。表を読む唯一の口で、flow list の renamed_from が使う。
// ワークスペースに同じ名前の定義がある古い名前は、読み替わらない（置いた定義が先）ので、呼び出し側が除く。
func renamedFromNames(name string) []string {
	var old []string
	for from, to := range renamedBuiltins {
		if to == name {
			old = append(old, from)
		}
	}
	slices.Sort(old)
	return old
}
