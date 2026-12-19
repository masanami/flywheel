package flow

import (
	"strings"
	"testing"
)

// 標準の実装（impl・impl-codex）で、レビュー待ちの後に宛先（main）と衝突して直したとき、直した先頭で linux-ci がもう 1 回通り、
// 契約の linux_ci の commit_sha が、push した直した後の PR の先頭と一致する（取り込む前の先頭ではない）ことを、偽の claude・codex・gh と
// 実際の git（bare の origin）で確かめる（重い実装の同じ確かめは impl_heavy_land_sync_test.go）。

// assertOrdered は、transitions の連結に、want の各語が、この順で（前の語より後ろに）現れることを確かめる。
func assertOrdered(t *testing.T, joined string, want ...string) {
	t.Helper()
	prev := 0
	for _, w := range want {
		j := strings.Index(joined[prev:], w)
		if j < 0 {
			t.Errorf("%q does not follow in order: %s", w, joined)
			return
		}
		prev += j + len(w)
	}
}

// checkLandSyncResolvedLinuxCI は、レビュー待ちの実行 id が衝突の後の land でレビュー待ちへ戻った後の確かめ。
func checkLandSyncResolvedLinuxCI(t *testing.T, f *fixture, id, head string, before map[string]int) {
	t.Helper()
	f.reviewWait(id)
	joined := strings.Join(f.lightEvents(id).all, " ")
	i := strings.Index(joined, "land:behind→land-sync")
	if i < 0 {
		t.Fatalf("no land:behind→land-sync: %s", joined)
	}
	assertOrdered(t, joined[i:], "land-sync:conflict→land-sync-resolve", "land-sync-resolve:resolved→land-sync-resolved", "land-sync-resolved:synced→quality",
		"quality:pass→publish", "publish:updated→ci-decide", "ci-decide:wait→ci", "ci-head:ok→linux-ci", "linux-ci:", "→review")
	after := f.attemptsOf(id, afterPushSteps...)
	for _, st := range afterPushSteps {
		if after[st] != before[st]+1 {
			t.Errorf("%s started %d times after the conflict fix, want %d (one more than before)", st, after[st], before[st]+1)
		}
	}
	pushed := f.originHead()
	if pushed == head {
		t.Fatal("the resolved merge was not pushed")
	}
	g := f.status(id).LinuxCI
	if g == nil || g.CommitSHA != pushed || g.CommitSHA == head {
		t.Errorf("linux_ci = %+v, want commit_sha = the pushed head %s (not the head before the sync %s)", g, pushed, head)
	}
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times, want 0", n)
	}
}

// impl: 衝突を直した後、直した先頭で CI を待ち直し、linux_ci がその先頭を指す。
func TestImplLinuxCIRunsAgainAtTheHeadAfterAConflictFix(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declarePRCheck(`{"where": "ci"}`, true)
	f.fakeCIAtTheBranchHead("success", "success")
	f.installSwitchableQualityRunnerEverywhere()
	f.resolveClashAs(4)
	id := lightV2ToReview(t, f, extra)
	head := f.clashWithMain(id)
	f.withPRNumber()
	before := f.attemptsOf(id, afterPushSteps...)
	f.landByResume(id, head)
	checkLandSyncResolvedLinuxCI(t, f, id, head, before)
}

// impl-codex: 同じ確かめ（Codex が実装・レビュー・コミット・衝突の解消をし、Claude は別系統のレビューだけ）。
func TestImplCodexLinuxCIRunsAgainAtTheHeadAfterAConflictFix(t *testing.T) {
	t.Parallel()
	c := newImplCodexFixture(t)
	c.f.declarePRCheck(`{"where": "ci"}`, true)
	c.f.fakeCIAtTheBranchHead("success", "success")
	c.f.installSwitchableQualityRunnerEverywhere()
	c.respond(1, implementPass)
	c.f.respond(1, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5))
	c.respond(2, implCodexReview("clean", "claude", "complete", ""))
	c.respond(3, ticketCommitPass())
	c.resolveClash(4)
	id := c.start("impl")
	c.waitReview(id)
	head := c.f.clashWithMain(id)
	c.f.withPRNumber()
	before := c.f.attemptsOf(id, afterPushSteps...)
	c.f.landByResume(id, head)
	checkLandSyncResolvedLinuxCI(t, c.f, id, head, before)
}
