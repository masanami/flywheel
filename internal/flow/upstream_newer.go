package flow

// 派生元より新しい標準が出た知らせ（フローのカスタマイズ S6）。flow.json の derived_from を、派生元のシステムのフローの
// いまの版のハッシュ（content_sha256）と比べるだけで、結果は表示（flow check のテキスト・flow list・flow show の upstream_newer）
// にだけ使う。実行の記録・契約・委譲の記録・ストアには残さず、置いた定義のファイルは書き換えない。

import (
	"github.com/masanami/flywheel/internal/flow/runstate"
)

// upstreamNewerSource は、d の派生元より新しい標準が出ているとき、その派生元の名前（derived_from.name）を返す。出ていなければ空。
// 比べるのは、ワークスペースのフォルダーの形の定義の derived_from が source: builtin で、content_sha256 が空でなく、
// derived_from.name のシステムのフローがいまもあって検査を通り（ハッシュが求まり）、そのハッシュが違うときだけ。
// derived_from.name は複製した時点で選ばれた名前そのもの（主の AI による読み替えは複製が済ませている）なので、読み替えずに探す。
//
// 比べる相手のハッシュは flow list が出すシステムのフローの content_sha256 と同じ値にする（builtinListedHash）。
// ワークスペースの定義の読み方は describeWorkspaceFolder（flow check・flow list・flow show で同じ）。
func upstreamNewerSource(d *definition, builtinDir, scriptsDir, provider string, pluginOK bool) string {
	from := d.DerivedFrom
	if d.Source != runstate.DefinitionWorkspace || d.Layout != layoutFolder || from == nil {
		return ""
	}
	if from.Source != runstate.DefinitionBuiltin || from.ContentSHA256 == "" || !flowName.MatchString(from.Name) {
		return ""
	}
	name := currentBuiltinName(from.Name) // 名前を変える前に複製した定義は、いまの名前のシステムと比べる
	if !pluginOK || !hasBuiltin(builtinDir, name) {
		return ""
	}
	current := builtinListedHash(name, builtinDir, scriptsDir, provider)
	if current == "" || current == from.ContentSHA256 {
		return ""
	}
	return name
}

// builtinListedHash はシステムのフロー name の、flow list が出す content_sha256（検査を通らなければ空）。
// flow list は名前を読み替えずに、主の AI が Codex なら engine の明示も確かめて検査する（読み替える名前を持つシステムは、
// 字面の定義を読み替えずに検査する）。呼ぶのはプラグインを解決できたときだけ（解決できなければ flow list はハッシュを出さない）。
func builtinListedHash(name, builtinDir, scriptsDir, provider string) string {
	if selected, err := builtinForEngine(name, provider); err == nil && selected != name {
		provider = ""
	}
	d := loadBuiltinDefinition(name, builtinDir, scriptsDir)
	requireExplicitEngines(d, provider)
	if !d.ok() {
		return ""
	}
	return d.ContentSHA256
}

// describeWorkspaceFolder は、ワークスペースのフォルダーの形の定義 d の flow.json（表示名・派生元・系統の名前）を読む。
// 置き場そのものがシンボリックリンクなどなら読まない。誤りは検査が返すので、ここでは捨てる。
func describeWorkspaceFolder(d *definition, workspace string) {
	if d.Source == runstate.DefinitionWorkspace && d.Layout == layoutFolder && d.DerivedFrom == nil && len(dirProblems(FlowsDir(workspace))) == 0 {
		_ = d.readFolder(FlowsDir(workspace))
	}
}
