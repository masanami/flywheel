// Package view は、記録から画面の内容を作る。集計は与えられた記録だけで行い、未計測・ゼロ・微小な値を区別して返す。
package view

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
)

// Records は、ある時点の全部の記録。
type Records struct {
	Settings   domain.Settings
	Requests   []domain.Request
	Issues     []domain.Issue
	Runs       []domain.Run
	Attempts   []domain.Attempt
	Evidence   []domain.Evidence
	Decisions  []domain.Decision
	Candidates []domain.Candidate
	Messages   []domain.Message
	Events     []domain.Event // 最近のもの
	Since      []domain.Event // 確認済みより後の全部
	Methods    []domain.Method
	Benches    []domain.Bench
	Versions   []domain.Version
	Flaws      []domain.Flaw
	Landings   []domain.Landing
	Tip        *domain.Tip
	Refs       *domain.RefsSeen
	Incoming   *domain.Incoming
	LastSeq    int64
	Now        int64
}

// Usage は使用量の集計。値が無ければ nil（未計測）で、計測できなかった処理の数を添える。
type Usage struct {
	Tokens        *int64   `json:"tokens"`
	TokensUnknown int      `json:"tokensUnknown"`
	Cost          *float64 `json:"cost"`
	CostUnknown   int      `json:"costUnknown"`
	Calls         int      `json:"calls"` // AI への依頼の数
}

func (u *Usage) add(a domain.Attempt) {
	if !domain.IsAI(a.Role) || a.Status == domain.AttemptLive || a.NeverRan() {
		return
	}
	u.Calls++
	if a.Usage == nil {
		u.TokensUnknown++
	} else {
		n := a.Usage.Total()
		if u.Tokens != nil {
			n += *u.Tokens
		}
		u.Tokens = &n
	}
	if a.CostUSD == nil {
		u.CostUnknown++
	} else {
		c := *a.CostUSD
		if u.Cost != nil {
			c += *u.Cost
		}
		u.Cost = &c
	}
}

type State struct {
	Requests   []domain.Request   `json:"requests"`
	Issues     []domain.Issue     `json:"issues"`
	Runs       []Run              `json:"runs"`
	Activities []Run              `json:"activities"` // 課題の実行ではない、整理・照合・提案・相談・出荷候補の検査
	Decisions  []domain.Decision  `json:"decisions"`
	Events     []domain.Event     `json:"events"`
	Candidates []domain.Candidate `json:"candidates"`
	Messages   []domain.Message   `json:"messages"`
	Chats      []Chat             `json:"conversations"` // 新しい順
	Settings   domain.Settings    `json:"settings"`
	Home       Home               `json:"home"`
	Improve    []MethodStats      `json:"improve"`
	Seq        int64              `json:"seq"`
	Proposals  Proposals          `json:"proposals"`
	Benches    []Bench            `json:"benches"`  // ベンチマーク。新しい順
	Subjects   []Subject          `json:"subjects"` // 終わった課題。題材にできるかと、できない理由
	Versions   []Version          `json:"versions"` // 記録のある方法の版。新しい順
	Latest     Latest             `json:"latest"`
}

// Proposals は自動提案の様子。必須の判断、利用者が頼んだ提案、後で直す候補は含まない。
type Proposals struct {
	Paused bool   `json:"paused"`
	Limit  int    `json:"limit"`
	Open   int    `json:"open"` // 未回答の数
	Held   []Held `json:"held"` // 尋ねずに保留した候補。次に確かめ直す順ではなく、要求ごと
}

type Held struct {
	RequestID string `json:"requestId"`
	Title     string `json:"title"`
	Why       string `json:"why"`
	Need      string `json:"need"`
	Revision  string `json:"revision"`
	At        int64  `json:"at"`
	Wait      string `json:"wait"` // 待っている理由
}

func proposals(r Records, ds []domain.Decision, attempts map[string][]domain.Attempt) Proposals {
	a := r.Settings.Auto()
	p := Proposals{Paused: a.Paused, Limit: a.Limit, Held: []Held{}}
	for _, d := range ds {
		if d.Status == domain.Open && d.Origin == domain.OriginSV {
			p.Open++
		}
	}
	for _, q := range r.Requests {
		if len(q.Held) == 0 {
			continue
		}
		var spent []domain.Attempt
		var checking []string
		for _, x := range r.Runs {
			if x.RequestID != q.ID {
				continue
			}
			if x.Kind != domain.KindConsult {
				spent = append(spent, attempts[x.ID]...)
			}
			if x.Kind == domain.KindReconsider && x.Active() {
				checking = x.Considers
			}
		}
		wait := domain.HeldWait(domain.HeldFacts{Settings: r.Settings, Request: q, Room: domain.Room(a, p.Open), Attempts: spent, Now: r.Now})
		hs := slices.Clone(q.Held)
		domain.SortHeld(hs)
		for _, h := range hs {
			w := cmp.Or(wait, "優先度の順に確かめ直します")
			if wait == "" && slices.Contains(checking, h.Title) {
				w = "いまの版で確かめ直しています"
			}
			p.Held = append(p.Held, Held{RequestID: q.ID, Title: h.Title, Why: h.Why, Need: h.Need, Revision: h.Revision, At: h.At, Wait: w})
		}
	}
	return p
}

// Run は一覧に要る分だけの実行。詳しい記録は実行ごとに読む。
type Run struct {
	domain.Run
	Usage    Usage      `json:"usage"`
	Active   []string   `json:"active"` // いま動いている役割
	Evidence []Evidence `json:"evidence"`
	Mock     bool       `json:"mock"` // 模擬の AI による実行
}

// Chat は会話の一覧の 1 件。発言から作り、別の対応表は持たない。
type Chat struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	TargetID string `json:"targetId"`
	Title    string `json:"title"` // 最初の発言
	Count    int    `json:"count"`
	Pending  bool   `json:"pending"` // 応答の終わっていない発言がある
	Past     bool   `json:"past"`    // 会話を分ける前の相談。読み返せるが、ハーネスの会話には結び付いていない
	At       int64  `json:"at"`      // 最後の発言
	Broken   string `json:"-"`       // 最後の発言で、前の会話を再開できなかった理由
}

func chats(ms []domain.Message) []Chat {
	byID, out := map[string]*Chat{}, []Chat{}
	for _, m := range ms {
		id, past := m.ConversationID, m.ConversationID == ""
		if past {
			id = "past:" + m.Kind + ":" + m.TargetID
		}
		c := byID[id]
		if c == nil {
			title, _, _ := strings.Cut(strings.TrimSpace(m.Text), "\n")
			c = &Chat{ID: id, Kind: m.Kind, TargetID: m.TargetID, Title: title, Past: past}
			byID[id] = c
		}
		if m.Role == "user" && !m.Answer && m.Order == nil { // 依頼は会話のハーネスを使わないので、続けられるかは変わらない
			c.Broken = ""
			if m.Cause == domain.CauseSession {
				c.Broken = m.Reason
			}
		}
		c.Count, c.At, c.Pending = c.Count+1, m.At, c.Pending || m.Status == "pending"
	}
	for _, c := range byID {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b Chat) int { return cmp.Or(cmp.Compare(b.At, a.At), strings.Compare(b.ID, a.ID)) })
	return out
}

type Evidence struct {
	Kind     string `json:"kind"`
	Verdict  string `json:"verdict"`
	Revision string `json:"revision"`
	Summary  string `json:"summary"`
	Current  bool   `json:"current"` // いまの提出版についての証拠か

	Probes []ProbeShort `json:"probes,omitempty"` // 選んだか、動かした追加検証
}

type ProbeShort struct {
	Kind string `json:"kind"`
	Aim  string `json:"aim"`
}

type Home struct {
	Gained      int        `json:"gained"`    // 確認済みより後に完了したポイント
	Total       int        `json:"total"`     // 累計
	Headline    string     `json:"headline"`  // 何が進んだか
	Outlook     string     `json:"outlook"`   // 判断待ちと残り
	Completed   []string   `json:"completed"` // 確認済みより後に完了した課題
	Accepted    int        `json:"accepted"`  // Completed のうち、残存リスクを受け入れて完了したもの
	Remaining   []SizeLeft `json:"remaining"` // 規模ごとの残り
	Left        int        `json:"left"`      // 残りのポイント
	Todo        int        `json:"todo"`
	Running     int        `json:"running"`
	Done        int        `json:"done"`
	Provisional int        `json:"provisional"` // 規模が仮のままの残りの件数
	Added       int        `json:"added"`       // 確認済みより後に増えた残りのポイント
	Working     []string   `json:"working"`     // いま動いているもの
	Usage       Usage      `json:"usage"`       // 確認済みより後
	TotalUsage  Usage      `json:"totalUsage"`
	First       bool       `json:"first"` // まだ一度も確認済みにしていない
}

type SizeLeft struct {
	Size    string `json:"size"`
	Points  int    `json:"points"`
	Todo    int    `json:"todo"`
	Running int    `json:"running"`
	Done    int    `json:"done"`
}

// MethodStats は、開発方法の版ごとの実績。
type MethodStats struct {
	Method    string `json:"method"`
	Title     string `json:"title"`
	Version   string `json:"version"`
	Develop   string `json:"develop"`
	Review    string `json:"review"`
	Mock      bool   `json:"mock"`
	Runs      int    `json:"runs"`
	Done      int    `json:"done"`
	Ended     int    `json:"ended"`     // 完了・失敗・取り下げ・切り替え
	Accepted  int    `json:"accepted"`  // 完了のうち、残存リスクを受け入れたもの
	FirstPass int    `json:"firstPass"` // 差し戻しなしで完了
	HandsOff  int    `json:"handsOff"`  // 着手後に人の回答なしで完了
	Rework    int    `json:"rework"`
	Answers   int    `json:"answers"` // 着手後の人の回答
	Failures  int    `json:"failures"`
	Points    int    `json:"points"`
	Lead      *int64 `json:"lead"`   // 完了までの時間の中央値（ミリ秒）。無ければ nil
	Waited    *int64 `json:"waited"` // 人の回答を待った時間の合計
	Usage     Usage  `json:"usage"`
	First     int64  `json:"first"`
	Last      int64  `json:"last"`
}

// Build は画面の全体を作る。
func Build(all Records) State {
	r, trials := split(all)
	s := State{Requests: r.Requests, Issues: r.Issues, Runs: []Run{}, Activities: []Run{}, Decisions: slices.Clone(r.Decisions), Events: r.Events, Candidates: r.Candidates,
		Messages: r.Messages, Chats: chats(r.Messages), Settings: r.Settings, Seq: r.LastSeq}
	attempts := map[string][]domain.Attempt{}
	for _, a := range all.Attempts {
		attempts[a.RunID] = append(attempts[a.RunID], a)
	}
	evidence := map[string][]domain.Evidence{}
	for _, e := range all.Evidence {
		evidence[e.RunID] = append(evidence[e.RunID], e)
	}
	for _, x := range r.Runs {
		if b := BuildRun(x, attempts[x.ID], evidence[x.ID]); x.Kind == domain.KindDevelop {
			s.Runs = append(s.Runs, b)
		} else {
			s.Activities = append(s.Activities, b)
		}
	}
	kinds := map[string]string{}
	for _, x := range r.Runs {
		kinds[x.ID] = x.Kind
	}
	for i, d := range s.Decisions {
		s.Decisions[i].Why = domain.OwnWhy(d)
		s.Decisions[i].Origin = domain.ProposalOrigin(d, kinds[d.RunID])
		if d.Status != domain.Open || d.Role != domain.RoleDevelop {
			continue
		}
		for _, run := range s.Runs {
			if run.ID == d.RunID {
				s.Decisions[i] = domain.WithRetest(d, run.Run, evidence[d.RunID])
				break
			}
		}
	}
	s.Proposals = proposals(r, s.Decisions, attempts)
	s.Home = home(r, s.Runs)
	s.Improve = improve(r, s.Runs, attempts)
	s.Benches, s.Subjects, s.Versions = benches(r, trials, attempts, evidence), subjects(r, evidence), versions(r.Methods)
	s.Latest = latest(r)
	s.Home.Outlook = strings.TrimSpace(s.Home.Outlook + " " + shipping(r, s.Latest))
	return s
}

func BuildRun(x domain.Run, attempts []domain.Attempt, evidence []domain.Evidence) Run {
	v := Run{Run: x, Active: []string{}, Evidence: []Evidence{}}
	v.Feedback, v.SuiteNote, v.KitNote = "", "", ""
	for _, a := range attempts {
		v.Usage.add(a)
		if a.Status == domain.AttemptLive {
			v.Active = append(v.Active, a.Role)
		}
		v.Mock = v.Mock || a.Harness == "demo"
	}
	v.Wait, v.Waits = domain.OwnWait(x.Wait), waits(x, attempts)
	for _, e := range evidence {
		c := domain.Find(evidence, x, e.Kind)
		if pick := domain.Find(evidence, x, domain.EvidencePick); e.Kind == domain.EvidenceProbe && pick != nil && len(e.Probes) > 0 { // 1 つの版に、選んだ数だけ結果がある
			c = domain.ProbeResult(evidence, x, *pick, e.Probes[0].ID)
		}
		s := Evidence{Kind: e.Kind, Verdict: e.Verdict, Revision: e.Revision, Summary: e.Summary, Current: c != nil && c.ID == e.ID}
		for _, p := range e.Probes {
			s.Probes = append(s.Probes, ProbeShort{Kind: p.Kind, Aim: p.Aim})
		}
		v.Evidence = append(v.Evidence, s)
	}
	return v
}

// waits は、いまも当てはまる待つ理由。動き始めた担当の古い理由と、照合が済んだ処理の理由は残さない。
func waits(x domain.Run, attempts []domain.Attempt) []domain.Wait {
	return slices.DeleteFunc(slices.Clone(x.Waiting()), func(w domain.Wait) bool {
		live := slices.ContainsFunc(attempts, func(a domain.Attempt) bool {
			return a.Status == domain.AttemptLive && a.Role == w.Role && (a.Unsure || w.Kind != domain.WaitUnsure)
		})
		return w.Role != "" && live != (w.Kind == domain.WaitUnsure)
	})
}

func home(r Records, runs []Run) Home {
	h := Home{Completed: []string{}, Remaining: []SizeLeft{}, Working: []string{}, First: r.Settings.Seen == 0}
	fresh, created := map[string]bool{}, map[string]bool{}
	for _, e := range r.Since {
		switch e.Kind {
		case "issue.done":
			fresh[e.IssueID] = true
		case "issue.created":
			created[e.IssueID] = true
		}
	}
	size := map[string]*SizeLeft{}
	for _, s := range domain.Sizes {
		h.Remaining = append(h.Remaining, SizeLeft{Size: s, Points: domain.Points(s)})
	}
	for i := range h.Remaining {
		size[h.Remaining[i].Size] = &h.Remaining[i]
	}
	delegated := map[string]domain.Request{}
	for _, q := range r.Requests {
		delegated[q.ID] = q
	}
	for _, i := range r.Issues {
		b := size[i.Size]
		switch i.Status {
		case domain.Done:
			h.Done++
			b.Done++
			h.Total += i.Points
			if fresh[i.ID] {
				h.Gained += i.Points
				h.Completed = append(h.Completed, i.Title)
				if i.Accepted != nil {
					h.Accepted++
				}
			}
			continue
		case domain.Todo:
			h.Todo++
			b.Todo++
		case domain.Running:
			h.Running++
			b.Running++
			h.Working = append(h.Working, i.Title)
		default:
			continue
		}
		h.Left += i.Points
		if i.SizeBy == "provisional" {
			h.Provisional++
		}
		if created[i.ID] && !h.First {
			h.Added += i.Points
		}
	}
	for _, a := range r.Attempts {
		h.TotalUsage.add(a)
		if a.EndedAt > r.Settings.SeenAt {
			h.Usage.add(a)
		}
	}
	h.Headline, h.Outlook = headline(r, h), outlook(r, h, runs)
	return h
}

func headline(r Records, h Home) string {
	switch n := len(h.Completed); {
	case n == 1 && h.Accepted == 1:
		return "「" + h.Completed[0] + "」が、受入テストに合格し、残存リスクを受け入れて完了しました。"
	case n > 1 && h.Accepted > 0:
		return fmt.Sprintf("「%s」ほか %d 件が完了しました。このうち %d 件は、残存リスクを受け入れた完了です。", h.Completed[n-1], n-1, h.Accepted)
	case n == 1 && r.Settings.Integration == domain.FlowLatest:
		return "「" + h.Completed[0] + "」が、受入の評価に合格して完了しました。"
	case n > 1 && r.Settings.Integration == domain.FlowLatest:
		return fmt.Sprintf("「%s」ほか %d 件が、受入の評価に合格して完了しました。", h.Completed[n-1], n-1)
	case n == 1:
		return "「" + h.Completed[0] + "」が、受入テストと別モデルのレビューを終えて完了しました。"
	case n > 1:
		return fmt.Sprintf("「%s」ほか %d 件が、受入テストと別モデルのレビューを終えて完了しました。", h.Completed[n-1], n-1)
	case len(r.Requests) == 0:
		return "まだ仕事はありません。最初の依頼から始められます。"
	case h.First && h.Done == 0:
		return "完了した課題はまだありません。"
	case h.Running > 0:
		return "前回から完了した課題はありません。進行中の仕事があります。"
	}
	return "前回から完了した課題はありません。"
}

func outlook(r Records, h Home, runs []Run) string {
	var parts []string
	asks, proposals, later, kept := 0, 0, 0, ""
	for _, d := range r.Decisions {
		if d.Status == domain.Kept {
			later++
		}
		if d.Status != domain.Open {
			continue
		}
		if d.Kind == domain.AskProposal {
			proposals++
		} else {
			asks++
		}
	}
	if asks > 0 {
		parts = append(parts, fmt.Sprintf("あなたの判断が必要な仕事が %d 件あります。", asks))
	}
	if proposals > 0 {
		parts = append(parts, fmt.Sprintf("次の課題の提案が %d 件あります。", proposals))
	}
	if later > 0 {
		kept = fmt.Sprintf("後で直す候補を %d 件残しています。", later)
	}
	moving, stopped := 0, 0
	for _, x := range runs {
		switch x.Status {
		case domain.Running:
			moving++
		case domain.Paused:
			stopped++
		}
	}
	if r.Settings.Paused {
		parts = append(parts, "自律実行は停止中です。")
	} else if moving > 0 {
		parts = append(parts, fmt.Sprintf("%d 件が進行中です。", moving))
	}
	if stopped > 0 && !r.Settings.Paused {
		parts = append(parts, fmt.Sprintf("%d 件は停止中です。", stopped))
	}
	held := 0
	for _, q := range r.Requests {
		held += len(q.Held)
	}
	switch {
	case r.Settings.Auto().Paused && held > 0:
		kept += fmt.Sprintf("自動提案は休止中で、%d 件を保留しています。", held)
	case r.Settings.Auto().Paused:
		kept += "自動提案は休止中です。"
	case held > 0:
		kept += fmt.Sprintf("自動提案 %d 件を保留しています。", held)
	}
	if h.Todo+h.Running == 0 && len(parts) == 0 {
		if len(r.Requests) == 0 {
			return ""
		}
		return "残っている課題はありません。" + kept
	}
	return strings.Join(parts, "") + kept
}

func improve(r Records, runs []Run, attempts map[string][]domain.Attempt) []MethodStats {
	methods := map[string]domain.Method{}
	for _, m := range r.Methods {
		methods[m.Version] = m
	}
	points, accepted := map[string]int{}, map[string]bool{}
	for _, i := range r.Issues {
		points[i.ID] = i.Points
		accepted[i.ID] = i.Accepted != nil
	}
	stats := map[string]*MethodStats{}
	leads := map[string][]int64{}
	order := []string{}
	for _, x := range runs {
		s := stats[x.MethodVersion]
		if s == nil {
			m := methods[x.MethodVersion]
			s = &MethodStats{Method: x.Method, Title: m.Title, Version: x.MethodVersion, Develop: m.Develop.Model, Review: m.Review.Model, Mock: m.Develop.Harness == "demo", First: x.StartedAt}
			stats[x.MethodVersion] = s
			order = append(order, x.MethodVersion)
		}
		s.Runs++
		s.Last = x.StartedAt
		s.Rework += x.Rework
		if !x.Run.Active() {
			s.Ended++
		}
		answers := 0
		for _, d := range r.Decisions {
			if d.RunID != x.ID || d.Status != domain.Answered || d.Kind == domain.AskProposal { // 後続候補への答えは、この実行を待たせていない
				continue
			}
			answers++
			w := d.EndedAt - d.CreatedAt
			if s.Waited != nil {
				w += *s.Waited
			}
			s.Waited = &w
		}
		s.Answers += answers
		for _, a := range attempts[x.ID] {
			s.Usage.add(a)
			if a.Status == domain.AttemptFailed {
				s.Failures++
			}
		}
		if x.Status != domain.Done {
			continue
		}
		s.Done++
		s.Points += points[x.IssueID]
		if accepted[x.IssueID] {
			s.Accepted++
		}
		if x.Rework == 0 {
			s.FirstPass++
		}
		if answers == 0 {
			s.HandsOff++
		}
		leads[x.MethodVersion] = append(leads[x.MethodVersion], x.EndedAt-x.StartedAt)
	}
	out := []MethodStats{}
	for _, v := range order {
		if l := leads[v]; len(l) > 0 {
			slices.Sort(l)
			mid := l[len(l)/2]
			if len(l)%2 == 0 {
				mid = (l[len(l)/2-1] + mid) / 2
			}
			stats[v].Lead = &mid
		}
		out = append(out, *stats[v])
	}
	slices.Reverse(out)
	return out
}
