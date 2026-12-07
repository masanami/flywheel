package cli

import (
	"fmt"
	"sort"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 小さなテスト支援（もとはフォローアップの試験に置いていたもの。flywheel#1669 で移した）。

// fuCount は query の 1 行目の 1 列目を文字列で返す。
func fuCount(t *testing.T, ws, query string, args ...any) string {
	t.Helper()
	return fmt.Sprint(coretest.QueryRows(t, ws, query, args...)[0][0])
}

// keysOf2 は m のキーを辞書順で返す。
func keysOf2(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
