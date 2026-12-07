package cli

import (
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// seedExecWork は、実行の側の周が始まる理由（完了確認待ちの課題に残る、止まった実行の片付け）を置く。判断点も外部の道具も呼ばせない。
func seedExecWork(t *testing.T, ws string) {
	t.Helper()
	id := createTitled(t, ws, "exec-work")
	setChallengeStatusForTest(t, ws, id, "awaiting_completion_approval")
	const old = "2026-01-01T00:00:00.000Z"
	coretest.InsertRun(t, ws, coretest.InsertRunInput{
		ChallengeID: challengeIDToInternalID(t, id), Kind: "judgment", Judgment: "J1", ChallengeVersion: 1,
		SessionID: "stale-exec-work", PID: 999999, Host: currentHost(t), HeartbeatAt: old, StartedAt: old, BudgetBucket: "judgment",
	})
}

// seedExecRelease は、実行の側にいま始められるもの（done の課題の、承認済みで未実行の release）を置く。
func seedExecRelease(t *testing.T, ws string) {
	t.Helper()
	writeConnectorsJSONForTest(t, ws, releaseConnectorsFixture)
	id := createTitled(t, ws, "release-work")
	setChallengeStatusForTest(t, ws, id, "done")
	coretest.InsertApprovedRelease(t, ws, challengeIDToInternalID(t, id), "o/r#1", "abc123", "2026-01-01T00:00:00.000Z")
}
