package view

import (
	"fmt"
	"slices"

	"github.com/masanami/flywheel/next/internal/domain"
)

// Latest は、統合した最新の版と、そこから出荷と反映までの状況。
type Latest struct {
	On       bool             `json:"on"`       // これから始める課題を Latest に統合する
	Head     *domain.Version  `json:"head"`     // 最新の版
	Versions []domain.Version `json:"versions"` // 新しい順
	Total    int              `json:"total"`
	Joining  []string         `json:"joining"` // 統合を待っているか、検査している課題
	Accept   []string         `json:"accept"`  // Latest に入り、受入の合格を待っている課題
	Tip      *domain.Tip      `json:"tip"`
	Incoming *domain.Incoming `json:"incoming"` // 取り込みを保留している元の枝の変更
	Unsure   []string         `json:"unsure"`   // 反映済みか決められない課題
	Review   Reviewed         `json:"review"`
	Flaws    []domain.Flaw    `json:"flaws"` // 新しい順
	Release  Release          `json:"release"`
	Landings []domain.Landing `json:"landings"` // 新しい順
}

// Reviewed は、独立レビューが最後に見た版と、その後の変更の量。
type Reviewed struct {
	Version  int   `json:"version"`
	At       int64 `json:"at"`
	Running  bool  `json:"running"`
	Versions int   `json:"versions"` // その後に加わった版の数
	Files    int   `json:"files"`
	Lines    int   `json:"lines"`
}

// Release は、次に出荷を検証する版と、先頭が進めない理由。
type Release struct {
	Checked int           `json:"checked"` // 最後に検証に合格した版
	Next    int           `json:"next"`    // いま検証へ進める版。0 なら無い
	Holds   []domain.Hold `json:"holds"`   // 最新の版を止めている理由
	Landed  int           `json:"landed"`  // 枝に反映した最新の版
	Wait    string        `json:"wait"`    // 合格した版の反映が待っている理由
	Stale   string        `json:"stale"`   // 最後の合格を、いまの検査の設定か参照資料では使えない理由
}

const shownVersions = 60

func latest(r Records) Latest {
	l := Latest{On: r.Settings.Integration == domain.FlowLatest, Versions: []domain.Version{}, Total: len(r.Versions), Joining: []string{}, Accept: []string{}, Unsure: []string{},
		Tip: r.Tip, Incoming: r.Incoming, Flaws: slices.Clone(r.Flaws), Landings: slices.Clone(r.Landings)}
	slices.Reverse(l.Flaws)
	slices.Reverse(l.Landings)
	if l.Flaws == nil {
		l.Flaws = []domain.Flaw{}
	}
	if l.Landings == nil {
		l.Landings = []domain.Landing{}
	}
	for _, v := range slices.Backward(r.Versions) {
		if len(l.Versions) == shownVersions {
			break
		}
		l.Versions = append(l.Versions, v)
	}
	if len(l.Versions) > 0 {
		l.Head = &l.Versions[0]
	}
	for _, i := range r.Issues {
		if i.Status == domain.Done && !i.Merged && i.Version == 0 && i.Stand != nil && (i.Stand.State == domain.StandUnsure || i.Stand.State == domain.StandConflict) {
			l.Unsure = append(l.Unsure, i.ID)
		}
	}
	for _, x := range r.Runs {
		if x.Kind == domain.KindReview {
			l.Review.Running = l.Review.Running || x.Active()
			if x.Status == domain.Done && x.To >= l.Review.Version {
				l.Review.Version, l.Review.At = x.To, x.EndedAt
			}
		}
		if x.Kind != domain.KindDevelop || !x.Active() || !x.Latest() {
			continue
		}
		if x.Landed() {
			l.Accept = append(l.Accept, x.IssueID)
		} else if x.Submitted > x.Round {
			l.Joining = append(l.Joining, x.IssueID)
		}
	}
	for _, v := range r.Versions {
		if v.N > max(1, l.Review.Version) {
			l.Review.Versions++
			l.Review.Files += v.Files
			l.Review.Lines += v.Lines
		}
	}
	if l.Head == nil || r.Tip == nil {
		l.Release.Holds = []domain.Hold{}
		return l
	}
	var seen domain.RefsSeen
	if r.Refs != nil {
		seen = *r.Refs
	}
	now := r.Settings.Inputs(seen.Key)
	var checked domain.Candidate
	facts := domain.ReleaseFacts{Versions: r.Versions, Issues: r.Issues, Flaws: r.Flaws}
	for _, c := range r.Candidates {
		if c.Version > 0 && c.Status == "passed" && c.Version >= l.Release.Checked {
			checked = c
			l.Release.Checked, l.Release.Wait = c.Version, c.LandWait
		}
	}
	for _, x := range r.Landings {
		if x.Status == domain.LandDone {
			l.Release.Landed = max(l.Release.Landed, x.Version)
		}
		if x.Status == domain.LandReady {
			l.Release.Wait = x.Reason
		}
	}
	if checked.ID != "" && !checked.Published && checked.Version > r.Tip.Same {
		if l.Release.Stale = seen.Problem; l.Release.Stale == "" {
			l.Release.Stale = domain.Outdated(checked, now)
		}
	}
	facts = facts.Under(now, false)
	if seen.Problem == "" { // 資料を読めない間は、検証を始めない
		l.Release.Next, _ = facts.PickRelease(facts.CheckedTo(r.Candidates, *r.Tip, now))
	}
	if l.Release.Holds = facts.Holds(l.Head.N); l.Release.Holds == nil {
		l.Release.Holds = []domain.Hold{}
	}
	return l
}

// shipping は、どこまで出荷できる状態かを 1 文か 2 文で示す。
func shipping(r Records, l Latest) string {
	if !l.On || l.Head == nil {
		return ""
	}
	text := ""
	switch rel := l.Release; {
	case r.Settings.Reflect != nil && rel.Landed > 0:
		text = fmt.Sprintf("版 %d までを枝 %s に反映しました。push はしていません。", rel.Landed, r.Settings.Reflect.Branch)
	case rel.Stale != "":
		text = fmt.Sprintf("版 %d の合格は、いまは使えません。%s。", rel.Checked, rel.Stale)
	case rel.Checked > 0:
		text = fmt.Sprintf("版 %d が出荷の検証に合格しています。", rel.Checked)
	}
	if n := len(l.Release.Holds); n > 0 && l.Head.N > max(l.Release.Landed, l.Release.Checked) {
		text += "その後の版は、" + l.Release.Holds[0].Text + "。"
	}
	return text
}
