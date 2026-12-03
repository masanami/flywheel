package core

// 分ける案の証跡と問いの文が改行と範囲を残すこと、分けないと決まった・取り下げた課題に証跡が残らないことを、
// 実ストアで検証する。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func multilineSplitOutput(t *testing.T) []byte {
	return j10TestOutput(t, func(m map[string]any) {
		m["reason"] = "理由の 1 行目\r\n- 理由の項目\n"
		first := j10TestSlice("TITLE-1")
		first["summary"] = "- 要旨 A\n- 要旨 B"
		first["scope"] = "- 範囲 A\n  - 範囲 A の内訳\n- 範囲 B"
		second := j10TestSlice("TITLE-2", 1)
		second["summary"] = "SUMMARY-2"
		second["scope"] = "SCOPE-2"
		m["slices"] = []any{first, second}
		m["evidence"] = []any{map[string]any{"path": "docs/a.md", "note": "NOTE"}}
	})
}

func TestApplyJ10_SliceSplitKeepsLineBreaksInTheQuestion(t *testing.T) {
	t.Parallel()
	f := newJ10Fixture(t)
	id := f.pending(t)
	f.judge(t, multilineSplitOutput(t), nil)

	got := f.detail(t, id).Holds[0].Question
	want := strings.Join([]string{
		"この課題は、区切り 1 つに収まらないと見ました。次の 2 つの課題に分ける案を作りました。推奨: この案で分ける",
		"1. TITLE-1（リポジトリ: app）",
		"   要旨:",
		"   - 要旨 A",
		"   - 要旨 B",
		"",
		"   範囲:",
		"   - 範囲 A",
		"     - 範囲 A の内訳",
		"   - 範囲 B",
		"2. TITLE-2 — SUMMARY-2（リポジトリ: app。1 の後）",
		"   範囲: SCOPE-2",
		"",
		"分ける理由:",
		"  理由の 1 行目",
		"  - 理由の項目",
		"",
		"調べた根拠: .flywheel/requirements/split-" + id + ".md",
		"案を直したいときは、この案で分けてから、対話の欄で課題を足す・取り下げる・依存を直してください",
	}, "\n")
	if got != want {
		t.Errorf("question =\n%s\nwant\n%s", got, want)
	}
}

func TestApplyJ10_SliceSplitKeepsLineBreaksInTheEvidence(t *testing.T) {
	t.Parallel()
	f := newJ10Fixture(t)
	id := f.pending(t)
	f.judge(t, multilineSplitOutput(t), nil)

	got := readTestFile(t, filepath.Join(f.s.Workspace(), requirementEvidenceDir, "split-"+id+".md"))
	for _, want := range []string{
		"## 分ける理由\n理由の 1 行目\n- 理由の項目\n\n## 区切りの案\n",
		"- 要旨:\n  - 要旨 A\n  - 要旨 B\n- 範囲:\n  - 範囲 A\n    - 範囲 A の内訳\n  - 範囲 B\n- リポジトリ: app\n",
		"- 要旨: SUMMARY-2\n- 範囲: SCOPE-2\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("evidence lacks %q:\n%s", want, got)
		}
	}
}

// 改行を残しても、判断点が書いた値は、見出し・コードの囲み・HTML のコメントを始められない。
func TestSliceSplitTextLines_CannotOpenMarkdownBlocks(t *testing.T) {
	t.Parallel()
	in := "本文\n## 見出し\n===\n---\n```\n~~~\n<!--\n- # 項目の中の見出し\n\n\n\n末尾 \u2028次"
	want := []string{"本文", `\## 見出し`, `\===`, `\---`, "\\```", `\~~~`, `\<!--`, `- \# 項目の中の見出し`, "", "末尾", "次"}
	if got := sliceTextLines(in); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

// 水平線と GFM の表の区切り行も始められない。
func TestSliceSplitTextLines_CannotOpenRulesOrTables(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"***":         `\***`,
		"___":         `\___`,
		"* * *":       `\* * *`,
		"_ _ _":       `\_ _ _`,
		"- - -":       `- - \-`,
		"|---|---|":   `\|---|---|`,
		"--- | ---":   `\--- | ---`,
		"| :-: | --:": `\| :-: | --:`,
		"|---":        `\|---`,
		"> |---|---|": `> \|---|---|`,
	} {
		if got := sliceTextLines(in); len(got) != 1 || got[0] != want {
			t.Errorf("sliceTextLines(%q) = %q, want %q", in, got, want)
		}
	}
}

// ブロックを始めない # と < には \ を足さない。
func TestSliceSplitTextLines_LeavesNonBlockMarksAlone(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"#1415 を参照":   "#1415 を参照",
		"<= 10":       "<= 10",
		"< 10":        "< 10",
		"####### 7 個": "####### 7 個",
		"- #1415 の件":  "- #1415 の件",
		"| a | b |":   "| a | b |",
		"a - b":       "a - b",
		"#":           `\#`,
		"###### 6 個":  `\###### 6 個`,
		"<div>":       `\<div>`,
		"</p>":        `\</p>`,
		"<?xml":       `\<?xml`,
	} {
		if got := sliceTextLines(in); len(got) != 1 || got[0] != want {
			t.Errorf("sliceTextLines(%q) = %q, want %q", in, got, want)
		}
	}
}

// leftoverEvidence は、証跡を書いた直後に記録の書き込みが失敗した後の形（記録は pending で、ファイルだけが在る）を作る。
func leftoverEvidence(t *testing.T, f *j10Fixture, id string) string {
	t.Helper()
	rel := sliceSplitEvidencePath(mustChallengeInternalID(t, id))
	if err := f.s.writeRequirementEvidence(rel, "LEFTOVER"); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(f.s.Workspace(), rel)
}

func TestApplyJ10_SingleRemovesALeftoverEvidence(t *testing.T) {
	t.Parallel()
	f := newJ10Fixture(t)
	id := f.pending(t)
	path := leftoverEvidence(t, f, id)
	f.judge(t, j10TestOutput(t, func(m map[string]any) { m["verdict"], m["slices"] = "single", []any{} }), nil)

	if got := f.splitState(t, id); got != SliceSplitStateSingle {
		t.Fatalf("slice_split.state = %q, want single", got)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("the leftover evidence remains (err = %v)", err)
	}
}

func TestWithdraw_RemovesALeftoverEvidenceOfAnUnsplitChallenge(t *testing.T) {
	t.Parallel()
	for _, state := range []SliceSplitState{SliceSplitStatePending, SliceSplitStateSingle} {
		for _, leftover := range []bool{true, false} {
			f := newJ10Fixture(t)
			id := f.pending(t)
			f.setSplitState(t, id, state)
			path := filepath.Join(f.s.Workspace(), sliceSplitEvidencePath(mustChallengeInternalID(t, id)))
			if leftover {
				path = leftoverEvidence(t, f, id)
			}
			if _, err := withdrawForTest(t, f.s, id, "不要"); err != nil {
				t.Fatalf("%s leftover=%v: withdraw: %v", state, leftover, err)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("%s leftover=%v: the evidence remains (err = %v)", state, leftover, err)
			}
			if got := f.activities(t, ActivityActionRequirementEvidenceCleanupFailed); len(got) != 0 {
				t.Errorf("%s leftover=%v: cleanup failures = %v, want none", state, leftover, got)
			}
		}
	}
}
