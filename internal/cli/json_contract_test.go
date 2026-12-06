package cli

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// 成功時の公開 CLI JSON の契約。期待値はテストコードで管理し、Markdown の仕様書を読まない。
type jsonContract struct {
	// topLevel はコマンド名ごとの、最上位のキーの集合の候補（approve・reject は
	// <C-ID> と <OP-ID> で形が 2 つある）。
	topLevel map[string][]map[string]bool
	// entity は要素の名前（challenge・plan・approval・hold・operation・activity）
	// ごとのキーの集合。
	entity map[string]map[string]bool
}

// assertReleasePhaseContract は release の段（cycle の phases の要素と `op exec` の phase が共有する形）の
// 1 要素 pm が公開契約の形と一致することを検査する。
func assertReleasePhaseContract(t *testing.T, doc jsonContract, where string, pm map[string]any) {
	t.Helper()
	if got := keysOf(pm); !reflect.DeepEqual(got, doc.entity["release_phase"]) {
		t.Errorf("%s keys = %v, expected = %v", where, sortedKeys(got), sortedKeys(doc.entity["release_phase"]))
	}
	items, ok := pm["items"].([]any)
	if !ok {
		t.Errorf("%s.items = %#v, want an array (never null)", where, pm["items"])
	}
	for j, it := range items {
		im, _ := it.(map[string]any)
		got := keysOf(im)
		// 省略できるキーは無い（new_operation_id・reopen_reason は items では出さない）。
		if !reflect.DeepEqual(got, doc.entity["release_item"]) {
			t.Errorf("%s.items[%d] keys = %v, expected = %v", where, j, sortedKeys(got), sortedKeys(doc.entity["release_item"]))
		}
	}
	tidied, ok := pm["tidied"].([]any)
	if !ok {
		t.Errorf("%s.tidied = %#v, want an array (never null)", where, pm["tidied"])
	}
	for j, td := range tidied {
		tm, _ := td.(map[string]any)
		got := keysOf(tm)
		for _, optional := range []string{"closed_reason", "new_operation_id", "reopen_reason", "wait_reason", "cancel_note"} {
			delete(got, optional)
		}
		if want := map[string]bool{"action": true, "challenge_id": true, "operation_id": true}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s.tidied[%d] keys = %v, expected = %v (+ optional closed_reason, new_operation_id, reopen_reason, wait_reason, cancel_note)", where, j, sortedKeys(got), sortedKeys(want))
		}
		action, _ := tm["action"].(string)
		switch action {
		case "closed":
			if _, has := tm["closed_reason"]; !has {
				t.Errorf("%s.tidied[%d] is closed without closed_reason", where, j)
			}
		case "reopened":
			if _, has := tm["reopen_reason"]; !has {
				t.Errorf("%s.tidied[%d] is reopened without reopen_reason", where, j)
			}
		case "needs_human", "skipped":
			if _, has := tm["wait_reason"]; !has {
				t.Errorf("%s.tidied[%d] is %s without wait_reason", where, j, action)
			}
		default:
			t.Errorf("%s.tidied[%d].action = %q, want closed, reopened, needs_human or skipped", where, j, action)
		}
	}
	ns, ok := pm["not_started"].([]any)
	if !ok {
		t.Errorf("%s.not_started = %#v, want an array (never null)", where, pm["not_started"])
	}
	for j, n := range ns {
		nm, _ := n.(map[string]any)
		got := keysOf(nm)
		if d, has := nm["detail"]; has {
			if s, _ := d.(string); s == "" {
				t.Errorf("%s.not_started[%d] has an empty detail, want the key omitted", where, j)
			}
			delete(got, "detail")
		}
		if !reflect.DeepEqual(got, doc.entity["release_not_started"]) {
			t.Errorf("%s.not_started[%d] keys = %v, expected = %v (+ optional detail)", where, j, sortedKeys(got), sortedKeys(doc.entity["release_not_started"]))
		}
	}
}

// expectedCyclePhaseNames は cycle の JSON の phase の閉集合（§IF / API「`phase` は
// `ingest | classify | plan | run | verify` の閉集合」）。M4.5 で release（最初）・learn・improve、M5 S1 で backup（最後）が加わり、要求と Issue の前半で settle（release の直後）が加わった。cycle は 11 の段をすべて出す。
var expectedCyclePhaseNames = map[string]bool{"ingest": true, "classify": true, "plan": true, "run": true, "verify": true, "release": true, "settle": true, "supervise": true, "learn": true, "improve": true, "backup": true}

// assertCycleContract は cycle の成功時の出力 out の内側（周の記録・段・items・not_started・
// ingest の result）が、文書の例と同じ形であることを検査する（最上位のキーは
// assertJSONContract の共通の検査が見る）。
func assertCycleContract(t *testing.T, doc jsonContract, out map[string]any) {
	t.Helper()
	if started, _ := out["started"].(bool); !started {
		// 周を始めなかった（進めるものが無い）形: cycle は null・phases は空・理由つき。
		phases, isArr := out["phases"].([]any)
		if out["cycle"] != nil || !isArr || len(phases) != 0 || out["not_started_reason"] != "nothing_to_advance" {
			t.Errorf("cycle (not started): cycle=%#v phases=%#v not_started_reason=%#v, want null / [] / nothing_to_advance", out["cycle"], out["phases"], out["not_started_reason"])
		}
		return
	}
	rec, ok := out["cycle"].(map[string]any)
	if !ok {
		t.Errorf("cycle: `cycle` is not an object: %#v", out["cycle"])
		return
	}
	if got := keysOf(rec); !reflect.DeepEqual(got, doc.entity["cycle_record"]) {
		t.Errorf("cycle.cycle keys = %v, expected = %v", sortedKeys(got), sortedKeys(doc.entity["cycle_record"]))
	}
	phases, ok := out["phases"].([]any)
	if !ok || len(phases) == 0 {
		t.Errorf("cycle: phases = %#v, want a non-empty array", out["phases"])
		return
	}
	for i, p := range phases {
		pm, ok := p.(map[string]any)
		if !ok {
			t.Errorf("cycle.phases[%d] is not an object: %#v", i, p)
			continue
		}
		name, _ := pm["phase"].(string)
		if !expectedCyclePhaseNames[name] {
			t.Errorf("cycle.phases[%d].phase = %v, want a member of the documented closed set", i, pm["phase"])
		}
		where := fmt.Sprintf("cycle.phases[%d](%s)", i, name)
		if name == "release" {
			assertReleasePhaseContract(t, doc, where, pm)
			continue
		}
		if name == "backup" {
			assertBackupPhaseContract(t, where, pm)
			continue
		}
		if name == "supervise" {
			// supervise の段は items を持たず、処理した件数 processed と手ごとの件数 hands を持つ（docs/features/m3-invoker-delegation.md）。
			if got := sortedKeys(keysOf(pm)); !reflect.DeepEqual(got, []string{"hands", "not_started", "phase", "processed", "skipped"}) {
				t.Errorf("%s keys = %v, expected = [hands not_started phase processed skipped]", where, got)
			}
			continue
		}
		if name == "ingest" {
			if got := keysOf(pm); !reflect.DeepEqual(got, doc.entity["cycle_phase_ingest"]) {
				t.Errorf("%s keys = %v, expected = %v", where, sortedKeys(got), sortedKeys(doc.entity["cycle_phase_ingest"]))
			}
			if res, ok := pm["result"].(map[string]any); ok {
				// ingest の result は ingest --json と同じ形（sources > repos > items の各要素）。
				if _, has := res["sources"]; !has {
					t.Errorf("%s.result lacks `sources`", where)
				}
				assertEntityContract(t, doc, where+".result", res)
			}
			continue
		}
		assertPhaseContract(t, doc, where, pm)
	}
}

// assertBackupPhaseContract は backup の段の 1 要素 pm が、m5 の仕様（§IF / API「`backup` の段の JSON」）の
// 形 `{"phase", "skipped", "result": {"outcome", "commit", "detail"}}` と一致することを検査する。
func assertBackupPhaseContract(t *testing.T, where string, pm map[string]any) {
	t.Helper()
	if got := sortedKeys(keysOf(pm)); !reflect.DeepEqual(got, []string{"phase", "result", "skipped"}) {
		t.Errorf("%s keys = %v, expected = [phase result skipped]", where, got)
	}
	if pm["skipped"] != false {
		t.Errorf("%s.skipped = %v, want false", where, pm["skipped"])
	}
	res, ok := pm["result"].(map[string]any)
	if !ok {
		t.Errorf("%s.result is not an object: %#v", where, pm["result"])
		return
	}
	if got := sortedKeys(keysOf(res)); !reflect.DeepEqual(got, []string{"commit", "detail", "outcome"}) {
		t.Errorf("%s.result keys = %v, expected = [commit detail outcome]", where, got)
	}
}

// assertPhaseContract は判断の段（分類・計画）の 1 要素 pm が公開契約の形と一致することを検査する
// （cycle の phases の要素も、`--auto` の個別の操作の `{"phase": {…}}` の phase も同じ形）。
func assertPhaseContract(t *testing.T, doc jsonContract, where string, pm map[string]any) {
	t.Helper()
	if _, ok := pm["serial_groups"]; ok {
		// 直列化グループの廃止（docs/features/core-redesign.md）。委譲の段も判断の段と同じ形で、serial_groups を持たない。
		t.Errorf("%s: has a serial_groups key: %#v", where, pm["serial_groups"])
	}
	if got := keysOf(pm); !reflect.DeepEqual(got, doc.entity["cycle_phase_judgment"]) {
		t.Errorf("%s keys = %v, expected = %v", where, sortedKeys(got), sortedKeys(doc.entity["cycle_phase_judgment"]))
	}
	// improve の段の items は J8 の run ごとの要素（AC-326）、not_started は challenge_id を持たない（failure_limit）。
	isImprove := pm["phase"] == "improve"
	wantItem, wantNS := doc.entity["cycle_item"], doc.entity["cycle_not_started"]
	if isImprove {
		wantItem = doc.entity["improve_item"]
		wantNS = map[string]bool{}
		for k := range doc.entity["cycle_not_started"] {
			if k != "challenge_id" {
				wantNS[k] = true
			}
		}
	}
	items, _ := pm["items"].([]any)
	for j, it := range items {
		im, ok := it.(map[string]any)
		if !ok {
			t.Errorf("%s.items[%d] is not an object", where, j)
			continue
		}
		if got := keysOf(im); !reflect.DeepEqual(got, wantItem) {
			t.Errorf("%s.items[%d] keys = %v, expected = %v", where, j, sortedKeys(got), sortedKeys(wantItem))
		}
	}
	ns, _ := pm["not_started"].([]any)
	for j, n := range ns {
		nm, ok := n.(map[string]any)
		if !ok {
			t.Errorf("%s.not_started[%d] is not an object", where, j)
			continue
		}
		got := keysOf(nm)
		if d, has := nm["detail"]; has { // detail は空文字のときだけ持たない（M4.5 §IF / API）
			if s, _ := d.(string); s == "" {
				t.Errorf("%s.not_started[%d] has an empty detail, want the key omitted", where, j)
			}
			delete(got, "detail")
		}
		if !reflect.DeepEqual(got, wantNS) {
			t.Errorf("%s.not_started[%d] keys = %v, expected = %v", where, j, sortedKeys(got), sortedKeys(wantNS))
		}
	}
	if _, ok := pm["items"].([]any); !ok {
		t.Errorf("%s.items = %#v, want an array (never null)", where, pm["items"])
	}
	if _, ok := pm["not_started"].([]any); !ok {
		t.Errorf("%s.not_started = %#v, want an array (never null)", where, pm["not_started"])
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func keysOf(m map[string]any) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}

// jsonEntityOf は出力のキー名から、その値（オブジェクト、または配列の要素）の
// 要素の名前を返す。
var jsonEntityOf = map[string]string{
	"challenge": "challenge", "challenges": "challenge",
	// show の plans の要素は plan に spec を足した形（#85。m3 §IF / API「show」）。
	"plan": "plan", "plans": "show_plan",
	"approval": "approval", "approvals": "approval",
	"hold": "hold", "holds": "hold",
	"operation": "operation", "operations": "operation",
	"activities":     "activity",
	"source_binding": "source_binding",
	// show の challenge.dependencies・status の actionable.challenges[].unmet_dependencies の要素（M4.5 S2）。
	"dependencies": "dependency", "unmet_dependencies": "unmet_dependency",
	// discrepancies は status の needs_human 配下の食い違いの一覧
	// （docs/features/m2-github-issue-ingest.md §食い違いの表示。#58 で追加）。
	"discrepancies": "discrepancy",
	// ingest の入れ子の要素（#59）。sources（最上位の一覧）> repos（取り込み元の
	// 中の一覧）> items（リポジトリの中の一覧）の3段。
	"sources": "source",
	"repos":   "repo",
	"items":   "item",
	// runs（#81。docs/features/m3-invoker-delegation.md §IF / API「runs」）。
	"runs": "run",
	// show の followups と followup list の followups の要素（S2b）。
	"followups": "followup",
	// goal list の goals の要素と、goal add・edit・withdraw の goal（目標の記録）。
	"goals": "goal",
	// show の source_children の要素（S2b。取り込み元の子）。文書の表の行の名前は、末尾の s を除いても変わらない
	// （children）ので、要素の形の名前も source_children のままになる。
	"source_children": "source_children",
	// slot clear の slot（S2。§IF / API の「slot clear」の行）。
	"slot": "slot",
	// status.needs_human.budget_exhausted（S2。§IF / API の「status.needs_human.budget_exhausted」の行）。
	"budget_exhausted": "budget_exhausted",
}

// assertEntityContract は出力の中の要素（オブジェクトと配列の要素）の
// キーが、文書の要素の形と一致することを再帰的に検査する。
func assertEntityContract(t *testing.T, doc jsonContract, where string, v map[string]any) {
	t.Helper()
	for k, val := range v {
		entity, known := jsonEntityOf[k]
		if k == "challenges" && strings.HasSuffix(where, "waiting_external") {
			// status.waiting_external.challenges の要素は課題の形ではない（S2）。
			entity, known = "waiting_external_challenge", true
		}
		if k == "challenge" && where == "show" {
			// show の challenge は共有の課題の形に dependencies・dependents を足した形（M4.5 S2）。
			entity, known = "show_challenge", true
		}
		if k == "challenges" && strings.HasSuffix(where, "actionable") {
			// status の actionable.challenges[] は共有の課題の形に unmet_dependencies を足した形（M4.5 S2）。
			entity, known = "actionable_challenge", true
		}
		if k == "runs" && where == "show" {
			// show の runs[] は run の形に fix_pending_ref を足した形（S3c）。
			entity, known = "show_run", true
		}
		if k == "followups" && where == "status" {
			// status.followups は未の件数 {"open"}（show・followup list の followups〔一覧〕ではない）。
			known = false
		}
		if k == "items" && where == "status.ingestable" {
			entity, known = "ingestable_item", true // ingest の items の要素ではない
		}
		if k == "children" && strings.HasPrefix(where, "status.ingestable.items[") {
			entity, known = "ingestable_child", true
		}
		switch x := val.(type) {
		case map[string]any:
			if !known {
				assertEntityContract(t, doc, where+"."+k, x) // status の区分
				continue
			}
			if got := withoutOptionalKeys(entity, keysOf(x)); !reflect.DeepEqual(got, doc.entity[entity]) {
				t.Errorf("%s.%s keys = %v, documented %s shape = %v", where, k, sortedKeys(got), entity, sortedKeys(doc.entity[entity]))
			}
			// known な単一エンティティの内側も再帰する（今のところ source_binding
			// に入れ子の既知エンティティは無いが、ingest の source/repo/item と
			// 同じ規律で将来の追加に備える）。
			assertEntityContract(t, doc, where+"."+k, x)
		case []any:
			if !known {
				continue
			}
			for i, e := range x {
				em, ok := e.(map[string]any)
				if !ok {
					t.Errorf("%s.%s[%d] is not an object: %#v", where, k, i, e)
					continue
				}
				if got := withoutOptionalKeys(entity, keysOf(em)); !reflect.DeepEqual(got, doc.entity[entity]) {
					t.Errorf("%s.%s[%d] keys = %v, documented %s shape = %v", where, k, i, sortedKeys(got), entity, sortedKeys(doc.entity[entity]))
				}
				// ingest の source/repo/item のように、要素自身がさらに入れ子の
				// 一覧（repos・items）を持つ場合もここで再帰的に照合する。
				assertEntityContract(t, doc, fmt.Sprintf("%s.%s[%d]", where, k, i), em)
			}
		}
	}
}

// assertJSONContract は name コマンドの成功時の出力 out が、公開契約の最上位の形の
// いずれかと一致し、含まれる要素が文書の要素の形と一致することを検査する。
func assertJSONContract(t *testing.T, doc jsonContract, name string, out map[string]any) {
	t.Helper()
	shapes := doc.topLevel[name]
	if len(shapes) == 0 {
		t.Errorf("%s: no documented success JSON shape in docs/features/m1-core.md", name)
		return
	}
	got := keysOf(out)
	matched := false
	for _, s := range shapes {
		if reflect.DeepEqual(got, s) {
			matched = true
		}
	}
	if !matched {
		var want [][]string
		for _, s := range shapes {
			want = append(want, sortedKeys(s))
		}
		t.Errorf("%s: top-level keys = %v, expected shapes = %v", name, sortedKeys(got), want)
	}
	if name != "run" && name != "op exec" && name != "improve" { // run・op exec・improve の phase の items は ingest の item と名前が同じなので別に照合する。
		assertEntityContract(t, doc, name, out)
	}
	if name == "cycle" {
		assertCycleContract(t, doc, out)
	}
	if name == "metrics" {
		assertMetricsContract(t, doc, out)
	}
	if name == "export" || name == "import" {
		body, ok := out[name].(map[string]any)
		if !ok {
			t.Fatalf("%s: `%s` is not an object: %#v", name, name, out[name])
		}
		if got := keysOf(body); !reflect.DeepEqual(got, doc.entity[name+"_body"]) {
			t.Errorf("%s.%s keys = %v, documented %v", name, name, sortedKeys(got), sortedKeys(doc.entity[name+"_body"]))
		}
	}
	if name == "op exec" {
		if pm, ok := out["phase"].(map[string]any); ok {
			assertReleasePhaseContract(t, doc, "op exec", pm)
		} else {
			t.Errorf("op exec: `phase` is not an object: %#v", out["phase"])
		}
	}
	if name == "run" || name == "learn" || name == "improve" {
		if pm, ok := out["phase"].(map[string]any); ok {
			assertPhaseContract(t, doc, name, pm)
		} else {
			t.Errorf("%s: `phase` is not an object: %#v", name, out["phase"])
		}
	}
}

// TestJSONContractCoversRegisteredCommands は、登録表の全コマンドに
// 成功時の公開 JSON の期待値があることを検査する（出力との照合は
// TestAllCommands_JSONSuccessWritesSingleDocumentToStdout が各コマンドの成功経路で行う）。
func TestJSONContractCoversRegisteredCommands(t *testing.T) {
	t.Parallel()
	doc := loadJSONContract(t)
	for name := range registeredCommands() {
		if len(doc.topLevel[name]) == 0 {
			t.Errorf("registered command %q has no expected success JSON shape", name)
		}
	}
	for name := range doc.topLevel {
		if _, ok := registeredCommands()[name]; !ok {
			t.Errorf("expected success JSON shape for %q, which is not a registered command", name)
		}
	}
}

// #86（仕様の仮定。受入基準は無い）: `--auto` の個別の操作（classify・plan）の --json は、cycle の
// phases の 1 要素と同じ形を {"phase": {…}} で返す（m3-invoker-delegation.md §IF / API
// 「`cycle` の JSON 出力」の最後の行）。`run` の --json も同じ規則で、期待値との照合は
// 上の run の項（assertPhaseContract(t, doc, "run", …)）が担う。ここは classify・plan・verify の --auto を回す。
func TestAutoOperationsReturnAPhaseObject(t *testing.T) {
	parallelTools(t, false)
	doc := loadJSONContract(t)

	ws := setupJ2Workspace(t)
	createTitled(t, ws, "auto-phase")
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1"), j2RoutePlan(t)}, "")

	for _, op := range []string{"classify", "plan"} {
		t.Run(op, func(t *testing.T) {
			out := runJSON(t, ws, op, "--auto")
			if got := keysOf(out); !reflect.DeepEqual(got, map[string]bool{"phase": true}) {
				t.Fatalf("%s --auto --json top-level keys = %v, want exactly [phase]", op, sortedKeys(got))
			}
			pm, ok := out["phase"].(map[string]any)
			if !ok {
				t.Fatalf("%s --auto --json: `phase` is not an object: %#v", op, out["phase"])
			}
			if pm["phase"] != op || pm["skipped"] != false {
				t.Errorf("phase = %v skipped = %v, want %q and false", pm["phase"], pm["skipped"], op)
			}
			if items, _ := pm["items"].([]any); len(items) != 1 {
				t.Fatalf("%s --auto items = %v, want 1 item so that the element shape is compared", op, pm["items"])
			}
			assertPhaseContract(t, doc, op+" --auto", pm)
		})
	}

	// verify --auto は、検証中の課題（直前の委譲の PR とそのチェックが揃ったもの）を対象に J5 を呼ぶ。
	t.Run("verify", func(t *testing.T) {
		vws := setupWorkspaceWithPosition(t)
		newVerifyingForCase(t, vws, true)
		withFakeGHRoutesOnPATH(t, ghChecksRoutes("open", checkRunsComplete))
		putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j5Route("met", nil, nil)}, "")
		out := runJSON(t, vws, "verify", "--auto")
		if got := keysOf(out); !reflect.DeepEqual(got, map[string]bool{"phase": true}) {
			t.Fatalf("verify --auto --json top-level keys = %v, want exactly [phase]", sortedKeys(got))
		}
		pm, ok := out["phase"].(map[string]any)
		if !ok {
			t.Fatalf("verify --auto --json: `phase` is not an object: %#v", out["phase"])
		}
		if pm["phase"] != "verify" || pm["skipped"] != false {
			t.Errorf("phase = %v skipped = %v, want %q and false", pm["phase"], pm["skipped"], "verify")
		}
		if items, _ := pm["items"].([]any); len(items) != 1 {
			t.Fatalf("verify --auto items = %v, want 1 item so that the element shape is compared", pm["items"])
		}
		assertPhaseContract(t, doc, "verify --auto", pm)
	})
}

// optionalEntityKeys は要素の形から省いてよいキー。discrepancy の operation_id は
// merged_unapproved を含む要素だけが持つ（上流の食い違いだけの要素は持たない。M4.5 S1）。
var optionalEntityKeys = map[string][]string{"discrepancy": {"operation_id", "challenge_ids", "cycle_only"}}

// withoutOptionalKeys は got から、entity で省いてよいキーを除いた写しを返す。
func withoutOptionalKeys(entity string, got map[string]bool) map[string]bool {
	opt := optionalEntityKeys[entity]
	if len(opt) == 0 {
		return got
	}
	out := map[string]bool{}
	for k := range got {
		out[k] = true
	}
	for _, k := range opt {
		delete(out, k)
	}
	return out
}

// assertMetricsContract は metrics の出力の入れ子のキーが公開契約の形と一致することを検査する。
func assertMetricsContract(t *testing.T, doc jsonContract, out map[string]any) {
	t.Helper()
	obj := func(where string, v any) map[string]any {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("metrics: %s is not an object: %#v", where, v)
		}
		return m
	}
	check := func(where string, got map[string]any, entity string) {
		if g := keysOf(got); !reflect.DeepEqual(g, doc.entity[entity]) {
			t.Errorf("metrics: %s keys = %v, documented %s = %v", where, sortedKeys(g), entity, sortedKeys(doc.entity[entity]))
		}
	}
	check("period", obj("period", out["period"]), "metrics_period")
	ms := obj("metrics", out["metrics"])
	check("metrics", ms, "metrics_metrics")
	for name := range doc.entity["metrics_metrics"] {
		check("metrics."+name, obj("metrics."+name, ms[name]), "metrics_"+name)
	}
	by, ok := obj("metrics.approval_count", ms["approval_count"])["by"].([]any)
	if !ok {
		t.Fatalf("metrics.approval_count.by is not an array (never null): %#v", ms["approval_count"])
	}
	for i, r := range by {
		check(fmt.Sprintf("metrics.approval_count.by[%d]", i), obj("by row", r), "metrics_approval_row")
	}
	check("occurrences", obj("occurrences", out["occurrences"]), "metrics_occurrences")
	defs := obj("definitions", out["definitions"])
	if g := keysOf(defs); !reflect.DeepEqual(g, doc.entity["metrics_metrics"]) {
		t.Errorf("metrics: definitions keys = %v, want the metric names %v", sortedKeys(g), sortedKeys(doc.entity["metrics_metrics"]))
	}
	for name, d := range defs {
		dm := obj("definitions."+name, d)
		check("definitions."+name, dm, "metrics_definition")
		for k, v := range dm {
			if _, isStr := v.(string); !isStr {
				t.Errorf("metrics: definitions.%s.%s = %#v, want a string", name, k, v)
			}
		}
	}
}
