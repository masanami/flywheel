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
