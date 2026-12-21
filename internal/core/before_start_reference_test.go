package core

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"math"
	"testing"
	"time"
)

// docs/features/before-start-evaluation.md の「6. 参考の数字」を実ストアで確かめる。
// 計画の記録は、計画の判断点（J2）の出力を実際の検査と登録の経路に通して作る。

func ptrF(v float64) *float64 { return &v }

func eqRef(got *float64, want *float64) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return math.Abs(*got-*want) < 1e-9
}

func showRef(v *float64) string {
	if v == nil {
		return "nil"
	}
	return fmt.Sprint(*v)
}

type refFixture struct{ f *j2Fixture }

func newRefFixture(t *testing.T) *refFixture { return &refFixture{f: newJ2Fixture(t)} }

// docChallenge は要求の文書つきの分類済の課題を作る。
func (r *refFixture) docChallenge(t *testing.T, body string) string {
	t.Helper()
	p := writeRequestFile(t, r.f.s.Workspace(), fmt.Sprintf("r%d.md", len(body)), body)
	ch, err := r.f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "doc", RequestFile: &p})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.s.ClassifyChallenge(context.Background(), ChannelCLI, ch.ID, ClassifyInput{Priority: "P1"}); err != nil {
		t.Fatal(err)
	}
	return ch.ID
}

// planWith は課題の計画を、J2 の出力 mut を通して 1 版立てる。cost は J2 の run の費用（nil なら費用の分からない実行）。
func (r *refFixture) planWith(t *testing.T, id string, cost *float64, mut func(m map[string]any)) {
	t.Helper()
	out := j2OutputFor(false, func(m map[string]any) {
		m["tasks"] = []any{j2TestTask("t1", "harness-repo", "brief")}
		m["summary"] = "方針の文"
		if mut != nil {
			mut(m)
		}
	})
	inv := succeededInvoker(out)
	inv.result.ReportedTotalCostUSD = cost
	res, err := r.f.run(t, inv, idPtr(id))
	if err != nil || len(res.Items) != 1 || res.Items[0].Result != RunResultSucceeded {
		t.Fatalf("plan: %v %+v", err, res)
	}
}

// reject は承認待ちの計画を差し戻す（次の J2 の実行が版を作り直す）。
func (r *refFixture) reject(t *testing.T, id string) {
	t.Helper()
	reason := "直して"
	prev, err := r.f.s.PrepareRejection(context.Background(), id, reason)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.f.s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: id, ExpectedVersion: prev.Version,
		Decision: ApprovalDecisionRejected, Reason: &reason}, relayedAtt(t, id)); err != nil {
		t.Fatal(err)
	}
}

func (r *refFixture) values(t *testing.T, id string) ReferenceValues {
	t.Helper()
	cid, _ := parseChallengeID(id)
	var v ReferenceValues
	if err := r.f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		var vs []ReferenceValues
		vs, err = loadReferenceForChallenges(context.Background(), tx, []int64{cid})
		if err == nil {
			v = vs[0]
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return v
}

func (r *refFixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	writeForTest(t, r.f.s, func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err })
}

func wantRef(t *testing.T, v ReferenceValues, m ReferenceMetric, want *float64) {
	t.Helper()
	if !eqRef(v[m], want) {
		t.Errorf("%s = %s, want %s", m, showRef(v[m]), showRef(want))
	}
}

// 依頼と違う点の数: 空の一覧は 0、欄の無い計画は記録なし。作り直した課題は、いちばん新しい版で数える。
func TestReference_RequestDifferences_EmptyIsZeroAbsentIsNoRecord(t *testing.T) {
	r := newRefFixture(t)
	empty := r.docChallenge(t, "# 要求\n- 一つ")
	r.planWith(t, empty, nil, func(m map[string]any) { m["request_differences"] = []any{} })
	wantRef(t, r.values(t, empty), ReferenceRequestDifferences, ptrF(0))

	r2 := newRefFixture(t)
	absent := r2.docChallenge(t, "# 要求\n- 一つ")
	r2.planWith(t, absent, nil, nil)
	wantRef(t, r2.values(t, absent), ReferenceRequestDifferences, nil)

	r3 := newRefFixture(t)
	two := r3.docChallenge(t, "# 要求\n- 一つ")
	r3.planWith(t, two, nil, func(m map[string]any) {
		m["request_differences"] = []any{map[string]any{"kind": "added", "text": "足した"}, map[string]any{"kind": "missing", "text": "抜けた"}}
	})
	r3.reject(t, two)
	r3.planWith(t, two, nil, func(m map[string]any) {
		m["request_differences"] = []any{map[string]any{"kind": "added", "text": "足した"}}
	})
	v := r3.values(t, two)
	wantRef(t, v, ReferenceRequestDifferences, ptrF(1))
	wantRef(t, v, ReferenceReplans, ptrF(1))
	wantRef(t, v, ReferencePlanRejections, ptrF(1))
}

// 決め直しの回数: 「変えた」の版の数。記録なしの版が 1 つでもあれば記録なし。一度も作り直さなければ 0 回。
func TestReference_DecisionChanges(t *testing.T) {
	r := newRefFixture(t)
	once := r.docChallenge(t, "# 要求\n- 一つ")
	r.planWith(t, once, nil, func(m map[string]any) { m["request_decision_changed"] = false })
	wantRef(t, r.values(t, once), ReferenceDecisionChanges, ptrF(0))
	wantRef(t, r.values(t, once), ReferenceReplans, ptrF(0))

	r.reject(t, once)
	r.planWith(t, once, nil, func(m map[string]any) { m["request_decision_changed"] = true })
	r.reject(t, once)
	r.planWith(t, once, nil, func(m map[string]any) { m["request_decision_changed"] = true })
	wantRef(t, r.values(t, once), ReferenceDecisionChanges, ptrF(2))

	// 記録なしの版（欄が無い）が 1 つでもあれば、その課題は記録なし。
	r2 := newRefFixture(t)
	gap := r2.docChallenge(t, "# 要求\n- 一つ")
	r2.planWith(t, gap, nil, func(m map[string]any) { m["request_decision_changed"] = false })
	r2.reject(t, gap)
	r2.planWith(t, gap, nil, nil)
	wantRef(t, r2.values(t, gap), ReferenceDecisionChanges, nil)

	// 要求の文書が無い課題は、書かれても記録なし。
	r3 := newRefFixture(t)
	nodoc := r3.f.newClassified(t, "nodoc", "P1")
	r3.planWith(t, nodoc.ID, nil, func(m map[string]any) { m["request_decision_changed"] = true })
	wantRef(t, r3.values(t, nodoc.ID), ReferenceDecisionChanges, nil)
}

// 完成の確認項目の数と、依頼 1 項目あたりの確認項目の数。
func TestReference_CriteriaCountAndPerRequestItem(t *testing.T) {
	r := newRefFixture(t)
	body := "# 要求\n- 一つ\n- 二つ\n  - 入れ子\n1. 番号\n"
	id := r.docChallenge(t, body)
	writeWorkspaceFile(t, r.f.s.workspace, criteriaDocPath, criteriaDoc)
	r.f.setSpec(t, id, criteriaDocPath)
	r.planWith(t, id, nil, func(m map[string]any) {
		task := j2TestTask("t1", "harness-repo", "brief")
		task["covers"] = []any{acceptanceCriterionID(criterionLong), acceptanceCriterionID(criterionShort)}
		m["tasks"] = []any{task}
	})
	v := r.values(t, id)
	wantRef(t, v, ReferenceCriteriaCount, ptrF(2))
	wantRef(t, v, ReferenceCriteriaPerItem, ptrF(2.0/4.0))

	// 一覧の無い計画（仕様の文書なし）は、確認項目の数も 1 項目あたりも記録なし。
	r2 := newRefFixture(t)
	none := r2.docChallenge(t, body)
	r2.planWith(t, none, nil, nil)
	v2 := r2.values(t, none)
	wantRef(t, v2, ReferenceCriteriaCount, nil)
	wantRef(t, v2, ReferenceCriteriaPerItem, nil)

	// 箇条書きの無い要求の文書は、1 項目あたりを記録なしにする（確認項目の数は残る）。
	r3 := newRefFixture(t)
	flat := r3.docChallenge(t, "# 要求\n文章だけ\n")
	writeWorkspaceFile(t, r3.f.s.workspace, criteriaDocPath, criteriaDoc)
	r3.f.setSpec(t, flat, criteriaDocPath)
	r3.planWith(t, flat, nil, func(m map[string]any) {
		task := j2TestTask("t1", "harness-repo", "brief")
		task["covers"] = []any{acceptanceCriterionID(criterionLong), acceptanceCriterionID(criterionShort)}
		m["tasks"] = []any{task}
	})
	v3 := r3.values(t, flat)
	wantRef(t, v3, ReferenceCriteriaCount, ptrF(2))
	wantRef(t, v3, ReferenceCriteriaPerItem, nil)
}

// 待機時間・差し戻しの回数・計画の費用。
func TestReference_WaitRejectionsAndCosts(t *testing.T) {
	r := newRefFixture(t)
	id := r.docChallenge(t, "# 要求\n- 一つ")
	cid, _ := parseChallengeID(id)
	r.planWith(t, id, ptrF(0.5), nil)
	// 下書きづくりの実行（contract_run の kind = spec）の費用 0.25 USD。
	r.exec(t, `INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, kind, cost_usd, max_budget_usd, started_at, observed_at)
		SELECT ?, 'tool', 'ext-spec', id, 'succeeded', 's', 'spec', 250000, 1000000, 'x', 'x' FROM run WHERE challenge_id = ? LIMIT 1`, cid, cid)
	r.exec(t, `UPDATE challenge SET created_at = '2026-12-01T00:00:00.000Z' WHERE id = ?`, cid)
	r.exec(t, `UPDATE task_plan SET created_at = '2026-12-01T05:30:00.000Z' WHERE challenge_id = ? AND version = 1`, cid)
	v := r.values(t, id)
	wantRef(t, v, ReferenceWaitHours, ptrF(5.5))
	wantRef(t, v, ReferenceDraftAndPlanCostUSD, ptrF(0.75))
	wantRef(t, v, ReferencePlanRejections, ptrF(0))

	// スーパーバイザーの差し戻しは数えない（オーナーのほかが差し戻す経路があれば除く）。
	r.reject(t, id)
	r.exec(t, `INSERT INTO approval (challenge_id, kind, decision, target_version, plan_version, actor, channel, verification, reason, decided_at)
		SELECT challenge_id, kind, decision, target_version, plan_version, 'supervisor', channel, verification, reason, decided_at FROM approval WHERE challenge_id = ? LIMIT 1`, cid)
	wantRef(t, r.values(t, id), ReferencePlanRejections, ptrF(1))

	// 費用の分からない計画の実行があれば、費用は記録なし。
	r2 := newRefFixture(t)
	unknown := r2.docChallenge(t, "# 要求\n- 一つ")
	// 費用の報告が無い実行は、判断の記録の経路が上限額を費用にして出所を unknown にする（金額は入っていても不明）。
	r2.planWith(t, unknown, nil, nil)
	var src string
	var micros int64
	readForTest(t, r2.f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT cost_source, cost_usd FROM run WHERE challenge_id = ?`, mustChallengeNumber(t, unknown)).Scan(&src, &micros)
	})
	if src != string(CostSourceUnknown) || micros <= 0 {
		t.Fatalf("recorded cost = %d (%s), want a budget amount with source unknown", micros, src)
	}
	wantRef(t, r2.values(t, unknown), ReferenceDraftAndPlanCostUSD, nil)

	// 下書きづくりの実行に費用不明のステップがあれば、費用は記録なし。
	r3 := newRefFixture(t)
	draftUnknown := r3.docChallenge(t, "# 要求\n- 一つ")
	dcid, _ := parseChallengeID(draftUnknown)
	r3.planWith(t, draftUnknown, ptrF(0.5), nil)
	r3.exec(t, `INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, kind, cost_usd, max_budget_usd, started_at, observed_at)
		SELECT ?, 'tool', 'ext-spec', id, 'succeeded', 's', 'spec', 250000, 1000000, 'x', 'x' FROM run WHERE challenge_id = ? LIMIT 1`, dcid, dcid)
	wantRef(t, r3.values(t, draftUnknown), ReferenceDraftAndPlanCostUSD, ptrF(0.75))
	r3.exec(t, `INSERT INTO contract_run_step (contract_run_id, seq, step, kind, attempt, state, started_at, cost_unknown)
		SELECT id, 1, 's', 'llm', 1, 'finished', 'x', 1 FROM contract_run WHERE external_run_id = 'ext-spec'`)
	wantRef(t, r3.values(t, draftUnknown), ReferenceDraftAndPlanCostUSD, nil)
}

// 対話の費用と下書きづくりの回数・問いの数。1 件も無い課題は 0 ではなく記録なし。
func TestReference_ChatCostAndSpecDraft(t *testing.T) {
	r := newRefFixture(t)
	id := r.docChallenge(t, "# 要求\n- 一つ")
	cid, _ := parseChallengeID(id)
	r.planWith(t, id, nil, nil)
	v := r.values(t, id)
	wantRef(t, v, ReferenceChatCostUSD, nil)
	wantRef(t, v, ReferenceDraftAttempts, nil)
	wantRef(t, v, ReferenceDraftQuestions, nil)

	// 対話の費用は、会話を課題に紐づける実際の経路（振り分け）で入れる。
	c := newChatFix(t, r.f.s)
	c.nextChatReply(t, 0.30)
	c.nextChatReply(t, 0.50)
	linked := c.createByChat(t, "紐づけ")
	c.finish(t, 0.50)
	if _, err := r.f.s.ClassifyChallenge(context.Background(), ChannelCLI, linked, ClassifyInput{Priority: "P1"}); err != nil {
		t.Fatal(err)
	}
	r.planWith(t, linked, nil, nil)
	wantRef(t, r.values(t, linked), ReferenceChatCostUSD, ptrF(0.5))
	// 振り分けが 1 件も無い課題は 0 ではなく記録なし。
	wantRef(t, r.values(t, id), ReferenceChatCostUSD, nil)

	// 下書きづくりの記録: 回数と、答えた問い・残っている問いの数（同じ問いは二重に数えない。添え書きは数えない）。
	writeForTest(t, r.f.s, func(tx *sql.Tx) error {
		d := SpecDraft{Path: "docs/x.md", Repo: "harness-repo", Reason: "r"}
		if err := insertSpecDraft(context.Background(), tx, cid, d, r.f.s.currentTime()); err != nil {
			return err
		}
		return updateSpecDraft(context.Background(), tx, cid, specDraftUpdate{State: SpecDraftStatePending, Attempts: 3,
			Questions: []SpecDraftQuestion{{Question: "Q2", Options: []SpecDraftOption{{Label: "a"}}, Recommended: 1, Reason: "r"}, {Question: "Q3", Options: []SpecDraftOption{{Label: "a"}}, Recommended: 1, Reason: "r"}},
			Answers: []SpecDraftAnswer{
				{Kind: SpecDraftAnswerKindAnswer, Attempt: 1, Question: "Q1", Answer: "x", By: "owner"},
				{Kind: SpecDraftAnswerKindAnswer, Attempt: 2, Question: "Q2", Answer: "y", By: "owner"},
				{Kind: SpecDraftAnswerKindNote, Attempt: 2, Answer: "添え書き", By: "owner"},
			}}, r.f.s.currentTime())
	})
	v = r.values(t, id)
	wantRef(t, v, ReferenceDraftAttempts, ptrF(3))
	wantRef(t, v, ReferenceDraftQuestions, ptrF(3))
}

func TestCountRequestDocumentItems(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, body string
		want       int
	}{
		{"箇条書きなし", "# 要求\n文章だけ\n-\n", 0},
		{"記号の 3 種", "- a\n* b\n+ c\n", 3},
		{"入れ子と字下げ", "- a\n  - b\n    - c\n\t- d\n", 4},
		{"番号付き", "1. a\n2. b\n10. c\n", 3},
		{"記号の後に空白が無い行は数えない", "-a\n*b\n1.a\n1) b\n", 0},
		{"コードの囲みの中は数えない", "- a\n```\n- b\n1. c\n```\n- d\n", 2},
		{"チルダの囲みの中も数えない", "~~~\n- b\n~~~\n- d\n", 1},
		{"表の行は数えない", "| - a | b |\n|---|---|\n- c\n", 1},
		{"長い囲みの中の短い囲みの行では閉じない", "````md\n```\n- 例\n```\n````\n- d\n", 1},
		{"囲みの記号が違えば閉じない", "```\n~~~\n- x\n```\n- y\n", 1},
		{"囲みの後は数え直す", "```go\n- x\n```\n1. y\n", 1},
	}
	for _, c := range cases {
		if got := countRequestDocumentItems(c.body); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestAggregateReference_MeanMedianAndNoRecord(t *testing.T) {
	t.Parallel()
	mk := func(m ReferenceMetric, v *float64) ReferenceValues {
		out := newReferenceValues()
		out[m] = v
		return out
	}
	// 平均: 記録なし（nil）は数えない。0 は 0 として数える。
	got := aggregateReference([]ReferenceValues{mk(ReferenceReplans, ptrF(0)), mk(ReferenceReplans, ptrF(3)), mk(ReferenceReplans, nil)})
	if !eqRef(got[ReferenceReplans], ptrF(1.5)) {
		t.Errorf("mean = %s, want 1.5", showRef(got[ReferenceReplans]))
	}
	// 組の全部が記録なし → nil。全部 0 → 0。
	got = aggregateReference([]ReferenceValues{mk(ReferenceReplans, nil), mk(ReferenceReplans, nil)})
	if got[ReferenceReplans] != nil {
		t.Errorf("all no-record = %s, want nil", showRef(got[ReferenceReplans]))
	}
	got = aggregateReference([]ReferenceValues{mk(ReferenceReplans, ptrF(0)), mk(ReferenceReplans, ptrF(0))})
	if !eqRef(got[ReferenceReplans], ptrF(0)) {
		t.Errorf("all zero = %s, want 0", showRef(got[ReferenceReplans]))
	}
	got = aggregateReference(nil)
	for _, d := range referenceDefs {
		if v, ok := got[d.metric]; !ok || v != nil {
			t.Errorf("empty cohort: %s = %v (present %v), want nil", d.metric, v, ok)
		}
	}
	// 中央値: 奇数は真ん中、偶数は中央の 2 つの平均。
	odd := aggregateReference([]ReferenceValues{mk(ReferenceWaitHours, ptrF(9)), mk(ReferenceWaitHours, ptrF(1)), mk(ReferenceWaitHours, ptrF(4))})
	if !eqRef(odd[ReferenceWaitHours], ptrF(4)) {
		t.Errorf("odd median = %s, want 4", showRef(odd[ReferenceWaitHours]))
	}
	even := aggregateReference([]ReferenceValues{mk(ReferenceCriteriaPerItem, ptrF(10)), mk(ReferenceCriteriaPerItem, ptrF(1)), mk(ReferenceCriteriaPerItem, ptrF(4)), mk(ReferenceCriteriaPerItem, ptrF(2)), mk(ReferenceCriteriaPerItem, nil)})
	if !eqRef(even[ReferenceCriteriaPerItem], ptrF(3)) {
		t.Errorf("even median = %s, want 3", showRef(even[ReferenceCriteriaPerItem]))
	}
	// まとめ方: 中央値は 2 つだけ（1 項目あたりと待機時間）。
	medians := 0
	for _, d := range referenceDefs {
		if d.median {
			medians++
		}
	}
	if medians != 2 || len(referenceDefs) != 11 {
		t.Errorf("medians = %d, defs = %d, want 2 and 11", medians, len(referenceDefs))
	}
}

// 前と後の組へ集計され、読むだけでストアが変わらない。
func TestBeforeStartMetrics_ReferenceNumbersPerSideAndReadOnly(t *testing.T) {
	setLocalZone(t, time.UTC)
	b := newBSFixture(t)
	b.plan(t, at("2026-12-01", "10:00:00"), hashA)
	b.plan(t, at("2026-12-02", "10:00:00"), hashB)
	b.plan(t, at("2026-12-02", "11:00:00"), hashB)
	ctx := context.Background()
	before, _, err := b.f.s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m := b.metrics(t, "")
	if m.Before.Count != 1 || m.After.Count != 2 {
		t.Fatalf("counts = %d / %d", m.Before.Count, m.After.Count)
	}
	// どの課題も作り直しは無い → 0。差し戻しなし → 0。要求の文書なし → 決め直しは記録なし。
	for _, side := range []*BeforeStartSide{m.Before, m.After} {
		if len(side.Reference) != 11 {
			t.Errorf("reference has %d values, want 11", len(side.Reference))
		}
		if !eqRef(side.Reference[ReferenceReplans], ptrF(0)) || !eqRef(side.Reference[ReferencePlanRejections], ptrF(0)) {
			t.Errorf("replans/rejections = %s/%s, want 0", showRef(side.Reference[ReferenceReplans]), showRef(side.Reference[ReferencePlanRejections]))
		}
		if side.Reference[ReferenceDecisionChanges] != nil || side.Reference[ReferenceChatCostUSD] != nil {
			t.Errorf("no record values must be nil: %+v", side.Reference)
		}
	}
	after, _, err := b.f.s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("the store changed by reading")
	}
}

// 作り直した課題は、確認項目の数と依頼 1 項目あたりを、いちばん新しい版で数える。
func TestReference_CriteriaUseTheLatestPlanVersion(t *testing.T) {
	r := newRefFixture(t)
	id := r.docChallenge(t, "# 要求\n- 一つ\n- 二つ\n")
	writeWorkspaceFile(t, r.f.s.workspace, criteriaDocPath, criteriaDoc)
	r.f.setSpec(t, id, criteriaDocPath)
	covers := func(ids ...string) func(m map[string]any) {
		return func(m map[string]any) {
			task := j2TestTask("t1", "harness-repo", "brief")
			list := []any{}
			for _, i := range ids {
				list = append(list, i)
			}
			task["covers"] = list
			m["tasks"] = []any{task}
		}
	}
	r.planWith(t, id, nil, covers(acceptanceCriterionID(criterionLong), acceptanceCriterionID(criterionShort)))
	wantRef(t, r.values(t, id), ReferenceCriteriaCount, ptrF(2))
	// 仕様の文書の基準が 3 件に増えた後の作り直し。
	writeWorkspaceFile(t, r.f.s.workspace, criteriaDocPath, criteriaDoc+"- [ ] 三つ目の基準\n")
	r.reject(t, id)
	r.planWith(t, id, nil, covers(acceptanceCriterionID(criterionLong), acceptanceCriterionID(criterionShort), acceptanceCriterionID("三つ目の基準")))
	v := r.values(t, id)
	wantRef(t, v, ReferenceReplans, ptrF(1))
	wantRef(t, v, ReferenceCriteriaCount, ptrF(3))
	wantRef(t, v, ReferenceCriteriaPerItem, ptrF(1.5))
}

// shaInvoker は計画の判断点の出力を差し替えられ、指示のハッシュも返す invoker。
type shaInvoker struct {
	*fakeJudgmentInvoker
	sha string
}

func (h *shaInvoker) JudgmentInstructionSHA256(JudgmentPoint) (string, error) { return h.sha, nil }

// 前と後の組の平均と中央値を、実ストアの BeforeStartMetrics の応答で確かめる。
// 前は待機時間が偶数件・確認項目の比が奇数件、後は待機時間が奇数件・比が偶数件。記録なしの課題を各組に混ぜる。
func TestBeforeStartMetrics_ReferenceMeanAndMedianPerSide(t *testing.T) {
	setLocalZone(t, time.UTC)
	b := newBSFixture(t)
	r := &refFixture{f: b.f}
	seq := 0
	// mk は課題を作って計画する。wait は作ってから計画までの時間、items は要求の文書の箇条書きの数、
	// criteria は確認項目の数（0 なら仕様の文書なし＝記録なし）、rejects は差し戻して作り直す回数。
	mk := func(planAt time.Time, hash string, wait time.Duration, items, criteria, rejects int) {
		t.Helper()
		seq++
		b.now = planAt.Add(-wait)
		body := "# 要求\n"
		for i := 0; i < items; i++ {
			body += fmt.Sprintf("- 項目 %d-%d\n", seq, i)
		}
		id := r.docChallenge(t, body)
		covers := func(m map[string]any) {}
		if criteria > 0 {
			path := fmt.Sprintf("docs/spec-%d.md", seq)
			doc := "# 仕様\n\n## 受入基準\n\n"
			ids := []any{}
			for i := 0; i < criteria; i++ {
				c := fmt.Sprintf("基準 %d-%d", seq, i)
				doc += "- [ ] " + c + "\n"
				ids = append(ids, acceptanceCriterionID(c))
			}
			writeWorkspaceFile(t, b.f.s.workspace, path, doc)
			b.f.setSpec(t, id, path)
			covers = func(m map[string]any) {
				task := j2TestTask("t1", "harness-repo", "brief")
				task["covers"] = ids
				m["tasks"] = []any{task}
			}
		}
		b.now = planAt
		plan := func() {
			out := j2OutputFor(false, func(m map[string]any) {
				m["tasks"] = []any{j2TestTask("t1", "harness-repo", "brief")}
				m["summary"] = "方針の文"
				covers(m)
			})
			inv := &shaInvoker{fakeJudgmentInvoker: succeededInvoker(out), sha: hash}
			res, err := b.f.run(t, inv, idPtr(id))
			if err != nil || len(res.Items) != 1 || res.Items[0].Result != RunResultSucceeded {
				t.Fatalf("plan: %v %+v", err, res)
			}
		}
		plan()
		for i := 0; i < rejects; i++ {
			r.reject(t, id)
			plan()
		}
	}
	h := time.Hour
	// 前（12-01）。待機 1・2・9・2 時間（中央値 2、平均 3.5）。確認項目の比 1/4・2/4・4/4＋記録なし（中央値 0.5、平均 7/12）。
	mk(at("2026-12-01", "10:00:00"), hashA, 1*h, 4, 1, 0)
	mk(at("2026-12-01", "11:00:00"), hashA, 2*h, 4, 2, 0)
	mk(at("2026-12-01", "12:00:00"), hashA, 9*h, 4, 4, 3) // 作り直し 3 回・差し戻し 3 回
	mk(at("2026-12-01", "13:00:00"), hashA, 2*h, 4, 0, 0) // 確認項目の記録なし
	// 後（12-02。最初の計画の時刻ちょうどで指示が変わる）。待機 1・3・4・10・2 時間（中央値 3、平均 4）。
	// 比 1/2・2/2・1/4・4/2＋記録なし（中央値 0.75、平均 0.9375）。
	mk(at("2026-12-02", "10:00:00"), hashB, 1*h, 2, 1, 0)
	mk(at("2026-12-02", "11:00:00"), hashB, 3*h, 2, 2, 0)
	mk(at("2026-12-02", "12:00:00"), hashB, 4*h, 4, 1, 0)
	mk(at("2026-12-02", "13:00:00"), hashB, 10*h, 2, 4, 0)
	mk(at("2026-12-02", "14:00:00"), hashB, 2*h, 2, 0, 0)

	m := b.metrics(t, "")
	if m.Before.Count != 4 || m.After.Count != 5 {
		t.Fatalf("counts = %d / %d", m.Before.Count, m.After.Count)
	}
	for _, c := range []struct {
		name   string
		side   *BeforeStartSide
		metric ReferenceMetric
		want   *float64
	}{
		{"前 待機（偶数件の中央値）", m.Before, ReferenceWaitHours, ptrF(2)},
		{"前 比（奇数件の中央値。記録なしは入らない）", m.Before, ReferenceCriteriaPerItem, ptrF(0.5)},
		{"前 確認項目の数（平均。記録なしは入らない）", m.Before, ReferenceCriteriaCount, ptrF(7.0 / 3)},
		{"前 作り直し（平均）", m.Before, ReferenceReplans, ptrF(0.75)},
		{"前 差し戻し（平均）", m.Before, ReferencePlanRejections, ptrF(0.75)},
		{"後 待機（奇数件の中央値）", m.After, ReferenceWaitHours, ptrF(3)},
		{"後 比（偶数件の中央値。記録なしは入らない）", m.After, ReferenceCriteriaPerItem, ptrF(0.75)},
		{"後 確認項目の数（平均。記録なしは入らない）", m.After, ReferenceCriteriaCount, ptrF(2)},
		{"後 作り直し（平均）", m.After, ReferenceReplans, ptrF(0)},
	} {
		if !eqRef(c.side.Reference[c.metric], c.want) {
			t.Errorf("%s: %s = %s, want %s", c.name, c.metric, showRef(c.side.Reference[c.metric]), showRef(c.want))
		}
	}
}
