package flow

import (
	"path/filepath"
	"strings"
	"testing"
)

// 実装のフロー 4 つ（impl・impl-codex・impl-heavy・impl-heavy-codex）で、宛先ごとの CI の待ちを、偽の claude・codex・gh と
// 実際の git（bare の origin）で確かめる（docs/features/ci-wait-once-before-main.md の S1）。本物の GitHub は呼ばない。
//   - 人が選んだ宛先（base の入力・Issue の Base: の行）の作業は、ci・linux-ci を通ってからレビュー待ちに入る
//   - 宛先が main で、変更が Linux で壊れうる規則に当たると、CI の起動は 1 回で、終わるまでレビュー待ちに入らない（当たらなければ 0 回）
//   - 宛先が main で、Linux の CI が落ちて直したときは、直した先頭で起動 1 回の後、成功してからレビュー待ちに入る

// linuxRuleFile は、Linux で壊れうる変更の規則（画面の見た目）に当たるパス。
const linuxRuleFile = "web/a.css"

// defRun は、4 つの定義のどれかの実行の足場。
type defRun struct {
	f        *fixture
	standard bool                         // impl・impl-codex（落ちた CI は機械が 1 回回し直す）。false なら重いフロー（すぐ fix へ）
	start    func(extra ...string) string // 始めて、レビュー待ちまで進める
	afterFix func(file string)            // 落ちた後の直し（fix・レビュー・コミット）の応答を足す。コミットは file を足す
}

var defNames = []string{"impl", "impl-codex", "impl-heavy", "impl-heavy-codex"}

// newDefRun は定義 name の足場を作る。file は、実装の後のコミットが足すファイル。
func newDefRun(t *testing.T, name, file string) *defRun {
	t.Helper()
	switch name {
	case "impl":
		f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK(), fixPass(), commitOK())
		f.commitsAs(3, file, "feat: add the widget")
		return &defRun{f: f, standard: true,
			start: func(more ...string) string {
				return lightV2ToReview(t, f, append(append([]string{}, extra...), more...))
			},
			afterFix: func(fixed string) {
				f.commitsAs(5, fixed, "fix: repair the Linux failure")
			},
		}
	case "impl-codex":
		c := newImplCodexFixture(t)
		c.respond(1, implementPass)
		c.f.respond(1, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5))
		c.respond(2, implCodexReview("clean", "claude", "complete", ""))
		c.respond(3, ticketCommitPass())
		writeFile(t, filepath.Join(c.dir, "3.run"), commitScript(file, "feat: add the widget"), 0o644)
		return &defRun{f: c.f, standard: true,
			start: func(more ...string) string {
				id := c.start("impl", more...)
				c.waitReview(id)
				return id
			},
			afterFix: func(fixed string) {
				c.respond(4, map[string]any{"outcome": "pass", "summary": "fixed", "deviation_report": ""})
				c.respond(5, ticketCommitPass())
				writeFile(t, filepath.Join(c.dir, "5.run"), commitScript(fixed, "fix: repair the Linux failure"), 0o644)
			},
		}
	}
	h := newHeavyRunFile(t, name, "", file)
	return &defRun{f: h.f, start: h.start, afterFix: h.afterFix}
}

func eachDef(t *testing.T, fn func(t *testing.T, name string)) {
	t.Helper()
	for _, n := range defNames {
		t.Run(n, func(t *testing.T) {
			t.Parallel()
			fn(t, n)
		})
	}
}

// pushBranch は、宛先 origin に、main と同じ中身のブランチ branch を作る（人が選んだ宛先）。
func (f *fixture) pushBranch(branch string) {
	f.t.Helper()
	git(f.t, f.repo, "push", "-q", "origin", "main:refs/heads/"+branch)
}

// 人が base の入力で、main でも統合先でもないブランチを宛先に選んだ作業は、ci・linux-ci を通ってからレビュー待ちに入る。
// （宣言が where: ci でなくても、統合先でない宛先は待つ。）
func TestImplDefinitionsWaitForCIOnAHumanChosenBaseInput(t *testing.T) {
	t.Parallel()
	eachDef(t, func(t *testing.T, name string) {
		r := newDefRun(t, name, "widget.txt")
		r.f.pushBranch("release/next")
		r.f.fakeCIAtTheBranchHead("success")
		id := r.start("base=release/next")
		joined := strings.Join(r.f.lightEvents(id).all, " ")
		assertOrdered(t, joined, "publish:opened→ci-decide", "ci-decide:wait→ci", "ci-head:ok→linux-ci", "linux-ci:", "→review")
		if strings.Contains(joined, "ci-decide:skip") {
			t.Errorf("a human-chosen base was skipped: %s", joined)
		}
	})
}

// 人が Issue の Base: の行で宛先を選んだ作業も同じ（文面のファイルが無い実行だけが Base: の行を読む。重い実装の 2 つで確かめる）。
func TestImplHeavyDefinitionsWaitForCIOnAHumanChosenBaseLine(t *testing.T) {
	t.Parallel()
	eachHeavy(t, func(t *testing.T, name string) {
		r := newDefRun(t, name, "widget.txt")
		r.f.pushBranch("release/next")
		r.f.ghFile("issue.json", `{"number":42,"title":"t","body":"Base: release/next\n","state":"OPEN"}`)
		r.f.fakeCIAtTheBranchHead("success")
		id := r.start()
		joined := strings.Join(r.f.lightEvents(id).all, " ")
		assertOrdered(t, joined, "publish:opened→ci-decide", "ci-decide:wait→ci", "ci-head:ok→linux-ci", "linux-ci:", "→review")
	})
}

// 宛先が main で、宣言（where: ci など）に頼らず、変更が Linux で壊れうる規則に当たるとき、CI の起動は 1 回で、通ってからレビュー待ちに入る。
// 規則に当たらない変更では、起動は 0 回。
func TestImplDefinitionsStartLinuxCIOnceOnMainOnlyWhenTheRuleMatches(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file string
		dispatches int
		outcome    string
	}{
		{"rule matches", linuxRuleFile, 1, "passed"},
		{"rule does not match", "widget.txt", 0, "not_needed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			eachDef(t, func(t *testing.T, name string) {
				r := newDefRun(t, name, c.file)
				r.f.addDispatchableCI()
				r.f.fakeCIAtTheBranchHead("success")
				id := r.start()
				joined := strings.Join(r.f.lightEvents(id).all, " ")
				assertOrdered(t, joined, "publish:opened→ci-decide", "ci-decide:wait→ci", "ci-head:ok→linux-ci", "linux-ci:"+c.outcome+"→review")
				if n := r.f.ciDispatches(); n != c.dispatches {
					t.Errorf("CI was dispatched %d times, want %d", n, c.dispatches)
				}
				g := r.f.status(id).LinuxCI
				if g == nil || g.Outcome != c.outcome || g.CommitSHA != r.f.originHead() {
					t.Errorf("linux_ci = %+v, want %s at the PR head %s", g, c.outcome, r.f.originHead())
				}
			})
		})
	}
}

// 宛先が main で、Linux の CI が落ちて直したとき、直した先頭で起動が 1 回あり、成功してからレビュー待ちに入る。
// 標準の 2 つは機械の回し直し 1 回の後に fix へ、重いフロー 2 つは落ちたらすぐ fix へ進む（いまの動きのまま）。
func TestImplDefinitionsRunLinuxCIOnceAtTheHeadAfterAFailureIsFixed(t *testing.T) {
	t.Parallel()
	eachDef(t, func(t *testing.T, name string) {
		r := newDefRun(t, name, linuxRuleFile)
		r.f.addDispatchableCI()
		const fixedFile = "web/fixed.css"
		r.afterFix(fixedFile)
		before := 2 // 落ちた起動の数（重いフローは 1 回、標準は回し直しを含めて 2 回）
		if r.standard {
			r.f.fakeCIAtTheBranchHead("failure", "failure", "success")
		} else {
			before = 1
			r.f.fakeCIAtTheBranchHead("failure", "success")
		}
		id := r.start()
		joined := strings.Join(r.f.lightEvents(id).all, " ")
		if r.standard {
			assertOrdered(t, joined, "linux-ci:failed→linux-ci", "linux-ci:failed→linux-ci-red", "linux-ci-red:failed→fix", "fix:", "linux-ci:passed→review")
		} else {
			assertOrdered(t, joined, "linux-ci:failed→fix", "fix:", "linux-ci:passed→review")
			if strings.Contains(joined, "linux-ci:failed→linux-ci") {
				t.Errorf("the heavy flow reran the failed CI: %s", joined)
			}
		}
		if n := r.f.ciDispatches(); n != before+1 {
			t.Errorf("CI was dispatched %d times, want %d (%d failed, then 1 at the fixed head)", n, before+1, before)
		}
		g := r.f.status(id).LinuxCI
		if g == nil || g.Outcome != "passed" || g.CommitSHA != r.f.originHead() {
			t.Errorf("linux_ci = %+v, want passed at the fixed head %s", g, r.f.originHead())
		}
	})
}
