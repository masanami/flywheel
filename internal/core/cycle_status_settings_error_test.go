package core

import (
	"context"
	"os"
	"testing"
)

// AC-a5afc03f・AC-2b9ce0b8: サイクルが動いている間に宣言を読めなくても、ReadCycleStatus は誤りを返さず、
// 全体と側ごとの running に読めない理由を入れる（件数は入れない）。宣言を直すと元に戻る。
func TestReadCycleStatus_RunningWithUnreadableDeclaration_ReportsSettingsError(t *testing.T) {
	t.Parallel()
	breakages := map[string]string{
		"truncated json":    `{"max_parallel_runs": `,
		"zero max parallel": `{"max_parallel_runs": 0}`,
		"unknown key":       `{"no_such_key": 1}`,
	}
	for name, content := range breakages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			sideCycle(t, s, CycleSideExec, "manual")
			if err := os.WriteFile(agentFilePath(s.Workspace()), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := s.ReadCycleStatus(context.Background())
			if err != nil {
				t.Fatalf("ReadCycleStatus: %v, want no error", err)
			}
			if got.State != CycleStateRunning || got.Running == nil {
				t.Fatalf("status = %+v, want a running cycle", got)
			}
			if got.Running.SettingsError == "" {
				t.Errorf("running.SettingsError = %q, want a reason", got.Running.SettingsError)
			}
			var side *CycleSideStatus
			for i := range got.Sides {
				if got.Sides[i].Side == CycleSideExec {
					side = &got.Sides[i]
				}
			}
			if side == nil || side.Running == nil || side.Running.SettingsError == "" || side.Running.MaxParallelRuns != 0 {
				t.Errorf("exec side = %+v, want a running cycle with SettingsError and no count", side)
			}

			// 宣言を直すと、誤りの欄は空になり件数が戻る。
			if err := os.WriteFile(agentFilePath(s.Workspace()), []byte(`{"max_parallel_runs": 3}`), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err = s.ReadCycleStatus(context.Background())
			if err != nil || got.Running == nil || got.Running.SettingsError != "" || got.Running.MaxParallelRuns != 3 {
				t.Errorf("after fixing: %+v, err %v; want max 3 and no SettingsError", got.Running, err)
			}
		})
	}
}
