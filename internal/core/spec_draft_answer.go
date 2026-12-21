package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// このファイルは、下書きづくりの保留への回答の規則（問いごとの答えと添え書きの検査と組み立て・選択肢ごとの記録と課題の書き換え）を持つ。
// どの保留かは下書きづくりの記録の保留の理由で見分ける。書き込みは、保留への回答（ExecuteAnswer）のトランザクションの中で行う。

// specDraftAnsweredByOwner は答えの一覧の、オーナーの答えの by の値。
const specDraftAnsweredByOwner = "owner"

// MaxSpecDraftNoteRunes は、記録に残す添え書きの長さの上限（コードポイント）。
const MaxSpecDraftNoteRunes = 2000

const (
	// specDraftDoneByOwner は、オーナーが選択肢 proceed で進めた（spec_draft_done の detail）。
	specDraftDoneByOwner = "owner"
	// specDraftSkippedByAnswer は、選択肢 skip の回答で省いた（spec_draft_skipped の detail）。
	specDraftSkippedByAnswer = "answer"
)

var (
	// ErrSpecAnswersNotAccepted は、問いごとの答えを渡した回答の相手が、下書きの問いの保留でないこと（保留を決められないときを含む）。
	ErrSpecAnswersNotAccepted = errors.New("answers per question are accepted only for a spec draft question hold")
	// ErrSpecQuestionNeedsOption は、計画の承認待ちでない課題の下書きの問いの保留へ、計画の問いへの答えを渡したこと。
	ErrSpecQuestionNeedsOption = errors.New("the open spec draft question hold is answered with the option " + specDraftOptionAnswer)
)

// specDraftOfHold は、保留 holdID が課題 cid の下書きづくりの保留なら記録を返し、そうでなければ nil を返す。
// 返す記録の HoldReason は nil でない。
func specDraftOfHold(ctx context.Context, tx *sql.Tx, cid, holdID int64) (*SpecDraft, error) {
	d, err := loadSpecDraft(ctx, tx, cid)
	if err != nil || d == nil || d.HoldID == nil || *d.HoldID != formatHoldID(holdID) || d.HoldReason == nil {
		return nil, err
	}
	return d, nil
}

// requireSpecQuestionHold は、問いごとの答え items があるとき、回答の相手 d が、問いごとの答えを受ける下書きの保留
// （問いの保留と、選択肢 answer を持つ回数の上限の保留。opts は保留の選択肢）であることを確かめる。
func requireSpecQuestionHold(d *SpecDraft, opts []HoldOption, items []PlanAnswerItem) error {
	if len(items) > 0 && (d == nil || !specDraftHoldTakesAnswers(*d.HoldReason, opts)) {
		return fmt.Errorf("%w: %w", ErrValidation, ErrSpecAnswersNotAccepted)
	}
	return nil
}

// specDraftReply は、下書きづくりの保留への回答で、記録に足す中身。
type specDraftReply struct {
	// Answers は問いごとの答え（選択肢 answer のときだけ）。Note は添え書き（無ければ nil）。
	Answers []SpecDraftAnswer
	Note    *SpecDraftAnswer
	// Changed は推奨と違う答えにした問いの番号（小さい順。無ければ nil）。
	Changed []int64
	// BaseSHA256 is the current original when the owner explicitly proceeds with a Codex draft.
	BaseSHA256 string
}

// entries は答えの一覧の後ろへ足す要素（問いごとの答え、添え書きの順）。
func (r specDraftReply) entries() []SpecDraftAnswer {
	out := slices.Clone(r.Answers)
	if r.Note != nil {
		out = append(out, *r.Note)
	}
	return out
}

const (
	specDraftChangedAnswerPrefix = "問いに答えた（推奨と違う答え: "
	specDraftChangedAnswerSuffix = "）"
)

// SpecDraftChangedQuestions は、保留に記録された回答の文 answer が、推奨と違う答えを含めた下書きの問いへの回答の見出し
// （specDraftChangedAnswerText の形）で始まるとき、違う答えにした問いの番号の並び（例: "Q1・Q3"）を返す。そうでなければ false。
func SpecDraftChangedQuestions(answer string) (string, bool) {
	rest, ok := strings.CutPrefix(answer, specDraftChangedAnswerPrefix)
	if !ok {
		return "", false
	}
	which, _, ok := strings.Cut(rest, specDraftChangedAnswerSuffix)
	if !ok || which == "" {
		return "", false
	}
	return which, true
}

// specDraftChangedAnswerText は、推奨と違う答え（問いの番号 changed。小さい順）をしたときの、回答の文の見出し。
func specDraftChangedAnswerText(changed []int64) string {
	numbers := make([]string, len(changed))
	for i, n := range changed {
		numbers[i] = fmt.Sprintf("Q%d", n)
	}
	return specDraftChangedAnswerPrefix + strings.Join(numbers, "・") + specDraftChangedAnswerSuffix
}

// specDraftNote は、次の実行へ渡す添え書き note を答えの一覧の要素にする。空白だけなら nil、長さの上限を超えれば ErrValidation。
func specDraftNote(d *SpecDraft, note string) (*SpecDraftAnswer, error) {
	if strings.TrimSpace(note) == "" {
		return nil, nil
	}
	if n := utf8.RuneCountInString(note); n > MaxSpecDraftNoteRunes {
		return nil, fmt.Errorf("%w: the note is %d characters; the limit is %d", ErrValidation, n, MaxSpecDraftNoteRunes)
	}
	return &SpecDraftAnswer{Kind: SpecDraftAnswerKindNote, Attempt: d.Attempts, Answer: note, By: specDraftAnsweredByOwner,
		Basis: []SpecDraftBasis{}}, nil
}

// checkSpecDraftAnswer は、下書きづくりの保留（記録 d）へ選択肢 option（添え書き note）で答えてよいかを確かめる。何も書かない。
// 返す値は、記録に足す中身。添え書きを記録に足すのは、次の実行がある answer と retry だけ。
// proceed は下書きを読み、読めないか受入基準が 0 件なら ErrValidation。
func (s *Store) checkSpecDraftAnswer(d *SpecDraft, option, note string, items []PlanAnswerItem) (specDraftReply, error) {
	var reply specDraftReply
	if len(items) > 0 && option != specDraftOptionAnswer {
		return reply, fmt.Errorf("%w: answers per question can only be given with the option %s", ErrValidation, specDraftOptionAnswer)
	}
	var err error
	switch option {
	case specDraftOptionAnswer:
		if reply.Answers, reply.Changed, err = ownerSpecDraftAnswers(d, items); err != nil {
			return reply, err
		}
		if *d.HoldReason == SpecDraftHoldAttemptLimit {
			// 上限の後の答えは下書きを書き直さず、いまの下書きで計画へ進む。proceed と同じく、下書きを読めなければ断る。
			if _, err := readSpecCriteria(s.workspace, d.Path); err != nil {
				return reply, fmt.Errorf("%w: cannot proceed with the draft: %s", ErrValidation, err.Error())
			}
		}
		reply.Note, err = specDraftNote(d, note)
	case specDraftOptionRetry:
		reply.Note, err = specDraftNote(d, note)
	case specDraftOptionProceed:
		if _, err := readSpecCriteria(s.workspace, d.Path); err != nil {
			// 仕様の文書を読めない誤りの種類は引き継がない（回答の検査の誤りとして返す）。
			return reply, fmt.Errorf("%w: cannot proceed with the draft: %s", ErrValidation, err.Error())
		}
	case specDraftOptionSkip:
	default:
		return reply, fmt.Errorf("%w: unknown option %q for a spec draft hold", ErrValidation, EscapeControl(option, false))
	}
	return reply, err
}

// ownerSpecDraftAnswers は残った問いの全部への、オーナーの答えを問いの並びの順に作る。items に無い問いの答えは、推奨の選択肢の見出し。
// changed は推奨と違う答え（推奨でない選択肢の番号か、文）にした問いの番号（小さい順）。
// 無い問いの番号・無い選択肢の番号・同じ問いへの 2 つの答え・番号と文の両方か無し・空の文は ErrValidation。
func ownerSpecDraftAnswers(d *SpecDraft, items []PlanAnswerItem) (answers []SpecDraftAnswer, changed []int64, err error) {
	given := map[int64]PlanAnswerItem{}
	for _, it := range items {
		if it.Question < 1 || it.Question > int64(len(d.Questions)) {
			return nil, nil, fmt.Errorf("%w: no such question Q%d", ErrValidation, it.Question)
		}
		if _, dup := given[it.Question]; dup {
			return nil, nil, fmt.Errorf("%w: Q%d is answered twice", ErrValidation, it.Question)
		}
		if (it.Choice == nil) == (it.Text == nil) {
			return nil, nil, fmt.Errorf("%w: Q%d needs either a choice or a text", ErrValidation, it.Question)
		}
		if it.Text != nil && strings.TrimSpace(*it.Text) == "" {
			return nil, nil, fmt.Errorf("%w: the text for Q%d is empty", ErrValidation, it.Question)
		}
		if n := len(d.Questions[it.Question-1].Options); it.Choice != nil && (*it.Choice < 1 || *it.Choice > int64(n)) {
			return nil, nil, fmt.Errorf("%w: choice %d is out of range for Q%d", ErrValidation, *it.Choice, it.Question)
		}
		given[it.Question] = it
	}
	answers = make([]SpecDraftAnswer, len(d.Questions))
	for i, q := range d.Questions {
		choice := int64(q.Recommended)
		var text *string
		if it, ok := given[int64(i+1)]; ok {
			if it.Choice != nil {
				choice = *it.Choice
			}
			text = it.Text
		}
		// 実行の回数は問いを出した後、次の実行を始めるまで変わらない。
		if text != nil || choice != int64(q.Recommended) {
			changed = append(changed, int64(i+1))
		}
		a := SpecDraftAnswer{Kind: SpecDraftAnswerKindAnswer, Attempt: d.Attempts, Question: q.Question, Title: q.Title, By: specDraftAnsweredByOwner,
			Basis: []SpecDraftBasis{}}
		if text != nil {
			a.Answer = *text
		} else {
			if choice < 1 || choice > int64(len(q.Options)) {
				return nil, nil, fmt.Errorf("core: spec draft question %d has no recommended option", i+1)
			}
			a.Answer = q.Options[choice-1].Label
			a.ChoiceName, a.ChoiceEffect = q.ownerChoice(choice)
		}
		answers[i] = a
	}
	return answers, changed, nil
}

// applySpecDraftAnswer は、下書きづくりの保留への回答を、記録と課題と作業ログへ書く（回答の遷移の書き込みの中で呼ぶ）。
// reply は checkSpecDraftAnswer が返した、足す中身。問いの一覧と実行の回数は変えない。
func applySpecDraftAnswer(ctx context.Context, tc *transitionCtx, d *SpecDraft, option string, reply specDraftReply) error {
	u := specDraftUpdate{State: SpecDraftStatePending, Attempts: d.Attempts, Questions: d.Questions,
		Answers: append(slices.Clone(d.Answers), reply.entries()...)}
	// 回数の上限の後の answer は、下書きを書き直さず、proceed と同じく記録を済みにして仕様の文書の場所を課題に書く。
	finishesDraft := option == specDraftOptionProceed || (option == specDraftOptionAnswer && specDraftAnswerEndsDraft(d))
	switch {
	case finishesDraft:
		u.State = SpecDraftStateDone
	case option == specDraftOptionSkip:
		u.State = SpecDraftStateSkipped
	}
	if err := updateSpecDraft(ctx, tc.tx, tc.id, u, tc.now); err != nil {
		return err
	}
	switch {
	case finishesDraft:
		path := d.Path
		tc.current.SpecPath = &path
		if d.BasePath != nil {
			tc.current.SpecBasePath = d.BasePath
		}
		return writeSpecDraftDone(ctx, tc.tx, tc.rec, tc.id, d, specDraftDoneByOwner, reply.BaseSHA256)
	case option == specDraftOptionSkip:
		return tc.rec.record("challenge", tc.id, ActivityActionSpecDraftSkipped, nil, map[string]any{"detail": specDraftSkippedByAnswer})
	}
	return nil
}

// specDraftAnswerEndsDraft は、記録 d の保留への選択肢 answer が、下書きを書き直さずに記録を済みにするか（回数の上限の保留のとき）。
func specDraftAnswerEndsDraft(d *SpecDraft) bool {
	return d.HoldReason != nil && *d.HoldReason == SpecDraftHoldAttemptLimit
}

// specDraftEndsWithBase は、記録 d への回答 option が、記録を済みにして置き換える元の版を確かめるものか（proceed と、上限の後の answer）。
func specDraftEndsWithBase(d *SpecDraft, option string) bool {
	return option == specDraftOptionProceed || (option == specDraftOptionAnswer && specDraftAnswerEndsDraft(d))
}

// writeSpecDraftDone は、記録 d を done にする書き込みの中で、課題の仕様の文書の場所を書き、作業ログ spec_draft_done（細目 detail）を
// 残す。仕様の文書の場所は、記録を done にするのと同じ書き込みの中だけで書く。置き換える元は、無ければ書かない。
func writeSpecDraftDone(ctx context.Context, tx *sql.Tx, rec *activityRecorder, cid int64, d *SpecDraft, detail, baseSHA256 string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE challenge SET spec_path = ?, spec_base_path = COALESCE(?, spec_base_path) WHERE id = ?`,
		d.Path, d.BasePath, cid); err != nil {
		return err
	}
	after := map[string]any{"detail": detail, "spec_path": d.Path}
	if baseSHA256 != "" {
		after[specBaseSHA256Fact] = baseSHA256
	}
	if d.BasePath != nil {
		after["spec_base_path"] = *d.BasePath
	}
	return rec.record("challenge", cid, ActivityActionSpecDraftDone, nil, after)
}

// specQuestionHoldOpen は課題 cid に、開いている下書きの問いの保留（回数の上限の後の、問いに答える保留を含む）があるか。
func specQuestionHoldOpen(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	d, err := loadSpecDraft(ctx, tx, cid)
	if err != nil || d == nil || d.HoldReason == nil {
		return false, err
	}
	if *d.HoldReason == SpecDraftHoldQuestion {
		return true, nil
	}
	if d.HoldID == nil {
		return false, nil
	}
	id, ok := parseHoldID(*d.HoldID)
	if !ok {
		return false, nil
	}
	opts, _, err := loadHoldOptionsOf(ctx, tx, id)
	if err != nil {
		return false, err
	}
	return specDraftHoldTakesAnswers(*d.HoldReason, opts), nil
}

// specDraftLimitAnswersNotReflected は、回数の上限の後の答えの前に置く、下書きに反映されていないことを示す 1 文。
const specDraftLimitAnswersNotReflected = "次の答えは、下書きにまだ反映されていません（回数の上限に達したため、下書きは書き直していません）。計画へ反映してください。"

// formatSpecDraftLimitAnswers は、記録 d の答えのうち、回数の上限の値の回数でオーナーが答えたもの（回数の上限の後の答え。
// それより前の答えは下書きへ反映済み）を、計画を作る判断点の「保留の記録」へ足す文にする。問いの全文・答え・読んだ選択肢の名前と結果・
// 添え書きを書き、先頭に「下書きにまだ反映されていない」事実を 1 文書く。該当する答えが無ければ空文字列。
func formatSpecDraftLimitAnswers(d *SpecDraft) string {
	if d == nil {
		return ""
	}
	var b strings.Builder
	for _, a := range d.Answers {
		if a.By != specDraftAnsweredByOwner || a.Attempt != SpecDraftMaxAttempts {
			continue
		}
		if b.Len() == 0 {
			b.WriteString(specDraftLimitAnswersNotReflected)
		}
		switch a.Kind {
		case SpecDraftAnswerKindAnswer:
			b.WriteString("\n問い: " + a.Question + "\n答え: " + a.Answer)
			if a.ChoiceName != "" {
				b.WriteString("\n選んだ選択肢: " + a.ChoiceName)
				if a.ChoiceEffect != "" {
					b.WriteString("（" + a.ChoiceEffect + "）")
				}
			}
		case SpecDraftAnswerKindNote:
			b.WriteString("\n添え書き: " + a.Answer)
		}
	}
	return b.String()
}
