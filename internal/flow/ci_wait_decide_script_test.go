package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// scripts/ci-wait-decide.sh（実装のフローの決めるステップ ci-decide）・scripts/merge-only-check.sh（衝突の無い取り込みだけかの見分け）・
// scripts/ci-head.sh を、実際の git（bare の origin と作業ツリー）で直接動かす試験。gh・claude は呼ばない。
// 仕様: docs/features/ci-wait-once-before-main.md の機能要件 1・3-1・7。

const decideScripts = "assets/files/workflows/scripts/"

type scriptResult struct {
	doc    map[string]any
	stderr string
	code   int
}

func (s scriptResult) str(k string) string {
	v, _ := s.doc[k].(string)
	return v
}

// runWorkflowScript は scripts/<name>.sh を作業ツリー r.wt で動かし、出力を schemas/<schema> で検証する。
func runWorkflowScript(t *testing.T, r *linuxCIRepo, name, schema string, env []string, args ...string) scriptResult {
	t.Helper()
	cmd := exec.Command("bash", append([]string{abs(t, decideScripts+name+".sh")}, args...)...)
	cmd.Dir = r.wt
	cmd.Env = append(append(os.Environ(), gitIdentity...), "HOME="+r.root, "GIT_CONFIG_GLOBAL="+filepath.Join(r.root, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1", "HARNESS_RUN_DIR=", "HARNESS_HOME_DECLARATIONS_DIR=")
	cmd.Env = append(cmd.Env, env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	res := scriptResult{}
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatal(err)
		}
		res.code = ee.ExitCode()
	}
	res.stderr = errb.String()
	if res.code != 0 {
		return res
	}
	if err := json.Unmarshal(out.Bytes(), &res.doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out.String())
	}
	sc, err := workflow.LoadOutputSchema(abs(t, "assets/files/workflows/schemas/"+schema))
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if err := sc.Validate(v); err != nil {
		t.Fatalf("output does not match schemas/%s: %v\n%s", schema, err, out.String())
	}
	return res
}

// writeRunRecord は、実行の記録（events.jsonl）に、終わった linux-ci の記録を 1 行ずつ足した run ディレクトリを作る。
func writeRunRecord(t *testing.T, records ...[2]string) string {
	t.Helper()
	dir := t.TempDir()
	var lines []string
	for i, rec := range records {
		out, _ := json.Marshal(map[string]any{"outcome": rec[1], "commit_sha": rec[0], "needed": true})
		ev, _ := json.Marshal(map[string]any{"seq": i + 1, "ts": "2026-12-19T00:00:00Z", "type": "step_finished", "step_finished": map[string]any{
			"unit": "main", "step": "linux-ci", "attempt": i + 1, "outcome": rec[1], "output": json.RawMessage(out)}})
		lines = append(lines, string(ev))
	}
	writeFile(t, filepath.Join(dir, "events.jsonl"), strings.Join(lines, "\n")+"\n", 0o644)
	return dir
}

// advanceMain は、origin の main に別の変更を 1 つ積む（作業ブランチは動かさない）。
func advanceMain(t *testing.T, r *linuxCIRepo, file, content string) {
	t.Helper()
	git(t, r.wt, "checkout", "-q", "main")
	writeFile(t, filepath.Join(r.wt, file), content, 0o644)
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "main: "+file)
	git(t, r.wt, "push", "-q", "origin", "main")
	git(t, r.wt, "checkout", "-q", r.branch)
}

func headOf(t *testing.T, r *linuxCIRepo) string {
	t.Helper()
	return git(t, r.wt, "rev-parse", "HEAD")
}

// 衝突の無い取り込みだけなら merge_only。取り込み以外が 1 つでも混ざる・見分けられない・前の結果が待ち直す結果なら、merge_only にならない。
func TestMergeOnlyCheckSeparatesCleanMergesFromEverythingElse(t *testing.T) {
	t.Parallel()
	type scenario struct {
		name     string
		setup    func(t *testing.T, r *linuxCIRepo)
		outcome  string
		reason   string
		prevPass bool // 前の結果を passed の記録にする
	}
	scenarios := []scenario{
		{"clean merge of main", func(t *testing.T, r *linuxCIRepo) {
			advanceMain(t, r, "b.txt", "b\n")
			git(t, r.wt, "merge", "-q", "--no-edit", "main")
		}, "merge_only", "merge_only", true},
		{"two clean merges (main moved twice)", func(t *testing.T, r *linuxCIRepo) {
			advanceMain(t, r, "b.txt", "b\n")
			git(t, r.wt, "merge", "-q", "--no-edit", "main")
			advanceMain(t, r, "c.txt", "c\n")
			git(t, r.wt, "merge", "-q", "--no-edit", "main")
		}, "merge_only", "merge_only", true},
		{"head did not move", func(_ *testing.T, _ *linuxCIRepo) {}, "merge_only", "same_head", true},
		{"merge with a hand-made change mixed in", func(t *testing.T, r *linuxCIRepo) {
			advanceMain(t, r, "b.txt", "b\n")
			git(t, r.wt, "merge", "-q", "--no-commit", "--no-ff", "main")
			writeFile(t, filepath.Join(r.wt, "extra.txt"), "手の変更\n", 0o644)
			git(t, r.wt, "add", ".")
			git(t, r.wt, "commit", "-q", "-m", "merge main with a change")
		}, "not_merge_only", "manual_changes", true},
		{"an ordinary commit after the merge", func(t *testing.T, r *linuxCIRepo) {
			advanceMain(t, r, "b.txt", "b\n")
			git(t, r.wt, "merge", "-q", "--no-edit", "main")
			writeFile(t, filepath.Join(r.wt, "after.txt"), "x\n", 0o644)
			git(t, r.wt, "add", ".")
			git(t, r.wt, "commit", "-q", "-m", "ordinary")
		}, "not_merge_only", "not_a_merge", true},
		{"merge whose conflict was fixed by hand", func(t *testing.T, r *linuxCIRepo) {
			advanceMain(t, r, "a.txt", "main side\n")
			cmd := exec.Command("git", "merge", "--no-edit", "main")
			cmd.Dir = r.wt
			cmd.Env = append(os.Environ(), gitIdentity...)
			_ = cmd.Run() // 衝突で止まる
			writeFile(t, filepath.Join(r.wt, "a.txt"), "resolved\n", 0o644)
			git(t, r.wt, "add", ".")
			git(t, r.wt, "commit", "-q", "-m", "resolve")
		}, "not_merge_only", "merge_conflicts", true},
		{"a merge whose merged side is not in the base history", func(t *testing.T, r *linuxCIRepo) {
			git(t, r.wt, "checkout", "-q", "-b", "side", "main")
			writeFile(t, filepath.Join(r.wt, "s.txt"), "s\n", 0o644)
			git(t, r.wt, "add", ".")
			git(t, r.wt, "commit", "-q", "-m", "side")
			git(t, r.wt, "checkout", "-q", r.branch)
			git(t, r.wt, "merge", "-q", "--no-edit", "side")
		}, "not_merge_only", "parent_not_in_base", true},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			r := newLinuxCIRepo(t, nil, map[string]string{"a.txt": "a\n"})
			prev := r.head
			sc.setup(t, r)
			head := headOf(t, r)
			res := runWorkflowScript(t, r, "merge-only-check", "merge-only-check.json", nil, "--head", head, "--base", "main", "--prev", prev)
			if res.code != 0 || res.str("outcome") != sc.outcome || res.str("reason") != sc.reason {
				t.Fatalf("merge-only-check = code %d %v (stderr %s), want %s/%s", res.code, res.doc, res.stderr, sc.outcome, sc.reason)
			}
		})
	}
}

// 前の先頭と結果は、実行の記録の、最後に終わった linux-ci から読む。記録が無い・読めないときは見分けられない（unknown）。前の結果が
// failed・unverified・failed_no_log・skipped_no_ci のときは、取り込みだけでも merge_only にならない。passed・not_needed・disabled は進める。
func TestMergeOnlyCheckReadsThePreviousHeadFromTheRunRecord(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, prevOutcome, wantOutcome, wantReason string
		noEvents, garbage                          bool
	}{
		{name: "passed", prevOutcome: "passed", wantOutcome: "merge_only", wantReason: "merge_only"},
		{name: "not_needed", prevOutcome: "not_needed", wantOutcome: "merge_only", wantReason: "merge_only"},
		{name: "disabled", prevOutcome: "disabled", wantOutcome: "merge_only", wantReason: "merge_only"},
		{name: "failed", prevOutcome: "failed", wantOutcome: "not_merge_only", wantReason: "previous_result_unusable"},
		{name: "unverified", prevOutcome: "unverified", wantOutcome: "not_merge_only", wantReason: "previous_result_unusable"},
		{name: "failed_no_log", prevOutcome: "failed_no_log", wantOutcome: "not_merge_only", wantReason: "previous_result_unusable"},
		{name: "skipped_no_ci", prevOutcome: "skipped_no_ci", wantOutcome: "not_merge_only", wantReason: "previous_result_unusable"},
		{name: "no record at all", noEvents: true, wantOutcome: "unknown", wantReason: "no_record"},
		{name: "a record without a linux-ci", garbage: true, wantOutcome: "unknown", wantReason: "no_record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newLinuxCIRepo(t, nil, map[string]string{"a.txt": "a\n"})
			prev := r.head
			advanceMain(t, r, "b.txt", "b\n")
			git(t, r.wt, "merge", "-q", "--no-edit", "main")
			var env []string
			switch {
			case tc.noEvents:
				env = []string{"HARNESS_RUN_DIR=" + t.TempDir()}
			case tc.garbage:
				dir := t.TempDir()
				writeFile(t, filepath.Join(dir, "events.jsonl"), "not json\n{\"type\":\"step_finished\",\"step_finished\":{\"step\":\"ci\",\"output\":{}}}\n", 0o644)
				env = []string{"HARNESS_RUN_DIR=" + dir}
			default:
				env = []string{"HARNESS_RUN_DIR=" + writeRunRecord(t, [2]string{prev, tc.prevOutcome})}
			}
			res := runWorkflowScript(t, r, "merge-only-check", "merge-only-check.json", env, "--head", headOf(t, r), "--base", "main")
			if res.code != 0 || res.str("outcome") != tc.wantOutcome || res.str("reason") != tc.wantReason {
				t.Fatalf("merge-only-check = code %d %v (stderr %s), want %s/%s", res.code, res.doc, res.stderr, tc.wantOutcome, tc.wantReason)
			}
		})
	}
}

// 同じ実行で最後に終わった linux-ci が、前の先頭になる（古い記録の先頭からの取り込みではなく、最後の記録の先頭から見る）。
func TestMergeOnlyCheckUsesTheLastFinishedLinuxCI(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, nil, map[string]string{"a.txt": "a\n"})
	first := r.head
	writeFile(t, filepath.Join(r.wt, "fix.txt"), "fix\n", 0o644)
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "fix")
	second := headOf(t, r)
	advanceMain(t, r, "b.txt", "b\n")
	git(t, r.wt, "merge", "-q", "--no-edit", "main")
	head := headOf(t, r)
	// 最後の記録（second）からは取り込みだけ。最初の記録（first）からでは、直しのコミットが混ざる。
	dir := writeRunRecord(t, [2]string{first, "passed"}, [2]string{second, "passed"})
	res := runWorkflowScript(t, r, "merge-only-check", "merge-only-check.json", []string{"HARNESS_RUN_DIR=" + dir}, "--head", head, "--base", "main")
	if res.str("outcome") != "merge_only" || res.str("previous_sha") != second {
		t.Fatalf("merge-only-check = %v, want merge_only from %s", res.doc, second)
	}
	dir = writeRunRecord(t, [2]string{second, "passed"}, [2]string{first, "passed"})
	res = runWorkflowScript(t, r, "merge-only-check", "merge-only-check.json", []string{"HARNESS_RUN_DIR=" + dir}, "--head", head, "--base", "main")
	if res.str("outcome") != "not_merge_only" || res.str("previous_sha") != first {
		t.Fatalf("merge-only-check = %v, want not_merge_only from the last record %s", res.doc, first)
	}
}

func TestMergeOnlyCheckRejectsBadArguments(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, nil, map[string]string{"a.txt": "a\n"})
	for _, args := range [][]string{{}, {"--head", "zz", "--base", "main"}, {"--head", r.head, "--base", "-x"}, {"--head", r.head, "--base", "main", "--prev", "nothex"}, {"--bogus"}} {
		if res := runWorkflowScript(t, r, "merge-only-check", "merge-only-check.json", nil, args...); res.code != 2 {
			t.Errorf("args %v: exit %d, want 2", args, res.code)
		}
	}
}

// decideRepo は、宛先 main に宣言（空のものは置かない）を持つリポジトリと、そこから分かれた作業ブランチ feat を用意する。
func decideRepo(t *testing.T, prCheck, ciJSON string) *linuxCIRepo {
	t.Helper()
	main := map[string]string{}
	if prCheck != "" {
		main[".claude-harness/pr-check.json"] = prCheck
	}
	if ciJSON != "" {
		main[".claude-harness/ci.json"] = ciJSON
	}
	return newLinuxCIRepo(t, main, map[string]string{"a.txt": "a\n"})
}

func decide(t *testing.T, r *linuxCIRepo, env []string, args ...string) scriptResult {
	t.Helper()
	if len(args) == 0 {
		args = []string{"--base", "main", "--head", r.head, "--uses_integration", "true"}
	}
	return runWorkflowScript(t, r, "ci-wait-decide", "ci-wait-decide.json", env, args...)
}

// 統合先へ入れる作業（uses_integration が真）は、作業ごとの待ちを選ぶ宣言が無ければ待たない。待たない理由は detail に残り、
// 「main の前にまとめて確かめる」旨を含む。宛先が main・人が選んだほかのブランチ（uses_integration が真でない）は、宣言に関わらず待つ。
func TestCIWaitDecideSkipsOnlyForTheIntegrationBranchWithoutAPerWorkDeclaration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, prCheck, ciJSON string
		want, reason          string
	}{
		{"no declarations", "", "", "skip", "integration_deferred"},
		{"where local", `{"where": "local"}`, "", "skip", "integration_deferred"},
		{"pr-check without where", `{}`, "", "skip", "integration_deferred"},
		{"trigger after-merge", "", `{"trigger": "after-merge"}`, "skip", "integration_deferred"},
		{"local and after-merge", `{"where": "local"}`, `{"trigger": "after-merge"}`, "skip", "integration_deferred"},
		{"where ci", `{"where": "ci"}`, "", "wait", "where_ci"},
		{"where ci and after-merge", `{"where": "ci"}`, `{"trigger": "after-merge"}`, "wait", "where_ci"},
		{"trigger per-push", "", `{"trigger": "per-push"}`, "wait", "ci_trigger_not_after_merge"},
		{"ci.json without trigger", "", `{}`, "wait", "ci_trigger_not_after_merge"},
		{"ci.json unknown trigger", "", `{"trigger": "before-merge"}`, "wait", "ci_trigger_not_after_merge"},
		{"ci.json broken", "", `{not json`, "wait", "ci_trigger_not_after_merge"},
		{"pr-check.json broken", `{not json`, "", "wait", "declaration_unreadable"},
		{"pr-check.json not a declaration", `{"where": "local", "extra": 1}`, "", "wait", "declaration_unreadable"},
		{"pr-check.json unknown where", `{"where": "somewhere"}`, "", "wait", "declaration_unreadable"},
		{"pr-check.json where is not a string", `{"where": 3}`, "", "wait", "declaration_unreadable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := decideRepo(t, tc.prCheck, tc.ciJSON)
			res := decide(t, r, nil)
			if res.code != 0 || res.str("decision") != tc.want || res.str("reason") != tc.reason || res.str("head_sha") != r.head {
				t.Fatalf("ci-wait-decide = code %d %v (stderr %s), want %s/%s", res.code, res.doc, res.stderr, tc.want, tc.reason)
			}
			if tc.want == "skip" && (!strings.Contains(res.str("detail"), "main の前にまとめて確かめる") || res.doc["uses_integration"] != true) {
				t.Errorf("detail = %q, want the reason 'main の前にまとめて確かめる'", res.str("detail"))
			}
		})
	}
}

func TestCIWaitDecideAlwaysWaitsOutsideTheIntegrationBranch(t *testing.T) {
	t.Parallel()
	for _, uses := range []string{"false", "", "no", "TRUE"} {
		for name, decl := range map[string][2]string{"none": {"", ""}, "local and after-merge": {`{"where":"local"}`, `{"trigger":"after-merge"}`}} {
			t.Run(fmt.Sprintf("uses_integration=%q/%s", uses, name), func(t *testing.T) {
				t.Parallel()
				r := decideRepo(t, decl[0], decl[1])
				args := []string{"--base", "main", "--head", r.head}
				if uses != "" {
					args = append(args, "--uses_integration", uses)
				}
				res := decide(t, r, nil, args...)
				if res.code != 0 || res.str("decision") != "wait" || res.str("reason") != "not_integration" {
					t.Fatalf("ci-wait-decide = code %d %v (stderr %s), want wait/not_integration", res.code, res.doc, res.stderr)
				}
			})
		}
	}
}

// pr-check.json は宛先だけを読む（作業ブランチに書いても効かない）。宛先を取得できないときは、宣言を読めないので待つ。
func TestCIWaitDecideReadsTheDeclarationsFromTheBaseOnly(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, nil, map[string]string{"a.txt": "a\n", ".claude-harness/pr-check.json": `{"where": "ci"}`, ".claude-harness/ci.json": `{"trigger": "per-push"}`})
	if res := decide(t, r, nil); res.str("decision") != "skip" {
		t.Errorf("declarations only on the work branch: %v, want skip", res.doc)
	}
	r2 := decideRepo(t, "", "")
	if res := decide(t, r2, nil, "--base", "no-such-branch", "--head", r2.head, "--uses_integration", "true"); res.str("decision") != "wait" || res.str("reason") != "declaration_unreadable" {
		t.Errorf("unreachable base: %v, want wait/declaration_unreadable", res.doc)
	}
}

// ci.json は宛先に無いときだけ、利用者の home の宣言（~/.claude-harness/repos/<owner>/<repo>/ci.json）を読む。pr-check.json は home を読まない。
func TestCIWaitDecideReadsCIJSONFromHomeOnlyWhenTheBaseHasNone(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, prCheck, baseCI, homeCI string) (*linuxCIRepo, []string) {
		r := decideRepo(t, prCheck, baseCI)
		// origin の URL を GitHub の形にして（<owner>/<repo> を求められるように）、取得は元の bare へ書き換える。
		git(t, r.wt, "remote", "set-url", "origin", "https://github.com/o/r.git")
		git(t, r.wt, "config", "url."+r.origin+".insteadOf", "https://github.com/o/r.git")
		homeRoot := filepath.Join(r.root, "homedecl")
		if homeCI != "" {
			writeFile(t, filepath.Join(homeRoot, "o", "r", "ci.json"), homeCI, 0o644)
		}
		return r, []string{"HARNESS_HOME_DECLARATIONS_DIR=" + homeRoot, "HARNESS_RUN_DIR=" + t.TempDir()}
	}
	for _, tc := range []struct {
		name, baseCI, homeCI, want string
	}{
		{"home after-merge, base none", "", `{"trigger": "after-merge"}`, "skip"},
		{"home per-push, base none", "", `{"trigger": "per-push"}`, "wait"},
		{"home broken, base none", "", `{oops`, "wait"},
		{"base after-merge wins over home per-push", `{"trigger": "after-merge"}`, `{"trigger": "per-push"}`, "skip"},
		{"base per-push wins over home after-merge", `{"trigger": "per-push"}`, `{"trigger": "after-merge"}`, "wait"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r, env := setup(t, "", tc.baseCI, tc.homeCI)
			if res := decide(t, r, env); res.code != 0 || res.str("decision") != tc.want {
				t.Fatalf("ci-wait-decide = code %d %v (stderr %s), want %s", res.code, res.doc, res.stderr, tc.want)
			}
		})
	}
	t.Run("pr-check.json in home is not read", func(t *testing.T) {
		t.Parallel()
		r, env := setup(t, "", "", "")
		writeFile(t, filepath.Join(r.root, "homedecl", "o", "r", "pr-check.json"), `{"where": "ci"}`, 0o644)
		if res := decide(t, r, env); res.str("decision") != "skip" {
			t.Errorf("ci-wait-decide = %v, want skip (home pr-check.json is not read)", res.doc)
		}
	})
}

// 前に Linux の CI を確かめた先頭から衝突の無い取り込みだけで動いた先頭は、宛先が main でも、作業ごとに待つ宣言があっても、待たない。
// 前の記録が無い・前の結果が待ち直す結果・手の変更が混ざるときは、いつもどおり宛先と宣言で決める（統合先でなければ待つ）。
func TestCIWaitDecideSkipsAfterACleanMergeFromTheLastLinuxCIHead(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		uses        string
		prCheck     string
		prevOutcome string
		manual      bool
		noRecord    bool
		want        string
		reason      string
	}{
		{"main, passed before", "false", "", "passed", false, false, "skip", "merge_only"},
		{"main with where ci, passed before", "false", `{"where": "ci"}`, "passed", false, false, "skip", "merge_only"},
		{"integration with where ci, passed before", "true", `{"where": "ci"}`, "passed", false, false, "skip", "merge_only"},
		{"main, failed before", "false", "", "failed", false, false, "wait", "not_integration"},
		{"main, unverified before", "false", "", "unverified", false, false, "wait", "not_integration"},
		{"main, failed_no_log before", "false", "", "failed_no_log", false, false, "wait", "not_integration"},
		{"main, skipped_no_ci before", "false", "", "skipped_no_ci", false, false, "wait", "not_integration"},
		{"main, no record", "false", "", "", false, true, "wait", "not_integration"},
		{"main, hand-made change in the merge", "false", "", "passed", true, false, "wait", "not_integration"},
		{"integration with where ci, failed before", "true", `{"where": "ci"}`, "failed", false, false, "wait", "where_ci"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := decideRepo(t, tc.prCheck, "")
			prev := r.head
			advanceMain(t, r, "b.txt", "b\n")
			if tc.manual {
				git(t, r.wt, "merge", "-q", "--no-commit", "--no-ff", "main")
				writeFile(t, filepath.Join(r.wt, "extra.txt"), "x\n", 0o644)
				git(t, r.wt, "add", ".")
				git(t, r.wt, "commit", "-q", "-m", "merge with change")
			} else {
				git(t, r.wt, "merge", "-q", "--no-edit", "main")
			}
			runDir := t.TempDir()
			if !tc.noRecord {
				runDir = writeRunRecord(t, [2]string{prev, tc.prevOutcome})
			}
			res := decide(t, r, []string{"HARNESS_RUN_DIR=" + runDir}, "--base", "main", "--head", headOf(t, r), "--uses_integration", tc.uses)
			if res.code != 0 || res.str("decision") != tc.want || res.str("reason") != tc.reason {
				t.Fatalf("ci-wait-decide = code %d %v (stderr %s), want %s/%s", res.code, res.doc, res.stderr, tc.want, tc.reason)
			}
		})
	}
}

func TestCIWaitDecideRejectsBadArguments(t *testing.T) {
	t.Parallel()
	r := decideRepo(t, "", "")
	for _, args := range [][]string{{}, {"--base", "main"}, {"--head", r.head}, {"--base", "main", "--head", "xyz"}, {"--base", "-x", "--head", r.head}, {"--base", "main", "--head", r.head, "--bogus", "1"}} {
		if res := runWorkflowScript(t, r, "ci-wait-decide", "ci-wait-decide.json", nil, args...); res.code != 2 {
			t.Errorf("args %v: exit %d, want 2", args, res.code)
		}
	}
}

// ci-head は、作業ツリーの HEAD と、受けた always をそのまま返す。
func TestCIHeadReturnsTheWorkingTreeHeadAndPassesAlwaysThrough(t *testing.T) {
	t.Parallel()
	r := decideRepo(t, "", "")
	writeFile(t, filepath.Join(r.wt, "more.txt"), "m\n", 0o644)
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "more")
	head := headOf(t, r)
	for _, always := range []string{"true", "false"} {
		res := runWorkflowScript(t, r, "ci-head", "ci-head.json", nil, "--always", always)
		if res.code != 0 || res.str("head_sha") != head || res.str("always") != always || res.str("outcome") != "ok" {
			t.Fatalf("ci-head --always %s = code %d %v, want head %s", always, res.code, res.doc, head)
		}
	}
	for _, args := range [][]string{{}, {"--always", "maybe"}, {"--always"}, {"--bogus"}} {
		if res := runWorkflowScript(t, r, "ci-head", "ci-head.json", nil, args...); res.code != 2 {
			t.Errorf("args %v: exit %d, want 2", args, res.code)
		}
	}
}
