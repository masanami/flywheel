package server

import (
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 仮決めの区分（docs/features/supervisor-provisional-decisions.md の S5・§12）の API。
// 見てほしいもの 2 件・記録だけのもの 3 件・確かめ済み 1 件のストアで、既定の一覧は 2 件、?all=true は 6 件。CLI と同じ値。

func provisionalClassWorkspace(t *testing.T) string {
	t.Helper()
	ws := provisionalWorkspace(t, 6)
	coretest.SetProvisionalReviewClass(t, ws, "PD-1", "review", "名前を foo にした", "既存の呼び名に合わせたため", `["bar"]`)
	for _, id := range []string{"PD-2", "PD-4", "PD-5"} {
		coretest.SetProvisionalReviewClass(t, ws, id, "record_only", "", "", "")
	}
	cliRelayed(t, ws, "provisional", "confirm", "PD-6")
	return ws
}

func idsAndClasses(list []any) []string {
	out := []string{}
	for _, e := range list {
		m := e.(map[string]any)
		out = append(out, m["id"].(string)+":"+m["review_class"].(string))
	}
	return out
}

func TestProvisionalDecisionsAPI_DefaultIsTheUnconfirmedReviewAndAllCarriesTheClass(t *testing.T) {
	ws := provisionalClassWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})

	code, body := apiGet(t, port, "/api/v1/workspaces/w/provisional-decisions")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	def := provisionalBody(t, body)
	if got := idsAndClasses(def); !reflect.DeepEqual(got, []string{"PD-1:review", "PD-3:review"}) {
		t.Errorf("default list = %v, want the two unconfirmed review rows", got)
	}
	code, body = apiGet(t, port, "/api/v1/workspaces/w/provisional-decisions?all=true")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	all := provisionalBody(t, body)
	want := []string{"PD-1:review", "PD-2:record_only", "PD-3:review", "PD-4:record_only", "PD-5:record_only", "PD-6:review"}
	if got := idsAndClasses(all); !reflect.DeepEqual(got, want) {
		t.Errorf("?all=true = %v, want %v", got, want)
	}
	first := all[0].(map[string]any)
	if first["summary"] != "名前を foo にした" || first["reason"] != "既存の呼び名に合わせたため" || !reflect.DeepEqual(first["alternatives"], []any{"bar"}) || first["challenge_status"] == "" {
		t.Errorf("PD-1 = %v, want the display values and the challenge status", first)
	}
	// 記録だけのものは pending のまま。
	if st := all[1].(map[string]any)["status"]; st != "pending" {
		t.Errorf("PD-2 status = %v, want pending", st)
	}
	// 件数（状況の API の元の値と同じ数え方）。
	cli := decodeMap(t, cliJSON(t, ws, "status"))
	if cli["provisional_pending"] != float64(2) {
		t.Errorf("status provisional_pending = %v, want 2", cli["provisional_pending"])
	}
}

func TestProvisionalDecisionsAPI_ClassBodyEqualsTheCLIJSON(t *testing.T) {
	ws := provisionalClassWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for _, tc := range []struct {
		name, query string
		cli         []string
	}{
		{"既定", "", []string{"provisional", "list"}},
		{"all=true", "?all=true", []string{"provisional", "list", "--all"}},
	} {
		code, body := apiGet(t, port, "/api/v1/workspaces/w/provisional-decisions"+tc.query)
		if code != 200 {
			t.Fatalf("%s: %d %s", tc.name, code, body)
		}
		if api, cli := provisionalBody(t, body), decodeArray(t, cliJSON(t, ws, tc.cli...)); !reflect.DeepEqual(api, cli) {
			t.Errorf("%s: API differs from the CLI:\napi = %v\ncli = %v", tc.name, api, cli)
		}
	}
}

// 対話の欄の文の件数は、見てほしいものだけ。記録だけのものは数えず、文にも出さない。記録だけなら文が出ない。
func TestChatWaitingReturnedCountsOnlyTheUnconfirmedReview(t *testing.T) {
	e := newChatEnv(t)
	cycle := seedChatPending(t, e) // PD-1（proceed）
	coretest.SeedProvisionalDecision(t, e.ws, cycle, 1, "answer", `["誰が？"]`, "担当者", "2026-01-01T00:00:02.000Z")
	coretest.SetProvisionalReviewClass(t, e.ws, "PD-1", "record_only", "", "", "")
	m := notifyWaiting(t, e, returnedEmpty)
	if !strings.Contains(m.Body, "代わりに決めたことが 1 件あります") || strings.Contains(m.Body, "PD-") || strings.Contains(m.Body, "どこで？") || strings.Contains(m.Body, "誰が？") {
		t.Errorf("body %q, want a count of 1 and no individual decision", m.Body)
	}
}

func TestChatWaitingReturnedOnlyRecordOnlyMakesNoSentence(t *testing.T) {
	e := newChatEnv(t)
	seedChatPending(t, e)
	coretest.SetProvisionalReviewClass(t, e.ws, "PD-1", "record_only", "", "", "")
	waitingNull(t, e, returnedEmpty)
}

// 見てほしいものが 0 件で、記録だけのものが 2 件あり、まだ知らせていない待ちが上がったときは、待ちの知らせだけの文が 1 つ出る。
// 「代わりに決めたこと」と一覧へのリンク、記録だけのものの件数・問い・決めたこと・ID は入らない。
func TestChatWaitingReturnedRecordOnlyWithWaitingSaysOnlyTheWaiting(t *testing.T) {
	e := newChatEnv(t)
	cycle := seedChatPending(t, e) // PD-1
	coretest.SeedProvisionalDecision(t, e.ws, cycle, 1, "answer", `["誰が？"]`, "担当者", "2026-01-01T00:00:02.000Z")
	coretest.SetProvisionalReviewClass(t, e.ws, "PD-1", "record_only", "", "", "")
	coretest.SetProvisionalReviewClass(t, e.ws, "PD-2", "record_only", "", "", "")
	m := notifyWaiting(t, e, `{"returned":true,"waiting":[`+planItem+`]}`)
	if !strings.Contains(m.Body, "計画の承認") {
		t.Fatalf("body %q, want the waiting notice", m.Body)
	}
	for _, bad := range []string{"代わりに決めたことが", "任せた判断", decisionsLink, "PD-", "どこで？", "いつ？", "東京で明日", "誰が？", "担当者", "2 件"} {
		if strings.Contains(m.Body, bad) {
			t.Errorf("body %q must not contain %q", m.Body, bad)
		}
	}
}
