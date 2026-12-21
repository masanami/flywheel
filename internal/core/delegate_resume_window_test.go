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
		// 委譲の run・J5・保留・send_back の並び（古い順）。
		// 委譲: s=succeeded e=errored t=timed_out l=launch_failed b=budget_exhausted R=枠超過で切れた errored。
		// J5: N=not_met M=met U=not_met（コンフリクトの置き換え。数えない）X=検査を通らない出力 F=errored（読まれない）。
		// |=オーナーが答えた保留 S=スーパーバイザーが閉じた保留 B=スーパーバイザーの send_back（executed）。
		seq string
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
		// J5（差し戻しの数え・最新の判定・差し戻しの再開）。窓は 4 件ずつ読むので、5 件以上の並びで境や上限で止まる場合を含める。
		{"j5_not_met_resume", "sN"},
		{"j5_limit_hit", "sNsN"},
		{"j5_not_met_then_met", "sNsNsM"},
		{"j5_met_then_not_met", "sMsN"},
		{"j5_many_not_met_hold_cut", "sNNNNNN|sN"},
		{"j5_boundary_then_limit", "sNNNN|sNsN"},
		{"j5_boundary_below_limit", "sNNNNNN|N"},
		{"j5_boundary_then_met", "sNNNNN|sNsM"},
		{"j5_uncounted_run", "sUUUUUNs"},
		{"j5_invalid_output_run", "sNXXXXXs"},
		{"j5_errored_run", "sNFFFFFs"},
		{"j5_supervisor_hold_not_boundary", "sNsNSsN"},
		{"j5_over_limit_with_supervisor_hold", "sNsNSsNsNsN"},
		{"j5_send_back_after_last", "sNsNB"},
		{"j5_send_back_before_not_met", "sBsNsN"},
		{"j5_send_back_between", "sNsBsN"},
		{"j5_send_back_with_boundary", "sNNNNN|BsN"},
		{"j5_send_back_many_before_boundary", "sNNNNNBNN|sN"},
		{"j5_send_back_over_window", "sNNNNNNNBsN"},
		{"j5_failed_after_not_met", "sNsee"},
		{"j5_launch_failed_after_not_met", "sNl"},
		{"j5_many_met", "sMMMMMMMMsN"},
		{"j5_limit_exceeded_by_owner_answered_hold", "sNsN|sNsNsN"},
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
			var cycleID int64
			mexec(t, f.s, `INSERT INTO cycle (trigger, budget_usd, started_at) VALUES ('manual', 0, '2026-12-01T00:00:00.000Z')`)
			if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
				return tx.QueryRow(`SELECT MAX(id) FROM cycle`).Scan(&cycleID)
			}); err != nil {
				t.Fatal(err)
			}
			j5Outputs := map[rune]string{
				'N': `{"verdict":"not_met","reason":"r","feedback":"直すこと"}`,
				'M': `{"verdict":"met","reason":"r"}`,
				'U': `{"verdict":"not_met","reason":"r","feedback":"f","conflict_overridden_from":"met"}`,
				'X': `{"verdict":"not_met","reason":"r"}`,
				'F': ``,
			}
			for i, ch := range c.seq {
				at := base.Add(time.Duration(i) * time.Hour)
				switch ch {
				case 'N', 'M', 'U', 'X', 'F':
					result := runResultSucceeded
					if ch == 'F' {
						result = runResultErrored
					}
					lastRun = lightBudgetRun(t, f, cid, runKindJudgment, JudgmentJ5, 1, at, result)
					mexec(t, f.s, `UPDATE run SET task_id = ?, output = ? WHERE id = ?`, taskID, j5Outputs[ch], lastRun)
				case 'S':
					mexec(t, f.s, `INSERT INTO hold (challenge_id, question, from_status, raised_at, run_id, answer, answered_at, answered_by, answered_channel, answered_verification, task_id)
						VALUES (?, 'q', 'in_progress', ?, ?, 'a', ?, 'supervisor', 'invoker', 'none', ?)`, cid, formatTimestamp(at), lastRun, formatTimestamp(at), taskID)
				case 'B':
					mexec(t, f.s, `INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at, task_id)
						VALUES (?, ?, 'rework_limit', 'send_back', 'f', '', '[]', 'executed', ?, ?)`, cycleID, cid, formatTimestamp(at), taskID)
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
				win, err = loadLaunchHistoryWith(context.Background(), tx, cid, &historyReads{planVersion: 1, taskID: taskID, reworkLimit: agent.ReworkLimit})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			tid := formatTaskID(taskID)
			df, dw := full.forTask(tid).decideLaunchFull(1, agent), win.forTask(tid).decideLaunchFull(1, agent)
			if got, want := describeDecision(dw), describeDecision(df); got != want {
				t.Fatalf("窓の読み %s、全件の読み %s", got, want)
			}
			// 窓の J5 は、最新の検査を通った判定を含み、全件の読みの部分集合（send_back の起点を足したものを含む）。
			fullV := map[int64]bool{}
			for _, v := range full.Verifications {
				fullV[runIntID(v)] = true
			}
			for _, v := range win.Verifications {
				if !fullV[runIntID(v)] {
					t.Fatalf("窓の J5 %s が全件の読みに無い", v.ID)
				}
			}
			if len(win.Verifications) > len(full.Verifications) {
				t.Fatalf("窓の J5 の方が多い")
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
		s += fmt.Sprintf("resume(%s,%s,%q)", d.Resume.Kind, d.Resume.Target.ID, d.Resume.Feedback)
	}
	if d.LimitHit != nil {
		s += fmt.Sprintf(" limit(%d/%d,%s)", d.LimitHit.Count, d.LimitHit.Limit, d.LimitHit.Last.ID)
	}
	if d.ReworkHit != nil {
		// 回数は上限で頭打ちにして比べる（窓は、上限に達した所で数えるのをやめうる。loadJ5Window）。
		n := d.ReworkHit.Count
		if n > d.ReworkHit.Limit {
			n = d.ReworkHit.Limit
		}
		s += fmt.Sprintf(" rework(%d,%s)", n, d.ReworkHit.Last.ID)
	}
	return s
}
