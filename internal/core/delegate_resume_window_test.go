package core

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

// 窓の読み（loadLaunchHistoryWindow）は、全件を読む版と同じ起動の形・連続失敗の上限の判定になる。
func TestLaunchHistoryWindow_SameDecisionAsFullRead(t *testing.T) {
	results := map[string]runResult{"s": runResultSucceeded, "e": runResultErrored, "t": runResultTimedOut, "l": runResultLaunchFailed, "b": runResultBudgetExhausted}
	cases := []struct {
		name string
		seq  string // 委譲の run の結果の並び（古い順）。R は枠超過で切れた errored、| は回答済みの保留をその時点で置く
	}{
		{"empty", ""},
		{"all_succeeded", "ssssssssss"},
		{"tail_failures_below_limit", "sssseee"},
		{"tail_failures_over_limit", "sssseeeeeeeeee"},
		{"only_failures", "eeeeeeeeeeee"},
		{"rate_limited_in_streak", "ssRReeRee"},
		{"hold_in_streak", "sseee|eeee"},
		{"hold_then_success", "ee|ssss"},
		{"launch_failed_tail", "sssseeel"},
		{"budget_tail", "ssssssb"},
		{"timeout_streak", "tttttttttt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newDelegateFixture(t)
			base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			f.s.now = func() time.Time { return base.Add(24 * time.Hour) }
			id := f.newInProgress(t, "t", "P1", budgetSpec(50, 30))
			cid := mustParseChallengeID(t, id)
			var taskID int64
			if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
				return tx.QueryRow(`SELECT id FROM task WHERE challenge_id = ?`, cid).Scan(&taskID)
			}); err != nil {
				t.Fatal(err)
			}
			var lastRun int64
			for i, ch := range c.seq {
				at := base.Add(time.Duration(i) * time.Hour)
				switch ch {
				case '|':
					mexec(t, f.s, `INSERT INTO hold (challenge_id, question, from_status, raised_at, run_id, answer, answered_at, answered_by, answered_channel, answered_verification, task_id)
						VALUES (?, 'q', 'in_progress', ?, ?, 'a', ?, 'owner', 'cli', 'tty_confirm', ?)`, cid, formatTimestamp(at), lastRun, formatTimestamp(at), taskID)
				case 'R':
					lastRun = lightBudgetRun(t, f, cid, runKindDelegate, "", 1, at, runResultErrored)
					mexec(t, f.s, `UPDATE run SET rate_limited = 1, task_id = ? WHERE id = ?`, taskID, lastRun)
				default:
					lastRun = lightBudgetRun(t, f, cid, runKindDelegate, "", 1, at, results[string(ch)])
					mexec(t, f.s, `UPDATE run SET task_id = ? WHERE id = ?`, taskID, lastRun)
				}
			}
			agent := f.agent
			var full, win *launchHistory
			if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
				var err error
				if full, err = loadLaunchHistoryWith(context.Background(), tx, cid, nil); err != nil {
					return err
				}
				win, err = loadLaunchHistoryWith(context.Background(), tx, cid, &historyReads{planVersion: 1, taskID: taskID})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			tid := formatTaskID(taskID)
			df, dw := full.forTask(tid).decideLaunchFull(1, agent), win.forTask(tid).decideLaunchFull(1, agent)
			if got, want := describeDecision(dw), describeDecision(df); got != want {
				t.Fatalf("窓の読み %s、全件の読み %s", got, want)
			}
			if len(win.Runs) > len(full.Runs) {
				t.Fatalf("窓の読みの方が多い: %d > %d", len(win.Runs), len(full.Runs))
			}
		})
	}
}

func describeDecision(d launchDecision) string {
	s := ""
	if d.Resume != nil {
		s += fmt.Sprintf("resume(%s,%s)", d.Resume.Kind, d.Resume.Target.ID)
	}
	if d.LimitHit != nil {
		s += fmt.Sprintf(" limit(%d/%d,%s)", d.LimitHit.Count, d.LimitHit.Limit, d.LimitHit.Last.ID)
	}
	if d.ReworkHit != nil {
		s += fmt.Sprintf(" rework(%d,%s)", d.ReworkHit.Count, d.ReworkHit.Last.ID)
	}
	return s
}
