package assets_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// ticket-light-v2（簡易フローの新しい定義。flywheel#1932）の資材（定義・プロンプト・出力の型）を検証する。

// ticketLightV2Materials は ticket-light-v2 が足した資材。
var ticketLightV2Materials = []string{
	"workflows/ticket-light-v2.yaml",
	"workflows/prompts/ticket-light-v2-review.md",
	"workflows/prompts/ticket-light-v2-codex-review.md",
	"workflows/prompts/ticket-light-v2-implement.md",
	"workflows/prompts/ticket-light-v2-self-review-fix.md",
	"workflows/prompts/ticket-light-v2-fix.md",
	"workflows/schemas/ticket-light-v2-review-result.json",
	"workflows/schemas/ticket-light-v2-codex-review-result.json",
	"workflows/scripts/pr-check-where.sh",
	"workflows/schemas/pr-check-where.json",
	"workflows/scripts/skip-ci-mark.sh",
	"workflows/schemas/skip-ci-mark.json",
}

// ticketLightV2AddedSteps は、ticket-light に無く ticket-light-v2 に在るステップ。Codex のレビュー（codex-review）と、
// 絞った形（flywheel#1974）が足したもの: 重い機械の検査をどこで回すかの読み取りと振り分け（check-where・check-route）・衝突を解いた後の取り込みの確かめ
// （sync-resolved・land-sync-resolved）・回し直しても落ちた CI の振り分け（linux-ci-red）・実装の途中の逸脱の待ちと続き（implement-deviation・implement-fix）・
// push しうる先頭のコミットへ [skip ci] の印を付けるステップ（skip-ci-mark。flywheel#2010）。
var ticketLightV2AddedSteps = []string{"codex-review", "check-where", "check-route", "skip-ci-mark", "sync-resolved", "land-sync-resolved", "linux-ci-red", "implement-deviation", "implement-fix"}

// ticketLightV2RemovedSteps は、ticket-light にあって ticket-light-v2 に無いステップ（マージ前の確かめと、その後ろ）。
var ticketLightV2RemovedSteps = []string{"merge-route", "merge-review", "merge", "merge-sync", "merge-sync-resolve", "merge-push"}

// 埋め込んだ ticket-light-v2 の定義は、定義の検査を誤りなしで通る。
func TestEmbeddedTicketLightV2PassesValidation(t *testing.T) { validateEmbedded(t, "ticket-light-v2") }

// ticket-light-v2 の資材は埋め込まれ、ハッシュの一覧に行がある。
func TestTicketLightV2MaterialsAreEmbeddedAndListed(t *testing.T) {
	sums := string(assets.Sums())
	for _, f := range ticketLightV2Materials {
		if _, err := fs.Stat(assets.FS, f); err != nil {
			t.Errorf("%s is not embedded: %v", f, err)
		}
		if !strings.Contains(sums, "  "+f+"\n") {
			t.Errorf("SHA256SUMS has no line for %s", f)
		}
	}
}

// ステップの集合は、ticket-light から、マージ前の確かめとその後ろの 6 つを除き、ticketLightV2AddedSteps を足したもの。
func TestTicketLightV2StepIDsAreTicketLightMinusTheMergeReviewPathPlusTheAddedSteps(t *testing.T) {
	want := slices.Clone(ticketLightV2AddedSteps)
	for _, id := range stepIDs(parseEmbedded(t, "ticket-light")) {
		if !slices.Contains(ticketLightV2RemovedSteps, id) {
			want = append(want, id)
		}
	}
	slices.Sort(want)
	if got := stepIDs(parseEmbedded(t, "ticket-light-v2")); !slices.Equal(got, want) {
		t.Errorf("ticket-light-v2 step ids = %v, want %v", got, want)
	}
}

// 差分の表に無いステップは、種類・遷移・with が ticket-light と一致する。違うのは、実装と直すステップ（implement・self-review-fix・fix。
// 指示文と行き先）・レビューのステップ（self-review）・コミット（commit。行き先と、型に合わない出力のやり直し）・取り込み（sync・sync-resolve・land-sync・land-sync-resolve。
// 行き先）・品質ゲートと CI 待ち（quality・ci。つなぎのスクリプトと、ci から linux-ci へ渡す値）・Linux の CI（linux-ci。渡す値と回し直し）・
// レビュー待ち（review。ready の行き先）・人の判断待ち（review-human。文面）・PR の実状態の待ち（human-merge。文面）だけ。
// ticketLightV2AddedSteps は ticket-light に無い。models・efforts の main・quick は ticket-light と同じ。
// limits は、レビューから直すステップへ戻る回数（self_review）が無いほかは ticket-light と同じ（レビューへは戻らないので、数えるものが無い）。
func TestTicketLightV2StepsOutsideTheTableMatchTicketLight(t *testing.T) {
	light, v2 := parseEmbedded(t, "ticket-light"), parseEmbedded(t, "ticket-light-v2")
	inTable := map[string]bool{"implement": true, "self-review": true, "self-review-fix": true, "fix": true, "quality": true, "ci": true,
		"review": true, "review-human": true, "human-merge": true,
		"commit": true, "sync": true, "sync-resolve": true, "land-sync": true, "land-sync-resolve": true, "linux-ci": true, "land": true}
	for _, s := range v2.Steps {
		if slices.Contains(ticketLightV2AddedSteps, s.ID) {
			continue
		}
		ls := light.Step(s.ID)
		if ls == nil {
			t.Fatalf("step %s is not in ticket-light", s.ID)
		}
		same := stepText(ls) == stepText(s)
		if inTable[s.ID] && same {
			t.Errorf("step %s is in the table of differences but equals ticket-light's", s.ID)
		}
		if !inTable[s.ID] && !same {
			t.Errorf("step %s is not in the table of differences but differs from ticket-light:\n--- ticket-light\n%s\n--- ticket-light-v2\n%s", s.ID, stepText(ls), stepText(s))
		}
		if s.Model != ls.Model || s.Effort != ls.Effort || s.PinEffort != ls.PinEffort {
			t.Errorf("step %s: model/effort/pin_effort differ from ticket-light", s.ID)
		}
	}
	lm, le := mainVars(t, light)
	vm, ve := mainVars(t, v2)
	if lm["main"] != vm["main"] || lm["quick"] != vm["quick"] || le["main"] != ve["main"] || le["quick"] != ve["quick"] {
		t.Errorf("models/efforts differ: %v %v, want %v %v", vm, ve, lm, le)
	}
	limits := func(wf *workflow.Workflow, without string) string {
		var parts []string
		for _, l := range wf.Limits {
			if l.Name != without {
				parts = append(parts, fmt.Sprintf("%s=%v", l.Name, l.Value))
			}
		}
		slices.Sort(parts)
		return strings.Join(parts, ",")
	}
	if got, want := limits(v2, ""), limits(light, "self_review"); got != want {
		t.Errorf("limits = %s, want ticket-light's without self_review: %s", got, want)
	}
}

// Codex のレビューのステップ（codex-review）は、flywheel が Codex を直接起動する llm のステップ（engine: codex）で、実装の pass・skip の先に在る。
// 完了（reviewed）・最後まで行えなかった（incomplete）・起動や実行の失敗（step_error）・時間切れ（step_timeout）・型に合わない出力（invalid_output）の
// どれでも、実行を失敗にせずレビューのステップ（self-review）へ進み、結果（codex）と報告（codex_report）を遷移で渡す。予算切れは遷移を持たない（既定の失敗）。
func TestTicketLightV2CodexReviewStepAlwaysGoesOnToTheReviewStep(t *testing.T) {
	v2 := parseEmbedded(t, "ticket-light-v2")
	s := v2.Step("codex-review")
	if s == nil || s.Kind != "llm" || s.Engine != "codex" || s.Prompt != "prompts/ticket-light-v2-codex-review.md" || s.Output != "schemas/ticket-light-v2-codex-review-result.json" || s.Session != "new" {
		t.Fatalf("codex-review = %+v", s)
	}
	for _, outcome := range []string{"pass", "skip"} {
		if tr := v2.Step("implement").OnFor(outcome); tr == nil || tr.Target != "codex-review" {
			t.Errorf("implement.%s = %s, want codex-review", outcome, transitionText(tr))
		}
	}
	for outcome, with := range map[string]string{
		"reviewed":       `codex="complete",codex_report=$steps.codex-review.report`,
		"incomplete":     `codex="incomplete",codex_report=$steps.codex-review.report`,
		"step_error":     `codex="step_error",codex_report=""`,
		"step_timeout":   `codex="step_timeout",codex_report=""`,
		"invalid_output": `codex="invalid_output",codex_report=""`,
	} {
		tr := s.OnFor(outcome)
		if tr == nil || tr.Target != "self-review" || bindingText(tr.With) != with {
			t.Errorf("codex-review.%s = %s, want self-review with %s", outcome, transitionText(tr), with)
		}
	}
	if tr := s.OnFor("budget_exhausted"); tr != nil {
		t.Errorf("codex-review routes budget_exhausted: %s", transitionText(tr))
	}
	// Codex のレビューへ入るのは実装と、実装の途中の逸脱の後の続き（implement-fix）からだけ（直しの後に Codex をもう 1 回走らせない）。
	for _, o := range v2.Steps {
		for _, e := range o.On {
			for tr := e.T; tr != nil; tr = tr.Exhausted {
				if tr.Target == "codex-review" && o.ID != "implement" && o.ID != "implement-fix" {
					t.Errorf("%s.%s enters codex-review", o.ID, e.Outcome)
				}
			}
		}
	}
}

// レビューのステップ（self-review）は Claude のステップで、Codex の結果と報告を遷移（$edge）から受ける。プラグインのレビュー役の名前（reviewers）は渡さない。
// 直すか直さないかの判断点で、1 回の実行につき 1 回だけ通る: 入るのは Codex のレビュー（codex-review）からだけで、直すステップ（self-review-fix・fix）は
// レビューへ戻らずコミット（commit）へ進む（直しの後の確かめ直しは、いったん外した。flywheel#1974）。指摘があれば直すステップへ、無ければ commit へ進む。
func TestTicketLightV2ReviewStepIsTheOneDecisionPoint(t *testing.T) {
	v2 := parseEmbedded(t, "ticket-light-v2")
	s := v2.Step("self-review")
	if s.Kind != "llm" || s.Engine == "codex" || s.Prompt != "prompts/ticket-light-v2-review.md" || s.Output != "schemas/ticket-light-v2-review-result.json" {
		t.Fatalf("self-review = kind %s engine %q prompt %s output %s", s.Kind, s.Engine, s.Prompt, s.Output)
	}
	if got := bindingText(s.With); !strings.Contains(got, "codex=$edge.codex,codex_report=$edge.codex_report") || !strings.Contains(got, `fix_threshold="medium"`) {
		t.Errorf("self-review with = %s", got)
	}
	for _, b := range s.With {
		if b.Name == "reviewers" || b.Name == "verifier" || b.Name == "codex_review" {
			t.Errorf("self-review still passes %s", b.Name)
		}
	}
	for _, from := range []string{"self-review-fix", "fix"} {
		if tr := v2.Step(from).OnFor("pass"); tr == nil || tr.Kind != workflow.TStep || tr.Target != "commit" {
			t.Errorf("%s.pass = %s, want commit (no recheck)", from, transitionText(tr))
		}
	}
	for _, o := range v2.Steps {
		for _, e := range o.On {
			for tr := e.T; tr != nil; tr = tr.Exhausted {
				if tr.Target == "self-review" && o.ID != "codex-review" {
					t.Errorf("%s.%s enters self-review; only codex-review may", o.ID, e.Outcome)
				}
				for _, b := range tr.With {
					if b.Name == "codex" && bindingText([]*workflow.Binding{b}) == `codex="skipped"` {
						t.Errorf("%s.%s still passes codex: skipped", o.ID, e.Outcome)
					}
				}
			}
		}
	}
	for _, l := range v2.Limits {
		if l.Name == "self_review" {
			t.Errorf("limits.self_review is still defined (%v)", l.Value)
		}
	}
	if tr := s.OnFor("findings"); tr == nil || tr.Kind != workflow.TStep || tr.Target != "self-review-fix" {
		t.Errorf("self-review.findings = %s, want self-review-fix", transitionText(tr))
	}
	if tr := s.OnFor("clean"); tr == nil || tr.Target != "commit" {
		t.Errorf("self-review.clean = %s, want commit", transitionText(tr))
	}
	if tr := s.OnFor("incomplete"); tr == nil || tr.Kind != workflow.TFail || tr.Reason != "self_review_incomplete" {
		t.Errorf("self-review.incomplete = %s, want fail self_review_incomplete", transitionText(tr))
	}
	// 実装の途中の逸脱は、人の指示の後に続きを実装して（implement-fix）レビューへ進む。レビューを通らずに commit へは進まない。
	if tr := v2.Step("implement").OnFor("deviation"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "implement-deviation" {
		t.Errorf("implement.deviation = %s, want the implement-deviation gate", transitionText(tr))
	}
	if tr := v2.Step("implement-deviation").OnFor("follow-decision"); tr == nil || tr.Target != "implement-fix" {
		t.Errorf("implement-deviation.follow-decision = %s, want implement-fix", transitionText(tr))
	}
	if tr := v2.Step("implement-fix").OnFor("pass"); tr == nil || tr.Target != "codex-review" {
		t.Errorf("implement-fix.pass = %s, want codex-review", transitionText(tr))
	}
}

// 重い機械の検査は通常の道で 1 回（flywheel#1974）。commit の後に宛先の宣言を読み（check-where）、取り込みが衝突なしで済めば、宣言で振り分ける
// （check-route: ci なら publish、local なら quality）。衝突を解いた後（sync-resolved・land-sync-resolved）は、宣言に関わらず手元の品質ゲート（quality）を通る。
// ci から linux-ci へは、規則に関わらず起動するか（always）を渡す: PR の CI が通った（green）なら false、PR で CI が走らない・無い（skipped・none）なら宣言の値。
// linux-ci の failed は 1 回だけ自分で回し直し（retry）、それでも落ちたら linux-ci-red が失敗ログを付けて fix へ回す（上限は rework）。
func TestTicketLightV2RunsTheHeavyCheckOnceAndTheLocalGateOnlyAfterAConflict(t *testing.T) {
	v2 := parseEmbedded(t, "ticket-light-v2")
	if tr := v2.Step("commit").OnFor("committed"); tr == nil || tr.Target != "check-where" {
		t.Errorf("commit.committed = %s, want check-where", transitionText(tr))
	}
	cw := v2.Step("check-where")
	if cw.Kind != "command" || cw.Run != "pr-check-where" || cw.Output != "schemas/pr-check-where.json" || bindingText(cw.With) != "base=$steps.resolve.base" {
		t.Errorf("check-where = run %s output %s with %s", cw.Run, cw.Output, bindingText(cw.With))
	}
	if tr := cw.OnFor("ok"); tr == nil || tr.Target != "skip-ci-mark" {
		t.Errorf("check-where.ok = %s, want skip-ci-mark", transitionText(tr))
	}
	if tr := v2.Step("skip-ci-mark").OnFor("ok"); tr == nil || tr.Target != "sync" {
		t.Errorf("skip-ci-mark.ok = %s, want sync", transitionText(tr))
	}
	for _, id := range []string{"sync", "land-sync"} {
		if tr := v2.Step(id).OnFor("synced"); tr == nil || tr.Target != "check-route" {
			t.Errorf("%s.synced = %s, want check-route", id, transitionText(tr))
		}
	}
	if tr := v2.Step("sync").OnFor("current"); tr == nil || tr.Target != "check-route" {
		t.Errorf("sync.current = %s, want check-route", transitionText(tr))
	}
	if tr := v2.Step("land-sync").OnFor("current"); tr == nil || tr.Target != "land-push" {
		t.Errorf("land-sync.current = %s, want land-push", transitionText(tr))
	}
	cr := v2.Step("check-route")
	if cr.Kind != "select" || cr.OnFor("ci") == nil || cr.OnFor("ci").Target != "publish" || cr.OnFor("local") == nil || cr.OnFor("local").Target != "quality" {
		t.Errorf("check-route = %s", stepText(cr))
	}
	for resolve, after := range map[string]string{"sync-resolve": "sync-resolved", "land-sync-resolve": "land-sync-resolved"} {
		if tr := v2.Step(resolve).OnFor("resolved"); tr == nil || tr.Target != after {
			t.Errorf("%s.resolved = %s, want %s", resolve, transitionText(tr), after)
		}
		a := v2.Step(after)
		if a.Kind != "pull-request" || a.Action != workflow.PRActionSync {
			t.Errorf("%s is not a sync step", after)
		}
		for _, outcome := range []string{"current", "synced"} {
			if tr := a.OnFor(outcome); tr == nil || tr.Target != "quality" {
				t.Errorf("%s.%s = %s, want quality", after, outcome, transitionText(tr))
			}
		}
		if c := a.OnFor("conflict"); c == nil || c.Kind != workflow.TGoto || c.Target != resolve || c.Limit != "sync_resolve" {
			t.Errorf("%s.conflict = %s, want %s limited by sync_resolve", after, transitionText(c), resolve)
		}
	}
	// 手元の品質ゲートへ入るのは、宣言の振り分け・衝突を解いた後・待ちからの回し直し・レビュー対応の push の後・人の push で先頭が動いた後だけ。
	for _, o := range v2.Steps {
		for _, e := range o.On {
			for tr := e.T; tr != nil; tr = tr.Exhausted {
				if tr.Target == "quality" && !slices.Contains([]string{"check-route", "sync-resolved", "land-sync-resolved", "quality-failed", "quality-stalled", "respond", "head-check"}, o.ID) {
					t.Errorf("%s.%s enters quality", o.ID, e.Outcome)
				}
			}
		}
	}
	ci := v2.Step("ci")
	for outcome, with := range map[string]string{"green": `always="false"`, "none": "always=$steps.check-where.ci_always", "skipped": "always=$steps.check-where.ci_always"} {
		if tr := ci.OnFor(outcome); tr == nil || tr.Target != "linux-ci" || bindingText(tr.With) != with {
			t.Errorf("ci.%s = %s, want linux-ci with %s", outcome, transitionText(tr), with)
		}
	}
	lc := v2.Step("linux-ci")
	if got := bindingText(lc.With); got != "pr=$steps.publish.pr_number,base=$steps.resolve.base,head=$steps.publish.head_sha,always=$edge.always" {
		t.Errorf("linux-ci with = %s", got)
	}
	if tr := lc.OnFor("failed"); tr == nil || tr.Kind != workflow.TRetry || tr.Retry != 1 || tr.Exhausted == nil || tr.Exhausted.Target != "linux-ci-red" {
		t.Errorf("linux-ci.failed = %s, want one retry, then linux-ci-red", transitionText(tr))
	}
	if tr := v2.Step("linux-ci-red").OnFor("failed"); tr == nil || tr.Kind != workflow.TGoto || tr.Target != "fix" || tr.Limit != "rework" ||
		bindingText(tr.With) != `failure=$steps.linux-ci.failure_log_excerpt,note=""` || tr.Exhausted == nil || tr.Exhausted.Reason != "linux_ci_red" {
		t.Errorf("linux-ci-red.failed = %s, want fix limited by rework, then linux_ci_red", transitionText(tr))
	}
	// レビュー対応（respond）へ入るのは、待ち（レビュー待ち・人の判断待ち・続きの確認・時間切れの待ち）の答えからだけ。通常の道は review → land → cleanup。
	for _, o := range v2.Steps {
		for _, e := range o.On {
			for tr := e.T; tr != nil; tr = tr.Exhausted {
				if tr.Target == "respond" && o.Kind != "gate" {
					t.Errorf("%s.%s enters respond without a wait", o.ID, e.Outcome)
				}
			}
		}
	}
	// 型に合わない出力は、実装の会話の続きのステップで 1 回だけやり直す。
	for _, id := range []string{"commit", "fix", "self-review-fix", "implement-fix"} {
		if tr := v2.Step(id).OnFor("invalid_output"); tr == nil || tr.Kind != workflow.TRetry || tr.Retry != 1 || tr.Exhausted == nil || tr.Exhausted.Kind != workflow.TFail {
			t.Errorf("%s.invalid_output = %s, want one retry, then fail", id, transitionText(tr))
		}
		if st := v2.Step(id); st.Session != "continue" || st.SessionFrom != "implement" {
			t.Errorf("%s session = %s:%s, want continue:implement (the retry goes on in the same conversation)", id, st.Session, st.SessionFrom)
		}
	}
}

// 品質ゲートと CI 待ちは、プラグインのスクリプトに頼らないつなぎのスクリプト（ticket-v2 と同じ）を呼び、結果ごとの行き先は ticket-light のまま
// （ci から linux-ci へ進む 3 つは、行き先は同じで、渡す値〔always〕だけが足されている）。
// レビュー対応（respond）を除き、定義とそれが指す指示文に、プラグインの名前・プラグインのスクリプトの場所・プラグインのスキルへの参照が無い。
func TestTicketLightV2DoesNotDependOnThePluginExceptRespond(t *testing.T) {
	light, v2, std := parseEmbedded(t, "ticket-light"), parseEmbedded(t, "ticket-light-v2"), parseEmbedded(t, "ticket-v2")
	for _, id := range []string{"quality", "ci"} {
		s := v2.Step(id)
		if s.Run != std.Step(id).Run || s.Run == light.Step(id).Run {
			t.Errorf("%s runs %s, want ticket-v2's %s", id, s.Run, std.Step(id).Run)
		}
		for _, e := range light.Step(id).On {
			if e.T.Target == "linux-ci" {
				if tr := s.OnFor(e.Outcome); tr == nil || tr.Target != "linux-ci" {
					t.Errorf("%s.%s = %s, want linux-ci", id, e.Outcome, transitionText(tr))
				}
				continue
			}
			if got, want := transitionText(s.OnFor(e.Outcome)), transitionText(e.T); got != want {
				t.Errorf("%s.%s = %s, want ticket-light's %s", id, e.Outcome, got, want)
			}
		}
	}
	for _, s := range v2.Steps {
		if s.ID == "respond" {
			continue
		}
		if s.Agent != "" {
			t.Errorf("%s names the plugin agent %s", s.ID, s.Agent)
		}
		if s.Prompt == "" {
			continue
		}
		p := readPrompt(t, strings.TrimPrefix(s.Prompt, "prompts/"))
		for _, w := range []string{"claude-harness:", "claude-harness-run", "HARNESS_SCRIPTS_DIR", "/quality-check", "/codex-review", "/pr-review-respond", "/commit` スキルを使"} {
			if s.ID == "commit" && w == "/commit` スキルを使" {
				continue // commit の指示文は「/commit スキルは使いません」と書くだけ
			}
			if strings.Contains(p, w) {
				t.Errorf("%s: %s contains %q", s.ID, s.Prompt, w)
			}
		}
	}
	for _, s := range v2.Steps {
		if strings.HasPrefix(s.Prompt, "prompts/ticket-light-v2-") && strings.Contains(readPrompt(t, strings.TrimPrefix(s.Prompt, "prompts/")), "claude-harness") {
			t.Errorf("%s: the ticket-light-v2 prompt %s mentions claude-harness", s.ID, s.Prompt)
		}
	}
}

// 宛先へ入れるステップ（pull-request の land）は land の 1 つだけで、入れる先頭はレビュー待ちの land の答えに添えられた
// 承認の先頭（$gate.approved_ref）だけから受ける。ステップの出力（reviewed_head など）から先頭を受ける land は無い。
// llm のステップに PR を入れる許し（allow_pr_merge）は無く、マージ前の確かめのプロンプト・型を指すステップも無い。
func TestTicketLightV2LandsOnlyTheHeadApprovedAtTheReviewGate(t *testing.T) {
	v2 := parseEmbedded(t, "ticket-light-v2")
	var lands []string
	for _, s := range v2.Steps {
		if s.Kind == "pull-request" && s.Action == workflow.PRActionLand {
			lands = append(lands, s.ID)
			for _, b := range s.With {
				if b.Name == "approved_ref" && (b.Value.Ref == nil || b.Value.Ref.Kind != workflow.RefEdge) {
					t.Errorf("%s takes approved_ref from %v, want $edge.approved_ref", s.ID, b.Value)
				}
				if b.Name == "forbid_default_base" {
					t.Errorf("%s uses the forbid_default_base exception", s.ID)
				}
			}
		}
		if s.AllowPRMerge {
			t.Errorf("%s allows gh pr merge", s.ID)
		}
		if strings.Contains(s.Prompt, "merge-review") || strings.Contains(s.Output, "merge-review") || strings.Contains(s.Prompt, "ticket-merge") {
			t.Errorf("%s points at the merge review materials (%s / %s)", s.ID, s.Prompt, s.Output)
		}
		for _, e := range s.On {
			for tr := e.T; tr != nil; tr = tr.Exhausted {
				if tr.Target != "land" {
					continue
				}
				if s.ID != "review" || e.Outcome != "land" || bindingText(tr.With) != "approved_ref=$gate.approved_ref" {
					t.Errorf("%s.%s enters land with %q; only review.land with $gate.approved_ref may", s.ID, e.Outcome, bindingText(tr.With))
				}
			}
		}
	}
	if !slices.Equal(lands, []string{"land"}) {
		t.Errorf("land steps = %v, want only land", lands)
	}
	// レビュー待ちの land は ticket-light と同じ遷移。ready は宛先へ入れるステップへ進まず、PR の実状態の待ちへ進む。
	light := parseEmbedded(t, "ticket-light")
	if got, want := transitionText(v2.Step("review").OnFor("land")), transitionText(light.Step("review").OnFor("land")); got != want {
		t.Errorf("review.land = %s, want ticket-light's %s", got, want)
	}
	if tr := v2.Step("review").OnFor("ready"); tr == nil || tr.Kind != workflow.TGate || tr.Target != "human-merge" {
		t.Errorf("review.ready = %s, want the human-merge gate", transitionText(tr))
	}
	// land は ticket-light と同じ。違うのは、squash の本文を決めるために skip_ci を受けること（flywheel#2010）だけ。
	if got, want := strings.Replace(stepText(v2.Step("land")), ",skip_ci=$steps.check-where.skip_ci", "", 1), stepText(light.Step("land")); got != want {
		t.Errorf("land differs from ticket-light:\n%s\n---\n%s", got, want)
	}
}

// レビューのプロンプトは、前のステップの Codex の結果（inputs.codex）で手順を分ける。Codex が完了していれば指摘を分けるだけで、
// Claude のレビュー役を呼ばない。使えなかったときだけ flywheel の定義のレビュー役（@名前）に代え、使えないことでは失敗にしない。
// 直しの後の確かめの手順は無い（直すステップの後にここへは戻らない）。どの目で見たかと代えた理由を返させる。このステップから Codex を起動しない。
func TestTicketLightV2ReviewPromptFallsBackToClaudeReviewers(t *testing.T) {
	p := readPrompt(t, "ticket-light-v2-review.md")
	for _, terms := range [][]string{
		{"`inputs.codex`", "`inputs.codex_report`"},
		{"このステップから Codex を起動しない"},
		{"`complete`", "「Codex の指摘を分ける」だけ"},
		{"自分でレビューし直さない", "Claude のレビュー役は呼ばず"},
		{"`reviewed_by` は `codex`", "`fallback_reason` は空文字"},
		{"そのほか", "`incomplete`", "`step_error`", "`step_timeout`", "`invalid_output`"},
		{"失敗にしない", "`incomplete` にしない"},
		{"`reviewed_by` は `claude`", "`codex_review` は `partial`", "`failed`"},
		{"`fallback_reason`", "代えた理由", "空にしない"},
		{"@code-reviewer", "@design-reviewer", "`subagent_type`", "同時に起動", "`run_in_background: false`"},
		{"直すか直さないかの判断点"},
		{"直さないと決めた指摘の全件"},
		{"ファイルを変更しない", "コミットしない", "push しない"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-light-v2-review.md has all of %q", terms)
		}
	}
	for _, w := range []string{"finding-verifier", "inputs.verifier", "inputs.codex_review", "inputs.reviewers", "harness.attempt", "gh pr merge", "claude-harness", "recheck", "`skipped`", "直しの後の確かめ」"} {
		if strings.Contains(p, w) {
			t.Errorf("ticket-light-v2-review.md contains %q", w)
		}
	}
}

// Codex のレビューのプロンプトは、変更を書かず、指摘を重さで間引かずに、報告を JSON の文字列で返させる。
// 出力の型は、outcome・summary・report の 3 つを必須にし、ほかの欄を許さない。
func TestTicketLightV2CodexReviewPromptAndSchema(t *testing.T) {
	p := readPrompt(t, "ticket-light-v2-codex-review.md")
	for _, terms := range [][]string{
		{"変更を書かず", "コミット・push・マージをしません"},
		{"別のエージェントやレビュー用の CLI を呼びません"},
		{"重さで間引かずに全件"},
		{"`report`", "JSON の文字列"},
		{`"findings"`, `"unverified"`},
		{"`outcome`", "`reviewed`"},
		{"`incomplete`", "最後まで行えなかった"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-light-v2-codex-review.md has all of %q", terms)
		}
	}
	sch := compileSchema(t, "ticket-light-v2-codex-review-result.json")
	ok := map[string]any{"outcome": "reviewed", "summary": "s", "report": `{"findings":[],"unverified":[]}`}
	if err := sch.Validate(jsonValue(t, ok)); err != nil {
		t.Errorf("rejected: %v", err)
	}
	for name, doc := range map[string]map[string]any{
		"no report":       {"outcome": "reviewed", "summary": "s"},
		"unknown outcome": {"outcome": "clean", "summary": "s", "report": ""},
		"extra field":     {"outcome": "reviewed", "summary": "s", "report": "", "findings": []any{}},
	} {
		if err := sch.Validate(jsonValue(t, doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func lightV2Review(reviewedBy, reason, codex, outcome string) map[string]any {
	findings := []any{}
	if outcome == "findings" {
		findings = []any{map[string]any{"file": "a.go", "line": 1, "severity": "high", "claim": "c", "evidence": "e", "source": "codex"}}
	}
	selfReview := "complete"
	if outcome == "incomplete" {
		selfReview = "incomplete"
	}
	return map[string]any{"outcome": outcome, "self_review": selfReview, "reviewed_by": reviewedBy, "fallback_reason": reason, "codex_review": codex,
		"summary": "s", "findings": findings, "residual_findings": []any{}, "unverified": []any{}}
}

// jsonValue は v を JSON にして読み直す（型の検査へ渡す形にする）。
func jsonValue(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// 出力の型は、どの目で見たか（reviewed_by）と代えた理由（fallback_reason）を必須にする。outcome と findings・self_review の
// 組み合わせの縛りは self-review-result.json と同じ。最上位に allOf・anyOf・oneOf を持たない（claude の API が断る。#1633）。
func TestTicketLightV2ReviewResultSchema(t *testing.T) {
	sch := compileSchema(t, "ticket-light-v2-review-result.json")
	for name, doc := range map[string]map[string]any{
		"codex findings":  lightV2Review("codex", "", "complete", "findings"),
		"codex clean":     lightV2Review("codex", "", "complete", "clean"),
		"claude fallback": lightV2Review("claude", "codex_usage_limit: 利用の上限", "failed", "clean"),
		"claude partial":  lightV2Review("claude", "部分の結果", "partial", "findings"),
		"incomplete":      lightV2Review("claude", "codex が無い", "failed", "incomplete"),
	} {
		if err := sch.Validate(jsonValue(t, doc)); err != nil {
			t.Errorf("%s: rejected: %v", name, err)
		}
	}
	bad := map[string]func(map[string]any){
		"no reviewed_by":       func(d map[string]any) { delete(d, "reviewed_by") },
		"no fallback_reason":   func(d map[string]any) { delete(d, "fallback_reason") },
		"unknown reviewed_by":  func(d map[string]any) { d["reviewed_by"] = "both" },
		"recheck":              func(d map[string]any) { d["reviewed_by"] = "recheck" },
		"codex_review skipped": func(d map[string]any) { d["codex_review"] = "skipped" },
		"codex_review off":     func(d map[string]any) { d["codex_review"] = "off" },
		"findings but empty":   func(d map[string]any) { d["outcome"] = "findings" },
		"clean but incomplete": func(d map[string]any) { d["self_review"] = "incomplete" },
		"extra field":          func(d map[string]any) { d["verifier"] = "none" },
	}
	for name, mutate := range bad {
		d := lightV2Review("codex", "", "complete", "clean")
		mutate(d)
		if err := sch.Validate(jsonValue(t, d)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	raw, err := fs.ReadFile(assets.FS, "workflows/schemas/ticket-light-v2-review-result.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"allOf"`, `"anyOf"`, `"oneOf"`} {
		if strings.Contains(string(raw), k) {
			t.Errorf("the schema uses %s", k)
		}
	}
}

// ticket-light の定義・プロンプト・出力の型は、ticket-light-v2 を足しても変えていない（ticket-light は新しい資材を指さない）。
func TestTicketLightDoesNotPointAtTheV2Materials(t *testing.T) {
	for _, id := range []string{"ticket-light", "ticket-light-codex", "ticket-light-codex-claude-review", "ticket", "ticket-v2"} {
		for _, s := range parseEmbedded(t, id).Steps {
			if strings.Contains(s.Prompt, "ticket-light-v2") || strings.Contains(s.Output, "ticket-light-v2") {
				t.Errorf("%s.%s points at %s / %s", id, s.ID, s.Prompt, s.Output)
			}
		}
	}
}
