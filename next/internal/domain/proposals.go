package domain

import (
	"cmp"
	"fmt"
	"slices"
)

// 自動提案（利用者が頼んでいないのに SV が挙げた、委譲の外の次の課題）を、どこまで利用者に尋ねるかの規則。
// 開発、達成の照合、必須の判断、利用者が頼んだ提案、後で直す候補には掛からない。

const (
	DefaultProposalLimit = 5
	MaxProposalLimit     = 50
)

// AutoProposals は自動提案の設定。ワークスペース全体に効く。
type AutoProposals struct {
	Paused bool `json:"paused"`
	Limit  int  `json:"limit"` // 未回答のまま置ける数。1〜MaxProposalLimit
}

// Auto は自動提案の設定。設定が増える前の記録では、休止せず、上限は初期値とする。
func (s Settings) Auto() AutoProposals {
	if s.AutoProposals == nil {
		return AutoProposals{Limit: DefaultProposalLimit}
	}
	a := *s.AutoProposals
	if a.Limit <= 0 {
		a.Limit = DefaultProposalLimit
	}
	return a
}

// CheckProposalLimit は上限の値を確かめる。出さないことは上限 0 ではなく休止で表す。
func CheckProposalLimit(n int) error {
	if n < 1 || n > MaxProposalLimit {
		return fmt.Errorf("未回答の自動提案の上限は 1〜%d 件で指定してください。提案を出さないときは休止を使ってください", MaxProposalLimit)
	}
	return nil
}

// 提案の出どころ。
const (
	OriginSV   = "sv"   // SV が自分から挙げた（自動提案）
	OriginUser = "user" // 利用者が頼んだ
)

// ProposalOrigin は提案の出どころ。提案でない判断と、後で直す候補では空。
// 出どころを残していなかった頃の提案は、それを挙げた実行の種類で決める。
func ProposalOrigin(d Decision, runKind string) string {
	switch {
	case d.Kind != AskProposal || d.FindingKey != "":
		return ""
	case d.Origin != "":
		return d.Origin
	case runKind == KindPropose:
		return OriginUser
	}
	return OriginSV
}

// Room は、自動提案をあと何件尋ねられるか。open は未回答の自動提案の数。
func Room(a AutoProposals, open int) int {
	if a.Paused {
		return 0
	}
	return max(0, a.Limit-open)
}

// SV が、提案の前に確かめた結果。
const (
	StandingNeeded    = "needed"    // 現行版でもまだ要る
	StandingResolved  = "resolved"  // すでに解決している
	StandingDuplicate = "duplicate" // 他の課題や出荷検証で確かめた範囲と重なる
	StandingObserve   = "observe"   // 実運用の観察で足りる
	StandingUnknown   = "unknown"   // 根拠が足りず、要るかを決められない
)

// Unneeded は、SV 自身が独立した仕事にしなくてよいと確かめた候補か。提案にも、委譲内の追加の課題にもしない。
func (p Proposal) Unneeded() bool {
	return p.Standing == StandingResolved || p.Standing == StandingDuplicate || p.Standing == StandingObserve
}

// HeldProposal は、休止か上限のために尋ねなかった自動提案。そのままでは出さず、空きができたときに現在の版で確かめ直す。
type HeldProposal struct {
	Proposal
	Kind     string `json:"from,omitempty"` // 最初に挙げた実行の種類。確かめ直しても引き継ぐ
	RunID    string `json:"runId"`
	Revision string `json:"revision"` // 挙げたときに見ていた版
	At       int64  `json:"at"`
}

// Addable は、挙げた実行の種類から、任せた範囲の追加の課題にしてよい案か。
// 照合から挙がった案だけが当たる。振り返りや、出どころの分からない案は、いつも尋ねる。
func Addable(from string) bool { return from == KindAssess }

func need(p Proposal) int {
	switch p.Need {
	case "high":
		return 1
	case "low":
		return -1
	}
	return 0
}

// SortByNeed は、必要性の高い順に並べる。同じなら元の順を保つ。
func SortByNeed[T any](xs []T, of func(T) Proposal) {
	slices.SortStableFunc(xs, func(a, b T) int { return cmp.Compare(need(of(b)), need(of(a))) })
}

// Precedes は、要求 r の候補 h を、要求 o の候補 k より先に尋ねるか。要求の優先度、候補の必要性、古さの順に比べる。
func Precedes(r Request, h HeldProposal, o Request, k HeldProposal) bool {
	return cmp.Or(cmp.Compare(r.Priority, o.Priority), cmp.Compare(need(h.Proposal), need(k.Proposal)), cmp.Compare(k.At, h.At)) > 0
}

// SortHeld は、1 つの要求の候補を尋ねる順に並べる。
func SortHeld(hs []HeldProposal) {
	slices.SortStableFunc(hs, func(a, b HeldProposal) int {
		return cmp.Or(cmp.Compare(need(b.Proposal), need(a.Proposal)), cmp.Compare(a.At, b.At))
	})
}

// HeldFacts は、保留した候補をいま確かめ直せるかを決める事実。
type HeldFacts struct {
	Settings Settings
	Request  Request
	Room     int
	Attempts []Attempt // この要求の試行
	Now      int64
}

// HeldWait は、保留した候補を待たせている理由。空なら、いま確かめ直せる。
func HeldWait(f HeldFacts) string {
	switch {
	case f.Request.Status != Adopted && f.Request.Status != Achieved: // 達成した仕事の振り返りからも、次の課題は挙がる
		return "要求が進行中ではありません"
	case f.Settings.Auto().Paused:
		return "自動提案を休止中です"
	}
	if why, _ := MayAdvise(f.Settings, f.Request, f.Attempts); why != "" {
		return why
	}
	switch {
	case f.Room <= 0:
		return "未回答の自動提案が上限に達しています"
	case f.Request.HeldUntil > f.Now:
		return "確かめ直しに失敗したため、時間を置いてやり直します"
	}
	return ""
}

// NextHeld は、次に確かめ直す候補を持つ要求の番号。優先度、必要性、古さの順に選ぶ。無ければ -1。
// ready は、いま確かめ直せる要求だけを true にする。
func NextHeld(rs []Request, ready func(Request) bool) int {
	best := -1
	var top HeldProposal
	for i, r := range rs {
		if len(r.Held) == 0 || !ready(r) {
			continue
		}
		hs := slices.Clone(r.Held)
		SortHeld(hs)
		if best < 0 || Precedes(r, hs[0], rs[best], top) {
			best, top = i, hs[0]
		}
	}
	return best
}
