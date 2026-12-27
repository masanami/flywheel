package work

import (
	"cmp"
	"slices"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// KeptFindings は、要求に残した、レビューの指摘の後続候補。採用した課題が終わったものと、要求の見送りで取り消したものは除く。
func KeptFindings(t *store.Tx, requestID string) ([]domain.Decision, error) {
	all, err := store.Under[domain.Decision](t, requestID)
	if err != nil {
		return nil, err
	}
	var out []domain.Decision
	for _, d := range all {
		if d.FindingKey == "" || d.Status == domain.Void {
			continue
		}
		if d.Adopted != "" { // 直したはずの問題がまた見つかったら、新しい候補にする
			i, err := store.Get[domain.Issue](t, d.Adopted)
			if err != nil {
				return nil, err
			}
			if i.Status == domain.Done || i.Status == domain.Withdrawn {
				continue
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// KeepFinding は、後で直す指摘を後続候補に残す。何も待たせず、利用者が採るまで始めない。
// 同じ指摘の候補がすでにあれば加えずに nil を返す。same は、SV が同じ問題とみなした候補の ID。
func KeepFinding(t *store.Tx, same string, d domain.Decision) (*domain.Decision, error) {
	kept, err := KeptFindings(t, d.RequestID)
	if err != nil || slices.ContainsFunc(kept, func(k domain.Decision) bool {
		return k.ID == same || (k.FindingKey == d.FindingKey && k.Evidence != d.Evidence) // 1 つのレビューの中で同じかは、SV の判断に従う
	}) {
		return nil, err
	}
	d.Status, d.CreatedAt = domain.Kept, t.Now()
	return &d, store.Insert(t, &d)
}

// answerFinding は、SV が決められなかった指摘への利用者の答えを、新しい判断の証拠として残す。SV の判断は書き換えない。
func answerFinding(t *store.Tx, d *domain.Decision) error {
	j, err := store.Get[domain.Evidence](t, d.Evidence)
	if err != nil {
		return err
	}
	review, err := store.Get[domain.Evidence](t, j.About)
	if err != nil {
		return err
	}
	next := *j
	next.ID, next.AttemptID, next.Model, next.SessionID, next.At = "", "", "", "", t.Now()
	next.Calls = slices.Clone(j.Calls)
	for i := range next.Calls {
		c := &next.Calls[i]
		if c.ID != d.Finding {
			continue
		}
		c.By, c.Action = "user", domain.ActNow // 当てた規則（Rule）は、判断を求めたときのまま残す
		if d.Answer == "later" {
			c.Action = domain.ActLater
			c.Remaining = cmp.Or(c.Remaining, d.Impact)
		}
		c.Reason = "利用者が「" + domain.OptionLabel(*d, d.Answer) + "」と決めました。" + d.Note
	}
	next.Calls, next.Verdict = domain.Judge(review.Findings, next.Calls)
	next.Summary = "利用者の判断を加えました: " + d.Question + " → " + domain.OptionLabel(*d, d.Answer)
	return store.Insert(t, &next)
}
