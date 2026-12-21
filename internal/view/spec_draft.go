package view

import "github.com/masanami/flywheel/internal/core"

// SpecDraft は課題の詳細の spec_draft（下書きづくりの記録）。
type SpecDraft struct {
	Answers  []SpecDraftAnswer `json:"answers"`
	Attempts int               `json:"attempts"`
	BasePath *string           `json:"base_path"`
	// HoldID は開いている下書きづくりの保留の表示用の ID、HoldReason はその理由。保留が無ければどちらも null。
	HoldID      *string             `json:"hold_id"`
	HoldReason  *string             `json:"hold_reason"`
	MaxAttempts int                 `json:"max_attempts"`
	Path        string              `json:"path"`
	Questions   []SpecDraftQuestion `json:"questions"`
	Reason      string              `json:"reason"`
	Repo        string              `json:"repo"`
	State       string              `json:"state"`
}

// SpecDraftAnswer は spec_draft.answers[] の要素。
type SpecDraftAnswer struct {
	Answer  string           `json:"answer"`
	Attempt int              `json:"attempt"`
	Basis   []SpecDraftBasis `json:"basis"`
	// By は答えた者。知らない値もそのまま出す。
	By string `json:"by"`
	// ChoiceEffect・ChoiceName は選んだ選択肢の読む文の結果と短い名前。無ければ null。
	ChoiceEffect *string `json:"choice_effect"`
	ChoiceName   *string `json:"choice_name"`
	// Kind は要素の種類（答えか添え書き）。
	Kind     string `json:"kind"`
	Question string `json:"question"`
	// Title は答えた問いの題名。記録に無ければ null。
	Title *string `json:"title"`
}

// SpecDraftBasis は答えの根拠の場所。
type SpecDraftBasis struct {
	Locator string `json:"locator"`
	Path    string `json:"path"`
}

// SpecDraftQuestion は spec_draft.questions[] の要素。
type SpecDraftQuestion struct {
	// OwnerText は利用者の言葉で書いた読む文。使えなかった・無いときは null（全文で出す）。
	OwnerText *SpecOwnerText    `json:"owner_text"`
	Options   []SpecDraftOption `json:"options"`
	// OwnerTextUnusedReason は読む文を使わなかった理由（1 行）。無ければ null。
	OwnerTextUnusedReason *string `json:"owner_text_unused_reason"`
	Question              string  `json:"question"`
	Reason                string  `json:"reason"`
	// Recommended は推奨の選択肢の、1 から数えた位置。
	Recommended int `json:"recommended"`
	// Title は問いの題名。無ければ null。
	Title *string `json:"title"`
}

// SpecOwnerText は問いの読む文。Options は全文の選択肢と同じ件数・同じ並び。
type SpecOwnerText struct {
	Now               string                `json:"now"`
	Options           []SpecOwnerTextOption `json:"options"`
	RecommendedReason string                `json:"recommended_reason"`
	Why               string                `json:"why"`
}

// SpecOwnerTextOption は読む文の選択肢。DecisionChange は以前の決定を変える選択肢だけが持ち、無ければ null。
type SpecOwnerTextOption struct {
	DecisionChange *string `json:"decision_change"`
	Effect         string  `json:"effect"`
	Name           string  `json:"name"`
}

// SpecDraftOption は問いの選択肢。
type SpecDraftOption struct {
	Label string `json:"label"`
}

// fromSpecDraft は下書きづくりの記録を変換する（記録が無ければ nil。一覧は空でも `[]`）。
func fromSpecDraft(d *core.SpecDraft) *SpecDraft {
	if d == nil {
		return nil
	}
	questions := fromSpecDraftQuestions(d.Questions)
	if questions == nil {
		questions = []SpecDraftQuestion{}
	}
	var holdReason *string
	if d.HoldReason != nil {
		r := string(*d.HoldReason)
		holdReason = &r
	}
	return &SpecDraft{
		Answers: fromSpecDraftAnswers(d.Answers), Attempts: d.Attempts, BasePath: d.BasePath, HoldID: d.HoldID, HoldReason: holdReason,
		MaxAttempts: core.SpecDraftMaxAttempts, Path: d.Path, Questions: questions, Reason: d.Reason, Repo: d.Repo, State: string(d.State),
	}
}

// fromSpecDraftAnswers は答えの一覧を変換する（空でも `[]`）。課題の詳細と計画の承認の要約が同じ形で出す。
func fromSpecDraftAnswers(as []core.SpecDraftAnswer) []SpecDraftAnswer {
	out := make([]SpecDraftAnswer, 0, len(as))
	for _, a := range as {
		basis := make([]SpecDraftBasis, 0, len(a.Basis))
		for _, b := range a.Basis {
			basis = append(basis, SpecDraftBasis{Locator: b.Locator, Path: b.Path})
		}
		out = append(out, SpecDraftAnswer{Answer: a.Answer, Attempt: a.Attempt, Basis: basis, By: a.By, Kind: string(a.Kind), Question: a.Question, Title: nonEmptyPtr(a.Title), ChoiceName: nonEmptyPtr(a.ChoiceName), ChoiceEffect: nonEmptyPtr(a.ChoiceEffect)})
	}
	return out
}

// nonEmptyPtr は、空でない文字列の指す先を返す（空なら nil＝JSON の null）。
func nonEmptyPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// fromSpecOwnerText は読む文を変換する（無ければ nil）。
func fromSpecOwnerText(t *core.SpecOwnerText) *SpecOwnerText {
	if t == nil {
		return nil
	}
	options := make([]SpecOwnerTextOption, 0, len(t.Options))
	for _, o := range t.Options {
		options = append(options, SpecOwnerTextOption{DecisionChange: o.DecisionChange, Effect: o.Effect, Name: o.Name})
	}
	return &SpecOwnerText{Now: t.Now, Options: options, RecommendedReason: t.RecommendedReason, Why: t.Why}
}

// fromSpecDraftQuestions は問いの一覧を変換する（nil なら nil。空でない一覧も空の一覧もそのまま）。
func fromSpecDraftQuestions(qs []core.SpecDraftQuestion) []SpecDraftQuestion {
	if qs == nil {
		return nil
	}
	questions := make([]SpecDraftQuestion, 0, len(qs))
	for _, q := range qs {
		options := make([]SpecDraftOption, 0, len(q.Options))
		for _, o := range q.Options {
			options = append(options, SpecDraftOption{Label: o.Label})
		}
		questions = append(questions, SpecDraftQuestion{Options: options, Question: q.Question, Reason: q.Reason, Recommended: q.Recommended,
			Title: nonEmptyPtr(q.Title), OwnerText: fromSpecOwnerText(q.OwnerText), OwnerTextUnusedReason: nonEmptyPtr(q.OwnerTextUnusedReason)})
	}
	return questions
}

// SpecDraftRound は課題の詳細の spec_rounds[] の要素（下書きづくりの 1 回の実行の、問いにしなかった点と 2 人目の批評の記録）。
type SpecDraftRound struct {
	// Attempt は何回目の下書きか。
	Attempt int `json:"attempt"`
	// SecondCritique は 2 人目の批評の記録。批評が走っていなければ null。
	SecondCritique *SpecSecondCritique `json:"second_critique"`
	// Unasked は問いにしなかった点。UnaskedUnreadable は、記録の形が壊れていて読めなかったとき true。
	Unasked           []SpecUnaskedPoint `json:"unasked"`
	UnaskedUnreadable bool               `json:"unasked_unreadable"`
}

// SpecSecondCritique は 2 人目の批評をした AI の記録。
type SpecSecondCritique struct {
	// Reasons は代えた理由（結果の種類の名前）。代えなければ []。
	Reasons []string `json:"reasons"`
	// Replaced は別の会社の AI が使えず代わりの批評で行った回数、Rounds は 2 人目の批評が走った回数。
	Replaced int `json:"replaced"`
	Rounds   int `json:"rounds"`
	// Text は読む人に見せる 1 文。
	Text string `json:"text"`
}

// SpecUnaskedPoint は問いにしなかった点 1 件。
type SpecUnaskedPoint struct {
	Kind string `json:"kind"`
	// KindLabel は種類の表示の語（書き方・実装する AI に任せる点・軽い指摘）。
	KindLabel string `json:"kind_label"`
	Note      string `json:"note"`
	Point     string `json:"point"`
	Section   string `json:"section"`
}

// fromSpecDraftRounds は下書きづくりの実行ごとの記録を変換する（空でも `[]`）。
func fromSpecDraftRounds(rs []core.SpecDraftRound) []SpecDraftRound {
	out := make([]SpecDraftRound, 0, len(rs))
	for _, r := range rs {
		points := make([]SpecUnaskedPoint, 0, len(r.Unasked))
		for _, p := range r.Unasked {
			points = append(points, SpecUnaskedPoint{Kind: string(p.Kind), KindLabel: p.Kind.Label(), Note: p.Note, Point: p.Point, Section: p.Section})
		}
		var sc *SpecSecondCritique
		if r.SecondCritique != nil {
			sc = &SpecSecondCritique{Reasons: append([]string{}, r.SecondCritique.Reasons...), Replaced: r.SecondCritique.Replaced, Rounds: r.SecondCritique.Rounds, Text: r.SecondCritique.Text}
		}
		out = append(out, SpecDraftRound{Attempt: r.Attempt, SecondCritique: sc, Unasked: points, UnaskedUnreadable: r.UnaskedUnreadable})
	}
	return out
}
