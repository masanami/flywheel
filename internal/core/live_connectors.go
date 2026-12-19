package core

// このファイルは、動いているサイクルが宣言（.flywheel/connectors.json）から読み直す唯一のもの、
// form: flow の委譲先の操作の並びを持つ（docs/features/plan-flow-selection.md §動いているサイクルでの読み直し）。
// 委譲先・リポジトリ・作業場所などは読み直さず、サイクルの始めの値のままにする。値は動いているサイクル
// （このプロセス）のメモリにだけ持ち、ファイルは書かない。

// liveFlowOperations は委譲先の ID から、最後に読めた操作の並びへの対応。
type liveFlowOperations map[string][]ConnectorOperation

// liveConnectors は start（サイクルの始めの宣言）に、読み直した form: flow の委譲先の操作の並びだけを重ねた写しを返す。
// start は書き換えない。読めない・検査を通らないときは最後に読めた値、1 度も読めていなければ start のまま。
// 呼び出しごとの入力に渡した写しは、その呼び出しが終わるまで変わらない（動いている呼び出しは始めたときの選択で進む）。
func (s *Store) liveConnectors(start *ConnectorsDeclaration) *ConnectorsDeclaration {
	if start == nil {
		return start
	}
	s.liveConnMu.Lock()
	defer s.liveConnMu.Unlock()
	if fresh, err := LoadConnectorsDeclaration(s.workspace); err == nil && fresh != nil {
		ops := liveFlowOperations{}
		for _, c := range fresh.Connectors {
			if c.Form == ConnectorFormFlow {
				ops[c.ID] = append([]ConnectorOperation(nil), c.Operations...)
			}
		}
		s.lastLiveOps, s.lastLiveOpsOK = ops, true
	}
	if !s.lastLiveOpsOK {
		return start
	}
	out := *start
	out.Connectors = make([]Connector, len(start.Connectors))
	copy(out.Connectors, start.Connectors)
	for i := range out.Connectors {
		c := &out.Connectors[i]
		if c.Form != ConnectorFormFlow {
			continue
		}
		if ops, ok := s.lastLiveOps[c.ID]; ok {
			c.Operations = append([]ConnectorOperation(nil), ops...)
		}
	}
	return &out
}
