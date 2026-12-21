package coretest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// HistoryRepo・HistoryOperation は、SeedHistory が種の計画のタスクに書くリポジトリと操作（Connectors が真なら置く connectors.json と合う）。
const (
	HistoryRepo      = "r-repo"
	HistoryOperation = "impl-op"
)

const historyConnectors = `{"version": 1,
  "connectors": [{"id": "harness", "form": "plugin", "permission_mode": "acceptEdits", "operations": [
    {"id": "impl-op", "invocation": "/h:impl {issue_number}", "interactive": false, "child_may_decide": true, "artifacts": "pr"}]}],
  "repos": [{"name": "r-repo", "remote": "o/r", "default_branch": "main", "connector": "harness"}]}`

// historySpec は、承認済みの計画の構造化した出力（タスク 1 件。検査を通る形）。implUSD・reviewUSD はタスクの枠。
func historySpec(implUSD, reviewUSD float64) string {
	b, _ := json.Marshal(map[string]any{
		"verdict": "plan", "summary": "要約", "topics": []any{}, "uses_integration": false, "size": "M",
		"done_criteria": "達成条件", "budget_impl_usd": nil, "budget_review_usd": nil, "cross_repo": false,
		"related_repos": []string{}, "question": nil,
		"expected":  []any{map[string]any{"kind": "cli", "scene": "場面", "before": "前", "after": "後"}},
		"non_goals": []string{"範囲外"}, "figure": "graph TD; A-->B",
		"tasks": []any{map[string]any{
			"key": "t1", "title": "タスク", "body": "b", "done_criteria": "d", "non_goals": []string{}, "depends_on": []string{},
			"repo": HistoryRepo, "operation": HistoryOperation, "budget_impl_usd": implUSD, "budget_review_usd": reviewUSD,
		}},
	})
	return string(b)
}

// launchHistoryChunkForSeed は、core の窓の読みが一度に読む件数（launchHistoryChunk）。種は、これを超える J5 を進行中の課題へ置く。
const launchHistoryChunkForSeed = 4

// historyJ5NotMet・historyJ5Met は、進行中の課題の J5 の run に置く、検査を通る出力。
const (
	historyJ5NotMet = `{"verdict":"not_met","reason":"理由","feedback":"直すこと"}`
	historyJ5Met    = `{"verdict":"met","reason":"理由"}`
)

// historyTasklessSpec は、タスクの行を持たない過去の課題の計画の出力（課題の単位の枠を持つ）。
func historyTasklessSpec() string {
	b, _ := json.Marshal(map[string]any{
		"verdict": "plan", "summary": "要約", "topics": []any{}, "uses_integration": false, "size": "M",
		"done_criteria": "達成条件", "budget_impl_usd": 0.001, "budget_review_usd": 0.001, "cross_repo": false,
		"related_repos": []string{}, "question": nil,
	})
	return string(b)
}

// HistoryInput は、終わった実行と済んだ作業ログを大量に持つストアの形。
// 課題は Challenges 件で、先頭の半分を完了（done）、残りを進行中・検証中・分類済みに分ける。
// 終わった実行は完了した課題と進行中の課題の両方に配る。
type HistoryInput struct {
	Challenges   int // 課題の数（0 なら 300）
	FinishedRuns int // 終わった実行の数
	ActivityRows int // 済んだ作業ログの数
	OutputBytes  int // 実行 1 件の出力の大きさ（0 なら 4096）
	// Connectors が真なら、種の計画のタスクと合う connectors.json（リポジトリ HistoryRepo・操作 HistoryOperation）を置く
	// （サイクルの数えが、委譲の対象の選びから起動の履歴の読み取りまで通る）。
	Connectors bool
}

// SeedHistory は、HistoryInput の形の記録を直接 SQL でストアへ足す（過去の記録の書き換えはしない。
// ワークスペースは core.Init 済みであること）。実行の出力は、全文を読む読み取りが重くなるように本物の大きさで入れる。
// 試験で使う既定の件数は小さくし、6 万件・12 万件は FLYWHEEL_TEST_TIMING=1 の試験だけが指定する。
func SeedHistory(t *testing.T, workspace string, in HistoryInput) {
	t.Helper()
	if in.Challenges <= 0 {
		in.Challenges = 300
	}
	if in.OutputBytes <= 0 {
		in.OutputBytes = 4096
	}
	output := strings.Repeat("x", in.OutputBytes)
	if in.Connectors {
		if err := os.WriteFile(filepath.Join(workspace, ".flywheel", "connectors.json"), []byte(historyConnectors), 0o644); err != nil {
			t.Fatalf("coretest: SeedHistory: %v", err)
		}
	}
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	ts := func(i int) string { return base.Add(time.Duration(i) * time.Second).Format("2006-01-02T15:04:05.000Z") }
	err := db.Write(context.Background(), func(tx *sql.Tx) error {
		statuses := []string{"in_progress", "verifying", "classified", "awaiting_human"}
		ids := make([]int64, 0, in.Challenges)
		doneIDs, liveIDs := []int64{}, []int64{}
		for i := 0; i < in.Challenges; i++ {
			st := "done"
			if i >= in.Challenges/2 {
				st = statuses[i%len(statuses)]
			}
			res, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES (?, ?, 'seed', ?, ?)`,
				fmt.Sprintf("課題 %d", i), st, ts(i), ts(i))
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			ids = append(ids, id)
			if st == "done" {
				doneIDs = append(doneIDs, id)
			} else {
				liveIDs = append(liveIDs, id)
			}
		}
		// 取り下げた改修課題は件数を固定し（5 件）、作業ログの増加はその課題の取り下げの履歴としても積む。
		improvementIDs := make([]int64, 0, 5)
		for i := 0; i < 5; i++ {
			res, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at, origin, improvement_layer, improvement_target)
				VALUES (?, 'withdrawn', 'seed', ?, ?, 'improvement', 'skill', ?)`, fmt.Sprintf("改修 %d", i), ts(i), ts(i), fmt.Sprintf("target-%d", i))
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			improvementIDs = append(improvementIDs, id)
		}
		// 進行中・検証中の課題は、承認済みの計画（タスク 1 件）を持つ。半分は枠を使い切る額にして、予算の判定が
		// 起動の履歴まで読む形にする。
		liveTask := map[int64]int64{}
		exhausted := []int64{} // 枠を使い切った進行中の課題。実行は件数を固定し、FinishedRuns の増加では増やさない
		openLive := []int64{}  // 枠に余裕のある進行中の課題。FinishedRuns を配る
		inProgressN := 0
		for _, cid := range liveIDs {
			var status string
			if err := tx.QueryRow(`SELECT status FROM challenge WHERE id = ?`, cid).Scan(&status); err != nil {
				return err
			}
			if status == "classified" {
				continue // 分類済みの課題（計画なし）
			}
			// 進行中の課題は 1 件おきに枠を使い切る額にする。それ以外（検証中・対応待ち）は余裕のある額。
			tight := status == "in_progress" && inProgressN%2 == 0
			if status == "in_progress" {
				inProgressN++
			}
			spec := historySpec(10, 5)
			if tight {
				exhausted = append(exhausted, cid)
				spec = historySpec(0.001, 0.001)
			} else {
				openLive = append(openLive, cid)
			}
			if _, err := tx.Exec(`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (?, 1, 'plan', ?, ?)`, cid, ts(0), spec); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO approval (challenge_id, kind, decision, target_version, plan_version, actor, channel, verification, decided_at)
				VALUES (?, 'plan', 'approved', (SELECT version FROM challenge WHERE id = ?), 1, 'seed', 'cli', 'tty_confirm', ?)`, cid, cid, ts(0)); err != nil {
				return err
			}
			if err := insertPlanTasks(tx, int(cid), 1, spec); err != nil {
				return err
			}
			var tid int64
			if err := tx.QueryRow(`SELECT id FROM task WHERE challenge_id = ?`, cid).Scan(&tid); err != nil {
				return err
			}
			liveTask[cid] = tid
		}
		// タスクの行を持たない過去の課題（見直し前の計画。課題の単位の枠）。枠を使い切る額にして、予算の判定が課題の単位の履歴の読みへ落ちる形にする。
		// 実行は、枠を使い切った課題と同じく FinishedRuns に合わせて増やす（task_id は NULL、計画の版は 1）。
		tasklessSpec := historyTasklessSpec()
		taskless := map[int64]bool{}
		for i := 0; i < 4; i++ {
			res, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES (?, 'in_progress', 'seed', ?, ?)`,
				fmt.Sprintf("過去の課題 %d", i), ts(i), ts(i))
			if err != nil {
				return err
			}
			cid, _ := res.LastInsertId()
			if _, err := tx.Exec(`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (?, 1, 'plan', ?, ?)`, cid, ts(0), tasklessSpec); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO approval (challenge_id, kind, decision, target_version, plan_version, actor, channel, verification, decided_at)
				VALUES (?, 'plan', 'approved', (SELECT version FROM challenge WHERE id = ?), 1, 'seed', 'cli', 'tty_confirm', ?)`, cid, cid, ts(0)); err != nil {
				return err
			}
			taskless[cid] = true
			exhausted = append(exhausted, cid)
		}
		stmt, err := tx.Prepare(`INSERT INTO run (cycle_id, challenge_id, kind, judgment, challenge_version, plan_version, task_id, session_id,
			pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, cost_source, output, error)
			VALUES (NULL, ?, ?, ?, 1, ?, ?, ?, 1, 'seed', ?, ?, ?, ?, 1000000, ?, ?, 'reported', ?, ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		// 枠を使い切った進行中の課題の実行（委譲と J5）も、FinishedRuns に合わせて増やす（件数に比例する読み取りを避けない）。
		perExhausted := 5
		if len(exhausted) > 0 {
			perExhausted += in.FinishedRuns / len(exhausted) / 2
		}
		total := in.FinishedRuns + len(exhausted)*perExhausted
		for i := 0; i < total; i++ {
			outputText := output
			// 実行は完了した課題と、枠に余裕のある進行中の課題へ半々に配る。枠を使い切った課題には、先頭で固定の件数だけ置く。
			var cid int64
			switch {
			case i < len(exhausted)*perExhausted:
				cid = exhausted[i%len(exhausted)]
			case i%2 == 0 && len(doneIDs) > 0:
				cid = doneIDs[(i/2)%len(doneIDs)]
			default:
				cid = openLive[(i/2)%len(openLive)]
			}
			kind, judgment := "delegate", any(nil)
			if i%5 == 0 {
				kind, judgment = "judgment", "J5"
			}
			var planVersion, taskID any
			if tid, ok := liveTask[cid]; ok {
				planVersion, taskID = 1, tid
			} else if taskless[cid] {
				planVersion = 1
			}
			bucket := "impl"
			if i%4 == 1 {
				bucket = "review"
			}
			result, errText := "succeeded", any(nil)
			if i%7 == 0 {
				result, errText = "failed", "seed error "+strings.Repeat("e", 200)
			}
			_, live := liveTask[cid]
			if (live || taskless[cid]) && kind == "judgment" {
				// 進行中の課題の J5 は、差し戻しの数えが読む succeeded で、検査を通る出力を持つ（件数に比例する読み方を避けない）。
				// 大半は not_met で、4 件に 1 件は met。
				result, errText = "succeeded", nil
				if i%4 == 3 {
					outputText = historyJ5Met
				} else {
					outputText = historyJ5NotMet
				}
			}
			if _, err := stmt.Exec(cid, kind, judgment, planVersion, taskID, fmt.Sprintf("seed-%d", i), ts(i), ts(i), ts(i+1), result, bucket, int64(1000+i%50), outputText, errText); err != nil {
				return err
			}
		}
		// 進行中の課題は、実行の件数が少ない小さい種でも、窓の読みが一度に読む件数（4 件）を超える J5 を持つ（件数の増え方が、
		// 窓の大きさで頭打ちになる所から測れるように）。
		seq := total
		insertRun := func(cid int64, kind string, judgment any, result, out string) error {
			var planVersion, taskID any
			if tid, ok := liveTask[cid]; ok {
				planVersion, taskID = 1, tid
			} else if taskless[cid] {
				planVersion = 1
			}
			seq++
			_, err := stmt.Exec(cid, kind, judgment, planVersion, taskID, fmt.Sprintf("seed-%d", seq), ts(seq), ts(seq), ts(seq+1), result, "impl", int64(1000), out, nil)
			return err
		}
		inProgressLive := append(append([]int64{}, exhausted...), openLive...)
		for _, cid := range inProgressLive {
			for k := 0; k < 3*launchHistoryChunkForSeed; k++ {
				out := historyJ5NotMet
				if k%4 == 3 {
					out = historyJ5Met
				}
				if err := insertRun(cid, "judgment", "J5", "succeeded", out); err != nil {
					return err
				}
			}
		}
		// 照合の取得の失敗を持つ進行中の課題（照合のやり直しの判定が、最後の委譲の run・その後の J5・保留を読む形）。
		// 枠を使い切った課題・余裕のある課題・タスクの行を持たない課題のそれぞれに置く。最後の委譲の run は、その後に J5 を持たない。
		for k, cid := range inProgressLive {
			if k%3 != 0 {
				continue
			}
			var status string
			if err := tx.QueryRow(`SELECT status FROM challenge WHERE id = ?`, cid).Scan(&status); err != nil {
				return err
			}
			if status != "in_progress" {
				continue
			}
			if err := insertRun(cid, "delegate", nil, "succeeded", output); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE challenge SET reconcile_fetch_failures = 1,
				reconcile_fetch_run_id = (SELECT MAX(id) FROM run WHERE challenge_id = ? AND kind = 'delegate') WHERE id = ?`, cid, cid); err != nil {
				return err
			}
		}
		// 枠に余裕のある進行中の課題は、失敗した契約の run を固定の件数だけ持つ（失敗の上限の数えが読む形）。
		for _, cid := range openLive {
			for k := 0; k < 2; k++ {
				if _, err := tx.Exec(`INSERT INTO run (challenge_id, kind, challenge_version, plan_version, task_id, session_id, pid, host, heartbeat_at, started_at, ended_at, result,
					max_budget_usd, budget_bucket, cost_usd, cost_source)
					VALUES (?, 'contract', 1, 1, ?, ?, 1, 'seed', ?, ?, ?, 'failed', 1000000, 'impl', 1000, 'reported')`,
					cid, liveTask[cid], fmt.Sprintf("seed-contract-%d-%d", cid, k), ts(0), ts(0), ts(1)); err != nil {
					return err
				}
			}
		}
		// 検証中の課題は PR の成果物を、対応待ちの課題は未回答の保留（原因の実行つき）を持つ。
		for n, cid := range liveIDs {
			var runID int64
			if err := tx.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM run WHERE challenge_id = ?`, cid).Scan(&runID); err != nil {
				return err
			}
			var status string
			if err := tx.QueryRow(`SELECT status FROM challenge WHERE id = ?`, cid).Scan(&status); err != nil {
				return err
			}
			switch {
			case status == "verifying" && runID != 0:
				if _, err := tx.Exec(`INSERT INTO run_artifact (run_id, kind, ref, state, base, verified_at) VALUES (?, 'pr', ?, 'open', 'main', ?)`,
					runID, fmt.Sprintf("https://github.com/o/r/pull/%d", n+1), ts(0)); err != nil {
					return err
				}
			case status == "awaiting_human":
				var rid any
				if runID != 0 {
					rid = runID
				}
				if _, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, run_id) VALUES (?, ?, 'in_progress', ?, ?)`,
					cid, fmt.Sprintf("問い %d", n), ts(0), rid); err != nil {
					return err
				}
			}
		}
		astmt, err := tx.Prepare(`INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, before, after)
			VALUES (?, 'seed', 'cli', 'none', 'challenge', ?, ?, NULL, ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = astmt.Close() }()
		for i := 0; i < in.ActivityRows; i++ {
			action := "update"
			if i%11 == 0 {
				action = "classify"
			}
			cid, after := ids[i%len(ids)], any(nil)
			if i%10 == 0 {
				cid, action, after = improvementIDs[(i/10)%len(improvementIDs)], "withdraw", `{"last_occurrence_id":0}`
			}
			if _, err := astmt.Exec(ts(i), cid, action, after); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("coretest: SeedHistory: %v", err)
	}
}

// UseQueryTrace は、以後に開くストアの問い合わせの数と受け取る行の数を数えられるようにし、数え始める。
// 返した関数で、ここまでの値を読んで数えるのをやめる（試験専用。試験の終わりに数えない版へ戻す）。
func UseQueryTrace(t *testing.T) *store.QueryTrace {
	t.Helper()
	restore := store.UseTracedDriver()
	tr := store.StartTrace()
	t.Cleanup(func() {
		store.StopTrace()
		restore()
	})
	return tr
}

// QueryPlans は、各 SQL の EXPLAIN QUERY PLAN の行（detail 列）を返す。
// プレースホルダ（?）は NULL を束縛する（計画の形を見るだけで、値は読まない）。
func QueryPlans(t *testing.T, workspace string, sqls []string) map[string][]string {
	t.Helper()
	db := openExisting(t, workspace)
	defer func() { _ = db.Close() }()
	out := map[string][]string{}
	err := db.Read(context.Background(), func(tx *sql.Tx) error {
		for _, q := range sqls {
			upper := strings.ToUpper(strings.TrimSpace(q))
			if !strings.HasPrefix(upper, "SELECT") && !strings.HasPrefix(upper, "WITH") {
				continue
			}
			args := make([]any, strings.Count(q, "?"))
			rows, err := tx.Query("EXPLAIN QUERY PLAN "+q, args...)
			if err != nil {
				return fmt.Errorf("explain %q: %w", q, err)
			}
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					_ = rows.Close()
					return err
				}
				out[q] = append(out[q], detail)
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("coretest: QueryPlans: %v", err)
	}
	return out
}
