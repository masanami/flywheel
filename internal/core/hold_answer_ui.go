package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// このファイルは、画面のボタン（経路 ui・本人確認 none）で受ける、選ぶだけの回答の規則を持つ: 選択肢ごとの「ボタンで選べるか」・保留の照合の値・
// 経路 ui の回答の限り（回答の書き込みの中で強制する）。経路 cli・chat の回答には効かない。

// holdOptionButtonOK は、保留の理由 reason の選択肢 optionID を、画面のボタンで選べるか。保留の理由と選択肢の識別だけで決め、選択肢の文は読まない。
// 選べないのは、足す依頼の保留（上限を超える足す依頼）の「足す」（上限が上がる）と「計画を作り直す」（範囲が変わる）、委譲の止まりの保留の
// 「計画を作り直す」だけ。
// 計画が一部だけのときの分けるかの保留（plan_split）の「分ける」も選べない（残りの課題を作らずに押すと、何も分けないまま計画の作り直しへ進むため。
// 対話の欄で伝える）。「分けずに全部をこの課題で扱う」は選べる。
// 分類のときの分けるかの保留（理由を持たない）はどれも選べる。その split は元の課題の取り下げを伴うが、取り下げを伴う回答をボタンで受けない
// 決まりの例外。
func holdOptionButtonOK(reason holdReason, optionID string) bool {
	if reason == holdReasonPlanSplit {
		return optionID != planSplitOptionSplit
	}
	if reason == holdReasonContractStopped || reason == holdReasonFailureLimit {
		return optionID != failureOptionReplan // 計画の作り直しは画面から受けない
	}
	if reason != holdReasonTaskAddOverLimit {
		return true
	}
	return optionID != taskAddOptionAdd && optionID != taskAddOptionReplan
}

// holdButtonReason は、ボタンで選べるかを決める理由。連続失敗の上限の保留は理由を行に書かないので、止まり方から補う。
func holdButtonReason(reason, stopKind string) holdReason {
	if reason == "" && StopKind(stopKind) == StopKindDelegateStopped {
		return holdReasonFailureLimit
	}
	return holdReason(reason)
}

// holdOptionButtons は opts と同じ並びの、選択肢ごとの「ボタンで選べるか」。
func holdOptionButtons(reason holdReason, opts []HoldOption) []bool {
	out := make([]bool, len(opts))
	for i, o := range opts {
		out[i] = holdOptionButtonOK(reason, o.ID)
	}
	return out
}

// holdCheckValue は保留の照合の値。問いの文と、選択肢（識別・見出し・説明）と、識別なしの回答を断るかから作る。どれかが変われば値が変わる。
// 作り方はここに閉じ、呼び出し側は受けた値をそのまま返す。保存しない（保留の行からその場で作る）。
func holdCheckValue(question string, opts []HoldOption, required bool) string {
	return holdCheckValueWithQuestions(question, opts, required, nil)
}

// specQuestionsForCheck は、保留の照合の値へ入れる下書きの問いを返す。問いごとの答えを受ける下書きの保留（理由が問いか、
// 選択肢 answer を持つ回数の上限の保留。opts は保留の選択肢）のときだけ、記録の問いの JSON（無ければ空の一覧）を読んで返し、
// それ以外は nil（ほかの保留の照合の値を変えない。前からある上限の保留も変えない）。
func specQuestionsForCheck(draftReason, draftQuestions sql.NullString, opts []HoldOption) ([]SpecDraftQuestion, error) {
	if !draftReason.Valid || !specDraftHoldTakesAnswers(SpecDraftHoldReason(draftReason.String), opts) {
		return nil, nil
	}
	qs := []SpecDraftQuestion{}
	if draftQuestions.Valid && draftQuestions.String != "" {
		if err := json.Unmarshal([]byte(draftQuestions.String), &qs); err != nil {
			return nil, fmt.Errorf("spec_draft questions: %w", err)
		}
	}
	return qs, nil
}

// holdCheckValueWithQuestions は holdCheckValue に、下書きの問いの保留の問いごとの全文・選択肢・おすすめ・題名・読む文を含める。
// specQuestions が nil のときの値は holdCheckValue と同じ（ほかの保留の値は前と変わらない）。
func holdCheckValueWithQuestions(question string, opts []HoldOption, required bool, specQuestions []SpecDraftQuestion) string {
	if opts == nil {
		opts = []HoldOption{}
	}
	var sq *[]SpecDraftQuestion
	if specQuestions != nil {
		sq = &specQuestions
	}
	b, _ := json.Marshal(struct {
		Question      string               `json:"q"`
		Options       []HoldOption         `json:"o"`
		Required      bool                 `json:"r"`
		SpecQuestions *[]SpecDraftQuestion `json:"sq,omitempty"`
	}{question, opts, required, sq})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// checkUIAnswer は、経路 ui の回答の限りを、回答の書き込みの中（保留がまだ開いている間）で確かめる。何も書かない。誤りの種類:
//   - ErrValidation: 保留の識別が H-<番号>の形でない・照合の値が空・計画を作り直す指定・選択肢の識別が無い・添え書きが空でない・保留に無い識別
//   - ErrNotFound: その課題に無い保留
//   - ErrConflict: 保留が閉じていた・照合の値がいまの値と違う（問いか選択肢が、読んだ後に変わった）
//   - ErrVerificationRejected: 選択肢を持たない保留・ボタンで選べない選択肢（経路で受けない操作）
func checkUIAnswer(ctx context.Context, tx *sql.Tx, cid int64, req AnswerRequest) error {
	n, ok := parseHoldID(req.HoldID)
	if !ok {
		return fmt.Errorf("%w: a hold must be given as H-<number>", ErrValidation)
	}
	if req.HoldCheck == "" {
		return fmt.Errorf("%w: the check value of the hold is required", ErrValidation)
	}
	var question string
	var raw, reason, stopKind, answered, closed, draftReason, draftQs sql.NullString
	var required int
	if err := tx.QueryRowContext(ctx, `SELECT h.question, h.options, h.option_required, h.reason, h.stop_kind, h.answered_at, h.closed_at, s.hold_reason, s.questions
		FROM hold h LEFT JOIN spec_draft s ON s.hold_id = h.id WHERE h.id = ? AND h.challenge_id = ?`, n, cid).
		Scan(&question, &raw, &required, &reason, &stopKind, &answered, &closed, &draftReason, &draftQs); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if answered.Valid || closed.Valid {
		return ErrConflict
	}
	var rp *string
	if raw.Valid {
		rp = &raw.String
	}
	opts, err := parseHoldOptions(rp)
	if err != nil {
		return err
	}
	specQs, err := specQuestionsForCheck(draftReason, draftQs, opts)
	if err != nil {
		return err
	}
	if holdCheckValueWithQuestions(question, opts, required == 1, specQs) != req.HoldCheck {
		return ErrConflict
	}
	if err := checkUIAnswerItems(req, specQs); err != nil {
		return err
	}
	if len(opts) == 0 {
		return fmt.Errorf("%w: a hold without options cannot be answered from the screen", ErrVerificationRejected)
	}
	if req.Replan {
		return fmt.Errorf("%w: a screen answer cannot ask for a replan", ErrValidation)
	}
	if req.Option == "" {
		return fmt.Errorf("%w: a screen answer needs an option", ErrValidation)
	}
	if strings.TrimSpace(req.Answer) != "" {
		return fmt.Errorf("%w: a screen answer cannot carry a note", ErrValidation)
	}
	for _, o := range opts {
		if o.ID != req.Option {
			continue
		}
		if !holdOptionButtonOK(holdButtonReason(reason.String, stopKind.String), o.ID) {
			return fmt.Errorf("%w: this option cannot be chosen from the screen", ErrVerificationRejected)
		}
		return nil
	}
	return fmt.Errorf("%w: option %q is not one of this hold's options", ErrValidation, EscapeControl(req.Option, false))
}

// checkUIAnswerItems は、画面の回答の問いごとの答え items を確かめる（何も書かない）。items が無い（nil）なら何も確かめない。
// 受けるのは、下書きの問いの保留（specQs が nil でない）で、選択肢が answer のときの、問いの番号と選択肢の番号の組だけ。
// 空の items・文の答え・選択肢の無い答え・無い問いの番号・無い選択肢の番号・同じ問いの重複・それ以外の保留・answer でない選択肢は ErrValidation。
func checkUIAnswerItems(req AnswerRequest, specQs []SpecDraftQuestion) error {
	if req.Items == nil {
		return nil
	}
	if specQs == nil {
		return fmt.Errorf("%w: %w", ErrValidation, ErrSpecAnswersNotAccepted)
	}
	if req.Option != specDraftOptionAnswer {
		return fmt.Errorf("%w: answers per question can only be given with the option %s", ErrValidation, specDraftOptionAnswer)
	}
	if len(req.Items) == 0 {
		return fmt.Errorf("%w: the answers per question are empty", ErrValidation)
	}
	seen := map[int64]bool{}
	for _, it := range req.Items {
		if it.Text != nil || it.Choice == nil {
			return fmt.Errorf("%w: a screen answer takes only a choice number for each question", ErrValidation)
		}
		if it.Question < 1 || it.Question > int64(len(specQs)) {
			return fmt.Errorf("%w: no such question Q%d", ErrValidation, it.Question)
		}
		if seen[it.Question] {
			return fmt.Errorf("%w: Q%d is answered twice", ErrValidation, it.Question)
		}
		seen[it.Question] = true
		if *it.Choice < 1 || *it.Choice > int64(len(specQs[it.Question-1].Options)) {
			return fmt.Errorf("%w: choice %d is out of range for Q%d", ErrValidation, *it.Choice, it.Question)
		}
	}
	return nil
}
