package flow

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// システムの impl-codex（impl の Codex 主体の形。flywheel#1867）を、偽の codex と偽の claude の応答で確かめる。
// Codex の呼び出しの順は、実装・レビュー（判断点）・（直し）・コミット。Claude は別系統のレビュー（peer-review）の 1 回だけ。

// implCodexPeerReport は偽の claude が返す別系統のレビューの報告（JSON の文字列）。
const implCodexPeerReport = `{"findings":[{"file":"README.md","line":1,"severity":"medium","claim":"typo","evidence":"widget"}],"unverified":[]}`

// implCodexReview はレビューのステップ（Codex）の出力。reviewedBy は claude・codex。
func implCodexReview(outcome, reviewedBy, peer, reason string) map[string]any {
	r := reviewResult(outcome)
	delete(r, "codex_review") // impl-codex の型は peer_review を持ち、codex_review を持たない
	r["reviewed_by"], r["peer_review"], r["fallback_reason"] = reviewedBy, peer, reason
	for _, f := range r["findings"].([]map[string]any) {
		f["source"] = reviewedBy
	}
	return r
}

// newImplCodexFixture は主の AI が codex のワークスペースで impl を始める用意をする（branch は impl と同じ feature/<鍵>-light）。
func newImplCodexFixture(t *testing.T) *codexTicketFixture {
	t.Helper()
	c := newCodexTicketFixture(t)
	c.f.branch = "feature/task-12-light"
	return c
}

// 主の AI が codex のワークスペースでは、impl が impl-codex で動く。Codex が実装し、Claude が別系統で 1 回レビューし、
// その報告がレビューのステップ（Codex）へ渡って、直すか直さないかが決まる。直した後はレビューへ戻らずコミットへ進む。
func TestImplCodexRunsCodexImplementationWithAClaudePeerReview(t *testing.T) {
	t.Parallel()
	c := newImplCodexFixture(t)
	c.respond(1, implementPass)
	c.f.respond(1, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "1 件", "report": implCodexPeerReport}, 0.5))
	c.respond(2, implCodexReview("findings", "claude", "complete", ""))
	c.respond(3, ticketFixPass())
	c.respond(4, ticketCommitPass())
	id := c.start("impl")
	c.waitReview(id)

	st := c.f.load(id)
	if st.Workflow.ID != "impl-codex" {
		t.Fatalf("workflow = %q, want impl-codex", st.Workflow.ID)
	}
	started := c.f.lightEvents(id).started
	want := []string{"implement", "peer-review", "self-review", "self-review-fix", "commit"}
	for i := 1; i < len(want); i++ {
		assertBefore(t, started, want[i-1], want[i])
	}
	if slices.Contains(started, "codex-review") {
		t.Errorf("impl-codex に Codex のレビューのステップがある: %v", started)
	}
	if n := strings.Count(strings.Join(started, ","), "self-review,"); n != 1 {
		t.Errorf("self-review が %d 回（1 回だけのはず）: %v", n, started)
	}
	// 別系統のレビューの結果と報告が、遷移でレビューのステップ（2 回目の Codex）へ渡る。
	turn := turnText(t, c.call(2, "turn"))
	if !regexp.MustCompile(`"peer":\s*"complete"`).MatchString(turn) {
		t.Errorf("self-review の入力に peer=complete が無い: %s", turn)
	}
	if !strings.Contains(turn, "typo") {
		t.Errorf("self-review の入力に Claude の報告が無い: %s", turn)
	}
}

// 別系統のレビュー（Claude）が使えなくても、実行は失敗にならず、レビューのステップ（Codex）が理由を受け取って自分でレビューする。
func TestImplCodexGoesOnWhenTheClaudePeerReviewFails(t *testing.T) {
	t.Parallel()
	c := newImplCodexFixture(t)
	c.respond(1, implementPass)
	c.f.respond(1, "not json") // 型に合わない出力
	c.respond(2, implCodexReview("clean", "codex", "failed", "Claude の出力が型に合わなかった（結果: invalid_output）"))
	c.respond(3, ticketCommitPass())
	id := c.start("impl")
	c.waitReview(id)
	turn := turnText(t, c.call(2, "turn"))
	if !regexp.MustCompile(`"peer":\s*"invalid_output"`).MatchString(turn) {
		t.Errorf("self-review の入力に Claude が使えなかった理由が無い: %s", turn)
	}
	out := c.f.reviewOutputs(id)
	if len(out) != 1 || out[0]["reviewed_by"] != "codex" || out[0]["peer_review"] != "failed" {
		t.Errorf("self-review の出力 = %v", out)
	}
}

// turnText は偽の codex が受けたターンの開始の要求から、入力の文の全部をつなげて返す。
func turnText(t *testing.T, raw string) string {
	t.Helper()
	var req struct {
		Params struct {
			Input []struct {
				Text string `json:"text"`
			} `json:"input"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &req); err != nil {
		t.Fatalf("turn: %v\n%s", err, raw)
	}
	var b strings.Builder
	for _, in := range req.Params.Input {
		b.WriteString(in.Text)
	}
	return b.String()
}
