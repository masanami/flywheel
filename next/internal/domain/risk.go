package domain

import (
	"slices"
	"strings"
)

// 修正の上限に達しても指摘が残ったとき、利用者がその版の残存リスクを受け入れて完了できる条件を置く。
// 受け入れても、レビューの結果と SV の判断は書き換えない。

// AnswerAccept は「残存リスクを受け入れて完了」の選択肢。推奨（approve）や見送り（reject）とは別の値にする。
const AnswerAccept = "accept-risk"

// Risk は、直さずに残る指摘と、今回直すと判断した理由。
type Risk struct {
	ID        string `json:"id"` // Finding.ID
	Title     string `json:"title"`
	Where     string `json:"where"`
	Condition string `json:"condition"`
	Impact    string `json:"impact"`
	Now       string `json:"now,omitempty"` // 再提出のレビューで確かめ直したこと
	Reason    string `json:"reason"`
	By        string `json:"by"` // 今回直すと判断した者: sv|user
}

// Acceptance は、残存リスクを受け入れた判断の記録。
type Acceptance struct {
	Decision   string `json:"decision"`
	RunID      string `json:"runId"`
	Revision   string `json:"revision"`
	Delegation int    `json:"delegation"`
	Review     string `json:"review"` // 指摘を報告したレビューの証拠
	Judge      string `json:"judge"`  // 指摘への SV の判断の証拠
	Risks      []Risk `json:"risks"`
	By         string `json:"by"` // user
	Note       string `json:"note,omitempty"`
	At         int64  `json:"at"`
}

// DeveloperOf は、提出版を作った試行。
func DeveloperOf(r Run, attempts []Attempt) (dev Attempt) {
	for _, a := range attempts {
		if a.Role == RoleDevelop && a.Status == AttemptOK && a.Round == r.Submitted-1 {
			dev = a
		}
	}
	return dev
}

// ResidualRisks は、いまの提出版で受け入れの対象になる指摘と、受け入れて完了にできない理由。
// 必須の証拠・版・委譲は、通常の完了と同じものを求める。害のある問題と、確かめられていない問題は、
// 前に利用者が後回しにしたものでも、残っていれば受け入れの対象にしない。
func ResidualRisks(f CompletionFacts) (risks []Risk, blocks []string) {
	r := f.Run
	for _, m := range missingProof(f) {
		blocks = append(blocks, m+"が足りません")
	}
	if n := len(r.Submissions); n == 0 || r.Submissions[n-1].Revision != r.Revision {
		blocks = append(blocks, "固定した提出版と、完了にする版が一致しません")
	} else if d := f.Request.Delegation; d != nil {
		if hits := ProtectedHits(r.Submissions[n-1].Files, d.Protected, r.AllowedNow()); len(hits) > 0 {
			blocks = append(blocks, "認められていない場所の変更があります: "+strings.Join(hits, "、"))
		}
	}
	review := Find(f.Evidence, r, EvidenceReview)
	if review == nil {
		return nil, blocks
	}
	j := JudgeOf(f.Evidence, r, *review)
	if j == nil {
		return nil, append(blocks, "レビューの指摘への SV の判断がありません")
	}
	calls, _ := Judge(review.Findings, j.Calls)
	for i, c := range calls {
		x := review.Findings[i]
		if touches := union(x.Touches, c.Touches); len(touches) > 0 {
			blocks = append(blocks, "「"+x.Title+"」に、受け入れられない問題（"+touchNames(touches)+"）が残っています")
		}
		if x.State == Unknown {
			blocks = append(blocks, "「"+x.Title+"」が直ったかを確かめられていません")
		}
		switch c.Outcome {
		case ActAsk:
			blocks = append(blocks, "「"+x.Title+"」を今回直すかの判断が決まっていません")
		case ActNow:
			risks = append(risks, Risk{ID: x.ID, Title: x.Title, Where: x.Where, Condition: x.Condition, Impact: x.Impact, Now: x.Now, Reason: c.Reason, By: c.By})
		}
	}
	if len(risks) == 0 {
		blocks = append(blocks, "受け入れの対象になる指摘がありません")
	}
	return risks, blocks
}

// RiskAccepted は、残っている指摘のすべてを、いまの版・委譲・SV の判断について利用者が受け入れたか。
func RiskAccepted(f CompletionFacts) bool {
	a := f.Run.Accepted
	if a == nil || a.By != "user" || a.RunID != f.Run.ID || a.Revision != f.Run.Revision || a.Delegation != f.Run.Delegation {
		return false
	}
	review := Find(f.Evidence, f.Run, EvidenceReview)
	if review == nil || review.ID != a.Review {
		return false
	}
	if j := JudgeOf(f.Evidence, f.Run, *review); j == nil || j.ID != a.Judge {
		return false
	}
	risks, blocks := ResidualRisks(f)
	return len(blocks) == 0 && slices.Equal(risks, a.Risks)
}
