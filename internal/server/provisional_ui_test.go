package server

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 画面から認める・直す口と、課題で絞る一覧（docs/features/supervisor-provisional-decisions.md §13・決定 18・22）を、実ストア・実際の HTTP で検証する。

const (
	pdListPath    = "/api/v1/workspaces/w/provisional-decisions"
	pdConfirmPath = pdListPath + "/confirm"
)

func pdCorrectPath(id string) string { return pdListPath + "/" + id + "/correct" }

func confirmBody(cid string, ids ...string) string {
	b, _ := json.Marshal(map[string]any{"challenge_id": cid, "provisional_ids": ids})
	return string(b)
}

// uiPDStatuses は仮決めの ID → 状態の表。
func uiPDStatuses(t *testing.T, ws string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, r := range coretest.QueryRows(t, ws, `SELECT id, status FROM provisional_decision`) {
		out[fmt.Sprintf("PD-%v", r[0])] = fmt.Sprint(r[1])
	}
	return out
}

func activityCount(t *testing.T, ws, action string) int {
	t.Helper()
	r := coretest.QueryRows(t, ws, `SELECT count(*) FROM activity WHERE action = ? AND entity = 'provisional_decision'`, action)
	var n int
	_, _ = fmt.Sscan(fmt.Sprint(r[0][0]), &n)
	return n
}

// AC-f48c0c28: challenge_id を指定すると、課題の状態に関わらずその課題の仮決めだけが返る。無ければ空・形の不正は 404・指定なしは変わらない。
func TestProvisionalDecisionsAPI_FilterByChallenge(t *testing.T) {
	ws := provisionalWorkspace(t, 2) // C-1 に PD-1・PD-2
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.InsertChallenge(t, ws, "二つ目")
	coretest.SeedProvisionalDecision(t, ws, cyc, 2, "answer", `["別"]`, "別の決定", "2026-01-01T00:01:00.000Z")
	coretest.SetChallengeStatus(t, ws, 1, "done")
	coretest.SetChallengeStatus(t, ws, 2, "withdrawn")
	coretest.SetProvisionalReviewClass(t, ws, "PD-2", "record_only", "", "", "")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})

	ids := func(path string) []string {
		code, body := apiGet(t, port, path)
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		var out []string
		for _, e := range provisionalBody(t, body) {
			out = append(out, e.(map[string]any)["id"].(string))
		}
		return out
	}
	join := func(s []string) string { return strings.Join(s, ",") }
	if got := join(ids(pdListPath + "?challenge_id=C-1")); got != "PD-1" {
		t.Errorf("C-1（完了）既定: %s, want PD-1（見てほしいものだけ）", got)
	}
	if got := join(ids(pdListPath + "?challenge_id=C-1&all=true")); got != "PD-1,PD-2" {
		t.Errorf("C-1 all: %s", got)
	}
	if got := join(ids(pdListPath + "?challenge_id=C-2")); got != "PD-3" {
		t.Errorf("C-2（取り下げ）: %s", got)
	}
	if got := ids(pdListPath + "?challenge_id=C-99"); len(got) != 0 {
		t.Errorf("在らない課題は空: %v", got)
	}
	if _, body := apiGet(t, port, pdListPath+"?challenge_id=C-99"); !strings.Contains(body, `"provisional_decisions":[]`) {
		t.Errorf("空の配列であること: %s", body)
	}
	for _, bad := range []string{"x", "C-0", "PD-1", "", "C-1x"} {
		if code, body := apiGet(t, port, pdListPath+"?challenge_id="+bad); code != 404 || errCode(t, body) != "not_found" {
			t.Errorf("challenge_id=%q: %d %s, want 404 not_found", bad, code, body)
		}
	}
	if got := join(ids(pdListPath)); got != "PD-1,PD-3" {
		t.Errorf("指定なしはエージェント全体の見てほしいもの: %s", got)
	}
}

// AC-f48c0c28: 課題が完了確認待ち・分類済でも、完了・取り下げと同じに返る。直し済みの行は既定では返らず、all=true では記録した順に含まれる。
// 返る各要素は、指定の無い一覧（?all=true）の同じ ID の要素と同じ値である。
func TestProvisionalDecisionsAPI_FilterByChallengeStatusesAndCorrected(t *testing.T) {
	ws := provisionalWorkspace(t, 2) // C-1 に PD-1・PD-2
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.InsertChallenge(t, ws, "二つ目")
	coretest.InsertChallenge(t, ws, "三つ目")
	coretest.SeedProvisionalDecision(t, ws, cyc, 2, "answer", `["別"]`, "別の決定", "2026-01-01T00:01:00.000Z")
	coretest.SeedProvisionalDecision(t, ws, cyc, 3, "answer", `["別2"]`, "別の決定2", "2026-01-01T00:02:00.000Z")
	// PD-1 は取り下げ済みの課題のうちに直す（効果なしで直し済みになる）。その後に課題の状態を替える。
	coretest.SetChallengeStatus(t, ws, 1, "withdrawn")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	if code, body := apiPost(t, port, pdCorrectPath("PD-1"), `{"text":"直す"}`); code != 200 {
		t.Fatalf("correct: %d %s", code, body)
	}
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_completion_approval")
	coretest.SetChallengeStatus(t, ws, 2, "classified")
	coretest.SetChallengeStatus(t, ws, 3, "done")

	elements := func(path string) []map[string]any {
		code, body := apiGet(t, port, path)
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		var out []map[string]any
		for _, e := range provisionalBody(t, body) {
			out = append(out, e.(map[string]any))
		}
		return out
	}
	idsOf := func(es []map[string]any) string {
		var ids []string
		for _, e := range es {
			ids = append(ids, e["id"].(string))
		}
		return strings.Join(ids, ",")
	}
	// 要素の形は all の有無で変わる（CLI の `provisional list [--all] --json` と同じ）ので、同じ all の指定なしの一覧と比べる。
	byID := func(path string) map[string]map[string]any {
		m := map[string]map[string]any{}
		for _, e := range elements(path) {
			m[e["id"].(string)] = e
		}
		return m
	}
	all := byID(pdListPath + "?all=true")
	def := byID(pdListPath)
	for _, tc := range []struct{ query, want string }{
		{"?challenge_id=C-1", "PD-2"},               // 完了確認待ち。直し済みの PD-1 は既定では返らない
		{"?challenge_id=C-1&all=true", "PD-1,PD-2"}, // 記録した順
		{"?challenge_id=C-2", "PD-3"},               // 分類済
		{"?challenge_id=C-3", "PD-4"},               // 完了
	} {
		got := elements(pdListPath + tc.query)
		if idsOf(got) != tc.want {
			t.Errorf("%s: %s, want %s", tc.query, idsOf(got), tc.want)
		}
		for _, e := range got {
			ref := def
			if strings.Contains(tc.query, "all=true") {
				ref = all
			}
			if want := ref[e["id"].(string)]; !reflect.DeepEqual(e, want) {
				t.Errorf("%s: %v の要素が指定の無い一覧と違う: %v / %v", tc.query, e["id"], e, want)
			}
		}
	}
	if all["PD-1"]["status"] != "corrected" {
		t.Errorf("PD-1 = %v, want corrected", all["PD-1"]["status"])
	}
}

// AC-5255e996・AC-9af3ad8b・AC-50d7f8e4: まとめて認めると、その課題の見せた見てほしいものだけが認めた状態になり、
// 作業ログは 1 件ごとに 1 行、記録は経路 ui・方式 none になる。ほかの課題・記録だけのものは変わらない。
func TestProvisionalConfirmAPI_ConfirmsShownSetViaUI(t *testing.T) {
	ws := provisionalWorkspace(t, 3)
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.InsertChallenge(t, ws, "二つ目")
	coretest.SeedProvisionalDecision(t, ws, cyc, 2, "answer", `["別"]`, "別の決定", "2026-01-01T00:01:00.000Z")
	coretest.SetProvisionalReviewClass(t, ws, "PD-3", "record_only", "", "", "")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})

	code, body := apiPost(t, port, pdConfirmPath, confirmBody("C-1", "PD-2", "PD-1", "PD-1"))
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	list := provisionalBody(t, body)
	if len(list) != 2 || list[0].(map[string]any)["id"] != "PD-1" || list[1].(map[string]any)["status"] != "confirmed" {
		t.Errorf("認めた後の要素を ID の順に返す: %s", body)
	}
	st := uiPDStatuses(t, ws)
	if st["PD-1"] != "confirmed" || st["PD-2"] != "confirmed" || st["PD-3"] != "pending" || st["PD-4"] != "pending" {
		t.Errorf("statuses = %v", st)
	}
	if n := activityCount(t, ws, core.ActivityActionProvisionalConfirm); n != 2 {
		t.Errorf("作業ログは 1 件ごとに 1 行: %d", n)
	}
	for _, r := range coretest.QueryRows(t, ws, `SELECT confirmed_route, confirmed_method FROM provisional_decision WHERE status = 'confirmed'`) {
		if r[0] != "ui" || r[1] != "none" {
			t.Errorf("route/method = %v", r)
		}
	}
}

// AC-fe99cd5d: 見せた組が書き込みの時点と違えば（足りない・余る・先に確かめ済み・記録だけ）conflict で、1 件も認めない。
func TestProvisionalConfirmAPI_MismatchedSetIsConflict(t *testing.T) {
	ws := provisionalWorkspace(t, 3)
	coretest.SetProvisionalReviewClass(t, ws, "PD-3", "record_only", "", "", "")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for name, body := range map[string]string{
		"足りない":     confirmBody("C-1", "PD-1"),
		"記録だけを含む":  confirmBody("C-1", "PD-1", "PD-2", "PD-3"),
		"別の課題の ID": confirmBody("C-1", "PD-1", "PD-9"),
		"課題が違う":    confirmBody("C-2", "PD-1", "PD-2"),
	} {
		code, res := apiPost(t, port, pdConfirmPath, body)
		if code != 409 || errCode(t, res) != "conflict" {
			t.Errorf("%s: %d %s, want 409 conflict", name, code, res)
		}
	}
	// 一部が先に確かめ済みになっていたときも、組の違いとして断る。
	coretest.Exec(t, ws, `UPDATE provisional_decision SET status='confirmed' WHERE id = 1`)
	if code, res := apiPost(t, port, pdConfirmPath, confirmBody("C-1", "PD-1", "PD-2")); code != 409 || errCode(t, res) != "conflict" {
		t.Errorf("先に確かめ済み: %d %s", code, res)
	}
	st := uiPDStatuses(t, ws)
	if st["PD-2"] != "pending" || st["PD-3"] != "pending" {
		t.Errorf("1 件も変えない: %v", st)
	}
	if n := activityCount(t, ws, core.ActivityActionProvisionalConfirm); n != 0 {
		t.Errorf("作業ログも増えない: %d", n)
	}
}

// 途中の書き込みが失敗したら、全部を巻き戻す（1 つのトランザクション）。
func TestProvisionalConfirmAPI_WriteFailureRollsBackAll(t *testing.T) {
	ws := provisionalWorkspace(t, 3)
	coretest.Exec(t, ws, `CREATE TRIGGER fail_second BEFORE UPDATE ON provisional_decision WHEN NEW.id = 2 BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, res := apiPost(t, port, pdConfirmPath, confirmBody("C-1", "PD-1", "PD-2", "PD-3"))
	if code < 500 {
		t.Fatalf("書き込みの失敗は断る: %d %s", code, res)
	}
	for id, s := range uiPDStatuses(t, ws) {
		if s != "pending" {
			t.Errorf("%s = %s, want pending（全部巻き戻す）", id, s)
		}
	}
	if n := activityCount(t, ws, core.ActivityActionProvisionalConfirm); n != 0 {
		t.Errorf("作業ログが残った: %d", n)
	}
}

// 本文の誤りは 400 で、何も書かない。CSRF の無い要求は書かない。
func TestProvisionalWriteAPIs_RejectBadBodies(t *testing.T) {
	ws := provisionalWorkspace(t, 2)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for name, tc := range map[string][2]string{
		"組が空で認めるものも無い": {pdConfirmPath, `{"challenge_id":"C-9","provisional_ids":[]}`},
		"課題の指定なし":      {pdConfirmPath, `{"provisional_ids":["PD-1"]}`},
		"未知のキー":        {pdConfirmPath, `{"challenge_id":"C-1","provisional_ids":["PD-1"],"x":1}`},
		"形の不正な ID":     {pdConfirmPath, `{"challenge_id":"C-1","provisional_ids":["x"]}`},
		"後ろに続き":        {pdConfirmPath, `{"challenge_id":"C-1","provisional_ids":["PD-1"]}{}`},
		"直し: 未知のキー":    {pdCorrectPath("PD-1"), `{"text":"t","x":1}`},
		"直し: 空":        {pdCorrectPath("PD-1"), `{"text":""}`},
		"直し: 空白だけ":     {pdCorrectPath("PD-1"), `{"text":" \n\t"}`},
	} {
		if code, res := apiPost(t, port, tc[0], tc[1]); code != 400 || errCode(t, res) != "validation_failed" {
			t.Errorf("%s: %d %s, want 400 validation_failed", name, code, res)
		}
	}
	if code, _ := apiPost(t, port, pdCorrectPath("PD-99"), `{"text":"t"}`); code != 404 {
		t.Errorf("在らない ID: %d", code)
	}
	if code, _ := apiGet(t, port, pdConfirmPath); code != 404 {
		t.Errorf("GET は受けない: %d", code)
	}
	for id, s := range uiPDStatuses(t, ws) {
		if s != "pending" {
			t.Errorf("%s = %s", id, s)
		}
	}
}

// AC-48a420c2・AC-50d7f8e4: 直すと、課題の状態に応じて計画の作り直し・新しい課題・記録だけのどれかが起き、応答の要素に結果が載る。
func TestProvisionalCorrectAPI_EffectByChallengeStatus(t *testing.T) {
	for _, tc := range []struct {
		status, effect string
		newChallenge   bool
		wantStatus     string
	}{
		{"withdrawn", "none", false, "withdrawn"},
		{"done", "new_challenge", true, "done"},
		{"in_progress", "replan", false, "classified"},
	} {
		ws := provisionalWorkspace(t, 1)
		coretest.SetChallengeStatus(t, ws, 1, tc.status)
		_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
		before := coretest.CountChallenges(t, ws)
		code, body := apiPost(t, port, pdCorrectPath("PD-1"), `{"text":"こう直す"}`)
		if code != 200 {
			t.Fatalf("%s: %d %s", tc.status, code, body)
		}
		var res struct {
			D map[string]any `json:"provisional_decision"`
		}
		if err := json.Unmarshal([]byte(body), &res); err != nil {
			t.Fatal(err)
		}
		if res.D["status"] != "corrected" || res.D["correction_effect"] != tc.effect || res.D["correction_text"] != "こう直す" || res.D["confirmed_route"] != "ui" || res.D["confirmed_method"] != "none" {
			t.Errorf("%s: %v", tc.status, res.D)
		}
		if (res.D["correction_challenge_id"] != nil) != tc.newChallenge {
			t.Errorf("%s: correction_challenge_id = %v", tc.status, res.D["correction_challenge_id"])
		}
		want := before
		if tc.newChallenge {
			want++
		}
		if got := coretest.CountChallenges(t, ws); got != want {
			t.Errorf("%s: challenges = %d, want %d", tc.status, got, want)
		}
		rows := coretest.QueryRows(t, ws, `SELECT status FROM challenge WHERE id = 1`)
		if fmt.Sprint(rows[0][0]) != tc.wantStatus {
			t.Errorf("%s: challenge status = %v, want %s", tc.status, rows[0][0], tc.wantStatus)
		}
		if n := activityCount(t, ws, core.ActivityActionProvisionalCorrect); n != 1 {
			t.Errorf("%s: 作業ログ = %d", tc.status, n)
		}
	}
}

// AC-3373082c: 同じ仮決めへの直しを二度送っても、直しの記録と新しい課題は 1 つだけ。2 回目は invalid_transition。
func TestProvisionalCorrectAPI_SecondCorrectionIsRefused(t *testing.T) {
	ws := provisionalWorkspace(t, 1)
	coretest.SetChallengeStatus(t, ws, 1, "done")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	if code, body := apiPost(t, port, pdCorrectPath("PD-1"), `{"text":"一度目"}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	challenges := coretest.CountChallenges(t, ws)
	code, body := apiPost(t, port, pdCorrectPath("PD-1"), `{"text":"二度目"}`)
	if code != 409 || errCode(t, body) != "invalid_transition" {
		t.Errorf("2 回目: %d %s", code, body)
	}
	if got := coretest.CountChallenges(t, ws); got != challenges {
		t.Errorf("新しい課題が増えた: %d → %d", challenges, got)
	}
	if n := activityCount(t, ws, core.ActivityActionProvisionalCorrect); n != 1 {
		t.Errorf("直しの記録 = %d", n)
	}
	rows := coretest.QueryRows(t, ws, `SELECT correction FROM provisional_decision WHERE id = 1`)
	if fmt.Sprint(rows[0][0]) != "一度目" {
		t.Errorf("直しの文が書き換わった: %v", rows[0][0])
	}
}

// AC-7cba367a: 直せない状態（対応待ち）の課題の直しは、理由つきで断られ、何も変わらない。
func TestProvisionalCorrectAPI_RefusedWhenChallengeAwaitsHuman(t *testing.T) {
	ws := provisionalWorkspace(t, 1)
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_human")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiPost(t, port, pdCorrectPath("PD-1"), `{"text":"書いた文"}`)
	if code != 409 || errCode(t, body) != "invalid_transition" || !strings.Contains(body, "PD-1") {
		t.Errorf("%d %s", code, body)
	}
	if uiPDStatuses(t, ws)["PD-1"] != "pending" || coretest.CountChallenges(t, ws) != 1 {
		t.Errorf("何も変えない")
	}
}

// AC-7cba367a: 課題に作業している契約の実行があると、直しは core の ErrValidation（400 validation_failed）で理由つきに断られ、何も変わらない。
func TestProvisionalCorrectAPI_RefusedWhenContractRunIsWorking(t *testing.T) {
	ws := provisionalWorkspace(t, 1)
	coretest.SetChallengeStatus(t, ws, 1, "in_progress")
	coretest.InsertContractRun(t, ws, 1, "c", "ext-working", "running")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	challenges := coretest.CountChallenges(t, ws)
	activities := coretest.QueryRows(t, ws, `SELECT count(*) FROM activity`)
	code, body := apiPost(t, port, pdCorrectPath("PD-1"), `{"text":"書いた文"}`)
	if code != 400 || errCode(t, body) != "validation_failed" || errMessage(t, body) == "" {
		t.Errorf("%d %s, want 400 validation_failed with a reason", code, body)
	}
	if uiPDStatuses(t, ws)["PD-1"] != "pending" {
		t.Errorf("仮決めが pending でない: %v", uiPDStatuses(t, ws))
	}
	if got := coretest.CountChallenges(t, ws); got != challenges {
		t.Errorf("課題の数が変わった: %d → %d", challenges, got)
	}
	if st := coretest.QueryRows(t, ws, `SELECT status FROM challenge WHERE id = 1`); fmt.Sprint(st[0][0]) != "in_progress" {
		t.Errorf("課題の状態が変わった: %v", st[0][0])
	}
	if got := coretest.QueryRows(t, ws, `SELECT count(*) FROM activity`); fmt.Sprint(got) != fmt.Sprint(activities) {
		t.Errorf("作業ログが変わった: %v → %v", activities, got)
	}
}

// AC-9af3ad8b: 認める・直すは、Host・Origin の検査を通らない要求を断り、CSRF の値が無ければ書かない。
func TestProvisionalWriteAPIs_NeedCSRF(t *testing.T) {
	ws := provisionalWorkspace(t, 1)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for _, path := range []string{pdConfirmPath, pdCorrectPath("PD-1")} {
		code, _ := postWith(t, port, path, "wrong-token", fmt.Sprintf("127.0.0.1:%d", port), "")
		if code != 403 {
			t.Errorf("%s: 誤った CSRF = %d, want 403", path, code)
		}
	}
	if uiPDStatuses(t, ws)["PD-1"] != "pending" {
		t.Errorf("書いてはいけない")
	}
}

// 見せた組が空でも、未確認の見てほしいものがあれば組の違いとして conflict。本文は完了の承認の口と同じ 16 KiB を超えると断る。
func TestProvisionalConfirmAPI_EmptySetConflictsAndBodyLimit(t *testing.T) {
	ws := provisionalWorkspace(t, 2)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	if code, res := apiPost(t, port, pdConfirmPath, `{"challenge_id":"C-1","provisional_ids":[]}`); code != 409 || errCode(t, res) != "conflict" {
		t.Errorf("空の組: %d %s", code, res)
	}
	big := `{"challenge_id":"C-1","provisional_ids":["PD-1"],"pad":"` + strings.Repeat("x", 17<<10) + `"}`
	if code, _ := apiPost(t, port, pdConfirmPath, big); code != 400 {
		t.Errorf("上限超過: %d", code)
	}
	bigText := `{"text":"` + strings.Repeat("x", 17<<10) + `"}`
	if code, _ := apiPost(t, port, pdCorrectPath("PD-1"), bigText); code != 400 {
		t.Errorf("直す口の上限超過: %d", code)
	}
	if uiPDStatuses(t, ws)["PD-1"] != "pending" {
		t.Errorf("書いてはいけない")
	}
}

func errMessage(t *testing.T, body string) string {
	t.Helper()
	var doc struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("body = %q: %v", body, err)
	}
	return doc.Error.Message
}
