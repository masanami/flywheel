package core

import (
	"fmt"
	"strings"
)

// SpecDraftAnswersSectionLabel は J2 の入力の区画「下書きづくりの答え」の見出し。
// 仕様の下書きづくりで答えた問いと、オーナーの添え書きを、答えた者つきで渡す（docs/features/plan-approval-summary.md §8.2・8.3）。
const SpecDraftAnswersSectionLabel = "下書きづくりの答え"

// formatSpecDraftAnswersSection は下書きづくりの記録の答えと添え書きを、記録された順に全部、区画の本文にする。
// 答えも添え書きも無い課題と、下書きづくりの記録が無い課題（d が nil）では空を返し、区画を作らない。
// 答えは問い・答え・答えた者（オーナーかスーパーバイザー）を、添え書きはオーナーの添え書きとして出す。
// 知らない答えた者は、オーナーと書かず値をそのまま出す。
func formatSpecDraftAnswersSection(d *SpecDraft) string {
	if d == nil || len(d.Answers) == 0 {
		return ""
	}
	var b strings.Builder
	for _, a := range d.Answers {
		if a.Kind == SpecDraftAnswerKindNote {
			fmt.Fprintf(&b, "- オーナーの添え書き: %s\n", a.Answer)
			continue
		}
		fmt.Fprintf(&b, "- 問い: %s\n  答え: %s\n  答えた者: %s\n", a.Question, a.Answer, specDraftAnswererLabel(a.By))
	}
	return strings.TrimRight(b.String(), "\n")
}

// specDraftAnswererLabel は答えた者の記録の値を区画の言葉にする。知らない値はそのまま出す。
func specDraftAnswererLabel(by string) string {
	switch by {
	case specDraftAnsweredByOwner:
		return "オーナー"
	case supervisorActorName:
		return "スーパーバイザー"
	default:
		return by
	}
}
