package core

import "testing"

// 昇格検査の有無は接続先のフローが決める。統合先を使う課題でも core は検査の口なしで承認済み head の land を返す。
func TestPromotionGate_IsOwnedByReflectNotCore(t *testing.T) {
	t.Parallel()
	f := newReflFixture(t)
	f.useIntegration(t)
	f.started(t)
	f.queue(reviewFor(relHead))
	if item := f.one(t); item.Result != ExecutionResultLandSent || len(f.client.resumes) != 1 {
		t.Fatalf("item = %+v, resumes = %v, want land_sent", item, f.client.resumes)
	}
	if got := argAfter(t, f.client.resumes[0], "--approved-ref"); got != relHead {
		t.Errorf("approved-ref = %q, want %q", got, relHead)
	}
}
