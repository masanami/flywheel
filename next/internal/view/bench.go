package view

import (
	"cmp"
	"slices"

	"github.com/masanami/flywheel/next/internal/domain"
)

// Bench はベンチマークと、その試行・版ごとの集計。通常の実績とは別に数える。
type Bench struct {
	domain.Bench
	Total  int          `json:"total"` // 試行の予定
	Runs   []Trial      `json:"runs"`
	Stats  []TrialStats `json:"stats"`
	Usage  Usage        `json:"usage"`  // 評価も含む、ベンチマークの全体
	Grader Usage        `json:"graded"` // 共通の評価の分
	Mock   bool         `json:"mock"`
}

// Trial は 1 回の試行。
type Trial struct {
	ID       string   `json:"id"`
	N        int      `json:"n"`
	Version  string   `json:"version"`
	Nth      int      `json:"nth"`
	Outcome  string   `json:"outcome"` // live|passed|failed|void|stopped|left（未実施）
	Stage    string   `json:"stage"`
	Halt     string   `json:"halt"`
	Reason   string   `json:"reason"`
	Wait     string   `json:"wait"`
	Rework   int      `json:"rework"`
	Person   bool     `json:"person"`   // 通常なら利用者の判断を待つところで終わった
	Findings *int     `json:"findings"` // 共通の評価の指摘。評価していなければ nil
	Harms    int      `json:"harms"`    // そのうち、起きると確かめた害のあるもの
	Span     *int64   `json:"span"`     // 処理が動いていた時間（ミリ秒）。待った時間と共通の評価は含まない
	Usage    Usage    `json:"usage"`    // 共通の評価は含まない
	Active   []string `json:"active"`
	Exposed  bool     `json:"exposed"` // 見せない場所の読み取りを制限できないまま動かした処理がある
	Started  int64    `json:"startedAt"`
	Ended    int64    `json:"endedAt"`
}

// TrialStats は、版ごとの集計。時間と使用量は、成否を判定できた試行だけで数える。
type TrialStats struct {
	domain.BenchMethod
	Planned   int     `json:"planned"`
	Left      int     `json:"left"` // 未実施
	Live      int     `json:"live"`
	Passed    int     `json:"passed"`
	Failed    int     `json:"failed"`
	Void      int     `json:"void"`
	Stopped   int     `json:"stopped"`
	FirstPass int     `json:"firstPass"` // 差し戻しなしの成功
	Rework    int     `json:"rework"`
	Person    int     `json:"person"`
	Graded    int     `json:"graded"` // 共通の評価を終えた数
	Findings  int     `json:"findings"`
	Harms     int     `json:"harms"`
	Span      *Spread `json:"span"`
	Tokens    *Spread `json:"tokens"` // 全部の処理を計測できた試行だけ
	Cost      *Spread `json:"cost"`
	Usage     Usage   `json:"usage"` // 判定できなかった試行も含む全部
}

// Spread は値の散らばり。N は測れた試行の数。1 つも無ければ、Spread ごと nil にする。
type Spread struct {
	N   int     `json:"n"`
	Mid float64 `json:"mid"`
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

func spread(xs []float64) *Spread {
	n := len(xs)
	if n == 0 {
		return nil
	}
	slices.Sort(xs)
	s := &Spread{N: n, Mid: xs[n/2], Min: xs[0], Max: xs[n-1]}
	if n%2 == 0 {
		s.Mid = (xs[n/2-1] + xs[n/2]) / 2
	}
	return s
}

// Subject は、題材の候補。選ぶ前に、何を固定するかを示す。
type Subject struct {
	IssueID   string       `json:"issueId"`
	Title     string       `json:"title"`
	Request   string       `json:"request"`
	Status    string       `json:"status"`
	Why       string       `json:"why"` // 題材にできない理由。空ならできる
	Base      string       `json:"base"`
	Refs      []domain.Ref `json:"refs"`
	Tests     int          `json:"tests"`
	Probes    int          `json:"probes"`
	Guidance  []string     `json:"guidance"` // 途中で利用者が答えたこと
	Allowed   []string     `json:"allowed"`
	EndedAt   int64        `json:"endedAt"`
	Condition string       `json:"acceptance"`
}

// Version は、記録した方法の版。比べる版の選択に使う。
type Version struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Develop string `json:"develop"`
	Review  string `json:"review"`
	Mock    bool   `json:"mock"`
}

// split は、試行の記録を通常の記録から外す。通常の画面と集計には、残りだけを使う。
func split(r Records) (usual Records, trials []domain.Run) {
	usual = r
	usual.Runs, usual.Attempts, usual.Evidence, usual.Events = nil, nil, nil, []domain.Event{}
	for _, x := range r.Runs {
		if x.Kind == domain.KindTrial {
			trials = append(trials, x)
		} else {
			usual.Runs = append(usual.Runs, x)
		}
	}
	for _, a := range r.Attempts {
		if !domain.IsTrial(a.RunID) {
			usual.Attempts = append(usual.Attempts, a)
		}
	}
	for _, e := range r.Evidence {
		if !domain.IsTrial(e.RunID) {
			usual.Evidence = append(usual.Evidence, e)
		}
	}
	for _, e := range r.Events {
		if !domain.IsTrial(e.RunID) {
			usual.Events = append(usual.Events, e)
		}
	}
	return usual, trials
}

func benches(r Records, trials []domain.Run, attempts map[string][]domain.Attempt, evidence map[string][]domain.Evidence) []Bench {
	runs := map[string]domain.Run{}
	for _, x := range trials {
		runs[x.ID] = x
	}
	out := []Bench{}
	for _, b := range r.Benches {
		v := Bench{Bench: b, Runs: []Trial{}, Stats: []TrialStats{}}
		spans, tokens, costs := map[string][]float64{}, map[string][]float64{}, map[string][]float64{}
		for _, m := range b.Methods {
			v.Stats = append(v.Stats, TrialStats{BenchMethod: m, Planned: b.Each})
			v.Mock = v.Mock || m.Develop.Harness == "demo"
		}
		for _, slot := range b.Schedule() {
			v.Total++
			id := domain.TrialID(b.ID, slot.N)
			x, made := runs[id]
			t := Trial{ID: id, N: slot.N, Version: slot.Version, Nth: slot.Nth, Outcome: "left", Active: []string{}}
			if made {
				t = trial(x, attempts[id], evidence[id])
				t.N, t.Nth = slot.N, slot.Nth
			}
			for _, a := range attempts[id] {
				v.Usage.add(a)
				if a.Role == domain.RoleGrade {
					v.Grader.add(a)
				}
			}
			v.Runs = append(v.Runs, t)
			s := &v.Stats[slices.IndexFunc(v.Stats, func(s TrialStats) bool { return s.Version == slot.Version })]
			s.Rework += t.Rework
			s.Harms += t.Harms
			if t.Findings != nil {
				s.Graded++
				s.Findings += *t.Findings
			}
			if t.Person {
				s.Person++
			}
			s.Usage.join(t.Usage)
			switch t.Outcome {
			case "left":
				s.Left++
			case domain.TrialLive:
				s.Live++
			case domain.TrialVoid:
				s.Void++
			case domain.TrialStopped:
				s.Stopped++
			case domain.TrialFailed:
				s.Failed++
			case domain.TrialPassed:
				s.Passed++
				if t.Rework == 0 {
					s.FirstPass++
				}
			}
			if t.Outcome != domain.TrialPassed && t.Outcome != domain.TrialFailed {
				continue
			}
			if t.Span != nil {
				spans[t.Version] = append(spans[t.Version], float64(*t.Span))
			}
			if t.Usage.Tokens != nil && t.Usage.TokensUnknown == 0 {
				tokens[t.Version] = append(tokens[t.Version], float64(*t.Usage.Tokens))
			}
			if t.Usage.Cost != nil && t.Usage.CostUnknown == 0 {
				costs[t.Version] = append(costs[t.Version], *t.Usage.Cost)
			}
		}
		for i := range v.Stats {
			s := &v.Stats[i]
			s.Span, s.Tokens, s.Cost = spread(spans[s.Version]), spread(tokens[s.Version]), spread(costs[s.Version])
		}
		out = append(out, v)
	}
	slices.Reverse(out)
	return out
}

func trial(x domain.Run, attempts []domain.Attempt, evidence []domain.Evidence) Trial {
	t := Trial{ID: x.ID, Version: x.MethodVersion, Outcome: x.Outcome(), Stage: x.Stage, Halt: x.Halt, Reason: x.Reason, Wait: domain.OwnWait(x.Wait), Rework: x.Rework, Person: x.NeedsPerson(),
		Active: []string{}, Started: x.StartedAt, Ended: x.EndedAt}
	var own []domain.Attempt
	for _, a := range attempts {
		if a.Status == domain.AttemptLive {
			t.Active = append(t.Active, a.Role)
		}
		t.Exposed = t.Exposed || a.Exposed
		if a.Role == domain.RoleGrade {
			continue
		}
		t.Usage.add(a)
		own = append(own, a)
	}
	t.Span = busy(own)
	if g := domain.Find(evidence, x, domain.EvidenceGrade); g != nil && g.Verdict != domain.Unknown {
		n := len(g.Findings)
		t.Findings, t.Harms = &n, len(domain.Harmful(*g))
	}
	return t
}

// busy は、処理が 1 つ以上動いていた時間。並行した処理を二重に数えない。
func busy(as []domain.Attempt) *int64 {
	as = slices.DeleteFunc(slices.Clone(as), func(a domain.Attempt) bool { return a.EndedAt == 0 || a.NeverRan() })
	if len(as) == 0 {
		return nil
	}
	slices.SortFunc(as, func(a, b domain.Attempt) int { return cmp.Compare(a.StartedAt, b.StartedAt) })
	sum, until := int64(0), int64(0)
	for _, a := range as {
		if from := max(a.StartedAt, until); a.EndedAt > from {
			sum += a.EndedAt - from
			until = a.EndedAt
		}
	}
	return &sum
}

func (u *Usage) join(o Usage) {
	u.Calls += o.Calls
	u.TokensUnknown += o.TokensUnknown
	u.CostUnknown += o.CostUnknown
	if o.Tokens != nil {
		n := *o.Tokens
		if u.Tokens != nil {
			n += *u.Tokens
		}
		u.Tokens = &n
	}
	if o.Cost != nil {
		c := *o.Cost
		if u.Cost != nil {
			c += *u.Cost
		}
		u.Cost = &c
	}
}

func subjects(r Records, evidence map[string][]domain.Evidence) []Subject {
	runs, titles := map[string]*domain.Run{}, map[string]string{}
	for i := range r.Runs {
		runs[r.Runs[i].ID] = &r.Runs[i]
	}
	for _, q := range r.Requests {
		titles[q.ID] = q.Title
	}
	out := []Subject{}
	for _, i := range r.Issues {
		if i.Status != domain.Done && i.Status != domain.Withdrawn {
			continue
		}
		x := runs[i.RunID]
		s := Subject{IssueID: i.ID, Title: i.Title, Request: titles[i.RequestID], Status: i.Status, Refs: []domain.Ref{}, Guidance: []string{}, Allowed: []string{}, Condition: i.Acceptance}
		if x == nil {
			s.Why = domain.SubjectProblem(i, nil, nil)
			out = append(out, s)
			continue
		}
		s.Why, s.Base, s.EndedAt = domain.SubjectProblem(i, x, evidence[x.ID]), x.Base, x.EndedAt
		s.Refs = append(s.Refs, x.Refs...)
		s.Guidance = append(s.Guidance, x.Guidance...)
		s.Allowed = append(s.Allowed, x.AllowedNow()...)
		if x.Suite != nil {
			s.Tests = len(x.Suite.Cases)
		}
		if p := domain.Find(evidence[x.ID], *x, domain.EvidencePick); p != nil {
			s.Probes = len(p.Probes)
		}
		out = append(out, s)
	}
	slices.Reverse(out)
	return out
}

func versions(ms []domain.Method) []Version {
	out := []Version{}
	for _, m := range ms {
		out = append(out, Version{Version: m.Version, Name: m.Name, Title: m.Title, Develop: m.Develop.Model, Review: m.Review.Model, Mock: m.Develop.Harness == "demo"})
	}
	slices.Reverse(out)
	return out
}
