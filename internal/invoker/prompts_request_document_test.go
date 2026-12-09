package invoker

import (
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは docs/features/request-document.md §判断点の指示文を、実行時の資材 j1.md・j2.md の文の有無と分量の上限で確かめる。

// AC-a0cc5fe3: j1.md に、区画「要求の文書」はオーナーが確かめた文章で、書かれていることを決まったこととして扱う旨の文がある。
func TestJ1Prompt_RequestDocumentIsTreatedAsDecided(t *testing.T) {
	body, err := Instructions(core.JudgmentJ1)
	if err != nil {
		t.Fatal(err)
	}
	requirePhrases(t, "j1.md", promptLine(t, body, "3. 区画「要求の文書」"),
		"オーナーが確かめた文章", "決まったこととして扱い")
}

// AC-aa794992: j2.md に、同じ旨と、課題の説明・達成条件と食い違うときは要求の文書を優先する旨の文がある。
func TestJ2Prompt_RequestDocumentIsTreatedAsDecidedAndWinsOverTheDescription(t *testing.T) {
	line := promptLine(t, j2Instructions(t), "- 「要求の文書」")
	requirePhrases(t, "j2.md", line,
		"オーナーが確かめた文章", "決まったこととして扱い",
		"課題の説明・達成条件と食い違うときは要求の文書を優先し", "食い違いを理由に書く")
}

// AC-324520e6: j1.md・j2.md の分量が、prompts.go の上限以内（足した文の分だけ上げた値）。
func TestJ1J2Prompts_SizeIsWithinTheLimit(t *testing.T) {
	for _, tc := range []struct {
		judgment core.JudgmentPoint
		file     string
	}{{core.JudgmentJ1, "j1.md"}, {core.JudgmentJ2, "j2.md"}} {
		body, err := Instructions(tc.judgment)
		if err != nil {
			t.Fatal(err)
		}
		if limit := judgmentPromptLimit[tc.file]; len(body) > limit {
			t.Errorf("%s is %d bytes, over the limit %d", tc.file, len(body), limit)
		}
	}
}
