package core

// currentMaxParallelRuns は、新しい開始の判定に使う同時に動かす数を返す（docs/features/settings-apply-to-next-start.md）。
// 宣言（.flywheel/agent.json）を読み直し、読めたらその値を「最後に読めた値」として覚えて返す。宣言のファイルが無いときは既定値。
// 読めなければ（ErrConfigInvalid）覚えている値を返し、まだ 1 度も読めていなければ start（サイクルの始めに読んだ値）を返す。
// 値は動いているサイクル（このプロセス）のメモリにだけ持ち、ストアにもファイルにも書かない。
func (s *Store) currentMaxParallelRuns(start int) int {
	// 読み取りと「最後に読めた値」の更新を 1 つの排他の中で行う（古い値を読んだ呼び出しが後から上書きしないように）。
	s.parallelMu.Lock()
	defer s.parallelMu.Unlock()
	decl, err := LoadAgentDeclaration(s.workspace)
	if err == nil && decl != nil && decl.MaxParallelRuns > 0 {
		s.lastParallel, s.lastParallelOK = decl.MaxParallelRuns, true
		return decl.MaxParallelRuns
	}
	if s.lastParallelOK {
		return s.lastParallel
	}
	return start
}
