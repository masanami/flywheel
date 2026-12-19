package flow

import (
	"encoding/json"
	"strings"
	"testing"
)

// 実装のフローの「CI を待つかを決めるステップ（ci-decide）」の進み方を、偽の claude・codex・gh で確かめる（ticket-light-v2 の実装のフロー impl）。
// 重い実装 4 つの道（取り込み・衝突の解消）は impl_heavy_land_sync_test.go、決める規則そのものは ci_wait_decide_script_test.go が確かめる。

// 統合ブランチ宛てで、作業ごとの CI の宣言が無いとき、CI を待たずにレビュー待ちへ進む。CI は起動せず、理由に「main の前にまとめて確かめる」が残る。
func TestImplSkipsCIForAnIntegrationTargetWithoutADeclaration(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.addDispatchableCI()
	f.fakeCIAtTheBranchHead("success")
	id := lightV2ToReview(t, f, append(extra, "uses_integration=true", "challenge_id=C-1"))

	joined := strings.Join(f.lightEvents(id).all, " ")
	mustContainAll(t, joined, "publish:opened→ci-decide", "ci-decide:skip→review")
	for _, no := range []string{"ci-decide:wait", " ci:", "→ci ", "linux-ci:", "ci-head"} {
		if strings.Contains(joined, no) {
			t.Errorf("transitions contain %q although the integration target defers CI: %s", no, joined)
		}
	}
	if n := f.ciDispatches(); n != 0 {
		t.Errorf("CI was dispatched %d times, want 0", n)
	}
	if g := f.status(id).LinuxCI; g != nil {
		t.Errorf("linux_ci = %+v, want none", g)
	}
	var out struct {
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(f.load(id).Unit(mainUnit).Outputs["ci-decide"], &out); err != nil || !strings.Contains(out.Detail, "main の前にまとめて確かめる") {
		t.Errorf("ci-decide output detail = %q (%v), want the reason to be recorded", out.Detail, err)
	}
}

// 統合ブランチ宛てでも、宛先の宣言が where: ci なら待つ（ci → ci-head → linux-ci の順に通り、CI を 1 回起動する）。
func TestImplWaitsForCIOnAnIntegrationTargetThatDeclaresWhereCI(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declareCheckInCI()
	f.fakeCIAtTheBranchHead("success")
	id := lightV2ToReview(t, f, append(extra, "uses_integration=true", "challenge_id=C-1"))

	joined := strings.Join(f.lightEvents(id).all, " ")
	mustContainAll(t, joined, "publish:opened→ci-decide", "ci-decide:wait→ci", "ci-head:ok→linux-ci", "linux-ci:passed→review")
	if n := f.ciDispatches(); n != 1 {
		t.Errorf("CI was dispatched %d times, want 1", n)
	}
}

// main 宛てでは、宣言の有無に関わらず待つ側へ進む（統合ブランチではないので、まとめて確かめる先が無い）。
func TestImplAlwaysWaitsOnTheMainTarget(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	id := lightV2ToReview(t, f, extra)

	joined := strings.Join(f.lightEvents(id).all, " ")
	mustContainAll(t, joined, "publish:opened→ci-decide", "ci-decide:wait→ci", "ci-head:ok→linux-ci", "linux-ci:")
	if strings.Contains(joined, "ci-decide:skip") {
		t.Errorf("the main target was skipped: %s", joined)
	}
}
