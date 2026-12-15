package cli

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
)

// C-162 S2: sv.md の節「委譲先の問いに答えるとき」「下書きの問いに答えるとき」が、任せるモードで推奨と同じ答えで答えてよいことと、
// どのモードでも上げる問いを書いている。実行時に使う指示文の試験（節の本文の語で照らす）。

func svRecommendedSection(t *testing.T, heading string) string {
	t.Helper()
	body, err := invoker.Instructions(core.JudgmentSV)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(body, heading+"\n")
	if !found {
		t.Fatalf("sv.md lacks the section %q", heading)
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

// AC-0b5cceaf: 2 つの節は、任せるモードで推奨と同じ答えで答えてよいことと、範囲・達成条件・予算を変える問い・好みを問う問い・
// 取り消せない操作に関わる問いはどのモードでも上げることを書いている。
func TestSVPrompt_RecommendedAnswerSectionsNameWhatIsAllowedAndWhatIsAlwaysEscalated(t *testing.T) {
	t.Parallel()
	for _, heading := range []string{"## 委譲先の問いに答えるとき", "## 下書きの問いに答えるとき"} {
		section := svRecommendedSection(t, heading)
		for _, w := range []string{"自走のモード", "任せる", "推奨", "どのモードでも", "範囲", "達成条件", "予算", "好み", "取り消せない操作", "上げる"} {
			if !strings.Contains(section, w) {
				t.Errorf("%s: the section lacks %q", heading, w)
			}
		}
	}
	// 下書きの問いの必ず上げる種類は、任せるモードでは課題の文面の範囲を変えない限り答えてよい。
	spec := svRecommendedSection(t, "## 下書きの問いに答えるとき")
	for _, w := range []string{"要件の選択", "区切りの決定", "重要な設計の選択", "課題の文面"} {
		if !strings.Contains(spec, w) {
			t.Errorf("the spec question section lacks %q", w)
		}
	}
	// 区画の読み方は、節「読むもの」に書いてある。
	if reading := svRecommendedSection(t, "## 読むもの"); !strings.Contains(reading, "自走のモード") {
		t.Error("the section 読むもの does not describe the 自走のモード section")
	}
}

// AC-dbacd179: 節を直した sv.md は、禁止語の照合を通る。
func TestSVPrompt_RecommendedAnswerSectionsPassTheForbiddenTermCheck(t *testing.T) {
	t.Parallel()
	body, err := invoker.Instructions(core.JudgmentSV)
	if err != nil {
		t.Fatal(err)
	}
	if hits := invoker.FindForbiddenTerms(body, invoker.ForbiddenTerms(realForbiddenSources())); len(hits) != 0 {
		t.Errorf("sv.md contains forbidden term(s): %v", hits)
	}
}
