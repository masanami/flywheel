package view

import (
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
)

// 試行は通常の集計に入らない。比較には、失敗と判定できない試行も件数で残り、測れていないものは 0 にならない。
func TestBenchIsCountedApart(t *testing.T) {
	cost := 0.5
	ai := func(run, role string, from, to int64, u *domain.Usage) domain.Attempt {
		a := domain.Attempt{RunID: run, Role: role, Status: domain.AttemptOK, Harness: "claude", StartedAt: from, EndedAt: to, Usage: u}
		if u != nil {
			a.CostUSD = &cost
		}
		return a
	}
	ten := &domain.Usage{Input: 10}
	r := Records{
		Requests: []domain.Request{{ID: "R-1", Title: "要求"}},
		Issues:   []domain.Issue{{ID: "I-1", RequestID: "R-1", RunID: "E-1", Status: domain.Done, Size: "S"}},
		Methods:  []domain.Method{{Version: "a"}, {Version: "b"}},
		Benches:  []domain.Bench{{ID: "B-1", Status: domain.BenchRunning, Each: 3, Methods: []domain.BenchMethod{{Version: "a"}, {Version: "b"}}}},
		Runs: []domain.Run{
			{ID: "E-1", Kind: domain.KindDevelop, IssueID: "I-1", RequestID: "R-1", Status: domain.Done, MethodVersion: "a"},
			{ID: "B-1-T1", Kind: domain.KindTrial, BenchID: "B-1", MethodVersion: "a", Status: domain.Done, Revision: "x"},
			{ID: "B-1-T2", Kind: domain.KindTrial, BenchID: "B-1", MethodVersion: "b", Status: domain.Failed, Halt: domain.HaltQuestion, Rework: 1},
			{ID: "B-1-T3", Kind: domain.KindTrial, BenchID: "B-1", MethodVersion: "b", Status: domain.Failed, Halt: domain.HaltSetup},
			{ID: "B-1-T4", Kind: domain.KindTrial, BenchID: "B-1", MethodVersion: "a", Status: domain.Done, Revision: "y"},
		},
		Attempts: []domain.Attempt{
			ai("E-1", domain.RoleDevelop, 0, 10, ten),
			ai("B-1-T1", domain.RoleDevelop, 100, 200, ten), ai("B-1-T1", domain.RoleReview, 150, 260, ten), ai("B-1-T1", domain.RoleGrade, 260, 900, &domain.Usage{Input: 1000}),
			ai("B-1-T2", domain.RoleDevelop, 0, 50, nil),
			ai("B-1-T4", domain.RoleDevelop, 0, 40, ten), ai("B-1-T4", domain.RoleReview, 1000, 1040, nil),
		},
		Evidence: []domain.Evidence{{ID: "V-1", RunID: "B-1-T1", Kind: domain.EvidenceGrade, Revision: "x", Verdict: domain.Pass, Findings: []domain.Finding{{Title: "軽い指摘"}}}},
		Events:   []domain.Event{{Kind: "run.started", RunID: "E-1"}, {Kind: "run.submitted", RunID: "B-1-T1"}, {Kind: "bench.started"}},
	}
	s := Build(r)
	if len(s.Runs) != 1 || len(s.Activities) != 0 || len(s.Improve) != 1 || s.Improve[0].Runs != 1 || *s.Home.TotalUsage.Tokens != 10 || len(s.Events) != 2 {
		t.Errorf("通常の集計に試行が混ざる: %+v %+v %+v", s.Runs, s.Improve, s.Events)
	}
	b := s.Benches[0]
	if b.Total != 6 || len(b.Runs) != 6 || b.Runs[5].Outcome != "left" {
		t.Fatalf("試行 = %+v", b.Runs)
	}
	x, y := b.Stats[0], b.Stats[1]
	if x.Passed != 2 || x.Left != 1 || x.Span.Mid != 120 || x.Span.Min != 80 || x.Span.Max != 160 || x.Tokens.N != 1 || x.Tokens.Mid != 20 || x.Graded != 1 || x.Findings != 1 {
		t.Errorf("a = %+v %+v %+v", x, x.Span, x.Tokens)
	}
	if y.Failed != 1 || y.Void != 1 || y.Left != 1 || y.Person != 1 || y.Rework != 1 || y.Tokens != nil || y.Cost != nil || y.Usage.TokensUnknown != 1 || y.Graded != 0 || y.Span.N != 1 {
		t.Errorf("b = %+v", y)
	}
	if *b.Usage.Tokens != 1030 || *b.Grader.Tokens != 1000 {
		t.Errorf("全体の使用量 = %+v 評価 %+v", b.Usage, b.Grader)
	}
	if len(s.Subjects) != 1 || s.Subjects[0].Why == "" || len(s.Versions) != 2 {
		t.Errorf("題材 = %+v 版 = %+v", s.Subjects, s.Versions)
	}
}
