package flow

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const ticketDesign = "既定ブランチに直接変更を加えない。"
const priorFinding = "候補のレビュー指摘"
const verifiedFinding = "懐疑確認を通った指摘"
const peerFinding = "別系統の指摘"

type codexTicketFixture struct {
	f   *fixture
	dir string
}

func newCodexTicketFixture(t *testing.T) *codexTicketFixture {
	t.Helper()
	f := newFixture(t, "5.4.0")
	dir := filepath.Join(f.root, "codex-ticket")
	f.setToolEnv("FAKE_CODEX_TICKET_DIR", dir)
	f.installCodex(`#!/bin/sh
set -eu
` + fakeCodexHandshake + `
dir="$FAKE_CODEX_TICKET_DIR"
n=$(( $(cat "$dir/count" 2>/dev/null || echo 0) + 1 ))
echo "$n" > "$dir/count"
printf '%s\n' "$*" > "$dir/$n.args"
read -r thread
printf '%s\n' "$thread" > "$dir/$n.thread"
case "$thread" in
  *'"method":"thread/resume"'*) sid=$(printf '%s' "$thread" | jq -er '.params.threadId') ;;
  *'"method":"thread/start"'*) sid="thread-$n" ;;
  *) exit 9 ;;
esac
printf '{"id":%s,"result":{"thread":{"id":"%s"},"model":"gpt-6.2-sol"}}\n' $((2+fence)) "$sid"
read -r turn
printf '%s\n' "$turn" > "$dir/$n.turn"
printf '{"id":%s,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}\n' $((3+fence))
if [ -f "$dir/$n.run" ]; then sh "$dir/$n.run" >&2; fi
tokens=$(( n * 1000 ))
printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"%s","turnId":"test-turn","tokenUsage":{"total":{"inputTokens":%s,"cachedInputTokens":0,"outputTokens":100,"reasoningOutputTokens":0,"totalTokens":%s}}}}\n' "$sid" "$tokens" "$(( tokens+100 ))"
sed "s/@SID@/$sid/g" "$dir/$n.json"
printf '{"method":"turn/completed","params":{"threadId":"%s","turn":{"id":"test-turn","status":"completed"}}}\n' "$sid"
read -r finish
`)
	return &codexTicketFixture{f: f, dir: dir}
}

func (c *codexTicketFixture) respond(n int, output map[string]any) {
	c.f.t.Helper()
	data, err := json.Marshal(output)
	if err != nil {
		c.f.t.Fatal(err)
	}
	frame, err := json.Marshal(map[string]any{"method": "item/completed", "params": map[string]any{
		"threadId": "@SID@", "turnId": "test-turn", "item": map[string]any{"type": "agentMessage", "phase": "final_answer", "text": string(data)},
	}})
	if err != nil {
		c.f.t.Fatal(err)
	}
	writeFile(c.f.t, filepath.Join(c.dir, fmt.Sprintf("%d.json", n)), string(frame)+"\n", 0600)
}

func (c *codexTicketFixture) call(n int, kind string) string {
	c.f.t.Helper()
	data, err := os.ReadFile(filepath.Join(c.dir, fmt.Sprintf("%d.%s", n, kind)))
	if err != nil {
		c.f.t.Fatal(err)
	}
	return string(data)
}

func (c *codexTicketFixture) start(name string, extra ...string) string {
	c.f.t.Helper()
	env, out, errb := c.f.env()
	env.PrimaryEngine = "codex"
	taskFile := filepath.Join(c.f.root, "task.md")
	writeFile(c.f.t, taskFile, "標準の要件\n"+ticketDesign, 0600)
	inputs := append([]string{"issue=42", "task_file=" + taskFile, "task_id=T-12"}, extra...)
	code := Start(env, StartOptions{Name: name, Inputs: inputs, PermissionMode: "auto", DelegatedRun: "R-start"})
	d := decodeDoc(c.f.t, out.String())
	if code != ExitOK || d.RunID == nil {
		c.f.t.Fatalf("start %d: %s (%s)", code, errb.String(), d.Summary)
	}
	return *d.RunID
}

func (c *codexTicketFixture) analyze(target string) {
	c.f.t.Helper()
	c.f.branch = "feature/task-12-add-widget"
	c.respond(1, map[string]any{"outcome": "ok", "e2e_target": target, "e2e_reason": "要件の操作", "branch": c.f.branch, "critical_design": ticketDesign})
	c.respond(2, implementPass)
}

func ticketReview(outcome, claim string) map[string]any {
	r := reviewResult(outcome)
	if outcome == "findings" {
		r["findings"] = []map[string]any{{"file": "README.md", "line": 1, "severity": "medium", "claim": claim, "evidence": "widget", "source": "codex"}}
		r["residual_findings"] = []map[string]string{{"location": "README.md:1", "severity": "medium", "claim": claim, "reason": "未修正"}}
	}
	return r
}

func ticketVerifiedReview(outcome, claim string) map[string]any {
	r := ticketReview(outcome, claim)
	r["deviation_report"] = ""
	r["resolutions"] = []map[string]string{}
	if outcome == "deviation" {
		r["self_review"] = "incomplete"
		r["deviation_report"] = claim
	}
	return r
}

// The fixture resolves an actual carried item by its stable identity, not
// by claiming that a blank latest review implicitly fixed every prior item.
func ticketResolved(t *testing.T, claim string) map[string]string {
	t.Helper()
	raw, err := json.Marshal([3]string{"finding", "README.md:1", claim})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"id": fmt.Sprintf("%x", sha256.Sum256(raw)), "status": "fixed", "evidence": "README.md:1 の差分と回帰試験 TestWidget の成功結果を照合した"}
}

func ticketFixPass() map[string]any {
	return map[string]any{"outcome": "pass", "summary": "指摘を修正済み", "deviation_report": ""}
}

func ticketCommitPass() map[string]any {
	return map[string]any{"outcome": "committed", "commit_sha": "abc", "summary": "コミット済み"}
}

func ticketE2EPass() map[string]any {
	return map[string]any{"outcome": "pass", "failure_summary": "", "scenarios": []string{"操作の検証"}, "traceability": "要件 ↔ 操作の検証", "execution_result": "操作の検証: 実行結果成功"}
}

func (c *codexTicketFixture) waitReview(id string) contractDoc {
	c.f.t.Helper()
	d := c.f.waitState(id, "waiting")
	c.f.waitRunnerExit(id)
	if d.RequestedAction == nil || d.RequestedAction.Kind != "review" || d.Facts["self_review"] != "complete" {
		c.f.t.Fatalf("review wait not reached: %+v (%+v)", d.RequestedAction, d.Facts)
	}
	return d
}

func assertBefore(t *testing.T, steps []string, a, b string) {
	t.Helper()
	i, j := slices.Index(steps, a), slices.Index(steps, b)
	if i < 0 || j <= i {
		t.Errorf("%s must precede %s: %v", a, b, steps)
	}
}

func TestCodexTicketStandardRunsAnalysisVerifiedReviewFixE2EAndQuality(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.analyze("yes")
	c.respond(3, ticketReview("findings", priorFinding))
	c.respond(4, ticketVerifiedReview("findings", verifiedFinding))
	c.respond(5, ticketFixPass())
	c.respond(6, ticketReview("clean", ""))
	verified := ticketVerifiedReview("clean", "")
	verified["residual_findings"] = []map[string]string{{"location": "README.md:1", "severity": "low", "claim": "懐疑確認後の残指摘", "reason": "範囲外"}}
	verified["unverified"] = []string{"懐疑確認後の未検証"}
	verified["resolutions"] = []map[string]string{ticketResolved(t, verifiedFinding)}
	c.respond(7, verified)
	c.respond(8, ticketCommitPass())
	c.respond(9, ticketE2EPass())
	// E2E テスト追加のコミットを実物の一時リポジトリで作る。機械ゲートが実際にこのコミットを検査する。
	writeFile(t, filepath.Join(c.dir, "9.run"), "echo scenario > e2e-test.txt\ngit add e2e-test.txt\ngit commit -m 'test: E2E'\n", 0600)

	id := c.start("ticket-codex")
	d := c.waitReview(id)
	if d.Flow == nil || *d.Flow != "ticket-codex" {
		t.Fatalf("wrong flow: %v", d.Flow)
	}
	for _, step := range *d.Steps {
		if step.Kind == "llm" && (step.Engine != "codex" || step.CostUSD == nil || !step.CostEstimated) {
			t.Errorf("AI step lost provider/cost telemetry: %+v", step)
		}
	}
	if _, err := os.Stat(filepath.Join(c.f.fdir, "count")); !os.IsNotExist(err) {
		t.Fatalf("Claude was invoked: %v", err)
	}
	l := c.f.lightEvents(id)
	steps := l.started
	for _, pair := range [][2]string{{"analyze", "implement"}, {"implement", "self-review"}, {"self-review", "verify-review"}, {"verify-review", "self-review-fix"}, {"commit", "e2e"}, {"e2e", "quality"}, {"quality", "publish"}, {"publish", "ci"}} {
		assertBefore(t, steps, pair[0], pair[1])
	}
	if n := strings.Count(strings.Join(steps, " "), "verify-review"); n != 2 {
		t.Errorf("review was not repeated after fix: %v", steps)
	}
	if !strings.Contains(c.call(2, "turn"), ticketDesign) || !strings.Contains(c.call(4, "turn"), priorFinding) ||
		!strings.Contains(c.call(5, "turn"), verifiedFinding) || strings.Contains(c.call(5, "turn"), priorFinding) {
		t.Error("critical design / verified review findings did not reach the intended steps")
	}
	if strings.Contains(c.call(3, "thread"), "thread/resume") || strings.Contains(c.call(4, "thread"), "thread/resume") ||
		!strings.Contains(c.call(5, "thread"), `"threadId":"thread-2"`) {
		t.Error("independent verifier or implementation session continuity was lost")
	}
	body, err := os.ReadFile(filepath.Join(c.f.ghDir, "body.1.md"))
	if err != nil || !strings.Contains(string(body), "懐疑確認後の残指摘") || !strings.Contains(string(body), "懐疑確認後の未検証") {
		t.Fatalf("PR body lost final review evidence: %s, %v", body, err)
	}
	if got := git(t, c.f.root, "--git-dir", c.f.origin, "show", c.f.branch+":e2e-test.txt"); got != "scenario" {
		t.Errorf("PR branch omitted committed E2E: %q", got)
	}
	// 実際の反映機械処理は承認と異なる head では戻り、正しい head のみを入れる。
	head := c.f.originHead()
	c.f.setPR("OPEN", head, "")
	c.f.ghFile("merge.then", `{"state":"MERGED","headRefOid":"`+head+`","baseRefName":"main","mergeCommit":{"oid":"squashed0000000000000000000000000000000000"},"isDraft":false}`)
	if _, errOut, code := c.f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "land", HasInput: true, ApprovedRef: strings.Repeat("0", 40)}); code != ExitOK {
		t.Fatalf("resume exit %d: %s", code, errOut)
	}
	c.waitReview(id)
	if n := c.f.merges(); n != 0 {
		t.Fatalf("merged a different head %d times", n)
	}
	if _, errOut, code := c.f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "land", HasInput: true, ApprovedRef: head}); code != ExitOK {
		t.Fatalf("resume exit %d: %s", code, errOut)
	}
	done := c.f.waitState(id, "succeeded")
	c.f.waitRunnerExit(id)
	if c.f.merges() != 1 || done.Flow == nil || *done.Flow != "ticket-codex" {
		t.Fatalf("approved landing or resolved definition lost: %d %+v", c.f.merges(), done.Flow)
	}
}

func TestCodexTicketOptionalClaudeReviewCombinesFindingsAndKeepsStandardSteps(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.analyze("no")
	c.respond(3, ticketReview("findings", priorFinding))
	c.respond(4, ticketVerifiedReview("findings", verifiedFinding))
	r := ticketVerifiedReview("findings", peerFinding)
	r["findings"] = append(r["findings"].([]map[string]any), ticketReview("findings", verifiedFinding)["findings"].([]map[string]any)...)
	c.f.respond(1, claudeStructured(r, 0.5))
	c.respond(5, ticketFixPass())
	c.respond(6, ticketReview("clean", ""))
	next := ticketVerifiedReview("clean", "")
	next["resolutions"] = []map[string]string{ticketResolved(t, verifiedFinding), ticketResolved(t, peerFinding)}
	c.respond(7, next)
	c.f.respond(2, claudeStructured(ticketVerifiedReview("clean", ""), 0.5))
	c.respond(8, ticketCommitPass())
	id := c.start("ticket-codex-claude-review")
	d := c.waitReview(id)
	if d.Flow == nil || *d.Flow != "ticket-codex-claude-review" {
		t.Fatalf("wrong flow: %v", d.Flow)
	}
	for _, step := range *d.Steps {
		if step.Kind == "llm" && ((step.Step == "peer-review" && step.Engine != "claude") || (step.Step != "peer-review" && step.Engine != "codex")) {
			t.Errorf("unexpected engine: %+v", step)
		}
	}
	steps := c.f.lightEvents(id).started
	assertBefore(t, steps, "analyze", "implement")
	assertBefore(t, steps, "verify-review", "peer-review")
	assertBefore(t, steps, "peer-review", "self-review-fix")
	assertBefore(t, steps, "commit", "quality")
	if slices.Contains(steps, "e2e") {
		t.Errorf("E2E ran despite no target: %v", steps)
	}
	for _, want := range []string{peerFinding, verifiedFinding} {
		if !strings.Contains(c.call(5, "turn"), want) {
			t.Errorf("combined finding missing: %s", want)
		}
	}
	peerInput, err := os.ReadFile(filepath.Join(c.f.fdir, "calls", "1.stdin"))
	if err != nil || !strings.Contains(string(peerInput), verifiedFinding) || !strings.Contains(string(peerInput), ticketDesign) {
		t.Errorf("Claude review didn't receive verified context: %s (%v)", peerInput, err)
	}
	// Claude のステップ（peer-review）には gh pr merge と既定ブランチへの push の拒否を付ける。
	assertDenied(t, "peer-review", c.f.claudeArgvForStep(id, "peer-review"), true)
	// Codex のステップ（8 回の起動）には、gh pr merge と既定ブランチへの push を止めるフックを載せて信頼済みにする。
	// merge のステップまでは進まないので、どの起動も gh pr merge を許さない（--allow-merge が無い）。
	for n := 1; n <= 8; n++ {
		args := c.call(n, "args")
		for _, want := range []string{"features.hooks=true", "__codex-fence", "hooks.state=", "exit 2"} {
			if !strings.Contains(args, want) {
				t.Errorf("codex call %d lacks %q: %s", n, want, args)
			}
		}
		if strings.Contains(args, "--allow-merge") {
			t.Errorf("codex call %d may merge: %s", n, args)
		}
	}
}

func TestCodexTicketReviewFailureAndDeviationNeverPublish(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, step, outcome string
	}{
		{"candidate incomplete", "self-review", "incomplete"},
		{"verifier incomplete", "verify-review", "incomplete"},
		{"confirmed design deviation", "verify-review", "deviation"},
		{"peer incomplete", "peer-review", "incomplete"},
		{"peer design deviation", "peer-review", "deviation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.analyze("no")
			name := "ticket-codex"
			const report = "クリティカル設計の前提と実装が食い違う。案A: 設計に従って直す。推奨: 案A"
			switch tc.step {
			case "self-review":
				c.respond(3, ticketReview(tc.outcome, report))
			case "verify-review":
				c.respond(3, ticketReview("clean", ""))
				c.respond(4, ticketVerifiedReview(tc.outcome, report))
			case "peer-review":
				name = "ticket-codex-claude-review"
				c.respond(3, ticketReview("clean", ""))
				c.respond(4, ticketVerifiedReview("clean", ""))
				c.f.respond(1, claudeStructured(ticketVerifiedReview(tc.outcome, report), 0.5))
			}
			id := c.start(name)
			want := "failed"
			if tc.outcome == "deviation" {
				want = "waiting"
			}
			d := c.f.waitState(id, want)
			c.f.waitRunnerExit(id)
			if tc.outcome == "deviation" {
				if d.RequestedAction == nil || d.RequestedAction.Kind != "approve" ||
					d.RequestedAction.Decider != "human" || d.RequestedAction.ResolvableBy != "terminal" ||
					!slices.Equal(d.RequestedAction.Options, []string{"follow-decision", "abort"}) || !strings.Contains(d.RequestedAction.Text, report) {
					t.Fatalf("not an owner decision with the report: %+v", d.RequestedAction)
				}
			} else {
				reason := "self_review_incomplete"
				if tc.step == "peer-review" {
					reason = "peer_review_incomplete"
				}
				if !strings.Contains(d.Summary, reason) {
					t.Errorf("failure does not explain the incomplete review: %s", d.Summary)
				}
			}
			if _, err := os.Stat(filepath.Join(c.f.ghDir, "body.1.md")); !os.IsNotExist(err) {
				t.Errorf("incomplete/deviation review published a PR: %v", err)
			}
			if slices.Contains(c.f.lightEvents(id).started, "commit") {
				t.Error("incomplete/deviation review continued to commit")
			}
		})
	}
}

func TestCodexTicketE2EFailureReturnsToFixBeforePublishing(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.analyze("yes")
	c.respond(3, ticketReview("clean", ""))
	c.respond(4, ticketVerifiedReview("clean", ""))
	c.respond(5, ticketCommitPass())
	const failure = "操作のE2Eが失敗した: 保存後に期待値が表示されない。"
	c.respond(6, map[string]any{"outcome": "fail", "failure_summary": failure, "scenarios": []string{"保存"}, "traceability": "要件 ↔ 保存", "execution_result": "保存の検査が失敗"})
	c.respond(7, ticketFixPass())
	c.respond(8, ticketReview("clean", ""))
	c.respond(9, ticketVerifiedReview("clean", ""))
	c.respond(10, ticketCommitPass())
	c.respond(11, ticketE2EPass())
	id := c.start("ticket-codex")
	c.waitReview(id)
	steps := c.f.lightEvents(id).started
	assertBefore(t, steps, "e2e", "fix")
	assertBefore(t, steps, "fix", "quality")
	if strings.Count(strings.Join(steps, " "), "e2e ") != 2 {
		t.Errorf("E2E was not retried following fix: %v", steps)
	}
	if !strings.Contains(c.call(7, "turn"), failure) || !strings.Contains(c.call(7, "thread"), `"threadId":"thread-2"`) {
		t.Error("E2E failure / implementation context did not reach fix")
	}
}

func TestCodexTicketStandardReviewKeepsOneFixLimitAndResiduals(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.analyze("no")
	for i := 0; i < 2; i++ {
		c.respond(3+i*3, ticketReview("findings", priorFinding))
		c.respond(4+i*3, ticketVerifiedReview("findings", verifiedFinding))
		if i < 1 {
			c.respond(5+i*3, ticketFixPass())
		}
	}
	c.respond(8, ticketCommitPass())
	id := c.start("ticket-codex")
	c.waitReview(id)
	steps := c.f.lightEvents(id).started
	fixes := 0
	for _, s := range steps {
		if s == "self-review-fix" {
			fixes++
		}
	}
	if fixes != 1 {
		t.Errorf("fix limit changed: %d, steps %v", fixes, steps)
	}
	body, err := os.ReadFile(filepath.Join(c.f.ghDir, "body.1.md"))
	if err != nil || !strings.Contains(string(body), verifiedFinding) || strings.Contains(string(body), priorFinding) {
		t.Fatalf("final verified residuals not published: %s (%v)", body, err)
	}
}

func TestCodexTicketMechanicalQualityFailureReturnsToFixDespiteCompletedReview(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.analyze("no")
	c.respond(3, ticketReview("clean", ""))
	c.respond(4, ticketVerifiedReview("clean", ""))
	c.respond(5, ticketCommitPass())
	c.respond(6, ticketFixPass())
	c.respond(7, ticketReview("clean", ""))
	c.respond(8, ticketVerifiedReview("clean", ""))
	c.respond(9, ticketCommitPass())
	counter := filepath.Join(c.f.root, "standard-quality-count")
	writeFile(t, filepath.Join(c.f.plugin, "scripts", "quality-check-runner.sh"), `#!/bin/sh
if [ ! -e "`+counter+`" ]; then
  : > "`+counter+`"
  printf '%s\n' '{"result":"fail","auto_fix":{},"gates":{"test":{"status":"fail"}}}'
  exit 1
fi
printf '%s\n' '{"result":"pass","auto_fix":{},"gates":{"test":{"status":"pass"}}}'
`, 0o755)
	id := c.start("ticket-codex")
	c.f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
	c.f.waitRunnerExit(id)
	c.waitReview(id)
	l := c.f.lightEvents(id)
	if !slices.Contains(l.all, "quality:fail→quality-failed") || !slices.Contains(l.all, "quality-failed:fix→fix") || !slices.Contains(l.all, "quality:pass→publish") {
		t.Errorf("mechanical quality failure was bypassed: %v", l.all)
	}
	assertBefore(t, l.started, "quality", "fix")
	assertBefore(t, l.started, "fix", "publish")
}

func TestCodexTicketVerifierRejectsDeviationWithoutReport(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.analyze("no")
	c.respond(3, ticketReview("clean", ""))
	c.respond(4, ticketVerifiedReview("deviation", ""))
	id := c.start("ticket-codex")
	d := c.f.waitState(id, "failed")
	c.f.waitRunnerExit(id)
	if !strings.Contains(d.Summary, "invalid_output") || slices.Contains(c.f.lightEvents(id).started, "publish") {
		t.Fatalf("invalid verifier output did not stop the run: %s", d.Summary)
	}
}

func TestCodexTicketAvailableFromCheckAndExport(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	for _, tc := range []struct{ name, id string }{
		{"ticket-codex", "ticket-codex"},
		{"ticket-codex-claude-review", "ticket-codex-claude-review"},
	} {
		env, out, errb := f.env()
		env.PrimaryEngine = "codex"
		if code := Check(env, CheckOptions{Names: []string{tc.name}, JSON: true}); code != ExitOK {
			t.Fatalf("check %s: %d %s %s", tc.name, code, out.String(), errb.String())
		}
		var doc checkDoc
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil || len(doc.Definitions) != 1 || !doc.Definitions[0].OK || doc.Definitions[0].SHA256 == "" {
			t.Fatalf("check: %s (%v)", out.String(), err)
		}
		out.Reset()
		if code := Export(env, tc.name); code != ExitOK {
			t.Fatalf("export %s: %d %s", tc.name, code, errb.String())
		}
		want := filepath.Join(FlowsDir(f.ws), tc.id+".yaml")
		if strings.TrimSpace(out.String()) != want {
			t.Fatalf("export path = %q, want %q", out.String(), want)
		}
	}
}

// 上限時に AI が residual_findings に確認済みの指摘を写し忘れても、PR から消さない。
func TestCodexTicketRetainsConfirmedFindingsWithEmptyResiduals(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ticket-codex", "ticket-codex-claude-review"} {
		t.Run(name, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.analyze("no")
			for i := range 2 { // limits.self_review is 1: one repair, then the exhausted round
				c.respond(3+i*3, ticketReview("findings", verifiedFinding))
				r := ticketVerifiedReview("findings", verifiedFinding)
				r["residual_findings"] = []map[string]string{}
				c.respond(4+i*3, r)
				if name == "ticket-codex-claude-review" {
					c.f.respond(i+1, claudeStructured(r, 0.5))
				}
				if i < 1 {
					c.respond(5+i*3, ticketFixPass())
				}
			}
			c.respond(8, ticketCommitPass())
			id := c.start(name)
			c.waitReview(id)
			body := c.f.prBody()
			if n := strings.Count(body, verifiedFinding); n != 1 {
				t.Fatalf("未修正の確認済み指摘の転記件数 = %d, want 1:\n%s", n, body)
			}
		})
	}
}

func TestCodexTicketCarriesPriorRoundResidualAndUnverified(t *testing.T) {
	t.Parallel()
	const oldResidual = "前のラウンドだけで見つかった低い指摘"
	const oldUnverified = "前のラウンドだけで報告された未検証"
	for _, name := range []string{"ticket-codex", "ticket-codex-claude-review"} {
		t.Run(name, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.analyze("no")
			for i := range 2 { // limits.self_review is 1: one repair, then the exhausted round
				c.respond(3+i*3, ticketReview("findings", verifiedFinding))
				r := ticketVerifiedReview("findings", verifiedFinding)
				recordPrior := func() {
					r["residual_findings"] = append(r["residual_findings"].([]map[string]string), map[string]string{"location": "README.md:2", "severity": "low", "claim": oldResidual, "reason": "閾値未満"})
					r["unverified"] = []string{oldUnverified}
				}
				if i == 0 && name == "ticket-codex" {
					recordPrior()
				}
				c.respond(4+i*3, r)
				if name == "ticket-codex-claude-review" {
					if i == 0 {
						recordPrior()
					}
					c.f.respond(i+1, claudeStructured(r, 0.5))
				}
				if i < 1 {
					c.respond(5+i*3, ticketFixPass())
				}
			}
			c.respond(8, ticketCommitPass())
			id := c.start(name)
			c.waitReview(id)
			for _, item := range []string{oldResidual, oldUnverified} {
				if !strings.Contains(c.call(7, "turn"), item) || !strings.Contains(c.f.prBody(), item) {
					t.Errorf("前の最終レビューの項目が次の確認や PR に残っていない: %s", item)
				}
			}
		})
	}
}

func TestCodexTicketRequiredE2EEmptyPassNeverPublishes(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ticket-codex", "ticket-codex-claude-review"} {
		t.Run(name, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.analyze("yes")
			c.respond(3, ticketReview("clean", ""))
			c.respond(4, ticketVerifiedReview("clean", ""))
			if name == "ticket-codex-claude-review" {
				c.f.respond(1, claudeStructured(ticketVerifiedReview("clean", ""), 0.5))
			}
			c.respond(5, ticketCommitPass())
			c.respond(6, map[string]any{"outcome": "pass", "failure_summary": "", "scenarios": []string{}, "traceability": "", "execution_result": ""})
			id := c.start(name)
			d := waitEnd(c.f, id)
			if d.State != "failed" || !strings.Contains(d.Summary, "invalid_output") || slices.Contains(c.f.lightEvents(id).started, "publish") {
				t.Fatalf("空の E2E pass で PR 作成へ進んだ: %s %s", d.State, d.Summary)
			}
		})
	}
}

// A blank clean result is not the same as checking the previous issue was
// fixed. Both standard variants must use the existing bounded repair route.
func TestCodexTicketPriorConfirmedFindingCannotBeClearedByOmission(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ticket-codex", "ticket-codex-claude-review"} {
		t.Run(name, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.analyze("no")
			// limits.self_review is 1: one repair, then a second review whose
			// clean result omits the confirmed issue.
			for i := range 2 {
				c.respond(3+i*3, ticketReview("clean", ""))
				r := ticketVerifiedReview("clean", "")
				if i == 0 {
					r = ticketVerifiedReview("findings", verifiedFinding)
				}
				c.respond(4+i*3, r)
				if name == "ticket-codex-claude-review" {
					// The peer omits even the current verifier's finding.
					c.f.respond(i+1, claudeStructured(ticketVerifiedReview("clean", ""), 0.5))
				}
				if i < 1 {
					c.respond(5+i*3, ticketFixPass())
				}
			}
			c.respond(8, ticketCommitPass())
			id := c.start(name)
			c.waitReview(id)
			l := c.f.lightEvents(id)
			fixes := 0
			for _, s := range l.started {
				if s == "self-review-fix" {
					fixes++
				}
			}
			// The omitted issue keeps the last review at findings, so it reaches
			// commit only because the repair bound is spent, not as clean.
			last := "verify-review"
			if name == "ticket-codex-claude-review" {
				last = "peer-review"
			}
			if fixes != 1 || l.transitions[last] != "findings→commit" || !strings.Contains(c.f.prBody(), verifiedFinding) {
				t.Fatalf("old confirmed issue was cleared or repair bound changed: %v", l.all)
			}
		})
	}
}

// Human resolution of a design deviation changes the next action, not the
// verification evidence already collected by a prior review or by the
// review that stopped at the deviation gate.
func TestCodexTicketCarriesReviewEvidenceAcrossHumanDeviation(t *testing.T) {
	t.Parallel()
	const priorResidual = "逸脱前の残指摘"
	const priorUnverified = "逸脱前の未検証"
	const deviationResidual = "逸脱を報告したレビューの残指摘"
	const deviationUnverified = "逸脱を報告したレビューの未検証"
	const candidateUnverified = "逸脱直前の候補レビューの未検証"
	const report = "設計が食い違うため人の判断が必要。案Aを推奨。"
	for _, name := range []string{"ticket-codex", "ticket-codex-claude-review"} {
		t.Run(name, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.analyze("no")
			c.respond(3, ticketReview("clean", ""))
			prior := ticketVerifiedReview("findings", verifiedFinding)
			prior["residual_findings"] = append(prior["residual_findings"].([]map[string]string),
				map[string]string{"location": "README.md:2", "severity": "low", "claim": priorResidual, "reason": "範囲外"})
			prior["unverified"] = []string{priorUnverified}
			c.respond(4, prior)
			if name == "ticket-codex-claude-review" {
				c.f.respond(1, claudeStructured(prior, 0.5))
			}
			c.respond(5, ticketFixPass())
			candidate := ticketReview("clean", "")
			candidate["unverified"] = []string{candidateUnverified}
			c.respond(6, candidate)
			deviation := ticketVerifiedReview("deviation", report)
			deviation["residual_findings"] = []map[string]string{{"location": "README.md:3", "severity": "low", "claim": deviationResidual, "reason": "確認継続"}}
			deviation["unverified"] = []string{deviationUnverified}
			// A resolution reported by an incomplete review is not applied
			// just because the owner authorizes its proposed direction.
			deviation["resolutions"] = []map[string]string{ticketResolved(t, verifiedFinding)}
			if name == "ticket-codex" {
				c.respond(7, deviation)
			} else {
				c.respond(7, ticketVerifiedReview("clean", ""))
				c.f.respond(2, claudeStructured(deviation, 0.5))
			}

			c.respond(8, ticketFixPass()) // follow-decision -> fix
			c.respond(9, ticketReview("clean", ""))
			c.respond(10, ticketVerifiedReview("clean", ""))
			// The carried evidence keeps the review at findings; the single
			// repair allowed by limits.self_review was spent before the
			// deviation, so the flow proceeds to commit.
			c.respond(11, ticketCommitPass())
			if name == "ticket-codex-claude-review" {
				c.f.respond(3, claudeStructured(ticketVerifiedReview("clean", ""), 0.5))
			}

			id := c.start(name)
			waiting := c.f.waitState(id, "waiting")
			c.f.waitRunnerExit(id)
			assertDecisionAction(t, waiting.RequestedAction, report, []string{"follow-decision", "abort"})
			env, _, errb := c.f.env()
			env.PrimaryEngine = "codex"
			code, err := Approve(env, ApproveOptions{ID: id, Unit: "main", Input: "follow-decision", HasInput: true,
				Note: "案Aに従う", HasNote: true, Confirm: confirmAs("owner")})
			if err != nil || code != ExitOK {
				t.Fatalf("resume decision: %d %v %s", code, err, errb)
			}
			c.waitReview(id)
			for _, item := range []string{verifiedFinding, priorResidual, priorUnverified, deviationResidual, deviationUnverified, candidateUnverified} {
				if !strings.Contains(c.call(10, "turn"), item) || !strings.Contains(c.f.prBody(), item) {
					t.Errorf("設計逸脱の保留をまたいだ確認事項が消えた: %s", item)
				}
			}
			gate := c.f.load(id).Unit(mainUnit).Gates[0]
			if gate.Resolution == nil || gate.Resolution.Actor != "approve" || gate.Resolution.Channel != "tty" ||
				gate.Resolution.User != "owner" || gate.Resolution.Outcome != "follow-decision" {
				t.Fatalf("owner decision semantics changed: %+v", gate.Resolution)
			}
		})
	}
}
