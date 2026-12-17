package cli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 仮決めの区分（docs/features/supervisor-provisional-decisions.md の S5・§12）を、CLI の入口から確かめる。
// 見てほしいもの 2 件・記録だけのもの 3 件・確かめ済み 1 件のワークスペースを作る。

func reviewClassWorkspace(t *testing.T) string {
	t.Helper()
	ws := pdWorkspace(t, 6)
	coretest.SetProvisionalReviewClass(t, ws, "PD-1", "review", "名前を foo にした", "既存の呼び名に合わせたため", `["bar","baz"]`)
	for _, id := range []string{"PD-2", "PD-4", "PD-5"} {
		coretest.SetProvisionalReviewClass(t, ws, id, "record_only", "", "", "")
	}
	pdConfirmRelayed(t, ws, "PD-6")
	return ws
}

func pdIDs(list []map[string]any) []string {
	out := []string{}
	for _, e := range list {
		out = append(out, e["id"].(string))
	}
	return out
}

// 件数（status の provisional_pending）と既定の一覧は、未確認の見てほしいものだけ。--all は全部で、区分で見分けられる。
func TestProvisionalList_DefaultIsTheUnconfirmedReviewAndAllShowsEveryClass(t *testing.T) {
	t.Parallel()
	ws := reviewClassWorkspace(t)
	if got := runJSON(t, ws, "status")["provisional_pending"]; got != float64(2) {
		t.Errorf("provisional_pending = %v, want 2 (the record_only and the confirmed rows are not counted)", got)
	}
	def := pdList(t, ws)
	if !reflect.DeepEqual(pdIDs(def), []string{"PD-1", "PD-3"}) {
		t.Errorf("default list = %v, want PD-1 and PD-3", pdIDs(def))
	}
	for _, e := range def {
		if e["review_class"] != "review" {
			t.Errorf("default list element %v has review_class %v, want review", e["id"], e["review_class"])
		}
	}
	all := pdList(t, ws, "--all")
	if !reflect.DeepEqual(pdIDs(all), []string{"PD-1", "PD-2", "PD-3", "PD-4", "PD-5", "PD-6"}) {
		t.Fatalf("--all list = %v, want all six in the order recorded", pdIDs(all))
	}
	want := map[string]string{"PD-1": "review", "PD-2": "record_only", "PD-3": "review", "PD-4": "record_only", "PD-5": "record_only", "PD-6": "review"}
	for _, e := range all {
		if e["review_class"] != want[e["id"].(string)] {
			t.Errorf("%v review_class = %v, want %s", e["id"], e["review_class"], want[e["id"].(string)])
		}
	}
	if all[5]["status"] != "confirmed" || all[1]["status"] != "pending" {
		t.Errorf("statuses = %v / %v, want the record_only row to stay pending and PD-6 confirmed", all[1]["status"], all[5]["status"])
	}
}

// 一覧の各要素: 区分・要約・理由・ほかの案・課題のいまの状態を読める。書いていない値は規則で組み立てる（要約は問いと決めたこと、理由は空、ほかの案は空の配列）。
func TestProvisionalList_ElementsCarryTheDisplayValues(t *testing.T) {
	t.Parallel()
	ws := reviewClassWorkspace(t)
	all := pdList(t, ws, "--all")
	declared := all[0]
	if declared["summary"] != "名前を foo にした" || declared["reason"] != "既存の呼び名に合わせたため" || !reflect.DeepEqual(declared["alternatives"], []any{"bar", "baz"}) {
		t.Errorf("PD-1 = %v, want the stored summary, reason and alternatives", declared)
	}
	composed := all[2]
	if composed["summary"] != "問い3 → 決めたこと3" || composed["reason"] != "" {
		t.Errorf("PD-3 summary/reason = %v / %v, want the composed summary and an empty reason", composed["summary"], composed["reason"])
	}
	if alts, ok := composed["alternatives"].([]any); !ok || len(alts) != 0 {
		t.Errorf("PD-3 alternatives = %#v, want an empty array (not null)", composed["alternatives"])
	}
	for _, e := range all {
		if e["challenge_status"] != "unclassified" {
			t.Errorf("%v challenge_status = %v, want the challenge's current status", e["id"], e["challenge_status"])
		}
	}
	// 課題の状態を変えると、いまの状態が出る。
	coretest.SetChallengeStatus(t, ws, 1, "withdrawn")
	if got := pdList(t, ws)[0]["challenge_status"]; got != "withdrawn" {
		t.Errorf("challenge_status after withdrawing = %v, want withdrawn", got)
	}
}

// テキストの一覧: 見出し行の末尾が区分で、要約・理由・ほかの案の行がある（理由が空なら理由の行は出さない）。
func TestProvisionalList_TextShowsTheClassAndTheDisplayLines(t *testing.T) {
	t.Parallel()
	ws := reviewClassWorkspace(t)
	code, out, stderr := runCLIRaw(t, "provisional", "list", "--all", "--workspace", ws)
	if code != 0 || stderr != "" {
		t.Fatalf("exit=%d stderr=%q", code, stderr)
	}
	for _, want := range []string{"PD-1\tC-1\tt\tanswer\tpending\treview\n", "PD-2\tC-1\tt\tanswer\tpending\trecord_only\n",
		"  要約: 名前を foo にした\n", "  理由: 既存の呼び名に合わせたため\n", "  ほかの案: bar\n", "  ほかの案: baz\n", "  要約: 問い3 → 決めたこと3\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("text output lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "  理由:"); n != 1 {
		t.Errorf("reason lines = %d, want 1 (rows without a reason print none)", n)
	}
}

// 記録だけのものを ID で指定した認める・直すは、いまどおり受ける。認めると確かめ済みになり、記録だけのままの区分は変わらない。
func TestProvisional_RecordOnlyRowCanBeConfirmedByID(t *testing.T) {
	t.Parallel()
	ws := reviewClassWorkspace(t)
	pdConfirmRelayed(t, ws, "PD-2")
	all := pdList(t, ws, "--all")
	if all[1]["status"] != "confirmed" || all[1]["review_class"] != "record_only" {
		t.Errorf("PD-2 = %v, want confirmed and still record_only (the class is never changed)", all[1])
	}
}

// 記録だけのものを ID で指定した直すも、いまどおり受ける。直すと corrected になり、区分は記録だけのまま変わらない。
func TestProvisional_RecordOnlyRowCanBeCorrectedByID(t *testing.T) {
	t.Parallel()
	ws := reviewClassWorkspace(t)
	pdCorrect(t, ws, "PD-2", "直し")
	all := pdList(t, ws, "--all")
	if all[1]["id"] != "PD-2" || all[1]["status"] != "corrected" || all[1]["review_class"] != "record_only" {
		t.Errorf("PD-2 = %v, want corrected and still record_only (the class is never changed)", all[1])
	}
	for _, e := range pdList(t, ws) {
		if e["id"] == "PD-2" {
			t.Errorf("PD-2 is in the default list: %v", e)
		}
	}
}

// 記録だけのものだけなら、件数は 0 で、既定の一覧は空の配列。status のテキストに件数の行は出ない。
func TestProvisional_OnlyRecordOnlyRowsMeanNoPending(t *testing.T) {
	t.Parallel()
	ws := pdWorkspace(t, 2)
	coretest.SetProvisionalReviewClass(t, ws, "PD-1", "record_only", "", "", "")
	coretest.SetProvisionalReviewClass(t, ws, "PD-2", "record_only", "", "", "")
	if got := runJSON(t, ws, "status")["provisional_pending"]; got != float64(0) {
		t.Errorf("provisional_pending = %v, want 0", got)
	}
	if got := pdList(t, ws); len(got) != 0 {
		t.Errorf("default list = %v, want an empty array", got)
	}
	if got := pdList(t, ws, "--all"); len(got) != 2 {
		t.Errorf("--all list = %v, want the two record_only rows", got)
	}
	if _, text, _ := runCLIRaw(t, "status", "--workspace", ws); strings.Contains(text, "未確認の仮決め") {
		t.Errorf("status text mentions pending provisional decisions with only record_only rows:\n%s", text)
	}
}
