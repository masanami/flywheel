package core

import "fmt"

// supervisorNotCalledText は、スーパーバイザーの判断点を呼べなかった理由を、保留の問いの文に書く日本語の文にする
// （下書きづくりの問いと委譲の子の問いで同じ文にする。オーナーの決定 2026-12-03・#1398）。
func supervisorNotCalledText(reason NotStartedReason) string {
	switch reason {
	case NotStartedRateLimited:
		return "利用上限のため、スーパーバイザーを呼べなかった。"
	case NotStartedCycleBudget:
		return "サイクルの費用の上限のため、スーパーバイザーを呼べなかった。"
	}
	return fmt.Sprintf("スーパーバイザーを呼べなかった（理由: %s）。", reason)
}
