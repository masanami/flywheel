package core

// このファイルは、品質ゲートを回し直させる置き換え（#1535）の、過去の記録の読み方だけを持つ。
//
// 前は、品質ゲートの記録の版が PR の先頭と違うと、J5 を呼ばずに core が not_met の出力（requality の印つき）で検証を閉じ、
// 品質ゲートを回し直させていた。完了の検証は中身だけを見ると決めた（flywheel#1975）ので、いまは置き換えない。
// ストアに残る過去の置き換えの出力は、今までどおり、差し戻しの上限・連続失敗の数え・発生に数えない（uncounted・isRequalityOutput）。

import "strings"

// activityKeyRequality は、品質ゲートを回し直させる置き換え（J5 を呼ばずに書いた not_met。検証していない差し戻し）の作業ログの after のキー。
// 値は {record_commit, head}。これがある not_met は、達成条件の未達ではない。
const activityKeyRequality = "requality"

// requalityActivity は作業ログの after に書く、置き換えの印。
func requalityActivity(q J5Requality) map[string]string {
	return map[string]string{"record_commit": q.RecordCommit, "head": q.Head}
}

// J5Requality は、品質ゲートの記録の版が PR の先頭と違うために、core が J5 を呼ばずに閉じた検証の印（出力の requality）。
type J5Requality struct {
	// RecordCommit は品質ゲートの記録の版（コミット）、Head は検証する PR の先頭。
	RecordCommit string
	Head         string
}

type j5RawRequality struct {
	RecordCommit string `json:"record_commit"`
	Head         string `json:"head"`
}

// requalityOutputMarker は、過去の置き換えの出力に必ずある文字列。連続失敗の数え（Go の isRequalityOutput と、
// SQL の LIKE）は、どちらもこの文字列の一致で見分ける。
const requalityOutputMarker = `"requality":{`

// isRequalityOutput は、J5 の run の出力が、品質ゲートを回し直させる置き換えか（連続失敗の数えが飛ばす）。
func isRequalityOutput(output string) bool {
	return strings.Contains(output, requalityOutputMarker)
}

// uncounted は、この not_met の出力が、差し戻しの上限と発生（verification_not_met）に数えない置き換え
// （コンフリクトの PR のため、または品質ゲートの回し直しのため）か。
func (v *j5ValidatedOutput) uncounted() bool {
	return v.ConflictOverriddenFrom != "" || v.Requality != nil
}
