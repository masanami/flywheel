package core

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"
)

// 下書きの問いの保留に、行の見出しと説明（hold.explanation）を、保留を作る同じ書き込みで残すことを実ストアで確かめる
// （docs/features/spec-draft-questions.md の要件 3・7）。

// shSuffixRunes は「（ほか1問）」の文字数。
const shSuffixRunes = 6

const shFixedTitle = "仕様の下書きに残った問いにどう答えるか"

func shTitled(titles ...string) []SpecDraftQuestion {
	var qs []SpecDraftQuestion
	for i, t := range titles {
		qs = append(qs, SpecDraftQuestion{Question: "問い " + strings.Repeat("あ", i+1) + "?", Title: t,
			Options: []SpecDraftOption{{Label: "案 A"}, {Label: "案 B"}}, Recommended: 1, Reason: "理由"})
	}
	return qs
}

func TestHoldSpecDraft_HeadingAndExplanation(t *testing.T) {
	t.Parallel()
	sixty := strings.Repeat("あ", 60)
	cases := []struct {
		name      string
		questions []SpecDraftQuestion
		want      string
	}{
		{"1 件ならその題名", shTitled("取り消しの範囲"), "取り消しの範囲"},
		{"2 件以上なら件数を添える", shTitled("取り消しの範囲", "記録の扱い", "通知"), "取り消しの範囲（ほか2問）"},
		{"1 件目の題名が無ければ固定の題名", shTitled("", "記録の扱い"), shFixedTitle},
		{"全体が 60 字ちょうどなら使う", shTitled(strings.Repeat("あ", 60-shSuffixRunes), "b"), strings.Repeat("あ", 60-shSuffixRunes) + "（ほか1問）"},
		{"1 字超過なら固定の題名", shTitled(strings.Repeat("あ", 60-shSuffixRunes+1), "b"), shFixedTitle},
		{"1 件で 60 字ちょうど", shTitled(sixty), sixty},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, id, runID := shDrafting(t, SpecDraftStateRunning, 1)
			hold, _ := shRaise(t, f, runID, id, specDraftHold{Reason: SpecDraftHoldQuestion, Questions: tc.questions, SupervisorAnswered: 0})
			hs := wantSourceTitle(t, f.s, tc.want)
			ex := hs.Explanation
			if ex == nil {
				t.Fatal("explanation is not saved")
			}
			if ex.Title != tc.want {
				t.Errorf("explanation title = %q, want %q", ex.Title, tc.want)
			}
			if wantHappened := "仕様の下書きに、あなたに決めてほしい点が " + string(rune('0'+len(tc.questions))) + " 件残りました。"; ex.Happened != wantHappened {
				t.Errorf("happened = %q, want %q", ex.Happened, wantHappened)
			}
			// 保留の問いと選択肢の識別・見出しは変えない。
			if got := shOptionIDs(hold); !reflect.DeepEqual(got, []string{"answer", "proceed", "skip"}) {
				t.Errorf("option ids = %v", got)
			}
			var ids, labels []string
			for _, o := range ex.Options {
				ids = append(ids, o.ID)
				labels = append(labels, o.Label)
				if o.Effect == "" || o.Effect == preparedEffectFallback {
					t.Errorf("effect of %s = %q", o.ID, o.Effect)
				}
			}
			if !reflect.DeepEqual(ids, []string{"answer", "proceed", "skip"}) ||
				!reflect.DeepEqual(labels, []string{"推奨のまま進める", "いまの下書きで計画へ進む", "仕様の文書なしで計画する"}) {
				t.Errorf("explanation options = %v %v", ids, labels)
			}
			if len(hs.SpecDraftQuestionList) != len(tc.questions) {
				t.Errorf("question list = %d, want %d", len(hs.SpecDraftQuestionList), len(tc.questions))
			}
		})
	}
}

func TestHoldSpecDraft_ExplanationMentionsWhatTheSupervisorDecided(t *testing.T) {
	t.Parallel()
	f, id, runID := shDrafting(t, SpecDraftStateRunning, 1)
	shRaise(t, f, runID, id, specDraftHold{Reason: SpecDraftHoldQuestion, Questions: shTitled("一つ目"), SupervisorAnswered: 2})
	hs := wantSourceTitle(t, f.s, "一つ目")
	want := "仕様の下書きに、あなたに決めてほしい点が 1 件残りました。ほかの 2 件は AI が決めました。課題の詳細の「AI が決めたこと」で読めます。"
	if hs.Explanation == nil || hs.Explanation.Happened != want {
		t.Errorf("happened = %+v", hs.Explanation)
	}
}

// 読む文が 1 件も無い問いでも、説明を残す（新しい見せ方の印は、説明が保存されているかだけ）。
func TestHoldSpecDraft_ExplanationIsSavedWithoutOwnerText(t *testing.T) {
	t.Parallel()
	f, id, runID := shDrafting(t, SpecDraftStateRunning, 1)
	shRaise(t, f, runID, id, specDraftHold{Reason: SpecDraftHoldQuestion, Questions: shQuestions()})
	hs := wantSourceTitle(t, f.s, shFixedTitle)
	if hs.Explanation == nil || len(hs.SpecDraftQuestionList) != 2 {
		t.Fatalf("hold = %+v", hs)
	}
}

// 上限に達した保留と失敗の保留には、この段では説明を残さない（いまの見せ方のまま）。
func TestHoldSpecDraft_LimitAndFailedHoldsKeepNoExplanation(t *testing.T) {
	t.Parallel()
	t.Run("上限", func(t *testing.T) {
		t.Parallel()
		f, id, runID := shDrafting(t, SpecDraftStateRunning, SpecDraftMaxAttempts)
		shRaise(t, f, runID, id, specDraftHold{Reason: SpecDraftHoldAttemptLimit, Questions: shTitled("題", "題2")})
		hs := wantSourceTitle(t, f.s, "回数の上限に達した下書きをどう扱うか")
		if hs.Explanation != nil || hs.SpecDraftQuestionList != nil || hs.SpecDraftQuestions == nil {
			t.Errorf("hold = %+v", hs)
		}
	})
	t.Run("失敗", func(t *testing.T) {
		t.Parallel()
		f, id, runID := shDrafting(t, SpecDraftStateRunning, 1)
		shRaise(t, f, runID, id, specDraftHold{Reason: SpecDraftHoldFailed, Detail: "失敗した"})
		hs, err := f.s.ListUnansweredHolds(context.Background())
		if err != nil || len(hs) != 1 || hs[0].Explanation != nil || hs[0].SpecDraftQuestionList != nil {
			t.Errorf("holds = %+v err = %v", hs, err)
		}
	})
}

// 説明の無い前からある保留は、問いの一覧を持たない（説明の列は NULL のまま書き換わらない）。
func TestListUnansweredHolds_OldSpecDraftHoldHasNoQuestionList(t *testing.T) {
	t.Parallel()
	f, id, runID := shDrafting(t, SpecDraftStateRunning, 1)
	shRaise(t, f, runID, id, specDraftHold{Reason: SpecDraftHoldQuestion, Questions: shTitled("題")})
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE hold SET explanation = NULL`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	hs, err := f.s.ListUnansweredHolds(context.Background())
	if err != nil || len(hs) != 1 || hs[0].Explanation != nil || hs[0].SpecDraftQuestionList != nil || hs[0].SpecDraftQuestions == nil || *hs[0].SpecDraftQuestions != 1 {
		t.Errorf("holds = %+v err = %v", hs, err)
	}
}

// フローが書き出す形の問いから、下書きづくりの終わりの処理を通って、保留の見出し・説明・問いの一覧までを通す。
func TestFinishSpecDraft_FlowFactsReachTheHoldHeadingAndQuestionList(t *testing.T) {
	t.Parallel()
	f := sfStart(t, SpecDraft{})
	d := f.finish(t, sfOut(ContractStateSucceeded, flowFactsQuestions))
	if d.Status != StatusAwaitingHuman || d.SpecDraft.HoldReason == nil || *d.SpecDraft.HoldReason != SpecDraftHoldQuestion {
		t.Fatalf("status = %s spec_draft = %+v", d.Status, d.SpecDraft)
	}
	hs := wantSourceTitle(t, f.s, "取り消しの効く範囲")
	if hs.Explanation == nil || hs.Explanation.Title != "取り消しの効く範囲" || len(hs.Explanation.Options) != 3 {
		t.Fatalf("explanation = %+v", hs.Explanation)
	}
	if len(hs.SpecDraftQuestionList) != 1 || hs.SpecDraftQuestionList[0].OwnerText == nil || hs.SpecDraftQuestionList[0].Question != "どうするか" {
		t.Fatalf("question list = %+v", hs.SpecDraftQuestionList)
	}
}
