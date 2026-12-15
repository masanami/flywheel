package cli

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
)

const svDeviationHeading = "## 逸脱の待ちに答えるとき"

// svDeviationSection は sv.md の節「逸脱の待ちに答えるとき」の本文（見出しから次の見出しの前まで）を返す。
func svDeviationSection(t *testing.T) string {
	t.Helper()
	body, err := invoker.Instructions(core.JudgmentSV)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(body, svDeviationHeading+"\n")
	if !found {
		t.Fatalf("sv.md lacks the section %q", svDeviationHeading)
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

// AC-a51a4f37: sv.md は節「逸脱の待ちに答えるとき」を持つ。
func TestSVPrompt_HasTheDeviationWaitSection(t *testing.T) {
	t.Parallel()
	if strings.TrimSpace(svDeviationSection(t)) == "" {
		t.Error("the section is empty")
	}
}

// AC-025de90f・631fee28・5e820474・813da777: 節は、範囲・完了条件・予算を変える案・好みを問う案・取り消せない操作に関わる案は上げる、
// `abort` は選ばず上げる、と書いている（節の本文の語で照らす）。
// AC-025de90f の「完了条件」は禁止語「完了」に部分一致するため、指示文では同じ意味の「達成条件」を照合する。
func TestSVPrompt_DeviationWaitSectionNamesWhatItMustEscalate(t *testing.T) {
	t.Parallel()
	section := svDeviationSection(t)
	for name, words := range map[string][]string{
		"scope, completion criteria and budget": {"範囲", "達成条件", "予算", "上げる"},
		"preference":                            {"好み", "上げる"},
		"irreversible operation":                {"取り消せない操作", "上げる"},
		"abort":                                 {"`abort`", "上げる"},
	} {
		for _, w := range words {
			if !strings.Contains(section, w) {
				t.Errorf("%s: the section lacks %q", name, w)
			}
		}
	}
}

// AC-ba7db709: 節を足した sv.md は、禁止語の照合を通る。
func TestSVPrompt_DeviationWaitSectionPassesTheForbiddenTermCheck(t *testing.T) {
	t.Parallel()
	body, err := invoker.Instructions(core.JudgmentSV)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, svDeviationHeading) {
		t.Fatalf("sv.md lacks the section %q", svDeviationHeading)
	}
	if hits := invoker.FindForbiddenTerms(body, invoker.ForbiddenTerms(realForbiddenSources())); len(hits) != 0 {
		t.Errorf("sv.md contains forbidden term(s): %v", hits)
	}
}
