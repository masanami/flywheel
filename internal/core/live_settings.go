package core

// このファイルは、動いているサイクルが宣言（.flywheel/agent.json）を読み直す唯一の仕組みを持つ
// （docs/features/settings-apply-to-running-cycle.md §読み直す仕組み）。
// 読み直す欄は 5 つ（自走のモード〔autonomy とその読み替え元の supervisor〕・auto_cycle・cycle_budget_usd・
// max_run_budget_usd・size_budgets_usd）と、同時に動かす数（max_parallel_runs。docs/features/settings-apply-to-next-start.md）。
// 欄は同じ 1 回の読み込みの値をまとめて持ち、欄ごとに違う時点の値を混ぜない。値は動いているサイクル
// （このプロセス）のメモリにだけ持ち、ストアにもファイルにも書かない。

// liveSettings は、宣言を最後に読めたときの、動いているサイクルへ効かせる欄の値。
type liveSettings struct {
	Autonomy           AutonomyMode
	Supervisor         bool
	SupervisorDeclared bool
	AutoCycle          bool
	CycleBudgetUSD     float64
	MaxRunBudgetUSD    float64
	SizeBudgetsUSD     SizeBudgetsUSD
	MaxParallelRuns    int
}

func liveSettingsOf(d *AgentDeclaration) liveSettings {
	return liveSettings{
		Autonomy: d.Autonomy, Supervisor: d.Supervisor, SupervisorDeclared: d.SupervisorDeclared, AutoCycle: d.AutoCycle,
		CycleBudgetUSD: d.CycleBudgetUSD, MaxRunBudgetUSD: d.MaxRunBudgetUSD, SizeBudgetsUSD: d.SizeBudgetsUSD,
		MaxParallelRuns: d.MaxParallelRuns,
	}
}

// overlay は start（サイクルの始めの宣言）に、l の欄だけを重ねた写しを返す。start は書き換えない。
func (l liveSettings) overlay(start *AgentDeclaration) *AgentDeclaration {
	var out AgentDeclaration
	if start != nil {
		out = *start
	} else {
		out = *defaultAgentDeclaration()
	}
	out.Autonomy, out.Supervisor, out.SupervisorDeclared, out.AutoCycle = l.Autonomy, l.Supervisor, l.SupervisorDeclared, l.AutoCycle
	out.CycleBudgetUSD, out.MaxRunBudgetUSD, out.SizeBudgetsUSD, out.MaxParallelRuns = l.CycleBudgetUSD, l.MaxRunBudgetUSD, l.SizeBudgetsUSD, l.MaxParallelRuns
	return &out
}

// readLiveSettings は宣言を読み直す。読めたら（ファイルが無いときの既定値を含む）その値を「最後に読めた値」として覚えて
// 返す。読めなければ覚えている値を返し、まだ 1 度も読めていなければ ok=false。fresh は今回読めたか。
// 読み取りと覚える更新を 1 つの排他の中で行う（古い値を読んだ呼び出しが後から上書きしないように）。
func (s *Store) readLiveSettings() (l liveSettings, fresh, ok bool) {
	s.parallelMu.Lock()
	defer s.parallelMu.Unlock()
	decl, err := LoadAgentDeclaration(s.workspace)
	if err == nil && decl != nil && decl.MaxParallelRuns > 0 {
		s.lastLive, s.lastLiveOK = liveSettingsOf(decl), true
		return s.lastLive, true, true
	}
	return s.lastLive, false, s.lastLiveOK
}

// liveDeclaration は、起動・判断 1 件の入り口で使う宣言の写しを返す。start（サイクルの始めの宣言）に、読み直した 5 つの欄
// （と同時に動かす数）だけを重ねる。読めなければ最後に読めた値、まだ 1 度も読めていなければ start のまま。
// start は書き換えない（3 つの側が同じ宣言を共有して並んで動くため）。
func (s *Store) liveDeclaration(start *AgentDeclaration) *AgentDeclaration {
	l, _, ok := s.readLiveSettings()
	if !ok {
		return start
	}
	return l.overlay(start)
}

// liveInput は、宣言の写し（liveDeclaration）を AgentDecl に差し替えた入力を返す。in は値渡しなので、呼び出し元の入力と
// サイクルが持つ宣言は変わらない。
func (s *Store) liveInput(in CycleRunInput) CycleRunInput {
	in.AgentDecl = s.liveDeclaration(in.AgentDecl)
	return in
}

// startDeclaration は、自動で次のサイクルを始めるかを決める直前に読み直した写しと、今回読めたかを返す。
// 読めなければ（fresh=false）、最後に読めた値が「する」でも新しいサイクルは始めない（呼び出し側が fresh を見る）。
// 写しの作り方は liveDeclaration と同じ（読めないときは最後に読めた値、まだ 1 度も読めていなければ start のまま）。
func (s *Store) startDeclaration(start *AgentDeclaration) (decl *AgentDeclaration, fresh bool) {
	l, fresh, ok := s.readLiveSettings()
	if !ok {
		return start, false
	}
	return l.overlay(start), fresh
}

// currentMaxParallelRuns は、新しい開始の判定に使う同時に動かす数を返す（docs/features/settings-apply-to-next-start.md）。
// 読めないときの値は liveDeclaration と同じ。
func (s *Store) currentMaxParallelRuns(start int) int {
	if l, _, ok := s.readLiveSettings(); ok {
		return l.MaxParallelRuns
	}
	return start
}

// currentCycleBudgetUSD は、次の起動の判定に使うサイクル 1 回の上限額（USD）を返す。読めないときは最後に読めた額、
// まだ 1 度も読めていなければ start（サイクルの始めの値）。
func (s *Store) currentCycleBudgetUSD(start float64) float64 {
	if l, _, ok := s.readLiveSettings(); ok {
		return l.CycleBudgetUSD
	}
	return start
}
