package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// AuthIdentity は gh がいま使う認証（`gh auth token` の値。GH_TOKEN を付けて起動したときはその値）を
// 区別するハッシュを返す。ハッシュはトークンの SHA-256 の 16 進で、トークンそのものは返さない・残さない。
// `gh auth token` はネットワークを使わない（手元の設定と鍵束を読むだけ）。
// 状況の API が取り込めるもの（上流の Issue の一覧）を短時間保持するとき、アカウントを切り替えた後に
// 前のアカウントで読んだ一覧を使わないための鍵に使う（flywheel#1471）。読めなければエラーを返す。
func (c *Client) AuthIdentity(ctx context.Context) (string, error) {
	res := c.run(ctx, "auth", "token")
	if res.timedOut {
		return "", fmt.Errorf("adapters/github: auth token timed out after %s: %w", c.timeout, context.DeadlineExceeded)
	}
	if res.ctxErr != nil {
		return "", fmt.Errorf("adapters/github: auth token: %w", res.ctxErr)
	}
	if res.err != nil {
		// 標準エラーは載せない（トークンの一部が混じる余地を残さない）。
		return "", fmt.Errorf("adapters/github: auth token: %w", res.err)
	}
	token := strings.TrimSpace(string(res.stdout))
	if token == "" {
		return "", fmt.Errorf("adapters/github: auth token: empty token")
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:]), nil
}
