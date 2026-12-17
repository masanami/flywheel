package core

import (
	"strconv"
	"testing"
)

// pinMaxParallel は、新しい開始の判定が読む宣言のファイルに同時に動かす数 n を書く（判定はサイクルの始めの値ではなくファイルを読む）。
func pinMaxParallel(t *testing.T, s *Store, n int) {
	t.Helper()
	writeAgentJSONAt(t, s.Workspace(), `{"max_parallel_runs":`+strconv.Itoa(n)+`}`)
}
