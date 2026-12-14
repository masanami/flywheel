package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// scripts/pr-check-where.sh（ticket-light-v2 の check-where。flywheel#1974）を、実際の git（bare の origin と作業ツリー）で直接動かす試験。
// gh・claude は呼ばない。

type prCheckWhereDoc struct {
	Outcome  string `json:"outcome"`
	Where    string `json:"where"`
	CIAlways string `json:"ci_always"`
	SkipCI   string `json:"skip_ci"`
	Declared bool   `json:"declared"`
	Detail   string `json:"detail"`
}

// runPRCheckWhere は、宛先 main に decl（空なら宣言なし）を置き、作業ブランチ feat（branchDecl が空でなければ、その中身の宣言を持つ）で
// スクリプトを動かす。出力は schemas/pr-check-where.json で検証する。
func runPRCheckWhere(t *testing.T, decl, branchDecl string, args ...string) (prCheckWhereDoc, string, int) {
	t.Helper()
	main := map[string]string{}
	if decl != "" {
		main[".claude-harness/pr-check.json"] = decl
	}
	change := map[string]string{"a.txt": "a\n"}
	if branchDecl != "" {
		change[".claude-harness/pr-check.json"] = branchDecl
	}
	r := newLinuxCIRepo(t, main, change)
	if len(args) == 0 {
		args = []string{"--base", "main"}
	}
	cmd := exec.Command("bash", append([]string{abs(t, "assets/files/workflows/scripts/pr-check-where.sh")}, args...)...)
	cmd.Dir = r.wt
	cmd.Env = append(append(os.Environ(), gitIdentity...), "HOME="+r.root, "GIT_CONFIG_GLOBAL="+filepath.Join(r.root, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	var doc prCheckWhereDoc
	if code == 0 {
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("stdout is not JSON: %v\n%s", err, out.String())
		}
		sc, err := workflow.LoadOutputSchema(abs(t, "assets/files/workflows/schemas/pr-check-where.json"))
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if err := sc.Validate(v); err != nil {
			t.Fatalf("output does not match schemas/pr-check-where.json: %v\n%s", err, out.String())
		}
	}
	return doc, errb.String(), code
}

// 宣言が無ければ local（手元の品質ゲート）。where: ci なら ci で、linux-ci へ渡す always は true。where: local・where なしは local。
func TestPRCheckWhereReadsTheDeclarationFromTheBase(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		decl, where, always string
		declared            bool
	}{
		"none":     {"", "local", "false", false},
		"ci":       {`{"where": "ci"}`, "ci", "true", true},
		"local":    {`{"where": "local"}`, "local", "false", true},
		"no where": {`{}`, "local", "false", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, errOut, code := runPRCheckWhere(t, tc.decl, "")
			if code != 0 || d.Outcome != "ok" || d.Where != tc.where || d.CIAlways != tc.always || d.Declared != tc.declared {
				t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
			}
		})
	}
}

// 宣言の形でないもの（知らない値・知らないキー・JSON でない・オブジェクトでない）は、検査を省く側（ci）へ倒さず local にして、理由を残す。
func TestPRCheckWhereFallsBackToLocalForAMalformedDeclaration(t *testing.T) {
	t.Parallel()
	for name, decl := range map[string]string{
		"unknown value": `{"where": "nowhere"}`,
		"unknown key":   `{"where": "ci", "skip": true}`,
		"not json":      `{"where": "ci"`,
		"not an object": `["ci"]`,
		"not a string":  `{"where": true}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, errOut, code := runPRCheckWhere(t, decl, "")
			if code != 0 || d.Where != "local" || d.CIAlways != "false" || !d.Declared {
				t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
			}
			if !strings.Contains(errOut, "pr-check-where:") || !strings.Contains(d.Detail, "local") {
				t.Errorf("the fallback is not explained: detail %q stderr %q", d.Detail, errOut)
			}
		})
	}
}

// 宣言は宛先から読む。作業ブランチが同じ PR の中で宣言を足しても・書き換えても、その PR の判定は変わらない。
func TestPRCheckWhereIgnoresTheDeclarationOnTheWorkBranch(t *testing.T) {
	t.Parallel()
	if d, _, code := runPRCheckWhere(t, "", `{"where": "ci"}`); code != 0 || d.Where != "local" || d.Declared {
		t.Errorf("a declaration added on the work branch was read: code %d doc %+v", code, d)
	}
	if d, _, code := runPRCheckWhere(t, `{"where": "ci"}`, `{"where": "local"}`); code != 0 || d.Where != "ci" {
		t.Errorf("a declaration rewritten on the work branch was read: code %d doc %+v", code, d)
	}
}

// 宛先を取り直せないときは local。引数の誤りは非 0。
func TestPRCheckWhereFallsBackWhenTheBaseCannotBeFetchedAndRejectsBadArguments(t *testing.T) {
	t.Parallel()
	d, errOut, code := runPRCheckWhere(t, `{"where": "ci"}`, "", "--base", "no-such-branch")
	if code != 0 || d.Where != "local" || d.Declared || !strings.Contains(errOut, "no-such-branch") {
		t.Errorf("code %d doc %+v stderr %s", code, d, errOut)
	}
	for _, args := range [][]string{{"--base"}, {"--base", "-x"}, {"--base", "a b"}, {"--head", "x"}} {
		if _, _, code := runPRCheckWhere(t, "", "", args...); code != 2 {
			t.Errorf("args %v: exit %d, want 2", args, code)
		}
	}
}

// linux-ci.sh の --always true は、規則に当たらない変更でも CI を起動する（needed は true。理由に呼び出し元の指定が残る）。
// --always false・渡さないときは、今までどおり起動しない。宣言の enabled: false は --always true でも起動しない。
func TestLinuxCIScriptAlwaysRunsWhenTheCallerAsksForIt(t *testing.T) {
	t.Parallel()
	change := map[string]string{"docs/a.md": "prose\n", "internal/x/x.go": "package x\n\nfunc F() int { return 1 }\n"}
	t.Run("true", func(t *testing.T) {
		t.Parallel()
		r := newLinuxCIRepo(t, ciMain, change)
		r.gh("run-list.before", `[]`)
		r.gh("run-list.after", r.runList(r.head, 4242, "queued", ""))
		r.gh("run-view.json", r.runView(r.head, 4242, "completed", "success"))
		res := r.run(nil, "--pr", "7", "--base", "main", "--head", r.head, "--timeout", "60", "--always", "true")
		d := res.doc
		if res.code != 0 || d.Outcome != "passed" || !d.Needed || d.RunID != "4242" || d.CommitSHA != r.head {
			t.Fatalf("code %d doc %+v stderr %s", res.code, d, res.errOut)
		}
		if len(d.Reasons) != 1 || !strings.Contains(d.Reasons[0], "呼び出し元の指定") {
			t.Errorf("reasons = %v", d.Reasons)
		}
		if !strings.Contains(r.calls(), "workflow\trun\tCI\t--ref\tfeat\n") {
			t.Errorf("CI was not dispatched:\n%s", r.calls())
		}
	})
	t.Run("false", func(t *testing.T) {
		t.Parallel()
		r := newLinuxCIRepo(t, ciMain, change)
		res := r.run(nil, "--pr", "7", "--base", "main", "--head", r.head, "--timeout", "60", "--always", "false")
		if res.code != 0 || res.doc.Outcome != "not_needed" || res.doc.Needed || strings.Contains(r.calls(), "workflow") {
			t.Fatalf("code %d doc %+v calls %s", res.code, res.doc, r.calls())
		}
	})
	t.Run("disabled", func(t *testing.T) {
		t.Parallel()
		main := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": `{"enabled": false}` + "\n"}
		r := newLinuxCIRepo(t, main, change)
		res := r.run(nil, "--pr", "7", "--base", "main", "--head", r.head, "--timeout", "60", "--always", "true")
		if res.code != 0 || res.doc.Outcome != "disabled" || !res.doc.Needed || strings.Contains(r.calls(), "workflow\trun") {
			t.Fatalf("code %d doc %+v calls %s", res.code, res.doc, r.calls())
		}
	})
	t.Run("bad value", func(t *testing.T) {
		t.Parallel()
		r := newLinuxCIRepo(t, ciMain, change)
		if res := r.run(nil, "--pr", "7", "--base", "main", "--head", r.head, "--always", "yes"); res.code != 2 {
			t.Errorf("exit %d, want 2", res.code)
		}
	})
}

// skip_ci_on_push（flywheel#2010）。where と組にして読む。真なら skip_ci は "true"、無い・false・宣言の形でないときは "false"。
// where: ci と組にしても止めない。宣言の形でない（真偽値でない・知らない項目）ときは where も local に倒す。
func TestPRCheckWhereReadsSkipCIOnPush(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		decl, where, skip string
	}{
		"local and true (AC-8ee54c37)":     {`{"where": "local", "skip_ci_on_push": true}`, "local", "true"},
		"ci and true (AC-2c9e5eea)":        {`{"where": "ci", "skip_ci_on_push": true}`, "ci", "true"},
		"true only":                        {`{"skip_ci_on_push": true}`, "local", "true"},
		"no declaration (AC-940df7f2)":     {"", "local", "false"},
		"no skip_ci_on_push (AC-940df7f2)": {`{"where": "ci"}`, "ci", "false"},
		"false (AC-940df7f2)":              {`{"where": "ci", "skip_ci_on_push": false}`, "ci", "false"},
		"unknown where is malformed":       {`{"where": "nowhere", "skip_ci_on_push": true}`, "local", "false"},
		"string (AC-bf97b02d)":             {`{"where": "ci", "skip_ci_on_push": "true"}`, "local", "false"},
		"number (AC-bf97b02d)":             {`{"where": "ci", "skip_ci_on_push": 1}`, "local", "false"},
		"null (AC-bf97b02d)":               {`{"where": "ci", "skip_ci_on_push": null}`, "local", "false"},
		"another key (AC-bf97b02d)":        {`{"where": "ci", "skip_ci_on_push": true, "other": 1}`, "local", "false"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, errOut, code := runPRCheckWhere(t, tc.decl, "")
			if code != 0 || d.Where != tc.where || d.SkipCI != tc.skip {
				t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
			}
			if d.CIAlways != map[string]string{"ci": "true", "local": "false"}[d.Where] {
				t.Errorf("ci_always = %q for where %s", d.CIAlways, d.Where)
			}
		})
	}
}

// 宣言は宛先から読む。作業ブランチが skip_ci_on_push を足しても、その PR の判定は変わらない。
func TestPRCheckWhereIgnoresSkipCIOnPushDeclaredOnTheWorkBranch(t *testing.T) {
	t.Parallel()
	if d, _, code := runPRCheckWhere(t, `{"where": "local"}`, `{"where": "local", "skip_ci_on_push": true}`); code != 0 || d.SkipCI != "false" {
		t.Errorf("a skip_ci_on_push added on the work branch was read: code %d doc %+v", code, d)
	}
}
