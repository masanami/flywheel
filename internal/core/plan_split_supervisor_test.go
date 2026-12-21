package core

// 任せるモードで SV が大きさ L の計画を承認するときの、受け持たない受入基準からの課題の起票（fileDeferredCriteria）。
// 取り込み元の Issue がある課題の whole の計画では起票しない（残りの課題は、オーナーに分けるかを聞いて作ってある）。
// docs/features/partial-source-issue-scope.md の S3「回答の後」。

import (
	"strings"
	"testing"
	"time"
)

func (f *planApprovalFixture) bindSource(t *testing.T, id string) {
	t.Helper()
	if _, err := createSourceBindingForTest(f.s, id, time.Now(), validBindingInput("o/r#7")); err != nil {
		t.Fatalf("createSourceBindingForTest: %v", err)
	}
}

// AC-4639c846: 取り込み元の Issue がある課題の、範囲が全部（whole・null・省略）の計画を SV が承認しても、受け持たない受入基準から課題は作られない。
// 取り込み元の対応が無い課題（whole でも）と、S3 より前から承認待ちだった partial の計画は、いまのまま 2 件起票する。
func TestPlanApprovalSVL_FilesDeferredCriteriaOnlyWhenThePlanIsNotWholeForASource(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		hasSource bool
		scope     any
		omit      bool
		wantFiled int
	}{
		{"source whole", true, "whole", false, 0},
		{"source null", true, nil, false, 0},
		{"source 省略", true, nil, true, 0},
		{"source partial（移行の前から承認待ち）", true, "partial", false, 2},
		{"no source whole", false, "whole", false, 2},
		{"no source partial", false, "partial", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "l-split", paLFileable(func(m map[string]any) {
				if tc.omit {
					delete(m, "source_issue_scope")
				} else {
					m["source_issue_scope"] = tc.scope
				}
			}))
			f.setPriority(t, id, "P2")
			if tc.hasSource {
				f.bindSource(t, id)
			}
			f.wantCalledAndApproved(t, id)
			if got := f.followups(t, id); len(got) != tc.wantFiled {
				t.Fatalf("followups = %+v, want %d", got, tc.wantFiled)
			}
		})
	}
}

// 判断点の入力の区画は、起票しない場合は「起票しない」と書き、起票する場合は「課題として起票される」と書く。
func TestPlanApprovalSVL_InputSaysWhetherTheDeferredCriteriaAreFiled(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		hasSource bool
		scope     string
		want      string
		notWant   string
	}{
		{"whole と取り込み元", true, "whole", "承認しても課題として起票しない", "承認すると、これらは課題として起票される"},
		{"partial と取り込み元", true, "partial", "承認すると、これらは課題として起票される", "起票しない"},
		{"取り込み元なし", false, "whole", "承認すると、これらは課題として起票される", "起票しない"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "l-input", paLFileable(func(m map[string]any) { m["source_issue_scope"] = tc.scope }))
			if tc.hasSource {
				f.bindSource(t, id)
			}
			f.wantCalledAndApproved(t, id)
			var content string
			for _, in := range f.inputs {
				for _, sec := range in.Sections {
					if sec.Label == planDeferralSectionLabel {
						content = sec.Content
					}
				}
			}
			if !strings.Contains(content, tc.want) || (tc.notWant != "" && strings.Contains(content, tc.notWant)) {
				t.Fatalf("section = %q, want it to contain %q and not %q", content, tc.want, tc.notWant)
			}
		})
	}
}
