package flow

import (
	"regexp"
	"strings"
	"testing"
)

// システムの impl-heavy-codex（impl-heavy の Codex 主体の形。flywheel#1867）を、偽の codex と偽の claude の応答で確かめる。
// Codex の呼び出しの順は、分析・実装・（レビュー〔判断点〕・直し）・コミット。Claude は別系統のレビュー（peer-review）だけ。

func implHeavyCodexReview(outcome, reviewedBy, peer, reason string) map[string]any {
	r := reviewResult(outcome)
	delete(r, "codex_review") // impl-heavy-codex の型は peer_review を持ち、codex_review を持たない
	r["reviewed_by"], r["peer_review"], r["fallback_reason"] = reviewedBy, peer, reason
	for _, f := range r["findings"].([]map[string]any) {
		f["source"] = reviewedBy
	}
	return r
}

func implHeavyCodexAnalyze() map[string]any {
	return map[string]any{"outcome": "ok", "e2e_target": "no", "e2e_reason": "r", "design_needed": "no",
		"design_reason": "r", "branch": v2Branch, "critical_design": ""}
}

// 主の AI が codex のワークスペースでは、impl-heavy が impl-heavy-codex で動く。Claude の別系統のレビューの報告が
// レビューのステップ（Codex）へ渡り、直した後は、もう一度 Claude のレビューを経てレビューのステップへ戻る。
func TestImplHeavyCodexRunsCodexStepsWithAClaudePeerReviewEachRound(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.f.branch = v2Branch
	c.respond(1, implHeavyCodexAnalyze())
	c.respond(2, implementResultV2(criteriaV2()))
	peer := map[string]any{"outcome": "reviewed", "summary": "1 件", "report": implCodexPeerReport}
	c.f.respond(1, claudeStructured(peer, 0.5))
	c.respond(3, implHeavyCodexReview("findings", "claude", "complete", ""))
	c.respond(4, ticketFixPass())
	c.f.respond(2, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5))
	c.respond(5, implHeavyCodexReview("clean", "claude", "complete", ""))
	c.respond(6, ticketCommitPass())
	id := c.start("impl-heavy")
	c.waitReview(id)

	if st := c.f.load(id); st.Workflow.ID != "impl-heavy-codex" {
		t.Fatalf("workflow = %q, want impl-heavy-codex", st.Workflow.ID)
	}
	joined := strings.Join(c.f.lightEvents(id).all, " ")
	mustContainAll(t, joined, "e2e-route:no→peer-review", "peer-review:reviewed→self-review", "self-review:findings→self-review-fix",
		"self-review-fix:pass→peer-review", "self-review:clean→commit")
	turn := turnText(t, c.call(3, "turn"))
	if !regexp.MustCompile(`"peer":\s*"complete"`).MatchString(turn) || !strings.Contains(turn, "typo") {
		t.Errorf("self-review の入力に Claude の結果と報告が無い: %s", turn)
	}
	if !strings.Contains(turn, "criteria_tests") {
		t.Errorf("self-review の入力に受入基準と試験の対応表が無い")
	}
}

// 別系統のレビュー（Claude）が使えなくても、実行は失敗にならず、レビューのステップ（Codex）が理由を受け取って自分でレビューする。
func TestImplHeavyCodexGoesOnWhenTheClaudePeerReviewFails(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.f.branch = v2Branch
	c.respond(1, implHeavyCodexAnalyze())
	c.respond(2, implementResultV2(criteriaV2()))
	c.f.respond(1, "not json")
	c.respond(3, implHeavyCodexReview("clean", "codex", "failed", "Claude の出力が型に合わなかった（結果: invalid_output）"))
	c.respond(4, ticketCommitPass())
	id := c.start("impl-heavy")
	c.waitReview(id)
	if turn := turnText(t, c.call(3, "turn")); !regexp.MustCompile(`"peer":\s*"invalid_output"`).MatchString(turn) {
		t.Errorf("self-review の入力に Claude が使えなかった理由が無い: %s", turn)
	}
	out := c.f.reviewOutputs(id)
	if len(out) != 1 || out[0]["reviewed_by"] != "codex" || out[0]["peer_review"] != "failed" {
		t.Errorf("self-review の出力 = %v", out)
	}
}
