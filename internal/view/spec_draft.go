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
	// Kind は要素の種類（答えか添え書き）。
	Kind     string `json:"kind"`
	Question string `json:"question"`
}

// SpecDraftBasis は答えの根拠の場所。
type SpecDraftBasis struct {
	Locator string `json:"locator"`
	Path    string `json:"path"`
}

// SpecDraftQuestion は spec_draft.questions[] の要素。
type SpecDraftQuestion struct {
	Options  []SpecDraftOption `json:"options"`
	Question string            `json:"question"`
	Reason   string            `json:"reason"`
	// Recommended は推奨の選択肢の、1 から数えた位置。
	Recommended int `json:"recommended"`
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
	questions := make([]SpecDraftQuestion, 0, len(d.Questions))
	for _, q := range d.Questions {
		options := make([]SpecDraftOption, 0, len(q.Options))
		for _, o := range q.Options {
			options = append(options, SpecDraftOption{Label: o.Label})
		}
		questions = append(questions, SpecDraftQuestion{Options: options, Question: q.Question, Reason: q.Reason, Recommended: q.Recommended})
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
		out = append(out, SpecDraftAnswer{Answer: a.Answer, Attempt: a.Attempt, Basis: basis, By: a.By, Kind: string(a.Kind), Question: a.Question})
	}
	return out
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
