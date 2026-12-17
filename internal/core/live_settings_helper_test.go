package core

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// pinCycleBudgetFile は、宣言のファイルの cycle_budget_usd を usd にする（ほかの欄はそのまま）。起動の判定は周の記録の額ではなく
// 宣言の額を読むので、周を始める試験は、周の額と同じ額を宣言のファイルへ置く（本番は、周の額が宣言の額から作られる）。
// 既にある宣言が JSON として読めなければ（読めないときの試験）、何も書かない。
func pinCycleBudgetFile(workspace string, usd float64) {
	path := agentFilePath(workspace)
	doc := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil || doc == nil {
			return
		}
	}
	doc["cycle_budget_usd"] = usd
	data, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		panic(err)
	}
}

// beginCyclePinned は、周の額と同じ額を宣言のファイルへ置いてから BeginCycle を呼ぶ試験の入口。
func (s *Store) beginCyclePinned(ctx context.Context, in BeginCycleInput) (*Cycle, error) {
	pinCycleBudgetFile(s.workspace, in.BudgetUSD)
	return s.BeginCycle(ctx, in)
}

// pinCycleBudget は試験の中で、次の起動の判定に使うサイクル 1 回の上限を usd にする（サイクルを止め直さずに設定を変えたのと同じ）。
func pinCycleBudget(t *testing.T, s *Store, usd float64) {
	t.Helper()
	pinCycleBudgetFile(s.Workspace(), usd)
}

func trimFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// pinModeFile は、宣言のファイルの自走のモード（autonomy・supervisor）と auto_cycle を、d の値にする（ほかの欄はそのまま）。
// 動いているサイクルは、止まりを誰に渡すか・次のサイクルを始めるかを、メモリで渡された宣言ではなく読み直した宣言で決めるので、
// モードをメモリの値だけで渡している試験は、試験の側で宣言のファイルへ同じ値を置く（本体に渡された値へ戻す逃げ道は作らない）。
// 既にある宣言が JSON として読めなければ（読めないときの試験）、何も書かない。
func pinModeFile(workspace string, d *AgentDeclaration) {
	if d == nil {
		return
	}
	path := agentFilePath(workspace)
	doc := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil || doc == nil {
			return
		}
	}
	if d.Autonomy != "" {
		doc["autonomy"] = string(d.Autonomy)
	} else {
		delete(doc, "autonomy")
	}
	doc["supervisor"] = d.Supervisor
	doc["auto_cycle"] = d.AutoCycle
	data, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		panic(err)
	}
}

// pinned は、f.agent のモードと auto_cycle を宣言のファイルへ置いてから f.agent を返す（試験の入力を組み立てる所で使う）。
func (f *delegateFixture) pinned() *AgentDeclaration {
	pinModeFile(f.s.Workspace(), f.agent)
	return f.agent
}

func (f *j6Fixture) pinned() *AgentDeclaration {
	pinModeFile(f.s.Workspace(), f.agent)
	return f.agent
}

func (f *cycleFixture) pinned() *AgentDeclaration {
	pinModeFile(f.s.Workspace(), f.agent)
	return f.agent
}

func (f *j2Fixture) pinned() *AgentDeclaration {
	pinModeFile(f.s.Workspace(), f.agent)
	return f.agent
}

func (f *j8Fixture) pinned() *AgentDeclaration {
	pinModeFile(f.s.Workspace(), f.agent)
	return f.agent
}

func (f *reflFixture) pinned() *AgentDeclaration {
	pinModeFile(f.s.Workspace(), f.agent)
	return f.agent
}
