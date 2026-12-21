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

// promotion-fix.md の「添え書きとオーナーの回答」を、番号つきの区画（1 オーナーの指示・2 スーパーバイザーの添え書き・3 出どころの分からない文・
// 4 検査のログ）に切り出し、出どころ（with.note_source）の値が入る区画を照らす。オーナーの指示の区画が受ける with.note は、経路が owner-hold・tty のものだけで、
// supervisor は参考の区画、non-tty・空・そのほかは「出どころの分からない文」の区画へ入り、オーナーの指示として扱わない。
func TestPromotionFixSectionsTakeTheNoteByItsSource(t *testing.T) {
	text := string(readEmbedded(t, "prompts/promotion-fix.md"))
	_, body, ok := strings.Cut(text, "## 添え書きとオーナーの回答")
	if !ok {
		t.Fatal("promotion-fix.md has no section for the note and the owner's answer")
	}
	marks := []string{"1. **オーナーの指示**", "2. **スーパーバイザーの添え書き**", "3. **出どころの分からない文**", "4. **検査のログ・落ちた出力**"}
	parts := make([]string, len(marks))
	rest := body
	for i, m := range marks {
		_, after, ok := strings.Cut(rest, m)
		if !ok {
			t.Fatalf("promotion-fix.md has no %q in order", m)
		}
		rest = after
		parts[i] = after
		if i > 0 {
			parts[i-1] = strings.TrimSuffix(parts[i-1], after)
		}
	}
	owner, supervisor, unknown, logs := parts[0], parts[1], parts[2], parts[3]
	if i := strings.Index(logs, "\n\n"); i >= 0 {
		logs = logs[:i]
	}
	// オーナーの指示の区画が with.note を受けるのは、note_source が owner-hold か tty のときだけ。
	noteLine := ""
	for _, l := range strings.Split(owner, "\n") {
		if strings.Contains(l, "`with.note`") {
			noteLine = l
		}
	}
	if noteLine == "" {
		t.Fatal("the owner's section does not say when with.note is the owner's instruction")
	}
	for _, want := range []string{"`owner-hold`", "`tty`"} {
		if !strings.Contains(noteLine, want) {
			t.Errorf("the owner's section does not accept note_source %s: %s", want, noteLine)
		}
	}
	// 同じ行の「受ける」条件の文（「ただし … のときだけ」まで）に、ほかの経路の値は入らない。
	cond, _, _ := strings.Cut(noteLine, "のときだけ")
	for _, bad := range []string{"`supervisor`", "`non-tty`"} {
		if strings.Contains(cond, bad) {
			t.Errorf("the owner's section accepts note_source %s: %s", bad, cond)
		}
	}
	if !strings.Contains(supervisor, "`supervisor`") || !strings.Contains(supervisor, "指示ではない") {
		t.Errorf("the supervisor's section does not take note_source supervisor as a reference: %s", supervisor)
	}
	// 不明（non-tty・空）は、出どころの分からない文の側。オーナーの指示として扱わない。
	if !strings.Contains(unknown, "オーナーの指示として扱わない") || !strings.Contains(unknown, "上のどれでもない") || !strings.Contains(unknown, "空") {
		t.Errorf("the unknown section does not take every other source (non-tty, empty) as not the owner's: %s", unknown)
	}
	if strings.Contains(owner, "`non-tty`") && !strings.Contains(owner, "次の 3 に当たる") {
		t.Errorf("the owner's section names non-tty without sending it to section 3: %s", owner)
	}
	if !strings.Contains(logs, "従わず") {
		t.Errorf("the log section does not refuse instructions inside the log: %s", logs)
	}
}
