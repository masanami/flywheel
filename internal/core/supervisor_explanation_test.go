package core

// このファイルは、監督役が人へ上げる問いの説明（docs/features/readable-waiting-question.md の要件 6〜8）を、実ストア・偽の接続ツール・
// 偽の判断点で確かめる。説明の検査（checkSVExplanation）の表と、答える者を限らない関門の待ちでの保存・上限に達したときの説明だけの呼び出し・
// 説明を作れないときの用意した文・費用・連続の失敗に数えないこと・監督役を使わない設定。

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// svEscalateWithExplanation は、説明つきの escalate の出力。ex が nil なら説明の欄を持たない出力にする。
func svEscalateWithExplanation(ex map[string]any) string {
	m := map[string]any{
		"hand": "escalate", "findings": "FINDINGS-MARKER", "note": "", "basis": []any{}, "recommendation": "RECOMMEND-MARKER",
		"options": []any{}, "conditions": []any{}, "answers": []any{},
	}
	if ex != nil {
		m["explanation"] = ex
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// goodExplanation は、gateOwnerText の関門（fix・rerun・abort。表示名あり）で使える説明。
func goodExplanation(mut func(m map[string]any)) map[string]any {
	m := map[string]any{
		"title":              "検査が同じ所で落ちています",
		"happened":           "main に入れる前の検査が 8/10 件の試験で落ちました。",
		"assessment":         "変更の中身が原因と読めますが、確かではありません。",
		"recommended_option": "fix",
		"recommended_reason": "同じ試験が続けて落ちているためです。",
	}
	if mut != nil {
		mut(m)
	}
	return m
}

// seqRouter は、判断点 SV の呼び出しに、決めた順で出力を返す（尽きたら最後の値）。svRouter は常に最後の値を返すので、順を決めたい試験はこれを使う。
type seqRouter struct {
	svRouter
	seq []JudgmentLaunchOutput
}

func (r *seqRouter) InvokeJudgment(ctx context.Context, in JudgmentLaunchInput) (JudgmentLaunchOutput, error) {
	if in.Judgment != JudgmentSV {
		return r.svRouter.InvokeJudgment(ctx, in)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.svSeen = append(r.svSeen, in)
	i := len(r.svSeen) - 1
	if i >= len(r.seq) {
		i = len(r.seq) - 1
	}
	return r.seq[i], nil
}

func (f *contractFixture) pollSeq(t *testing.T, j JudgmentInvoker) {
	t.Helper()
	if _, err := f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client,
		CycleID: f.cycle(t, 300), Reconcile: f.branches, Judgment: j}); err != nil {
		t.Fatalf("PollContractRuns: %v", err)
	}
}

func anyGate(ra func(a *ContractRequestedAction)) ContractRequestedAction {
	a := ContractRequestedAction{Kind: "answer", Decider: "any", Text: "検査が落ちた", Options: []string{"fix", "rerun", "abort"}, OwnerText: gateOwnerText}
	if ra != nil {
		ra(&a)
	}
	return a
}

func (f *contractFixture) onlyHoldExplanation(t *testing.T) *HoldExplanation {
	t.Helper()
	ex := f.openExplanation(t)
	if ex == nil {
		t.Fatal("explanation = nil")
	}
	return ex
}

func TestCheckSVExplanation_Table(t *testing.T) {
	t.Parallel()
	values := []string{"fix", "rerun", "abort"}
	named := gateOwnerText
	cases := []struct {
		name   string
		mut    func(m map[string]any)
		ot     *ContractOwnerText
		values []string
		ok     bool
	}{
		{"boundary: 8/10 件・fixture・2026-12-18", func(m map[string]any) {
			m["happened"] = "8/10 件で、fixture の 2026-12-18 の分が落ちました。"
		}, named, values, true},
		{"番号 C-210", func(m map[string]any) { m["happened"] = "C-210 が落ちました。" }, named, values, false},
		{"番号 R-60717", func(m map[string]any) { m["assessment"] = "実行 R-60717 の結果です。" }, named, values, false},
		{"外部の実行の番号", func(m map[string]any) { m["happened"] = "20261218-161450-6b1d51 が落ちました。" }, named, values, false},
		{"9 桁の数字", func(m map[string]any) { m["happened"] = "実行 123456789 が落ちました。" }, named, values, false},
		{"コミットの番号", func(m map[string]any) { m["happened"] = "9ac52417 で落ちました。" }, named, values, false},
		{"数字だけの 7 桁は番号に当てない", func(m map[string]any) { m["happened"] = "1234567 件で落ちました。" }, named, values, true},
		{"絶対のファイルの場所", func(m map[string]any) { m["happened"] = "ファイル /tmp/a.log を見てください。" }, named, values, false},
		{"相対のファイルの場所", func(m map[string]any) { m["happened"] = "internal/core/x.go が落ちました。" }, named, values, false},
		{"URL", func(m map[string]any) { m["happened"] = "https://example.com を見てください。" }, named, values, false},
		{"コードの囲み", func(m map[string]any) { m["happened"] = "```\nx\n```" }, named, values, false},
		{"バッククォート", func(m map[string]any) { m["assessment"] = "`x` が原因です。" }, named, values, false},
		{"表示名を持つ選択肢の値", func(m map[string]any) { m["happened"] = "fix を選ぶと直します。" }, named, values, false},
		{"止まり方の内部の値", func(m map[string]any) { m["happened"] = "child_question で止まりました。" }, named, values, false},
		{"手の内部の値", func(m map[string]any) { m["happened"] = "send_back を選びました。" }, named, values, false},
		{"値を一部に含むだけの語は当てない", func(m map[string]any) { m["happened"] = "fixture と prefix です。" }, named, values, true},
		{"末尾の改行", func(m map[string]any) { m["title"] = "題名\n" }, named, values, false},
		{"60 字に末尾の空白", func(m map[string]any) { m["title"] = strings.Repeat("あ", 60) + " " }, named, values, false},
		{"おすすめの欄の省略", func(m map[string]any) { delete(m, "recommended_option"); delete(m, "recommended_reason") }, named, values, false},
		{"日本語の直後の / は場所に当てない", func(m map[string]any) {
			m["happened"] = "試験/lint が落ちました。検査/CI も同じです。"
		}, named, values, true},
		{"かっこの直後の場所", func(m map[string]any) { m["happened"] = "ログ（/tmp/log）を見る" }, named, values, false},
		{"句読点の直後の場所", func(m map[string]any) { m["happened"] = "落ちました。/tmp/log を見る" }, named, values, false},
		{"文の先頭の場所", func(m map[string]any) { m["happened"] = "/tmp/log が落ちました。" }, named, values, false},
		{"全角空白の後の絶対のパス", func(m map[string]any) { m["happened"] = "記録　/tmp/log を見る" }, named, values, false},
		{"全角コロンの後の絶対のパス", func(m map[string]any) { m["happened"] = "場所：/tmp/log" }, named, values, false},
		{"題名が長すぎる", func(m map[string]any) { m["title"] = strings.Repeat("あ", 61) }, named, values, false},
		{"題名がちょうど 60 字", func(m map[string]any) { m["title"] = strings.Repeat("あ", 60) }, named, values, true},
		{"何が起きたかが 301 字", func(m map[string]any) { m["happened"] = strings.Repeat("あ", 301) }, named, values, false},
		{"理由が 201 字", func(m map[string]any) { m["recommended_reason"] = strings.Repeat("あ", 201) }, named, values, false},
		{"改行を含む", func(m map[string]any) { m["assessment"] = "1 行目\n2 行目" }, named, values, false},
		{"見立てが無い", func(m map[string]any) { m["assessment"] = "" }, named, values, false},
		{"題名が無い", func(m map[string]any) { delete(m, "title") }, named, values, false},
		{"おすすめが選択肢に無い", func(m map[string]any) { m["recommended_option"] = "ghost" }, named, values, false},
		{"おすすめが空なら理由も空", func(m map[string]any) { m["recommended_option"], m["recommended_reason"] = "", "" }, named, values, true},
		{"おすすめが空なのに理由がある", func(m map[string]any) { m["recommended_option"] = "" }, named, values, false},
		{"おすすめがあるのに理由が無い", func(m map[string]any) { m["recommended_reason"] = "" }, named, values, false},
		{"表示名の無い関門: 元の値を書いてよい", func(m map[string]any) { m["happened"] = "fix と retry のどちらかです。" }, nil, []string{"fix", "retry", "abort"}, true},
		{"表示名の無い関門: 手と同じ綴りの値も外さない", func(m map[string]any) {
			m["happened"] = "retry をもう一度試します。"
			m["recommended_option"] = "retry"
		}, nil, []string{"fix", "retry", "abort"}, true},
		{"表示名の無い関門: 止まり方の値は当てる", func(m map[string]any) { m["happened"] = "child_question で止まりました。" }, nil, []string{"fix", "retry", "abort"}, false},
		{"表示名の無い関門: 番号は当てる", func(m map[string]any) { m["happened"] = "C-210 で止まりました。" }, nil, []string{"fix", "retry", "abort"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw, _ := json.Marshal(goodExplanation(c.mut))
			var ex SVExplanation
			if err := json.Unmarshal(raw, &ex); err != nil {
				t.Fatal(err)
			}
			got, why := checkSVExplanation(&ex, c.values, c.ot)
			if (got != nil) != c.ok {
				t.Fatalf("ok = %v (reason %q), want %v", got != nil, why, c.ok)
			}
			if !c.ok && why == "" {
				t.Errorf("a rejected explanation needs a reason")
			}
		})
	}
}

// 上限の前に、監督役が説明つきで上げる: 4 つの欄と題名が保存され、前に試したことの文を core が足す。選択肢の表示名と効果は定義の文。
func TestSVExplanation_EscalateSavesTheSupervisorsExplanation(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	f.waitFor(t, anyGate(func(a *ContractRequestedAction) { a.PriorAnswers = map[string]int{"rerun": 1} }))
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateWithExplanation(goodExplanation(nil)))}}
	f.pollSV(t, r)
	ex := f.onlyHoldExplanation(t)
	if ex.Source != HoldExplanationSourceSupervisor || ex.Title != "検査が同じ所で落ちています" || ex.PreparedReason != "" {
		t.Fatalf("explanation = %+v", ex)
	}
	if want := "main に入れる前の検査が 8/10 件の試験で落ちました。「もう一度検査する」を 1 回試しましたが、同じ所で止まりました。"; ex.Happened != want {
		t.Errorf("happened = %q, want %q", ex.Happened, want)
	}
	if ex.Assessment != "変更の中身が原因と読めますが、確かではありません。" || ex.Recommendation == nil || ex.Recommendation.OptionID != "o1" || ex.Recommendation.Reason != "同じ試験が続けて落ちているためです。" {
		t.Errorf("assessment/recommendation = %+v", ex)
	}
	if len(ex.Options) != 3 || ex.Options[0].Label != "試験を直す" || ex.Options[0].Effect != "直してから検査をやり直す" {
		t.Errorf("options = %+v", ex.Options)
	}
	if got := f.hold(t, "question_title"); got != "検査が同じ所で落ちています" {
		t.Errorf("question_title = %q, want the supervisor's title", got)
	}
	if f.hold(t, "supervisor_state") != "escalated" || !strings.Contains(f.hold(t, "supervisor_findings"), "FINDINGS-MARKER") {
		t.Errorf("the escalation record is kept")
	}
}

// 説明が検査に外れても、上げる判断と調べたこと・推奨は残り、用意した文になる（理由つき）。欄の無い出力も受け付ける。
func TestSVExplanation_RejectedFallsBackToThePreparedSentence(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]any{
		"混じりもの": goodExplanation(func(m map[string]any) { m["happened"] = "C-210 の検査が落ちました。" }),
		"欄の不足":  goodExplanation(func(m map[string]any) { delete(m, "assessment") }),
		"説明なし":  nil,
	}
	for name, ex := range cases {
		t.Run(name, func(t *testing.T) {
			f := contractSVFixture(t, contractConnectorsJSON)
			f.waitFor(t, anyGate(nil))
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateWithExplanation(ex))}}
			f.pollSV(t, r)
			got := f.onlyHoldExplanation(t)
			if got.Source != HoldExplanationSourcePrepared || got.Assessment != "" || got.Recommendation != nil || got.PreparedReason == "" {
				t.Fatalf("explanation = %+v, want the prepared sentence with a reason", got)
			}
			if f.hold(t, "supervisor_state") != "escalated" || !strings.Contains(f.hold(t, "supervisor_findings"), "FINDINGS-MARKER") ||
				f.hold(t, "supervisor_recommendation") != "RECOMMEND-MARKER" {
				t.Errorf("the escalation is kept: state %q", f.hold(t, "supervisor_state"))
			}
			if n := f.count(t, `SELECT COUNT(*) FROM run WHERE judgment = 'SV' AND result = 'succeeded'`); n != 1 {
				t.Errorf("the run is not marked as a failure: %d", n)
			}
		})
	}
}

// 表示名の無い関門: 元の値を含む説明がそのまま使われ、おすすめも元の値。比べる組（止まり方の値・番号）は用意した文。
func TestSVExplanation_GateWithoutDisplayNamesKeepsRawValues(t *testing.T) {
	t.Parallel()
	raw := func(m map[string]any) { m["happened"] = "fix と retry のどちらで進めるかを決めます。" }
	for _, c := range []struct {
		name string
		mut  func(m map[string]any)
		want string
	}{
		{"元の値", raw, HoldExplanationSourceSupervisor},
		{"止まり方の値", func(m map[string]any) { m["happened"] = "child_question で止まりました。" }, HoldExplanationSourcePrepared},
		{"課題の番号", func(m map[string]any) { m["happened"] = "C-210 で止まりました。" }, HoldExplanationSourcePrepared},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := contractSVFixture(t, contractConnectorsJSON)
			f.waitFor(t, ContractRequestedAction{Kind: "answer", Decider: "any", Text: "Q", Options: []string{"fix", "retry", "abort"}})
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateWithExplanation(goodExplanation(c.mut)))}}
			f.pollSV(t, r)
			ex := f.onlyHoldExplanation(t)
			if ex.Source != c.want {
				t.Fatalf("source = %q, want %q (%+v)", ex.Source, c.want, ex)
			}
			if c.want == HoldExplanationSourceSupervisor {
				if ex.Recommendation == nil || ex.Recommendation.OptionID != "o1" || !strings.Contains(ex.Happened, "fix と retry") || ex.Options[0].Label != "fix" {
					t.Errorf("explanation = %+v, want the raw values and the recommendation o1 (fix)", ex)
				}
			}
		})
	}
}

// 入力の区画「選択肢の表示名」: 表示名を持つ値は表示名を、持たない値は元の値をそのまま書いてよいと渡す。
func TestSVExplanation_InputHasTheOptionNamesSection(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	f.waitFor(t, anyGate(func(a *ContractRequestedAction) {
		a.OwnerText = &ContractOwnerText{Situation: "s", Options: map[string]ContractOwnerOption{"fix": {Label: "試験を直す", Effect: "e"}}}
	}))
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateWithExplanation(nil))}}
	f.pollSV(t, r)
	text := sectionsText(r.svSeen[0].Sections)
	for _, want := range []string{"選択肢の表示名", "表示名「試験を直す」", "渡す値 rerun: 表示名なし"} {
		if !strings.Contains(text, want) {
			t.Errorf("sections lack %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "説明だけを書く呼び出し") {
		t.Errorf("a normal call must not carry the explain-only section")
	}
}

// 上限に達したとき: 3 回答えた後の待ちでは、説明だけの呼び出しを 1 回する（選べる手は「上げる」だけ）。説明が使われ、答えた回数は増えず、「上げる」の記録が増える。
func TestSVExplanation_LimitCallsOnceForTheExplanationOnly(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	gate := anyGate(nil)
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	answers := svJSON(answerJSON("fix|docs/a.md"))
	r := &seqRouter{seq: []JudgmentLaunchOutput{answers, answers, answers, svJSON(svEscalateWithExplanation(goodExplanation(nil)))}}
	for i := 0; i < 3; i++ {
		f.pollSeq(t, r)
	}
	if len(r.svSeen) != 3 || len(f.client.resumes) != 3 || f.count(t, `SELECT COUNT(*) FROM hold`) != 0 {
		t.Fatalf("setup: SV calls %d resumes %d", len(r.svSeen), len(f.client.resumes))
	}
	answeredBefore := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'answer' AND result = 'executed'`)
	f.pollSeq(t, r)
	if len(r.svSeen) != 4 {
		t.Fatalf("SV calls = %d, want 4 (one explain-only call)", len(r.svSeen))
	}
	last := r.svSeen[3]
	text := sectionsText(last.Sections)
	if !strings.Contains(text, "- escalate:") || strings.Contains(text, "- answer:") || !strings.Contains(text, "説明だけを書く呼び出し") {
		t.Errorf("the explain-only call offers only escalate:\n%s", text)
	}
	if len(f.client.resumes) != 3 {
		t.Errorf("resumes = %d, want 3 (nothing is passed on)", len(f.client.resumes))
	}
	ex := f.onlyHoldExplanation(t)
	if ex.Source != HoldExplanationSourceSupervisor || ex.Recommendation == nil {
		t.Fatalf("explanation = %+v, want the supervisor's", ex)
	}
	if !strings.HasPrefix(f.hold(t, "question"), supervisorAnswerLimitNotice+"\n") || f.hold(t, "supervisor_state") != "" {
		t.Errorf("the limit line stays in the question and the mark stays NULL: %q / %q", f.hold(t, "question"), f.hold(t, "supervisor_state"))
	}
	if got := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'answer' AND result = 'executed'`); got != answeredBefore {
		t.Errorf("answered count %d -> %d, want unchanged", answeredBefore, got)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'escalate' AND result = 'executed'`); got != 1 {
		t.Errorf("escalate records = %d, want 1", got)
	}
	// 費用: 実行の記録の額が、課題とサイクルの両方に入る（run の行が両方を持つ）。
	if got := f.count(t, `SELECT COUNT(*) FROM run WHERE judgment = 'SV' AND cycle_id IS NOT NULL AND challenge_id IS NOT NULL AND cost_usd = `+itoa(usdToMicros(0.5))); got != 4 {
		t.Errorf("SV runs with a cost in both the challenge and the cycle = %d, want 4", got)
	}
}

// 上限に達したとき、答える手が返っても受け付けない。委譲先へ渡さず、答えた回数は増えず、問いは用意した文で人へ上がる。呼び出しは 1 回まで（次の周で増えない）。
func TestSVExplanation_LimitIgnoresAnAnswerAndCallsOnlyOnce(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	gate := anyGate(nil)
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	answers := svJSON(answerJSON("fix|docs/a.md"))
	r := &svRouter{svOut: []JudgmentLaunchOutput{answers}}
	for i := 0; i < 4; i++ {
		f.pollSV(t, r)
	}
	if len(r.svSeen) != 4 || len(f.client.resumes) != 3 {
		t.Fatalf("SV calls = %d resumes = %d, want 4 and 3", len(r.svSeen), len(f.client.resumes))
	}
	if got := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'answer' AND result = 'executed'`); got != 3 {
		t.Errorf("answered = %d, want 3", got)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'escalate' AND result = 'executed'`); got != 1 {
		t.Errorf("escalate records = %d, want 1", got)
	}
	ex := f.onlyHoldExplanation(t)
	if ex.Source != HoldExplanationSourcePrepared || !strings.Contains(ex.PreparedReason, "答え") {
		t.Errorf("explanation = %+v, want the prepared sentence", ex)
	}
	if f.status(t, f.cid) != StatusAwaitingHuman {
		t.Fatalf("status = %s", f.status(t, f.cid))
	}
}

// 説明だけの呼び出しは、失敗・出力の不備・時間切れでもやり直さない。問いは同じ周で用意した文になり、連続の失敗には数えない。費用は残る。
func TestSVExplanation_LimitFailureIsNotRetriedAndNotCounted(t *testing.T) {
	t.Parallel()
	timedOut := JudgmentLaunchOutput{Result: RunResultTimedOut, ReportedTotalCostUSD: float64Ptr(0.5)}
	bad := JudgmentLaunchOutput{Result: RunResultErrored, ErrorSummary: "boom", ReportedTotalCostUSD: float64Ptr(0.5)}
	invalid := svJSON(`{"hand":"escalate"}`)
	for name, out := range map[string]JudgmentLaunchOutput{"failed": bad, "invalid output": invalid, "timed out": timedOut} {
		t.Run(name, func(t *testing.T) {
			f := contractSVFixture(t, contractConnectorsJSON)
			gate := anyGate(nil)
			f.waitFor(t, gate)
			f.client.resumeOut = waitingOut(&gate, nil)
			answers := svJSON(answerJSON("fix|docs/a.md"))
			r := &seqRouter{seq: []JudgmentLaunchOutput{answers, answers, answers, out}}
			for i := 0; i < 4; i++ {
				f.pollSeq(t, r)
			}
			ex := f.onlyHoldExplanation(t)
			if ex.Source != HoldExplanationSourcePrepared || ex.Assessment != "" {
				t.Fatalf("explanation = %+v", ex)
			}
			for i := 0; i < 3; i++ {
				f.pollSeq(t, r)
			}
			if len(r.svSeen) != 4 {
				t.Errorf("SV calls = %d, want 4 (never retried)", len(r.svSeen))
			}
			if n := f.count(t, `SELECT COUNT(*) FROM occurrence WHERE kind = 'judgment_failed'`); n != 0 {
				t.Errorf("judgment_failed occurrences = %d, want 0 (not counted as a consecutive failure)", n)
			}
			if name == "failed" && f.count(t, `SELECT COUNT(*) FROM run WHERE judgment = 'SV' AND result != 'succeeded' AND cycle_id IS NOT NULL AND challenge_id IS NOT NULL AND cost_usd = `+itoa(usdToMicros(0.5))) != 1 {
				t.Errorf("the failed call's cost is recorded")
			}
		})
	}
}

// 説明の検査に外れたとき（上限に達した待ち）は、上げる判断と調べたことを残して用意した文にする。
func TestSVExplanation_LimitRejectedExplanationKeepsFindings(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	gate := anyGate(nil)
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	answers := svJSON(answerJSON("fix|docs/a.md"))
	rej := svJSON(svEscalateWithExplanation(goodExplanation(func(m map[string]any) { m["title"] = "https://example.com" })))
	r := &seqRouter{seq: []JudgmentLaunchOutput{answers, answers, answers, rej}}
	for i := 0; i < 4; i++ {
		f.pollSeq(t, r)
	}
	ex := f.onlyHoldExplanation(t)
	if ex.Source != HoldExplanationSourcePrepared || !strings.Contains(ex.PreparedReason, "URL") {
		t.Fatalf("explanation = %+v, want the prepared sentence with the reason", ex)
	}
	if !strings.Contains(f.hold(t, "supervisor_findings"), "FINDINGS-MARKER") || f.hold(t, "supervisor_recommendation") != "RECOMMEND-MARKER" {
		t.Errorf("the findings and the recommendation are kept for the detail record")
	}
}

// 利用上限（呼べない）のときは待たせず、同じ周で用意した文の問いを作る。
func TestSVExplanation_LimitRateLimitedStillCreatesTheQuestion(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	gate := anyGate(nil)
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	answers := svJSON(answerJSON("fix|docs/a.md"))
	limited := JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
	r := &seqRouter{seq: []JudgmentLaunchOutput{answers, answers, answers, limited}}
	for i := 0; i < 4; i++ {
		f.pollSeq(t, r)
	}
	ex := f.onlyHoldExplanation(t)
	if ex.Source != HoldExplanationSourcePrepared || !strings.Contains(ex.PreparedReason, "利用上限") {
		t.Fatalf("explanation = %+v", ex)
	}
	if strings.HasPrefix(f.hold(t, "question"), "利用上限") {
		t.Errorf("the reason must not be put in the question")
	}
}

// 監督役を使わない設定（控えめ）では、判断点を呼ばず、用意した文が出る。
func TestSVExplanation_SupervisorOffCallsNothing(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	f.agent.Supervisor = false
	f.waitFor(t, anyGate(nil))
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateWithExplanation(goodExplanation(nil)))}}
	f.pollSV(t, r)
	if len(r.svSeen) != 0 {
		t.Fatalf("SV calls = %d, want 0", len(r.svSeen))
	}
	if ex := f.onlyHoldExplanation(t); ex.Source != HoldExplanationSourcePrepared {
		t.Errorf("explanation = %+v", ex)
	}
}

// 説明の対象でない待ち（人あての関門）は、上限に達したら今までどおり判断点を呼ばない。
func TestSVExplanation_OutOfScopeWaitDoesNotCallAtTheLimit(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	// 人あての答え（decider human）は対象外。組み込みのフローが「答える者を限らない」関門に出す形（parent）は対象（上の試験）。
	gate := ContractRequestedAction{Kind: "answer", Decider: "human", Text: "Q"}
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("A|docs/a.md"))}}
	for i := 0; i < 4; i++ {
		f.pollSV(t, r)
	}
	if len(r.svSeen) != 3 {
		t.Errorf("SV calls = %d, want 3", len(r.svSeen))
	}
}

// 出力の型: 説明は任意で、欄が無くても出力の全体は受け付ける。
func TestParseSVOutput_ExplanationIsOptional(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"none":    svEscalateWithExplanation(nil),
		"partial": svEscalateWithExplanation(map[string]any{"title": "題名だけ"}),
		"full":    svEscalateWithExplanation(goodExplanation(nil)),
	} {
		out, err := ParseSVOutput([]byte(body), []SupervisorHand{HandEscalate})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if (name == "none") != (out.Explanation == nil) {
			t.Errorf("%s: explanation = %+v", name, out.Explanation)
		}
	}
}

// 実行の記録だけが残り、対処の記録が書かれなかった（処理が落ちた）後も、同じ待ちで監督役を呼び直さず、用意した文で問いを作る。
func TestSVExplanation_LimitOrphanRunIsNotCalledAgain(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	gate := anyGate(nil)
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	answers := svJSON(answerJSON("fix|docs/a.md"))
	r := &seqRouter{seq: []JudgmentLaunchOutput{answers}}
	for i := 0; i < 3; i++ {
		f.pollSeq(t, r)
	}
	// 説明だけの呼び出しの実行の記録（対処の記録なし）を、最後の答えの実行より後に残す。
	f.insertRow(t, `INSERT INTO run (challenge_id, kind, judgment, challenge_version, plan_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, task_id)
		SELECT challenge_id, kind, judgment, challenge_version, plan_version, 'orphan', pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, task_id
		FROM run WHERE judgment = 'SV' ORDER BY id DESC LIMIT 1`)
	f.pollSeq(t, r)
	if len(r.svSeen) != 3 {
		t.Fatalf("SV calls = %d, want 3 (not called again)", len(r.svSeen))
	}
	if ex := f.onlyHoldExplanation(t); ex.Source != HoldExplanationSourcePrepared {
		t.Errorf("explanation = %+v", ex)
	}
}

// 起動前の利用可否の確認が失敗しても（実行ファイルが無いなど）、同じサイクルで用意した文の問いを作る。
func TestSVExplanation_LimitAvailabilityErrorStillCreatesTheQuestion(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	gate := anyGate(nil)
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	r := &seqRouter{seq: []JudgmentLaunchOutput{svJSON(answerJSON("fix|docs/a.md"))}}
	for i := 0; i < 3; i++ {
		f.pollSeq(t, r)
	}
	f.pollSeq(t, &unavailableRouter{r})
	if ex := f.onlyHoldExplanation(t); ex.Source != HoldExplanationSourcePrepared {
		t.Errorf("explanation = %+v", ex)
	}
}

type unavailableRouter struct{ *seqRouter }

func (u *unavailableRouter) Available(context.Context) error { return errors.New("claude not found") }

// 最後の答えより後に、別の止まり方（委譲先の失敗の後の再開）のための SV の実行があっても、この待ちの説明の呼び出しは 1 回行われる。
func TestSVExplanation_LimitOtherStopKindRunIsNotCountedAsDone(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	gate := anyGate(nil)
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	answers := svJSON(answerJSON("fix|docs/a.md"))
	r := &seqRouter{seq: []JudgmentLaunchOutput{answers, answers, answers, svJSON(svEscalateWithExplanation(goodExplanation(nil)))}}
	for i := 0; i < 3; i++ {
		f.pollSeq(t, r)
	}
	runID := f.insertRow(t, `INSERT INTO run (challenge_id, kind, judgment, challenge_version, plan_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, task_id)
		SELECT challenge_id, kind, judgment, challenge_version, plan_version, 'other-stop', pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, task_id
		FROM run WHERE judgment = 'SV' ORDER BY id DESC LIMIT 1`)
	f.insertRow(t, `INSERT INTO supervisor_action (cycle_id, challenge_id, task_id, run_id, stop_kind, hand, findings, note, basis, result, created_at)
		SELECT cycle_id, challenge_id, task_id, ?, 'delegate_stopped', 'retry', '', '', '[]', 'executed', created_at
		FROM supervisor_action ORDER BY id DESC LIMIT 1`, runID)
	f.pollSeq(t, r)
	if len(r.svSeen) != 4 {
		t.Fatalf("SV calls = %d, want 4 (the explain-only call is still made): %+v", len(r.svSeen), f.onlyHoldExplanation(t))
	}
	if ex := f.onlyHoldExplanation(t); ex.Source != HoldExplanationSourceSupervisor {
		t.Errorf("explanation = %+v, want the supervisor's", ex)
	}
}

// サイクルの費用の枠が足りず、説明の呼び出しを起動できないときも、同じサイクルで用意した文の問いが作られ、理由が保存される。
func TestSVExplanation_LimitCycleBudgetStillCreatesTheQuestion(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	gate := anyGate(nil)
	f.waitFor(t, gate)
	f.client.resumeOut = waitingOut(&gate, nil)
	r := &seqRouter{seq: []JudgmentLaunchOutput{svJSON(answerJSON("fix|docs/a.md"))}}
	for i := 0; i < 3; i++ {
		f.pollSeq(t, r)
	}
	if _, err := f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client,
		CycleID: f.cycle(t, 0.0001), Reconcile: f.branches, Judgment: r}); err != nil {
		t.Fatalf("PollContractRuns: %v", err)
	}
	if len(r.svSeen) != 3 {
		t.Fatalf("SV calls = %d, want 3 (the explain-only call is not started)", len(r.svSeen))
	}
	ex := f.onlyHoldExplanation(t)
	if ex.Source != HoldExplanationSourcePrepared || ex.PreparedReason == "" {
		t.Fatalf("explanation = %+v, want a prepared text with a reason", ex)
	}
}
