package flow

import (
	"path/filepath"
	"strings"
	"testing"
)

// #2083: Git は版の参照だけを衝突とみなす。別名の SQL も同じマージで
// 付け直せることと、移行番号を重複させたままでは昇格できないことを実測する。
func TestPromotionConflictRelatedMigration(t *testing.T) {
	for _, fl := range promotionFlows() {
		for _, renumber := range []bool{true, false} {
			name := "duplicate"
			if renumber {
				name = "renumber"
			}
			t.Run(fl.name+"/"+name, func(t *testing.T) {
				p := preparePromotionRun(t, fl.codex, func(repo string) {
					writeFile(t, filepath.Join(repo, "version.txt"), "branch=73\n", 0644)
					writeFile(t, filepath.Join(repo, "0073_branch.sql"), "SELECT 2;\n", 0644)
					writeFile(t, filepath.Join(repo, "gate.sh"), `#!/bin/sh
set -eu
git rev-parse HEAD >> "$FAKE_GH_DIR/promotion-calls"
if test -f 0073_main.sql; then
  test ! -e 0073_branch.sql
  grep -qx 'SELECT 1;' 0073_main.sql
  grep -qx 'SELECT 2;' 0074_branch.sql
  grep -qx 'main=73' version.txt
  grep -qx 'branch=74' version.txt
fi
`, 0755)
				})
				f := p.f
				p.start()
				f.waitGate(p.id, "review")
				writeFile(t, filepath.Join(f.repo, "version.txt"), "main=73\n", 0644)
				writeFile(t, filepath.Join(f.repo, "0073_main.sql"), "SELECT 1;\n", 0644)
				git(t, f.repo, "add", "version.txt", "0073_main.sql")
				git(t, f.repo, "commit", "-qm", "main migration")
				git(t, f.repo, "push", "-q", "origin", "main")
				base := strings.TrimSpace(git(t, f.repo, "rev-parse", "HEAD"))
				f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
				script := `set -eu
test "$(git diff --name-only --diff-filter=U)" = version.txt
printf 'main=73\nbranch=74\n' > version.txt
git add version.txt
`
				if renumber {
					script += "git mv 0073_branch.sql 0074_branch.sql\n"
				}
				script += "git commit -q --no-edit\n"
				if fl.codex {
					p.cx.respond(1, map[string]any{"outcome": "resolved", "summary": "版の衝突を解消"})
					writeFile(t, filepath.Join(p.cx.dir, "1.run"), script, 0600)
				} else {
					f.respond(1, syncResolved(0.2))
					writeFile(t, filepath.Join(f.fdir, "responses", "1.run"), script, 0644)
				}
				f.landByResume(p.id, p.head)
				if renumber {
					f.waitGate(p.id, "review")
				} else {
					p.failedWait()
				}
				head := f.originHead()
				if calls := p.gateCalls(); len(calls) != 2 || calls[0] != p.head || calls[1] != head {
					t.Fatalf("gate calls %v, original %s, resolved %s", calls, p.head, head)
				}
				if parents := strings.TrimSpace(git(t, f.origin, "show", "-s", "--format=%P", head)); parents != p.head+" "+base {
					t.Fatalf("unexpected parents %s", parents)
				}
				if f.merges() != 0 {
					t.Fatal("landed before verification")
				}
			})
		}
	}
}

// ci-wait-once-before-main: 取り込みの衝突を直した先頭は、衝突の無い取り込みだけで動いた先頭ではないので、main に入れる前の Linux の CI をもう 1 回待つ。
// 最初の Linux の CI が通ってレビュー待ちに入る → main が衝突する形で進む → land → land-sync が衝突を直す → 昇格前の検査 → promotion-push → ci-route → merge-only は
// not_merge_only で linux-ci へ進む。契約の linux_ci は直した後の先頭を指す。
func TestPromotionConflictFixRunsLinuxCIAgain(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newConflictLinuxCIRun(t, fl.codex)
			f := p.f
			p.armLinuxCI("success")
			p.start()
			f.waitGate(p.id, "review")
			if n := p.dispatches(); n != 1 {
				t.Fatalf("CI dispatched %d times before the review wait, want 1", n)
			}
			writeFile(t, filepath.Join(f.repo, "version.txt"), "main=73\n", 0644)
			git(t, f.repo, "add", "version.txt")
			git(t, f.repo, "commit", "-qm", "main version")
			git(t, f.repo, "push", "-q", "origin", "main")
			f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
			script := `set -eu
test "$(git diff --name-only --diff-filter=U)" = version.txt
printf 'main=73\nbranch=74\n' > version.txt
git add version.txt
git commit -q --no-edit
`
			if fl.codex {
				p.cx.respond(1, map[string]any{"outcome": "resolved", "summary": "版の衝突を解消"})
				writeFile(t, filepath.Join(p.cx.dir, "1.run"), script, 0600)
			} else {
				f.respond(1, syncResolved(0.2))
				writeFile(t, filepath.Join(f.fdir, "responses", "1.run"), script, 0644)
			}
			p.armLinuxCI("success", "success")
			f.landByResume(p.id, p.head)
			f.waitGate(p.id, "review")
			fixed := f.originHead()
			if fixed == p.head {
				t.Fatal("the conflict fix was not pushed")
			}
			for _, want := range []string{"land-sync:conflict→land-sync-resolve", "land-push:pushed→promotion-gate", "promotion-gate:pass→promotion-push", "promotion-push:unchanged→ci-route", "ci-route:integration→merge-only", "merge-only:not_merge_only→linux-ci", "linux-ci:passed→review"} {
				if !strings.Contains(p.path(), want) {
					t.Errorf("transitions lack %q: %s", want, p.path())
				}
			}
			if n := strings.Count(p.path(), "linux-ci:passed→review"); n != 2 {
				t.Errorf("linux-ci passed %d times, want 2: %s", n, p.path())
			}
			if n := p.dispatches(); n != 2 {
				t.Errorf("CI dispatched %d times, want 2 (the first head and the fixed head)", n)
			}
			g := f.status(p.id).LinuxCI
			if g == nil || g.Outcome != "passed" || g.CommitSHA != fixed || g.CommitSHA == p.head {
				t.Fatalf("linux_ci = %+v, want passed at the fixed head %s (not %s)", g, fixed, p.head)
			}
			if f.merges() != 0 {
				t.Fatal("landed before the review answer")
			}
		})
	}
}

// newConflictLinuxCIRun は、衝突の試験（TestPromotionConflictRelatedMigration）と同じ統合ブランチに、起動できる CI と偽の gh を足した run。
func newConflictLinuxCIRun(t *testing.T, codex bool) *promotionRun {
	t.Helper()
	p := preparePromotionRunOn(t, codex, func(repo string) {
		writeFile(t, filepath.Join(repo, "version.txt"), "branch=73\n", 0644)
		writeFile(t, filepath.Join(repo, "gate.sh"), "#!/bin/sh\nset -eu\ngit rev-parse HEAD >> \"$FAKE_GH_DIR/promotion-calls\"\n", 0755)
	}, func(f *fixture) { f.addDispatchableCI() })
	p.f.setToolEnv("FAKE_GH_LINUX_CI", abs(t, "testdata/scripts/fake-gh-linux-ci.sh"))
	p.f.setRunnerEnv("LINUX_CI_DISCOVER_TIMEOUT", "30")
	p.f.setRunnerEnv("LINUX_CI_POLL_SLEEP", "0.05")
	return p
}
