package invoker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 固定の節「取り込み元の Issue」の「閉じない」の行（core が渡す KeepSourceIssueOpen を写すだけ）・固定の節「最終報告の様式」の
// Refs の例外・指示文 j3.md の 2 つの規則の試験（docs/features/partial-source-issue-scope.md の節「直接の指示での委譲」）。
// 各試験の名前に対応する受入基準の識別（AC-<8 桁>）を書く。実行時に使う指示文・固定の節の本文を読む試験で、文書を読むテストの対象外。

const keepOpenLine = "閉じない: PR の本文には `Refs #7` だけを書き、`Closes`・`Fixes`・`Resolves` を書かない（範囲が取り込み元の Issue の一部だけの課題）"

const plainSourceSection = "# 取り込み元の Issue\n\n番号: 7\nURL: https://example.invalid/o/r/issues/7\n\n"

func sourceStdin(t *testing.T, keepOpen bool) string {
	t.Helper()
	out, err := BuildDelegationStdin(DelegationBrief{
		Decider: "child", DeciderRow: 4, Brief: "BRIEF-FROM-J3",
		SourceIssueNumber: 7, SourceIssueURL: "https://example.invalid/o/r/issues/7", KeepSourceIssueOpen: keepOpen,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// AC-3dbdec6b: 閉じない入力のとき、節「取り込み元の Issue」に閉じない行が入る（節の中・J3 の出力の区画の前）。
func TestBuildDelegationStdin_AC3dbdec6b_KeepOpenAddsTheLineToTheSourceIssueSection(t *testing.T) {
	text := sourceStdin(t, true)
	want := "# 取り込み元の Issue\n\n番号: 7\nURL: https://example.invalid/o/r/issues/7\n" + keepOpenLine + "\n\n"
	if strings.Count(text, want) != 1 {
		t.Fatalf("stdin lacks the source issue section with the keep-open line exactly once:\n%s", text)
	}
	if at, begin := strings.Index(text, want), strings.Index(text, briefRegionBegin); at < 0 || at >= begin {
		t.Errorf("the section (%d) must come before the brief region (%d)", at, begin)
	}
}

// AC-8aa8e0de: 閉じない入力でない（whole・NULL の課題）とき、節は番号と URL だけ。
func TestBuildDelegationStdin_AC8aa8e0de_WithoutKeepOpenTheSourceIssueSectionIsTheNumberAndURLOnly(t *testing.T) {
	text := sourceStdin(t, false)
	if strings.Count(text, plainSourceSection) != 1 {
		t.Fatalf("stdin lacks the plain source issue section exactly once:\n%s", text)
	}
	if strings.Contains(text, "閉じない:") {
		t.Errorf("stdin has a keep-open line although KeepSourceIssueOpen is false:\n%s", text)
	}
}

// AC-217d4e8d: 節の番号がタスクの取り込み元の子のとき、core は閉じない入力を渡さない。invoker は渡された値を写すだけなので、
// 閉じない入力が false なら、子の番号の節も番号と URL だけ。取り込み元が無いときは節自体が出ない（閉じない入力があっても行を足さない）。
func TestBuildDelegationStdin_AC217d4e8d_ChildNumberSectionStaysPlainAndNoSourceHasNoSection(t *testing.T) {
	out, err := BuildDelegationStdin(DelegationBrief{
		Decider: "child", DeciderRow: 4, Brief: "b",
		SourceIssueNumber: 12, SourceIssueURL: "https://example.invalid/o/r/issues/12",
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "# 取り込み元の Issue\n\n番号: 12\nURL: https://example.invalid/o/r/issues/12\n\n"; !strings.Contains(string(out), want) || strings.Contains(string(out), "閉じない:") {
		t.Errorf("child section is not the plain one:\n%s", out)
	}
	none, err := BuildDelegationStdin(DelegationBrief{Decider: "child", DeciderRow: 4, Brief: "b", KeepSourceIssueOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(none), "# 取り込み元の Issue") || strings.Contains(string(none), "閉じない:") {
		t.Errorf("stdin without a source issue has the section or the line:\n%s", none)
	}
}

// AC-526ac0e5: BuildDelegationStdin の出力の固定の節「最終報告の様式」に、閉じない行があれば Closes を書かず Refs を書く規則が入る。
// 規則が条件にする語は、節に足す行の先頭の語と同じ。閉じない行が無い依頼でも規則の文は固定で入り、行が無いときの Closes の規則も残る。
func TestBuildDelegationStdin_AC526ac0e5_ReportStyleHasTheRefsException(t *testing.T) {
	for _, keepOpen := range []bool{true, false} {
		text := sourceStdin(t, keepOpen)
		for _, want := range []string{
			"プルリクエストを作るときは、本文に `Closes #<Issue 番号>` を書く",
			"その節に「閉じない」の行があれば、`Closes #<Issue 番号>` を書かず `Refs #<Issue 番号>` を書く",
		} {
			if strings.Count(text, want) != 1 {
				t.Errorf("keepOpen=%v: stdin lacks %q exactly once", keepOpen, want)
			}
		}
	}
	if !strings.HasPrefix(keepOpenLine, "閉じない") {
		t.Errorf("the keep-open line must start with the word the report style rule names")
	}
}

// AC-26eae9cc: j3.md の本文に、PR の本文の Issue 参照（Closes・Refs）を brief に書かないことが入る。
func TestJ3Prompt_AC26eae9cc_ForbidsWritingTheIssueReferenceIntoTheBrief(t *testing.T) {
	ins, err := Instructions(core.JudgmentJ3)
	if err != nil {
		t.Fatalf("Instructions(J3): %v", err)
	}
	for _, want := range []string{
		"PR の本文の Issue 参照（`Closes`・`Refs`）の指定",
		"固定の節（「取り込み元の Issue」「最終報告の様式」）が持つ",
	} {
		if !strings.Contains(ins, want) {
			t.Errorf("j3.md does not contain %q", want)
		}
	}
	// 「書いてはいけないこと」の節の中にある。
	forbid := strings.Index(ins, "## 書いてはいけないこと")
	keep := strings.Index(ins, "## 守ること")
	at := strings.Index(ins, "PR の本文の Issue 参照（`Closes`・`Refs`）の指定")
	if forbid < 0 || keep < 0 || at < forbid || at > keep {
		t.Errorf("the rule is not in the section 書いてはいけないこと (forbid=%d at=%d keep=%d)", forbid, at, keep)
	}
}

// AC-e17be9bc: j3.md の本文に、source_issue_scope が partial の計画では brief の「範囲」に「PR の本文で取り込み元の Issue を閉じない」と書くことが入る。
func TestJ3Prompt_ACe17be9bc_PartialPlanWritesOnlyDoNotCloseInTheScope(t *testing.T) {
	ins, err := Instructions(core.JudgmentJ3)
	if err != nil {
		t.Fatalf("Instructions(J3): %v", err)
	}
	for _, want := range []string{
		"`source_issue_scope` が `partial` のときは、brief の「範囲」に「PR の本文で取り込み元の Issue を閉じない」とだけ書く",
		"`Closes` を書かせる文は書かない",
	} {
		if !strings.Contains(ins, want) {
			t.Errorf("j3.md does not contain %q", want)
		}
	}
	keep := strings.Index(ins, "## 守ること")
	at := strings.Index(ins, "`source_issue_scope` が `partial` のときは")
	if keep < 0 || at < keep {
		t.Errorf("the rule is not in the section 守ること (keep=%d at=%d)", keep, at)
	}
}

// 起動の入力（core.DelegateLaunchInput）の KeepSourceIssueOpen が、新しいセッションの標準入力の節「取り込み元の Issue」へ届く（AC-3dbdec6b の経路）。
func TestLauncher_InvokeDelegation_PassesKeepSourceIssueOpenOnStdin(t *testing.T) {
	for _, keepOpen := range []bool{true, false} {
		t.Run(map[bool]string{true: "keep open", false: "whole"}[keepOpen], func(t *testing.T) {
			setFakeClaudePath(t, newFakeClaudeDir(t))
			ws := newWorkspace(t)
			stdinLog := filepath.Join(t.TempDir(), "stdin.log")
			t.Setenv(envFixture, writeFixture(t, fakeClaudeFixture{
				Stdout:       `{"session_id":"22222222-2222-4222-8222-222222222222","is_error":false,"total_cost_usd":1,"structured_output":{}}`,
				StdinLogPath: stdinLog,
			}))
			in := baseDelegateInput(t, ws, t.TempDir())
			in.SourceIssueNumber, in.SourceIssueURL, in.KeepSourceIssueOpen = 7, "https://example.invalid/o/r/issues/7", keepOpen
			if _, err := NewLauncher().InvokeDelegation(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			stdin, err := os.ReadFile(stdinLog)
			if err != nil {
				t.Fatalf("the stdin was not recorded: %v", err)
			}
			// 閉じない行が無いことを確かめる前に、節そのもの（番号 7）が記録した標準入力にあることを確かめる。
			if !strings.Contains(string(stdin), "# 取り込み元の Issue\n\n番号: 7\n") {
				t.Fatalf("stdin lacks the source issue section:\n%s", stdin)
			}
			if got := strings.Contains(string(stdin), keepOpenLine); got != keepOpen {
				t.Errorf("stdin has the keep-open line = %v, want %v:\n%s", got, keepOpen, stdin)
			}
		})
	}
}

// 再開（続きのセッション）の標準入力にも、KeepSourceIssueOpen のとき閉じない行と、最初の依頼の Closes の規則より優先する旨が届く。
// 閉じない入力でない再開には、どちらも入らない。
func TestLauncher_InvokeDelegation_ResumePassesKeepSourceIssueOpenOnStdin(t *testing.T) {
	for _, keepOpen := range []bool{true, false} {
		t.Run(map[bool]string{true: "keep open", false: "whole"}[keepOpen], func(t *testing.T) {
			setFakeClaudePath(t, newFakeClaudeDir(t))
			ws := newWorkspace(t)
			stdinLog := filepath.Join(t.TempDir(), "stdin.log")
			t.Setenv(envFixture, writeFixture(t, fakeClaudeFixture{
				Stdout:       `{"session_id":"22222222-2222-4222-8222-222222222222","is_error":false,"total_cost_usd":1,"structured_output":{}}`,
				StdinLogPath: stdinLog,
			}))
			in := baseDelegateInput(t, ws, t.TempDir())
			in.IsResume, in.ResumeKind, in.Brief = true, core.ResumeKindInterrupted, ""
			in.SourceIssueNumber, in.SourceIssueURL, in.KeepSourceIssueOpen = 7, "https://example.invalid/o/r/issues/7", keepOpen
			if _, err := NewLauncher().InvokeDelegation(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			stdin, err := os.ReadFile(stdinLog)
			if err != nil || len(stdin) == 0 {
				t.Fatalf("the stdin was not recorded: %v", err)
			}
			text := string(stdin)
			if got := strings.Contains(text, keepOpenLine); got != keepOpen {
				t.Errorf("resume stdin has the keep-open line = %v, want %v:\n%s", got, keepOpen, text)
			}
			if got := strings.Contains(text, keepSourceIssueOpenResumeNote); got != keepOpen {
				t.Errorf("resume stdin has the precedence note = %v, want %v:\n%s", got, keepOpen, text)
			}
		})
	}
}
