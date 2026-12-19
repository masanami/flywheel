package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The built-in reflect checks the integration head exactly once, before presenting
// its review gate. A red or malformed declaration cannot reach land.
func TestReflectPromotionGate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, declaration string
		wantState         string
		calls             bool
		moveHead          bool
		custom            bool
	}{
		{"base moved", `{"command":["./gate.sh","an argument with spaces"]}`, "waiting", true, false, false},
		{"pass", `{"command":["./gate.sh","an argument with spaces"]}`, "waiting", true, false, false},
		{"fail", `{"command":["./gate.sh","fail"]}`, "waiting", true, false, false},
		{"invalid", `{"command":[]}`, "failed", false, false, false},
		{"trailing JSON", `{"command":["./gate.sh"]}{}`, "failed", false, false, false},
		{"missing command", `{"command":["no-such-promotion-command"]}`, "failed", false, false, false},
		{"no declaration fallback", "", "waiting", false, false, false},
		{"externally merged unverified head", `{"command":["./gate.sh","an argument with spaces"]}`, "waiting", true, true, false},
		{"externally merged verified head", `{"command":["./gate.sh","an argument with spaces"]}`, "waiting", true, false, false},
		{"moved head", `{"command":["./gate.sh","an argument with spaces"]}`, "waiting", true, true, false},
		{"direct PR", `{"command":["./gate.sh","fail"]}`, "waiting", false, false, false},
		{"custom reflect without gate", `{"command":["./gate.sh","fail"]}`, "waiting", false, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			f.branch = "integration/c-1"
			git(t, f.repo, "checkout", "-q", "-b", f.branch)
			writeFile(t, filepath.Join(f.repo, "gate.sh"), `#!/bin/bash
set -eu
printf '%s\n' "$(git rev-parse HEAD)" "${1:-}" >> "$FAKE_GH_DIR/promotion-calls"
echo "gate stdout"
echo "gate stderr" >&2
[ "${1:-}" != fail ]
[ -z "${FLYWHEEL_WORKSPACE:-}" ]
`, 0755)
			if c.declaration != "" {
				writeFile(t, filepath.Join(f.repo, ".claude-harness", "promotion-gate.json"), c.declaration, 0644)
			}
			git(t, f.repo, "add", ".")
			git(t, f.repo, "commit", "-qm", "integration")
			git(t, f.repo, "push", "-q", "origin", f.branch)
			head := f.originHead()
			git(t, f.repo, "checkout", "-q", "main")
			f.setPR("OPEN", head, "")
			f.ghFile("pr-list", fmt.Sprintf(`[{"number":7,"url":"https://github.com/o/r/pull/7","baseRefName":"main","headRefName":%q,"headRefOid":%q,"isCrossRepository":false,"isDraft":false}]`, f.branch, head))
			f.setRunnerEnv("FLYWHEEL_WORKSPACE", filepath.Join(f.root, "not-the-workspace"))
			if c.custom {
				// An existing complete replacement has no promotion gate, and is
				// not required by core to add one.
				b, err := os.ReadFile("assets/files/workflows/merge-to-default.yaml")
				if err != nil {
					t.Fatal(err)
				}
				s := string(b)
				a := strings.Index(s, "\n  promotion-gate:")
				z := strings.Index(s[a:], "\n  land:")
				s = s[:a] + s[a+z:]
				for _, step := range []string{"push", "land-push"} {
					transition := "{ goto: promotion-gate, with: { detail: $steps." + step + ".detail } }"
					s = strings.ReplaceAll(s, transition, "{ gate: review, detail: $steps."+step+".detail }")
				}
				s = strings.ReplaceAll(s, ", verified_ref: $steps.promotion-gate.verified_ref", "")
				writeFile(t, filepath.Join(FlowsDir(f.ws), "merge-to-default.yaml"), s, 0644)
			}
			artifact := f.branch
			if c.name == "direct PR" {
				artifact = "https://github.com/o/r/pull/7"
				f.ghFile("adopt.json", fmt.Sprintf(`{"number":7,"url":%q,"state":"OPEN","baseRefName":"main","headRefName":%q,"headRefOid":%q,"isCrossRepository":false,"isDraft":false}`, artifact, f.branch, head))
			}
			env, out, errb := f.env()
			code := Start(env, StartOptions{Name: "merge-to-default", PermissionMode: "auto", DelegatedRun: "R-1", Inputs: []string{"artifact_ref=" + artifact}})
			d := decodeDoc(t, out.String())
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start %d: %s\n%s", code, out, errb)
			}
			id := *d.RunID
			f.waitState(id, c.wantState)
			f.waitRunnerExit(id)
			b, err := os.ReadFile(filepath.Join(f.ghDir, "promotion-calls"))
			if c.calls {
				want := head + "\n"
				if c.name != "fail" {
					want += "an argument with spaces\n"
				} else {
					want += "fail\n"
				}
				if err != nil || string(b) != want {
					t.Fatalf("gate calls = %q, %v, want %q", b, err, want)
				}
				log, err := os.ReadFile(filepath.Join(runsDir(f.ws), id, "logs", "promotion-gate.1.stderr"))
				if err != nil || !strings.Contains(string(log), "gate stdout") || !strings.Contains(string(log), "gate stderr") {
					t.Fatalf("gate log = %q, %v", log, err)
				}
			} else if err == nil {
				t.Fatalf("unexpected gate call: %s", b)
			}
			if _, err := os.Stat(filepath.Join(f.ghDir, "plugin-version")); (err == nil) != (c.name == "no declaration fallback" || c.name == "direct PR") {
				t.Fatalf("ordinary quality gate should run only for fallback: %v", err)
			}
			if c.name == "fail" {
				// 落ちても失敗で終わらず、待ち（promotion-failed）で止まる。入れず、落ちた先頭も push しない（直す・回し直す・やめるは promotion_fix_test.go）。
				if detail := f.waitGate(id, "promotion-failed"); !strings.Contains(detail, "gate stdout") || !strings.Contains(detail, "gate stderr") {
					t.Fatalf("wait detail lacks the failing output: %q", detail)
				}
				if f.merges() != 0 || f.originHead() != head {
					t.Fatalf("a failing gate merged or moved the branch: merges=%d head=%s want %s", f.merges(), f.originHead(), head)
				}
				return
			}
			if c.wantState == "failed" {
				if f.merges() != 0 {
					t.Fatal("failed gate merged")
				}
				return
			}
			if c.moveHead {
				git(t, f.repo, "checkout", "-q", f.branch)
				writeFile(t, filepath.Join(f.repo, "new.txt"), "changed\n", 0644)
				git(t, f.repo, "add", "new.txt")
				git(t, f.repo, "commit", "-qm", "outside change")
				git(t, f.repo, "push", "-q", "origin", f.branch)
				head = f.originHead()
				f.setPR("OPEN", head, "")
			}
			if c.name == "base moved" {
				// The first approved head is now behind the target. The flow
				// must sync, run the full gate again, and await a new approval.
				writeFile(t, filepath.Join(f.repo, "base.txt"), "new base\n", 0644)
				git(t, f.repo, "add", "base.txt")
				git(t, f.repo, "commit", "-qm", "advance base")
				git(t, f.repo, "push", "-q", "origin", "main")
				f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
				_, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head})
				if code != ExitOK {
					t.Fatalf("resume %d: %s", code, errOut)
				}
				f.waitState(id, "waiting")
				f.waitRunnerExit(id)
				newHead := f.originHead()
				want := head + "\nan argument with spaces\n" + newHead + "\nan argument with spaces\n"
				b, err := os.ReadFile(filepath.Join(f.ghDir, "promotion-calls"))
				if newHead == head || err != nil || string(b) != want || f.merges() != 0 {
					t.Fatalf("head: %s -> %s; gate calls = %q, %v; merges=%d", head, newHead, b, err, f.merges())
				}
				head = newHead
				f.setPR("OPEN", head, "")
			}
			externallyMerged := c.name == "externally merged unverified head" || c.name == "externally merged verified head"
			if externallyMerged {
				git(t, f.origin, "update-ref", "refs/heads/main", head)
				f.setPR("MERGED", head, head)
				f.ghFile("pr-view.json", fmt.Sprintf(`{"state":"MERGED","headRefOid":%q,"headRefName":%q,"baseRefName":"main","mergeCommit":{"oid":%q},"isDraft":false}`, head, f.branch, head))
			}
			// Fake the GitHub result, but still require an observed, approved head.
			if !c.moveHead && !externallyMerged {
				merged, _ := json.Marshal(map[string]any{"state": "MERGED", "headRefOid": head, "baseRefName": "main", "mergeCommit": map[string]string{"oid": head}, "isDraft": false})
				f.ghFile("merge.then", string(merged))
			}
			_, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head})
			if code != ExitOK {
				t.Fatalf("resume %d: %s", code, errOut)
			}
			if c.moveHead {
				f.waitState(id, "failed")
				if f.merges() != 0 {
					t.Fatal("unverified head merged")
				}
			} else {
				f.waitState(id, "succeeded")
				wantMerges := 1
				if externallyMerged {
					wantMerges = 0
				}
				if f.merges() != wantMerges {
					t.Fatalf("merges=%d, want %d", f.merges(), wantMerges)
				}
			}
			f.waitRunnerExit(id)
			if externallyMerged {
				ref := git(t, f.repo, "ls-remote", "--heads", f.origin, f.branch)
				if c.moveHead && !strings.HasPrefix(ref, head+"\t") {
					t.Fatalf("unverified integration branch was not retained: %q", ref)
				}
				if !c.moveHead && ref != "" {
					t.Fatalf("verified integration branch was not retired: %q", ref)
				}
			}
		})
	}
}

// ci-wait-once-before-main（S1）: reflect が受けた統合ブランチに、入れる操作（land）の後で宛先の最新を取り込んで push したとき、
// land-ci は通らない（ステップが無い）。昇格前の検査を通った後、前に Linux の CI を確かめた先頭から衝突の無い取り込みだけで動いた先頭なので、
// Linux の CI を起動も待ちもせず（gh workflow run を呼ばない）、レビュー待ちへ戻る。宛先へは入れない（新しい先頭の承認を待つ）。
func TestReflectLandPushOfAMergeOnlyHeadDoesNotRunLinuxCIAgain(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.branch = "integration/c-1"
	git(t, f.repo, "checkout", "-q", "-b", f.branch)
	writeFile(t, filepath.Join(f.repo, "work.txt"), "work\n", 0644)
	git(t, f.repo, "add", ".")
	git(t, f.repo, "commit", "-qm", "integration")
	git(t, f.repo, "push", "-q", "origin", f.branch)
	head := f.originHead()
	git(t, f.repo, "checkout", "-q", "main")
	f.setPR("OPEN", head, "")
	f.ghFile("pr-list", fmt.Sprintf(`[{"number":7,"url":"https://github.com/o/r/pull/7","baseRefName":"main","headRefName":%q,"headRefOid":%q,"isCrossRepository":false,"isDraft":false}]`, f.branch, head))
	env, out, errb := f.env()
	code := Start(env, StartOptions{Name: "merge-to-default", PermissionMode: "auto", DelegatedRun: "R-1", Inputs: []string{"artifact_ref=" + f.branch}})
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start %d: %s\n%s", code, out, errb)
	}
	id := *d.RunID
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)

	// 宛先が動いた。取り込む前の先頭には、人が手動で起動した run がある。起動の後の一覧には、取り込みの後の先頭（@HEAD@）の run が現れる。
	writeFile(t, filepath.Join(f.repo, "base.txt"), "new base\n", 0644)
	git(t, f.repo, "add", "base.txt")
	git(t, f.repo, "commit", "-qm", "advance base")
	git(t, f.repo, "push", "-q", "origin", "main")
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.setToolEnv("FAKE_GH_LINUX_CI", abs(t, "testdata/scripts/fake-gh-linux-ci.sh")) // 起動されたら calls に残る（起動されないことを確かめる）

	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head}); code != ExitOK {
		t.Fatalf("resume %d: %s", code, errOut)
	}
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)

	merged := f.originHead()
	if merged == head || f.merges() != 0 {
		t.Fatalf("head: %s -> %s merges=%d, want a pushed merge commit and no merge into the base", head, merged, f.merges())
	}
	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"land:behind→land-sync", "land-sync:synced→land-push", "land-push:pushed→promotion-gate", "promotion-push:unchanged→ci-route", "ci-route:integration→merge-only", "merge-only:merge_only→review"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(f.ghDir, "calls"))
	if strings.Contains(string(calls), "workflow\trun") {
		t.Errorf("CI was dispatched for a head that only merged the base in:\n%s", calls)
	}
	// linux-ci を通ったのは、最初の（レビュー待ちの前の）1 回だけ。取り込みの後は通らない。
	if strings.Contains(joined, "land-ci") || strings.Count(joined, "linux-ci:") != 1 {
		t.Errorf("the path went through land-ci, or through linux-ci after the merge-only check (want exactly the first linux-ci): %s", joined)
	}
	var doc struct {
		Outcome      string `json:"outcome"`
		HeadSHA      string `json:"head_sha"`
		PreviousSHA  string `json:"previous_sha"`
		MergeCommits int    `json:"merge_commits"`
	}
	u := f.load(id).Unit(mainUnit)
	if err := json.Unmarshal(u.Outputs["merge-only"], &doc); err != nil || doc.Outcome != "merge_only" || doc.HeadSHA != merged || doc.PreviousSHA != head || doc.MergeCommits != 1 {
		t.Fatalf("merge-only output = %s (%v), want merge_only at the merged head %s after %s", u.Outputs["merge-only"], err, merged, head)
	}
	if u.Gate == nil || u.Gate.Gate != "review" {
		t.Fatalf("after the merge-only check = %+v, want the review wait", u.Gate)
	}

	// 宛先がもう 1 回動いて、2 回目の取り込み。Linux の CI を確かめた先頭は最初の head のまま、取り込みのマージが 2 件になっても、起動も待ちもしない。
	f.setPR("OPEN", merged, "")
	writeFile(t, filepath.Join(f.repo, "base2.txt"), "newer base\n", 0644)
	git(t, f.repo, "add", "base2.txt")
	git(t, f.repo, "commit", "-qm", "advance base again")
	git(t, f.repo, "push", "-q", "origin", "main")
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: merged}); code != ExitOK {
		t.Fatalf("second resume %d: %s", code, errOut)
	}
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	merged2 := f.originHead()
	if merged2 == merged {
		t.Fatalf("the second merge commit was not pushed")
	}
	u = f.load(id).Unit(mainUnit)
	if err := json.Unmarshal(u.Outputs["merge-only"], &doc); err != nil || doc.Outcome != "merge_only" || doc.HeadSHA != merged2 || doc.PreviousSHA != head || doc.MergeCommits != 2 {
		t.Fatalf("second merge-only output = %s (%v), want merge_only at %s after %s with 2 merges", u.Outputs["merge-only"], err, merged2, head)
	}
	calls, _ = os.ReadFile(filepath.Join(f.ghDir, "calls"))
	if strings.Contains(string(calls), "workflow\trun") {
		t.Errorf("CI was dispatched after the second merge-in:\n%s", calls)
	}
}
