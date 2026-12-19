package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 昇格前の検査が落ちたときの待ち（promotion-failed）と直すステップ（promotion-fix）を、reflect（claude）と reflect-codex の両方で確かめる。
// 検査は、リポジトリの宣言（.claude-harness/promotion-gate.json）が指す gate.sh。作業ツリーに ok.txt があれば通り、
// 無ければ落ちる（落ちた出力は "promotion-red-output"）。直すステップは ok.txt を足してコミットする。

type promotionRun struct {
	t     *testing.T
	f     *fixture
	codex bool
	cx    *codexTicketFixture
	flow  string
	id    string
	head  string // 統合ブランチの、検査にかける先頭（origin にもこの値で在る）
}

func newPromotionRun(t *testing.T, codex bool) *promotionRun {
	t.Helper()
	return preparePromotionRun(t, codex, nil)
}

func preparePromotionRun(t *testing.T, codex bool, setup func(string)) *promotionRun {
	t.Helper()
	return preparePromotionRunOn(t, codex, setup, nil)
}

// preparePromotionRunOn は、統合ブランチを切る前に、宛先 main へ足すもの（起動できる CI など）を pre で整える版。
func preparePromotionRunOn(t *testing.T, codex bool, setup func(string), pre func(*fixture)) *promotionRun {
	t.Helper()
	p := &promotionRun{t: t, codex: codex, flow: "merge-to-default"}
	if codex {
		p.cx = newCodexTicketFixture(t)
		p.f = p.cx.f
	} else {
		p.f = newFixture(t, "5.3.0")
	}
	f := p.f
	if pre != nil {
		pre(f)
	}
	f.branch = "integration/c-1"
	git(t, f.repo, "checkout", "-q", "-b", f.branch)
	writeFile(t, filepath.Join(f.repo, "gate.sh"), `#!/bin/bash
set -eu
git rev-parse HEAD >> "$FAKE_GH_DIR/promotion-calls"
if [ -f "$FAKE_GH_DIR/gate-fail" ]; then echo "promotion-red-output"; exit 1; fi
if [ -f ok.txt ] || [ -f "$FAKE_GH_DIR/gate-ok" ]; then exit 0; fi
echo "promotion-red-output"
exit 1
`, 0755)
	writeFile(t, filepath.Join(f.repo, ".claude-harness", "promotion-gate.json"), `{"command":["./gate.sh"]}`, 0644)
	if setup != nil {
		setup(f.repo)
	}
	git(t, f.repo, "add", ".")
	git(t, f.repo, "commit", "-qm", "integration")
	git(t, f.repo, "push", "-q", "origin", f.branch)
	p.head = f.originHead()
	git(t, f.repo, "checkout", "-q", "main")
	f.setPR("OPEN", p.head, "")
	f.ghFile("pr-list", fmt.Sprintf(`[{"number":7,"url":"https://github.com/o/r/pull/7","baseRefName":"main","headRefName":%q,"headRefOid":%q,"isCrossRepository":false,"isDraft":false}]`, f.branch, p.head))
	return p
}

// fixer は n 回目の直しの呼び出しの応答を決める。commitOK が真なら ok.txt を足してコミットする（検査が通る直し）。偽なら、通らないコミットだけを作る。
func (p *promotionRun) fixer(n int, commitOK bool) {
	p.t.Helper()
	script := fmt.Sprintf("echo changed-%d > notes.txt && git add notes.txt && git commit -q -m 'fix attempt %d'\n", n, n)
	if commitOK {
		script = "echo ok > ok.txt && git add ok.txt && git commit -q -m 'fix promotion gate'\n"
	}
	out := map[string]any{"outcome": "fixed", "summary": "直した"}
	if p.codex {
		p.cx.respond(n, out)
		writeFile(p.t, filepath.Join(p.cx.dir, fmt.Sprint(n)+".run"), script, 0o600)
		return
	}
	p.f.respond(n, claudeStructured(out, 0.2))
	writeFile(p.t, filepath.Join(p.f.fdir, "responses", fmt.Sprint(n)+".run"), script, 0o644)
}

// fixPrompt は n 回目の直しの呼び出しが受けた指示（claude は標準入力、Codex はターン）。
func (p *promotionRun) fixPrompt(n int) string {
	p.t.Helper()
	if p.codex {
		return p.cx.call(n, "turn")
	}
	b, err := os.ReadFile(filepath.Join(p.f.fdir, "calls", fmt.Sprint(n)+".stdin"))
	if err != nil {
		p.t.Fatal(err)
	}
	return string(b)
}

func (p *promotionRun) start() {
	p.t.Helper()
	env, out, errb := p.f.env()
	if p.codex {
		env.PrimaryEngine = "codex"
	}
	code := Start(env, StartOptions{Name: p.flow, PermissionMode: "auto", DelegatedRun: "R-1", Inputs: []string{"artifact_ref=" + p.f.branch}})
	d := decodeDoc(p.t, out.String())
	if code != ExitOK || d.RunID == nil {
		p.t.Fatalf("start %d: %s\n%s", code, out, errb)
	}
	p.id = *d.RunID
}

// answer は待ちへ答える。
func (p *promotionRun) answer(input string) {
	p.t.Helper()
	if _, errOut, code := p.f.resume(ResumeOptions{ID: p.id, Unit: mainUnit, Input: input, HasInput: true, PermissionMode: "auto", DelegatedRun: "R-resume"}); code != ExitOK {
		p.t.Fatalf("resume %s exit %d: %s", input, code, errOut)
	}
}

// failedWait は検査が落ちた待ちで止まるまで待ち、待ちの詳細を返す。
func (p *promotionRun) failedWait() string {
	p.t.Helper()
	return p.f.waitGate(p.id, "promotion-failed")
}

func (p *promotionRun) gateCalls() []string {
	p.t.Helper()
	b, _ := os.ReadFile(filepath.Join(p.f.ghDir, "promotion-calls"))
	return strings.Fields(string(b))
}

func (p *promotionRun) started(step string) int {
	p.t.Helper()
	n := 0
	for _, s := range p.f.lightEvents(p.id).started {
		if s == step {
			n++
		}
	}
	return n
}

func (p *promotionRun) reason() string {
	p.t.Helper()
	return p.f.load(p.id).Reason
}

func promotionFlows() []struct {
	name  string
	codex bool
} {
	return []struct {
		name  string
		codex bool
	}{{"merge-to-default", false}, {"merge-to-default-codex", true}}
}

// 昇格前の検査が落ちると、実行は失敗で終わらず待ちで止まり、落ちた出力が待ちの詳細に載る。直す（fix）と答えると、直すステップが
// 作業ツリーを直してコミットし、検査をやり直す。通った先頭だけが push されてレビュー待ちに出て、land が読む検査済みの先頭
// （promotion-gate の verified_ref）と昇格前の検査の記録は、直したコミットを含む先頭になる。
func TestReflectPromotionFailureWaitsAndFixPushesOnlyThePassingHead(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			f := p.f
			p.fixer(1, true)
			p.start()
			detail := p.failedWait()
			if !strings.Contains(detail, "promotion-red-output") {
				t.Fatalf("the wait detail lacks the failing output: %q", detail)
			}
			// 落ちた先頭は push しない（最初の検査は push の後に回るので、origin の先頭は検査にかけた先頭のまま）。
			if got := f.originHead(); got != p.head {
				t.Fatalf("origin head = %s, want %s", got, p.head)
			}
			if n := p.started("promotion-fix"); n != 0 {
				t.Fatalf("promotion-fix started %d times before an answer", n)
			}

			p.answer("fix")
			f.waitGate(p.id, "review")
			if got := p.fixPrompt(1); !strings.Contains(got, "promotion-red-output") {
				t.Errorf("the fix step was not given the failing output:\n%s", got)
			}
			fixed := f.originHead()
			if fixed == p.head {
				t.Fatal("the fixed commit was not pushed after the gate passed")
			}
			calls := p.gateCalls()
			if len(calls) != 2 || calls[0] != p.head || calls[1] != fixed {
				t.Fatalf("gate calls = %v, want [%s %s] (the push follows the passing check of the same head)", calls, p.head, fixed)
			}
			git(t, f.origin, "cat-file", "-e", fixed+":ok.txt")
			path := strings.Join(f.lightEvents(p.id).all, " ")
			for _, want := range []string{"promotion-gate:fail→promotion-failed", "promotion-failed:fix→promotion-fix", "promotion-fix:fixed→promotion-gate", "promotion-gate:pass→promotion-push", "promotion-push:pushed→ci-route"} {
				if !strings.Contains(path, want) {
					t.Errorf("transitions lack %q: %s", want, path)
				}
			}
			if d := f.status(p.id); d.PromotionGate == nil || d.PromotionGate.Result != "pass" || d.PromotionGate.CommitSHA != fixed {
				t.Fatalf("promotion_gate record = %+v, want a pass at the fixed head %s", d.PromotionGate, fixed)
			}
			var out struct {
				VerifiedRef string `json:"verified_ref"`
			}
			if err := json.Unmarshal(f.load(p.id).Unit(mainUnit).Outputs["promotion-gate"], &out); err != nil || out.VerifiedRef != fixed {
				t.Fatalf("verified_ref = %q (%v), want %s", out.VerifiedRef, err, fixed)
			}

			// land は、承認した先頭と検査済みの先頭（直したコミット）が合うので入れる。
			f.setPR("OPEN", fixed, "")
			f.ghFile("merge.then", fmt.Sprintf(`{"state":"MERGED","headRefOid":%q,"baseRefName":"main","mergeCommit":{"oid":%q},"isDraft":false}`, fixed, fixed))
			if _, errOut, code := f.resume(ResumeOptions{ID: p.id, Unit: mainUnit, Input: "land", HasInput: true, ApprovedRef: fixed, PermissionMode: "auto", DelegatedRun: "R-land"}); code != ExitOK {
				t.Fatalf("land resume %d: %s", code, errOut)
			}
			f.waitState(p.id, "succeeded")
			f.waitRunnerExit(p.id)
			if f.merges() != 1 {
				t.Fatalf("merges = %d, want 1", f.merges())
			}
		})
	}
}

// 直した先頭が検査に通らないときは push しない。もう一度、待ちへ戻る。
func TestReflectPromotionFixThatStillFailsIsNeverPushed(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.fixer(1, false)
			p.start()
			p.failedWait()
			p.answer("fix")
			// 直すステップが 1 回動いたあと、検査が落ちて 2 回目の待ちになる。
			p.f.waitState(p.id, "waiting")
			p.f.waitRunnerExit(p.id)
			if p.started("promotion-fix") != 1 {
				t.Fatalf("promotion-fix started %d times, want 1", p.started("promotion-fix"))
			}
			p.failedWait()
			if got := p.f.originHead(); got != p.head {
				t.Fatalf("a head that failed the gate was pushed: origin = %s, want %s", got, p.head)
			}
			if n := len(p.gateCalls()); n != 2 {
				t.Fatalf("gate ran %d times, want 2", n)
			}
			if strings.Contains(strings.Join(p.f.lightEvents(p.id).all, " "), "promotion-push") {
				t.Fatalf("promotion-push ran for a head that failed the gate")
			}
		})
	}
}

// rerun は検査だけをやり直す（直すステップを起動しない・コミットを変えない）。やめる（abort）は、これまでと同じ promotion_gate_red で失敗で終える。
func TestReflectPromotionRerunRerunsOnlyTheGateAndAbortFails(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name+"/rerun", func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.start()
			p.failedWait()
			writeFile(t, filepath.Join(p.f.ghDir, "gate-ok"), "", 0644) // 不安定な試験が、2 回目は通る
			p.answer("rerun")
			p.f.waitGate(p.id, "review")
			if n := p.started("promotion-fix"); n != 0 {
				t.Fatalf("promotion-fix started %d times for a rerun", n)
			}
			if calls := p.gateCalls(); len(calls) != 2 || calls[0] != p.head || calls[1] != p.head {
				t.Fatalf("gate calls = %v, want two runs of %s", calls, p.head)
			}
			if got := p.f.originHead(); got != p.head {
				t.Fatalf("origin head = %s, want the unchanged %s", got, p.head)
			}
		})
		t.Run(fl.name+"/abort", func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.start()
			p.failedWait()
			p.answer("abort")
			if d := waitEnd(p.f, p.id); d.State != "failed" {
				t.Fatalf("state = %s, want failed", d.State)
			}
			if r := p.reason(); r != "promotion_gate_red" {
				t.Fatalf("reason = %q, want promotion_gate_red", r)
			}
			if p.f.merges() != 0 {
				t.Fatal("merged after abort")
			}
		})
	}
}

// fix・rerun の回数は、それぞれ上限 2 で数える（1 回の実行の累計）。尽きたら失敗で終える。
func TestReflectPromotionFixAndRerunLimits(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name+"/fix", func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.fixer(1, false)
			p.fixer(2, false)
			p.start()
			for i := 1; i <= 2; i++ {
				p.failedWait()
				p.answer("fix")
				p.f.waitState(p.id, "waiting")
				p.f.waitRunnerExit(p.id)
			}
			p.failedWait()
			p.answer("fix") // 3 回目: 上限が尽きている
			if d := waitEnd(p.f, p.id); d.State != "failed" {
				t.Fatalf("state = %s, want failed", d.State)
			}
			if r := p.reason(); r != "promotion_gate_red" {
				t.Fatalf("reason = %q, want promotion_gate_red", r)
			}
			if n := p.started("promotion-fix"); n != 2 {
				t.Fatalf("promotion-fix started %d times, want 2", n)
			}
		})
		t.Run(fl.name+"/rerun", func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.start()
			for i := 1; i <= 2; i++ {
				p.failedWait()
				p.answer("rerun")
				p.f.waitState(p.id, "waiting")
				p.f.waitRunnerExit(p.id)
			}
			p.failedWait()
			p.answer("rerun")
			if d := waitEnd(p.f, p.id); d.State != "failed" {
				t.Fatalf("state = %s, want failed", d.State)
			}
			if r := p.reason(); r != "promotion_gate_rerun_exhausted" {
				t.Fatalf("reason = %q, want promotion_gate_rerun_exhausted", r)
			}
			if n := len(p.gateCalls()); n != 3 {
				t.Fatalf("gate ran %d times, want 3 (the first and two reruns)", n)
			}
		})
	}
}

// land の後の道（land → behind → land-sync → land-push → promotion-gate）で検査が落ちても、同じ待ちへ入る。直した後は、検査が通った先頭だけを
// push してレビュー待ちへ戻る。fix の上限は、レビュー待ちの前の検査と land の後の検査を合わせて数える（2 回で尽き、3 回目は失敗で終わる）。
func TestReflectPromotionFailureAfterLandSharesTheFixLimit(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			f := p.f
			p.fixer(1, true)
			// 2 回目の直しは、検査を通さない（gate-fail は残る）。
			p.fixer(2, false)
			p.start()
			p.failedWait()
			p.answer("fix")
			f.waitGate(p.id, "review")
			fixed := f.originHead()

			// 宛先が動いた。land は behind を返し、取り込みの push の後の検査が落ちる。
			writeFile(t, filepath.Join(f.repo, "base.txt"), "new base\n", 0644)
			git(t, f.repo, "add", "base.txt")
			git(t, f.repo, "commit", "-qm", "advance base")
			git(t, f.repo, "push", "-q", "origin", "main")
			f.setPR("OPEN", fixed, "")
			f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
			writeFile(t, filepath.Join(f.ghDir, "gate-fail"), "", 0644)
			if _, errOut, code := f.resume(ResumeOptions{ID: p.id, Unit: mainUnit, Input: "land", HasInput: true, ApprovedRef: fixed, PermissionMode: "auto", DelegatedRun: "R-land"}); code != ExitOK {
				t.Fatalf("land resume %d: %s", code, errOut)
			}
			if detail := p.failedWait(); !strings.Contains(detail, "promotion-red-output") {
				t.Fatalf("the wait detail lacks the failing output: %q", detail)
			}
			merged := f.originHead()
			if merged == fixed {
				t.Fatal("the sync commit was not pushed before the gate")
			}
			path := strings.Join(f.lightEvents(p.id).all, " ")
			for _, want := range []string{"land:behind→land-sync", "land-push:pushed→promotion-gate", "promotion-gate:fail→promotion-failed"} {
				if !strings.Contains(path, want) {
					t.Errorf("transitions lack %q: %s", want, path)
				}
			}

			p.answer("fix") // 累計 2 回目（直しても検査は通らない）
			p.f.waitState(p.id, "waiting")
			p.f.waitRunnerExit(p.id)
			p.failedWait()
			if n := p.started("promotion-fix"); n != 2 {
				t.Fatalf("promotion-fix started %d times, want 2", n)
			}
			if f.originHead() != merged {
				t.Fatalf("a head that failed the gate was pushed")
			}
			p.answer("fix") // 3 回目: 累計の上限が尽きている
			if d := waitEnd(f, p.id); d.State != "failed" {
				t.Fatalf("state = %s, want failed", d.State)
			}
			if r := p.reason(); r != "promotion_gate_red" {
				t.Fatalf("reason = %q, want promotion_gate_red", r)
			}
			if n := p.started("promotion-fix"); n != 2 {
				t.Fatalf("promotion-fix started %d times, want 2", n)
			}
		})
	}
}

// 直すステップが未コミットの変更を残したときも、検査は失敗で返り、待ちへ戻る（ステップの誤りで実行を失敗にしない）。
func TestReflectPromotionFixLeavingADirtyWorktreeReturnsToTheWait(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.fixer(1, false)
			// コミットの後に、追跡していないファイルを残す。
			script := "echo x > leftover.txt\n"
			if fl.codex {
				writeFile(t, filepath.Join(p.cx.dir, "1.run"), "echo y > a.txt && git add a.txt && git commit -q -m c; "+script, 0o600)
			} else {
				writeFile(t, filepath.Join(p.f.fdir, "responses", "1.run"), "echo y > a.txt && git add a.txt && git commit -q -m c; "+script, 0o644)
			}
			p.start()
			p.failedWait()
			p.answer("fix")
			p.f.waitState(p.id, "waiting")
			p.f.waitRunnerExit(p.id)
			if detail := p.failedWait(); !strings.Contains(detail, "leftover.txt") {
				t.Fatalf("the wait detail lacks the leftover file: %q", detail)
			}
			if got := p.f.originHead(); got != p.head {
				t.Fatalf("origin head moved to %s", got)
			}
		})
	}
}
