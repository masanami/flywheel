package domain

import (
	"cmp"
	"slices"
	"strings"
)

// 実行が待つ理由の種類。並びは、利用者の行動が要るものから。文章を解釈しなくても見分けられるように、理由と一緒に記録する。
const (
	WaitDecision = "decision" // 利用者の回答
	WaitSetup    = "setup"    // 設定か環境を直すまで進まない
	WaitPaused   = "paused"   // 停止中
	WaitLimit    = "limit"    // ハーネスの利用制限。On はハーネス
	WaitSlot     = "slot"     // 実行枠。On は枠の名前
	WaitRetry    = "retry"    // 一時的な失敗のやり直し
	WaitUnsure   = "unsure"   // 動いているか確かめられない処理の照合
	WaitOther    = "other"
)

var waitOrder = []string{WaitDecision, WaitSetup, WaitPaused, WaitLimit, WaitSlot, WaitRetry, WaitUnsure, WaitOther}

// Wait は、待つ理由の 1 つ。Role が空なら、実行の全体が待っている。
type Wait struct {
	Role    string `json:"role,omitempty"`
	Kind    string `json:"kind"`
	On      string `json:"on,omitempty"`
	Text    string `json:"text"`
	RetryAt int64  `json:"retryAt,omitempty"` // 次に試す時刻。分からなければ 0
}

const slotWait = "PC 全体の枠 " // 枠を待つ文章の書き出し

// OwnWait は、前の版が枠待ちの文章に添えた、枠の使い手の名前を除く。別のワークスペースの名前と仕事が入っている。
func OwnWait(text string) string {
	if strings.HasPrefix(text, slotWait) {
		text, _, _ = strings.Cut(text, "。使用中: ")
	}
	return text
}

// ChatWaitKind は、会話の番人が書いた待つ理由の種類。番人は管理側の更新をまたいで動き続け、文章だけを残す。
func ChatWaitKind(text string) string {
	switch {
	case text == "":
		return ""
	case strings.HasPrefix(text, slotWait):
		return WaitSlot
	case strings.HasSuffix(text, "の利用制限が解けるのを待っています"):
		return WaitLimit
	}
	return WaitOther
}

// Waiting は、いま有効な待つ理由。
func (r Run) Waiting() []Wait {
	if r.Wait == "" {
		return nil
	}
	return r.Waits
}

// WaitsBut は、role のほかの担当が待つ理由。role が待ち始めたか、動き始めたときに残すもの。
func (r Run) WaitsBut(role string) []Wait {
	return slices.DeleteFunc(slices.Clone(r.Waiting()), func(w Wait) bool { return w.Role == "" || w.Role == role })
}

// SetWaits は待つ理由を置き換える。並行する担当が別々の理由で待つときも、書いた順によらず同じ記録になる。
func (r *Run) SetWaits(ws []Wait) {
	ws = slices.Clone(ws)
	slices.SortFunc(ws, func(a, b Wait) int {
		return cmp.Or(cmp.Compare(slices.Index(waitOrder, a.Kind), slices.Index(waitOrder, b.Kind)), cmp.Compare(a.Role, b.Role))
	})
	r.Waits, r.Wait, r.RetryAt = ws, "", 0
	if len(ws) > 0 {
		r.Wait, r.RetryAt = ws[0].Text, ws[0].RetryAt
	}
}
