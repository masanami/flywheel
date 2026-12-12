package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// このファイルは、範囲が取り込み元の Issue の一部だけの課題で、PR が取り込み元の Issue を閉じないこと（入力 keep_open_issue・with.keep_open）の試験。

func keepOpenTaskFile(t *testing.T) []string {
	t.Helper()
	taskFile := filepath.Join(t.TempDir(), "task.md")
	if err := os.WriteFile(taskFile, []byte("# タスク\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return []string{"--task_file", taskFile, "--task_id", "T-1"}
}

func joinArgs(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// AC-d0df13f6・AC-986169f3: 統合先を使わない実行で、issue と keep_open_issue が同じ番号なら、本文に Closes: 行が無くても Closes: なし でも、
// closes は 0 で refs にその番号が入る。
func TestResolveTicketKeepOpenIssueIsTheInputIssue(t *testing.T) {
	task := keepOpenTaskFile(t)
	for _, c := range []struct{ name, body string }{
		{name: "AC-d0df13f6 no Closes line", body: "x\n"},
		{name: "AC-986169f3 Closes: なし", body: "Closes: なし\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tl := newTools(t)
			r, code, stderr := resolveWith(t, tl, c.body, joinArgs([]string{"--issue", "42"}, task, []string{"--keep_open_issue", "42"})...)
			if code != 0 || r.Outcome != "ok" || r.Closes == nil || *r.Closes != 0 {
				t.Fatalf("exit %d: %s %+v", code, stderr, r)
			}
			if !reflect.DeepEqual(r.Refs, []int{42}) {
				t.Fatalf("refs = %v, want [42]", r.Refs)
			}
		})
	}
}

// 本文に Refs: 行で同じ番号があっても、refs に 1 回だけ入る。Refs: 行の別の番号は残る。
func TestResolveTicketKeepOpenIssueDoesNotRepeatTheReference(t *testing.T) {
	r, code, stderr := resolveWith(t, newTools(t), "Refs: #42, #7\n", "--issue", "42", "--keep_open_issue", "42")
	if code != 0 || r.Outcome != "ok" || r.Closes == nil || *r.Closes != 0 || !reflect.DeepEqual(r.Refs, []int{42, 7}) {
		t.Fatalf("exit %d: %s %+v", code, stderr, r)
	}
}

// AC-db3d44cb: 統合先を使う実行で、challenge_issue と keep_open_issue が同じ番号なら、取り込み元の本文が Closes: なし でも、closes は N でなく refs に N が入る。
// 取り込み元が入力の issue のとき（本文が同じ）も、別の issue のとき（取り込み元の本文を番号で読む）も。
func TestResolveTicketKeepOpenIssueIsTheSourceIssue(t *testing.T) {
	task := keepOpenTaskFile(t)
	integ := []string{"--uses_integration", "true", "--challenge_id", "C-9"}
	for _, c := range []struct {
		name          string
		child, parent string
		args          []string
		closes        int
		refs          []int
	}{
		{name: "AC-db3d44cb the source issue says Closes: なし, no issue input", child: "Closes: なし\n", args: joinArgs(task, integ, []string{"--challenge_issue", "42", "--keep_open_issue", "42"}), closes: 0, refs: []int{42}},
		{name: "the source issue is the input issue and says Closes: なし", child: "Closes: なし\n", args: joinArgs([]string{"--issue", "42"}, task, integ, []string{"--challenge_issue", "42", "--keep_open_issue", "42"}), closes: 0, refs: []int{42}},
		{name: "the source issue is the input issue and says nothing", child: "x\n", args: joinArgs([]string{"--issue", "42"}, task, integ, []string{"--challenge_issue", "42", "--keep_open_issue", "42"}), closes: 0, refs: []int{42}},
		{name: "a child task issue still closes the child", child: "x\n", parent: "Closes: なし\n", args: joinArgs([]string{"--issue", "42"}, task, integ, []string{"--challenge_issue", "40", "--keep_open_issue", "40"}), closes: 42, refs: []int{40}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tl := newTools(t)
			if c.parent != "" {
				tl.write(tl.gh, "issue.40.json", `{"number":40,"title":"parent","body":`+jsonQuote(c.parent)+`,"state":"OPEN"}`)
			}
			r, code, stderr := resolveWith(t, tl, c.child, c.args...)
			if code != 0 || r.Outcome != "ok" || r.Closes == nil || *r.Closes != c.closes {
				t.Fatalf("exit %d: %s %+v", code, stderr, r)
			}
			if !reflect.DeepEqual(r.Refs, c.refs) {
				t.Fatalf("refs = %v, want %v", r.Refs, c.refs)
			}
		})
	}
}

// AC-73b610f7: keep_open_issue が closes とも challenge_issue とも違う番号なら、closes と refs は keep_open_issue を渡さないときと同じ。
func TestResolveTicketKeepOpenIssueOfAnotherNumberChangesNothing(t *testing.T) {
	task := keepOpenTaskFile(t)
	integ := []string{"--uses_integration", "true", "--challenge_id", "C-9"}
	for _, c := range []struct {
		name, body string
		args       []string
	}{
		{name: "no integration", body: "Refs: #7\n", args: joinArgs([]string{"--issue", "42"}, task)},
		{name: "no integration, Closes: なし", body: "Closes: なし\n", args: joinArgs([]string{"--issue", "42"}, task)},
		{name: "integration with a source issue", body: "x\n", args: joinArgs([]string{"--issue", "42"}, task, integ, []string{"--challenge_issue", "40"})},
		{name: "integration without a source issue", body: "x\n", args: joinArgs(task, integ)},
	} {
		t.Run(c.name, func(t *testing.T) {
			without, code, stderr := resolveWith(t, newTools(t), c.body, c.args...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			with, code, stderr := resolveWith(t, newTools(t), c.body, append(append([]string{}, c.args...), "--keep_open_issue", "99")...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			if without.Closes == nil || with.Closes == nil || *without.Closes != *with.Closes || !reflect.DeepEqual(without.Refs, with.Refs) || without.Outcome != with.Outcome || without.Message != with.Message {
				t.Fatalf("without %+v\nwith    %+v", without, with)
			}
		})
	}
}

// 本文の Closes: 行・Refs: 行が読めないとき（links_invalid）の扱いは、keep_open_issue があっても変わらない。
func TestResolveTicketKeepOpenIssueKeepsLinksInvalid(t *testing.T) {
	r, code, stderr := resolveWith(t, newTools(t), "Closes: #1\n", "--issue", "42", "--keep_open_issue", "42")
	if code != 0 || r.Outcome != "links_invalid" || !strings.Contains(r.Message, "Closes:") {
		t.Fatalf("exit %d: %s %+v", code, stderr, r)
	}
}

// AC-212b214a: keep_open_issue が 1 以上の整数でないと、標準エラーに理由を出して終了コード 2 で終わる（通常の実行も links_only も）。
func TestResolveTicketKeepOpenIssueMustBeAPositiveInteger(t *testing.T) {
	for _, v := range []string{"0", "abc", "-1", "1.5", "", "007"} {
		for _, mode := range [][]string{{"--issue", "42"}, {"--links_only", "true"}} {
			t.Run(strings.Join(mode, " ")+" '"+v+"'", func(t *testing.T) {
				tl := newTools(t)
				_, code, stderr := resolveWith(t, tl, "x\n", append(append([]string{}, mode...), "--keep_open_issue", v)...)
				if code != 2 || !strings.Contains(stderr, "--keep_open_issue must be a positive integer") {
					t.Fatalf("exit %d, stderr %q", code, stderr)
				}
				if tl.read(tl.gh, "calls") != "" {
					t.Fatalf("gh was called: %s", tl.read(tl.gh, "calls"))
				}
			})
		}
	}
}

// AC-438e5b73: links_only で challenge_issue と keep_open_issue が同じ番号なら、gh を呼ばずに closes が 0 で、message が空でない出力を返す。
// 違う番号なら、いまと同じ（取り込み元の本文を読んで closes を決める）。
func TestResolveTicketLinksOnlyKeepOpenIssue(t *testing.T) {
	tl := newTools(t)
	r, code, stderr := resolveWith(t, tl, "x\n", "--links_only", "true", "--challenge_issue", "42", "--keep_open_issue", "42")
	if code != 0 || r.Outcome != "ok" || r.Closes == nil || *r.Closes != 0 || r.Message == "" {
		t.Fatalf("exit %d: %s %+v", code, stderr, r)
	}
	if !strings.Contains(r.Message, "Closes を書かない") {
		t.Errorf("message = %q", r.Message)
	}
	if calls := tl.read(tl.gh, "calls"); calls != "" {
		t.Fatalf("gh was called: %s", calls)
	}

	other := newTools(t)
	r, code, stderr = resolveWith(t, other, "x\n", "--links_only", "true", "--challenge_issue", "42", "--keep_open_issue", "7")
	if code != 0 || r.Closes == nil || *r.Closes != 42 || r.Message != "" || !strings.Contains(other.read(other.gh, "calls"), "issue\tview\t42\t") {
		t.Fatalf("exit %d: %s %+v\n%s", code, stderr, r, other.read(other.gh, "calls"))
	}
}

// keep_open_issue を渡さない実行の出力は、いまと同じ（フィールドの集合・値）。
func TestResolveTicketWithoutKeepOpenIssueIsUnchanged(t *testing.T) {
	task := keepOpenTaskFile(t)
	cases := []struct {
		name   string
		args   []string
		body   string
		closes int
		refs   []int
	}{
		{name: "issue only", args: []string{"--issue", "42"}, body: "x\n", closes: 42},
		{name: "Closes: なし", args: []string{"--issue", "42"}, body: "Closes: なし\n", closes: 0},
		{name: "integration with the same source issue", args: joinArgs([]string{"--issue", "42"}, task, []string{"--uses_integration", "true", "--challenge_id", "C-9", "--challenge_issue", "42"}), body: "x\n", closes: 0, refs: []int{42}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, code, stderr := resolveWith(t, newTools(t), c.body, c.args...)
			if code != 0 || r.Outcome != "ok" || r.Closes == nil || *r.Closes != c.closes || !reflect.DeepEqual(append([]int{}, r.Refs...), append([]int{}, c.refs...)) {
				t.Fatalf("exit %d: %s %+v", code, stderr, r)
			}
		})
	}
	// links_only も同じ: 取り込み元が無ければ gh を呼ばず closes は 0。
	tl := newTools(t)
	r, code, _ := resolveWith(t, tl, "x\n", "--links_only", "true")
	if code != 0 || r.Closes == nil || *r.Closes != 0 || r.Message != "" || tl.read(tl.gh, "calls") != "" {
		t.Fatalf("links_only without a source issue: %+v", r)
	}
}

// keepOpenBody は、open が書いた本文の「## Issue 参照」の節の行と、本文の全体（run の識別は R に置き換える）を返す。
var reRunID = regexp.MustCompile("run `[0-9a-f-]+`")

func keepOpenBody(t *testing.T, prBody string, extra map[string]any) (section, body string) {
	t.Helper()
	p := newPREnv(t)
	p.tl.write(p.tl.gh, "pr-list-merged", `[{"number":11,"title":"t","url":"u","body":`+jsonQuote(prBody)+`}]`)
	st, _ := p.open(extra)
	if st.Reason != "opened" {
		t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	body = reRunID.ReplaceAllString(p.tl.read(p.tl.gh, "body.1.md"), "run `R`")
	return issueRefSection(body), body
}

// AC-6c36ffb5: keep_open が N のとき、入ったタスクの PR の本文の Closes #N の行は Refs #N にして書き、Closes #N を書かない。ほかの番号の Closes は残る。
func TestOpenWritesRefsForTheKeepOpenIssueCopiedFromATaskPullRequest(t *testing.T) {
	section, body := keepOpenBody(t, "Closes #1419\nCloses #5\nRefs #7\n", map[string]any{"keep_open": 1419})
	if section != "Closes #5\nRefs #7\nRefs #1419" {
		t.Fatalf("Issue 参照 = %q\n%s", section, body)
	}
	if strings.Contains(body, "Closes #1419") {
		t.Fatalf("the body closes the issue:\n%s", body)
	}
}

// AC-4777116d: keep_open が N のとき、入ったタスクの PR の本文に N の参照が無くても Refs #N の行を書く（タスクの PR が無くても）。
func TestOpenWritesRefsForTheKeepOpenIssueWithoutAReferenceInTheTaskPullRequests(t *testing.T) {
	section, body := keepOpenBody(t, "## 概要\n\nx\n", map[string]any{"keep_open": 1419})
	if section != "Refs #1419" || strings.Contains(body, "Closes #1419") {
		t.Fatalf("Issue 参照 = %q\n%s", section, body)
	}
	// 入ったタスクの PR が 1 件も無くても書く。
	p := newPREnv(t)
	st, _ := p.open(map[string]any{"keep_open": 1419})
	if st.Reason != "opened" {
		t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	if got := issueRefSection(p.tl.read(p.tl.gh, "body.1.md")); got != "Refs #1419" {
		t.Fatalf("Issue 参照 = %q", got)
	}
}

// AC-63b757ce: closes（links の出力）と keep_open がともに N のとき、本文に Closes #N を書かず、Refs #N を 1 行だけ書く。
func TestOpenWritesOneRefsLineWhenClosesAndKeepOpenAreTheSameIssue(t *testing.T) {
	for _, prBody := range []string{"x\n", "Closes #1419\n", "Refs #1419\n", "Closes #1419\nRefs #1419\n"} {
		section, body := keepOpenBody(t, prBody, map[string]any{"closes": 1419, "keep_open": 1419})
		if section != "Refs #1419" || strings.Contains(body, "Closes #1419") || strings.Count(body, "Refs #1419") != 1 {
			t.Fatalf("task pull request body %q: Issue 参照 = %q\n%s", prBody, section, body)
		}
	}
	// ほかの番号の closes は、keep_open があっても書く。
	section, _ := keepOpenBody(t, "x\n", map[string]any{"closes": 5, "keep_open": 1419})
	if section != "Closes #5\nRefs #1419" {
		t.Fatalf("Issue 参照 = %q", section)
	}
}

// AC-3aae63b2: keep_open が 0・省略のとき、いまと同じ本文を作る（keep_open を渡さない本文と 1 バイトも変わらない）。
func TestOpenWithoutKeepOpenWritesTheSameBody(t *testing.T) {
	const prBody = "Closes #1419\nCloses #5\nRefs #7\n"
	for _, extra := range []map[string]any{{"closes": 1419}, {}} {
		_, omitted := keepOpenBody(t, prBody, extra)
		withZero := map[string]any{"keep_open": 0}
		for k, v := range extra {
			withZero[k] = v
		}
		section, zero := keepOpenBody(t, prBody, withZero)
		if zero != omitted {
			t.Fatalf("keep_open 0 changes the body:\n%s\n--- omitted:\n%s", zero, omitted)
		}
		if want := "Closes #5\nCloses #1419\nRefs #7"; extra["closes"] != nil && section != want {
			t.Fatalf("Issue 参照 = %q, want %q", section, want)
		}
	}
	prs := []mergedPR{{Number: 11, Title: "t", URL: "u", Body: prBody}}
	if renderIntegrationPRBody("s", prs, 1419, 0, "R", "C-1") != renderIntegrationPRBody("s", append([]mergedPR{}, prs...), 1419, 0, "R", "C-1") {
		t.Fatal("not deterministic")
	}
}

// 開いている昇格の PR があるときは、keep_open があっても本文を書かない（PR を作らない）。
func TestOpenWithAnExistingPullRequestIgnoresKeepOpen(t *testing.T) {
	p := newPREnv(t)
	p.tl.write(p.tl.gh, "pr-list", `[{"number":9,"url":"https://github.com/o/r/pull/9","baseRefName":"main","headRefName":"feature/x","headRefOid":"`+p.head+`","isCrossRepository":false,"isDraft":false}]`)
	st, _ := p.open(map[string]any{"keep_open": 1419})
	if st.Reason != "existing" || strings.Contains(p.ghCalls(), "pr\tcreate") {
		t.Fatalf("status %s reason %s\n%s", st.Status, st.Reason, p.ghCalls())
	}
}
