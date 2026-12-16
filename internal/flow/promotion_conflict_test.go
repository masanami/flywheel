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
