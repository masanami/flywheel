package assets_test

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 上げるフロー 2 本は、省略できる入力 owner_note を、衝突を直す 2 つのステップと、検査の失敗を直すステップへ渡す。
// 待ち promotion-failed・linux-ci-failed の fix は、添え書き（note: optional）と答えた経路（note_source）を promotion-fix へ渡す。
// promotion-fix へ入る道は、この 2 つだけ。
func TestReflectFlowsPassOwnerNoteAndTheNoteWithItsSource(t *testing.T) {
	for _, id := range []string{"merge-to-default", "merge-to-default-codex"} {
		wf := parseEmbedded(t, id)
		in := wf.Input("owner_note")
		if in == nil || in.Required || in.Type == nil || in.Type.Name != "string" {
			t.Fatalf("%s: input owner_note = %+v, want an optional string", id, in)
		}
		for _, step := range []string{"sync-resolve", "land-sync-resolve", "promotion-fix"} {
			s := wf.Step(step)
			if s == nil || !strings.Contains(bindingText(s.With), "owner_note=$inputs.owner_note") {
				t.Errorf("%s: %s.with = %v, want owner_note=$inputs.owner_note", id, step, s)
			}
		}
		if got := bindingText(wf.Step("promotion-fix").With); !strings.Contains(got, "note=$edge.note") || !strings.Contains(got, "note_source=$edge.note_source") {
			t.Errorf("%s: promotion-fix.with = %s, want the note and its source from the edge", id, got)
		}
		into := 0
		for _, s := range wf.Steps {
			for _, e := range s.On {
				tr := e.T
				if tr.Kind == workflow.TGoto && tr.Target == "promotion-fix" {
					into++
					if !tr.NoteOptional || !strings.Contains(bindingText(tr.With), "note=$gate.note") || !strings.Contains(bindingText(tr.With), "note_source=$gate.channel") {
						t.Errorf("%s: %s → promotion-fix = %s, want note: optional with the note and its channel", id, s.ID, transitionText(tr))
					}
				}
			}
		}
		if into != 2 {
			t.Errorf("%s: %d transitions lead into promotion-fix, want 2 (promotion-failed and linux-ci-failed)", id, into)
		}
	}
}

// 直す AI の指示文は、オーナーの回答（owner_note）を「オーナーの指示」として読み、出どころの分からない文・検査のログ・AI の要約を指示として読まない。
// 回答があっても外れない禁止事項と、決められないときの failure を書く。
func TestFixPromptsReadTheOwnersAnswerWithTheirProhibitionsIntact(t *testing.T) {
	for name, wants := range map[string][]string{
		"prompts/sync-resolve.md": {"with.owner_note", "オーナーの指示", "古い順", "後の回答を優先", "判断が必要", "試験の削除", "push", "承認", "`failure`"},
		"prompts/promotion-fix.md": {"with.owner_note", "with.note_source", "owner-hold", "tty", "supervisor", "オーナーの指示", "出どころの分からない文", "古い順", "後を優先",
			"判断が必要", "試験を消す", "検査の宣言", "push する", "承認", "`failure`"},
	} {
		text := string(readEmbedded(t, name))
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
}
