package core_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 本物の serve の大量の記録の E2E（web/e2e-real/refresh-load.spec.ts。AC-d94eb126）の、種づくりと書き換えの 2 つの口。
// どちらも環境変数が渡されたときだけ動く（ふだんの go test では飛ばす。種は 6 万件を超える実行を入れるので重い）。
// ほかの試験の種（TestE2ESeed）とは別のワークスペースに作る。
const (
	// E2ELoadWorkspaceEnvVar は、種を作る（TestE2ELoadSeed）・書き換える（TestE2ELoadChurn）ワークスペースのディレクトリ。
	E2ELoadWorkspaceEnvVar = "FLYWHEEL_E2E_LOAD_WORKSPACE"
	// E2ELoadControlEnvVar は、種が課題の番号を書き、書き換えのプロセスが依頼を受けるディレクトリ。
	E2ELoadControlEnvVar = "FLYWHEEL_E2E_LOAD_CONTROL"

	e2eLoadRounds    = 3
	e2eLoadFinished  = 60_001 // 6 万件を超える
	e2eLoadChurnTick = 100 * time.Millisecond
	e2eLoadDeadline  = 15 * time.Minute // 親が止め損ねたときの保険。試験の合否には使わない
)

// e2eLoadIDs は、種が control に書く ids.json の形（web/e2e-real/refresh-load.spec.ts が読む）。
type e2eLoadIDs struct {
	Status []string `json:"status"` // 周ごとに、状態を変える課題の番号（C-n）
	Human  []string `json:"human"`  // 周ごとに、新しいあなた待ちにする課題の番号
	Noise  int      `json:"noise"`  // 書き換え続ける課題の番号（数字）
}

func e2eLoadEnv(t *testing.T) (workspace, control string) {
	t.Helper()
	workspace, control = os.Getenv(E2ELoadWorkspaceEnvVar), os.Getenv(E2ELoadControlEnvVar)
	if workspace == "" || control == "" {
		t.Skipf("%s と %s が無いので飛ばす（make e2e-real の準備の段が渡す）", E2ELoadWorkspaceEnvVar, E2ELoadControlEnvVar)
	}
	workspace, err := filepath.Abs(workspace)
	if err != nil {
		t.Fatal(err)
	}
	return workspace, control
}

func e2eLoadNum(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "C-"))
	return n
}

// TestE2ELoadSeed は、終わった実行を 6 万件より多く持つ種のストア（課題 300 件・出力 1 件 4 KB）と、
// 周ごとの課題（状態を変えるもの・あなた待ちになるもの）を作る。
func TestE2ELoadSeed(t *testing.T) {
	dir, control := e2eLoadEnv(t)
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		t.Fatalf("%s=%s is not empty", E2ELoadWorkspaceEnvVar, dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	core.CopyInitTemplate(t, dir)
	coretest.SeedHistory(t, dir, coretest.HistoryInput{Challenges: 300, FinishedRuns: e2eLoadFinished, ActivityRows: e2eLoadFinished, OutputBytes: 4096})

	st, err := core.OpenWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	create := func(title string) string {
		t.Helper()
		c, err := st.CreateChallenge(ctx, core.ChannelCLI, core.CreateInput{Title: title, DoneCriteria: "完了条件"})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	ids := e2eLoadIDs{}
	noise := create("書き換え続ける課題")
	ids.Noise = e2eLoadNum(noise)
	for r := 1; r <= e2eLoadRounds; r++ {
		ids.Status = append(ids.Status, create(fmt.Sprintf("状態が変わる課題 %d", r)))
		ids.Human = append(ids.Human, create(fmt.Sprintf("あなた待ちになる課題 %d", r)))
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	// 周ごとの課題は、承認済みの計画（タスク 1 件）を持つ進行中の課題から始める（TestE2ESeed の C-2 と同じ形）。
	for _, id := range append(append([]string{}, ids.Status...), ids.Human...) {
		n := e2eLoadNum(id)
		coretest.InsertApprovedPlan(t, dir, n, "計画", seedPlanSpec(t, []string{"a"}, nil, false))
		coretest.Exec(t, dir, `UPDATE task SET status = 'in_progress' WHERE challenge_id = ?`, n)
	}

	// 変わる前と後で、画面の区分が違うことを確かめる（違わなければ、画面の試験が変化を見分けられない）。
	before := e2eLoadCategory(t, dir, ids.Status[0])
	e2eLoadApply(t, dir, ids, "status-1")
	after := e2eLoadCategory(t, dir, ids.Status[0])
	t.Logf("状態を変える前の区分 %s、後の区分 %s", before, after)
	if before == after {
		t.Fatalf("状態を変えても区分が同じ（%s）。画面の試験が変化を見分けられない", before)
	}
	// 確かめるために進めた分を、種の状態へ戻す。
	coretest.Exec(t, dir, `UPDATE challenge SET status = 'in_progress' WHERE id = ?`, e2eLoadNum(ids.Status[0]))

	b, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(control, "ids.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func e2eLoadCategory(t *testing.T, dir, id string) string {
	t.Helper()
	st, err := core.OpenWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	ov, err := st.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	cards, err := st.ListChallenges(ctx, core.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if c.ID != id {
			continue
		}
		runs, err := st.LoadCardRuns(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		p := runs.Derive(c, ov, time.Now()).Progress
		if p == nil || p.Category == nil {
			return "none"
		}
		return string(*p.Category)
	}
	t.Fatalf("%s が一覧に無い", id)
	return ""
}

// e2eLoadApply は、依頼 name（status-<周>・human-<周>）をストアへ反映する。
func e2eLoadApply(t *testing.T, dir string, ids e2eLoadIDs, name string) {
	t.Helper()
	kind, roundText, _ := strings.Cut(name, "-")
	round, err := strconv.Atoi(roundText)
	if err != nil || round < 1 || round > e2eLoadRounds {
		t.Fatalf("知らない依頼: %q", name)
	}
	switch kind {
	case "status":
		// 計画の承認待ちへ移す。画面の区分「あなた待ち」へ移る（種の検査が、前後で区分が違うことを確かめる）。
		coretest.SetChallengeStatus(t, dir, e2eLoadNum(ids.Status[round-1]), "awaiting_plan_approval")
	case "human":
		n := e2eLoadNum(ids.Human[round-1])
		coretest.InsertHold(t, dir, n, "どちらで進めますか", "in_progress", "2026-11-19T00:00:00.000Z", nil)
		coretest.Exec(t, dir, `UPDATE hold SET task_id = (SELECT id FROM task WHERE challenge_id = ? AND key = 'a') WHERE challenge_id = ?`, n, n)
		coretest.Exec(t, dir, `UPDATE challenge SET status = 'awaiting_human', version = version + 1 WHERE id = ?`, n)
	default:
		t.Fatalf("知らない依頼: %q", name)
	}
}

// TestE2ELoadChurn は、親（Playwright の試験）が止めるまで、ストアを書き換え続ける別のプロセスの本体。
// 100 ミリ秒ごとにノイズの課題の更新時刻を書いて（ストアの変化の観測が合図を出し続ける）、書いた回数を control/writes へ
// 置く。control に依頼のファイル（status-<周>・human-<周>）が置かれると反映し、終わったら <名前>.done を置く。
// control/stop が置かれたら終わる。
func TestE2ELoadChurn(t *testing.T) {
	dir, control := e2eLoadEnv(t)
	raw, err := os.ReadFile(filepath.Join(control, "ids.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ids e2eLoadIDs
	if err := json.Unmarshal(raw, &ids); err != nil {
		t.Fatal(err)
	}
	var requests []string
	for r := 1; r <= e2eLoadRounds; r++ {
		requests = append(requests, fmt.Sprintf("status-%d", r), fmt.Sprintf("human-%d", r))
	}
	deadline := time.Now().Add(e2eLoadDeadline)
	writes := 0
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(control, "stop")); err == nil {
			return
		}
		for _, name := range requests {
			if _, err := os.Stat(filepath.Join(control, name)); err != nil {
				continue
			}
			if _, err := os.Stat(filepath.Join(control, name+".done")); err == nil {
				continue
			}
			e2eLoadApply(t, dir, ids, name)
			if err := os.WriteFile(filepath.Join(control, name+".done"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		writes++
		coretest.Exec(t, dir, `UPDATE challenge SET updated_at = ? WHERE id = ?`, time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), ids.Noise)
		tmp := filepath.Join(control, "writes.tmp")
		if err := os.WriteFile(tmp, []byte(strconv.Itoa(writes)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(control, "writes")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(e2eLoadChurnTick)
	}
}
