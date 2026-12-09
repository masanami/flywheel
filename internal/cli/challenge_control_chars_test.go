package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// show のテキスト出力の、人の自由な文（保留の問い・回答・調べたこと・推奨・閉じた理由・スーパーバイザーの記録・計画）は、
// 生の制御文字を出さず、改行は行として保つ。
func TestChallengeDetailText_FreeTextEscapesControlCharsAndKeepsNewlines(t *testing.T) {
	t.Parallel()
	closedAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	answer := "回答1\x07行目\n回答2\x1b[31m"
	reason := "承認理由1\x1b[1m\n承認理由2"
	d := &core.ChallengeDetail{
		Plans:     []core.Plan{{Version: 1, Body: "計画1\x1b[0m\n計画2"}},
		Approvals: []core.Approval{{Reason: &reason}},
		Holds: []core.Hold{
			{
				HoldID: "H-1", SupervisorState: core.SupervisorStateEscalated, Question: "問い1\x1b[31m\n問い2", Answer: &answer,
				SupervisorFindings: "調べ1\x1b]0;x\x07\n調べ2", SupervisorRecommendation: "推奨1\x07\n推奨2",
				ClosedAt: &closedAt, ClosedReason: "理由1\x1b[1m\n理由2",
			},
			{
				HoldID: "H-2", Question: "問い", ClosedAt: &closedAt, ClosedReason: "無回答理由1\x07\n無回答理由2",
			},
		},
		SupervisorActions: []core.SupervisorAction{{Findings: "対処1\x1b[2J\n対処2"}},
	}
	d.ID = "C-1"
	out := challengeDetailText(d)
	for _, r := range out {
		if r < 0x20 && r != '\n' {
			t.Fatalf("生の制御文字 %q が出た: %q", r, out)
		}
		if r == 0x7f {
			t.Fatalf("生の DEL が出た: %q", out)
		}
	}
	for _, want := range []string{
		"問い: 問い1\\x1b[31m\n    問い2\n",
		"調べたこと: 調べ1\\x1b]0;x\\x07\n    調べ2\n",
		"推奨: 推奨1\\x07\n    推奨2\n",
		"回答: 回答1\\x07行目\n    回答2\\x1b[31m\n",
		"閉じた理由: 理由1\\x1b[1m\n    理由2\n",
		"調べたこと: 対処1\\x1b[2J\n    対処2\n",
		"計画1\\x1b[0m\n    計画2\n",
		"理由: 承認理由1\\x1b[1m\n    承認理由2\n",
		"閉じた理由: 無回答理由1\\x07\n    無回答理由2\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("出力に %q が無い:\n%s", want, out)
		}
	}
}
