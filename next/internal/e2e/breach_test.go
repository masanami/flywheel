package e2e

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// under は、始まっている実行の開発方法を、前の方針で記録された版に見せる。
func (a *app) under(version, judge string) {
	a.t.Helper()
	a.kill()
	st, err := store.Open(filepath.Join(a.dir, "flywheel.db"), false)
	must(a.t, err)
	must(a.t, st.Write(func(tx *store.Tx) error {
		m, err := store.Get[domain.Method](tx, version)
		if err != nil {
			return err
		}
		m.Judge = judge
		return store.Update(tx, m)
	}))
	must(a.t, st.Close())
	a.serve()
}

// 受入条件の違反の報告は、SV が認めても認めなくても、報告を残したまま、利用者に尋ねずに完了できる。AI の呼び出しは増えない。
// 完了は出荷の許可ではなく、出荷候補の検査は別に落ちる。
func TestAcceptanceFindingIsLeftForLater(t *testing.T) {
	t.Parallel()
	for mark, admitted := range map[string]bool{"軽微な違反": true, "見解の相違": false} {
		t.Run(mark, func(t *testing.T) {
			t.Parallel()
			a := start(t)
			r := a.do(fix(h{"body": "[[" + mark + "]]"}))
			a.done(r.IssueID)
			s := a.until("達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
			run, i := s.runs(r.IssueID)[0], s.issue(r.IssueID)
			d := a.detail(run.ID)
			rev, j := only(t, "レビュー", of(d, a.verifier())), only(t, "判断", of(d, "judge"))
			if run.Rework != 0 || len(d.Attempts) != a.steps(6) || only(t, "受入テスト", of(d, "after")).Verdict != domain.Pass { // 判断のほかに、指摘なしの完了と違う処理は無い
				t.Errorf("差し戻し %d 試行 %d 件", run.Rework, len(d.Attempts))
			}
			f, c := only(t, "指摘", rev.Findings), only(t, "対応", j.Calls)
			if rev.Verdict != domain.Found || !slices.Equal(f.Touches, []string{"acceptance"}) || c.Outcome != domain.ActLater || c.Why != "" || c.Rule != domain.JudgeBySV || slices.Contains(c.Touches, "acceptance") != admitted {
				t.Errorf("レビュー %+v 判断 %+v", rev, j)
			}
			if b := only(t, "残した違反", i.Breaches); !b.Reported || b.Admitted != admitted || b.Reason != c.Reason || b.Remaining == "" || b.Revision != run.Revision || b.Judge != j.ID || i.Accepted != nil {
				t.Errorf("完了の記録 = %+v", i)
			}
			k := only(t, "後続候補", s.kept())
			said := map[bool]string{true: "SV も認めています", false: "SV は違反と認めていません"}[admitted]
			if len(s.Decisions) != 1 || k.Revision != run.Revision || k.Evidence != j.ID || !strings.Contains(k.Why, said) || !strings.Contains(k.Proposal.Body, "起きると確かめた害: 受入条件を満たさない") || !strings.Contains(k.Proposal.Body, said) {
				t.Errorf("判断 %+v", s.Decisions)
			}
			if basis := s.request(r.RequestID).Conditions[0].Basis; !strings.Contains(basis, "受入条件の違反の報告 1 件") {
				t.Errorf("達成の根拠 = %s", basis)
			}
			set := s.Settings
			set.FullCheck = "exit 1"
			a.do(h{"action": "settings", "settings": set})
			if !a.latest { // Latest では、検査の設定が変わると自動で検証し直す
				a.do(h{"action": "candidate"})
			}
			s = a.until("候補の検査", func(s state) bool { return s.newest().Check.Command == "exit 1" && s.newest().Status != "checking" })
			if c := s.newest(); c.Status != "failed" || s.issue(r.IssueID).Status != domain.Done {
				t.Errorf("候補 = %+v", c)
			}
		})
	}
}

// 主目的に関わる違反は今回直し、その指摘だけを担当に伝える。価値のない指摘は、理由を残して対応しない。
func TestAcceptanceFindingsAreSorted(t *testing.T) {
	t.Parallel()
	a, calls := harness(t,
		[]h{found(h{}, finding("甲", "acceptance"), finding("乙", "acceptance"), finding("丙", "acceptance")),
			found(checks(check("F1", "resolved"), check("F2", "remains", "acceptance")))},
		[][]h{{call("F1", "now", "acceptance"), call("F2", "later", "acceptance"), call("F3", "none")}, {call("F2", "later", "acceptance")}})
	r := a.do(fix(nil))
	s := a.done(r.IssueID)
	run := s.runs(r.IssueID)[0]
	j := of(a.detail(run.ID), "judge")
	if run.Rework != 1 || len(j) != 2 || j[0].Verdict != domain.Fail || j[0].Calls[2].Outcome != domain.ActNone || j[0].Calls[2].Reason != "F3 の理由" || len(s.Decisions) != 1 {
		t.Fatalf("実行 %+v 判断 %+v", run, j)
	}
	if b := only(t, "残した違反", s.issue(r.IssueID).Breaches); b.ID != "F2" || b.Revision != run.Revision {
		t.Errorf("残した違反 = %+v", b)
	}
	if dev := calls("develop"); len(dev) != 2 || !strings.Contains(dev[1].Prompt, "甲の根拠") || !strings.Contains(dev[1].Prompt, "F1 の理由") || strings.Contains(dev[1].Prompt, "乙") || strings.Contains(dev[1].Prompt, "丙") {
		t.Errorf("開発への返し = %+v", dev)
	}
	if p := calls("judge")[0].Prompt; !strings.Contains(p, "直す費用や、直すことで増える複雑さ") || !strings.Contains(p, "出荷の許可ではなく") || strings.Contains(p, "受入条件の不成立、権限の逸脱") {
		t.Errorf("判断の依頼 = %s", p)
	}
	facts := map[bool]string{true: "この課題の変更で起きると確かめたものだけ", false: "実際に何が起きるか"}[a.latest]
	if p := calls(a.verifier())[0].Prompt; !strings.Contains(p, facts) {
		t.Errorf("レビューの依頼 = %s", p)
	}
}

// レビューの報告を保持し、SV と見解が違うだけなら人の回答を待たずに完了する。
func TestDisputedHarmFollowsSV(t *testing.T) {
	t.Parallel()
	a, calls := harness(t, []h{found(h{}, finding("甲", "acceptance", "permission"), finding("乙", "acceptance", "loss"))}, [][]h{{call("F1", "later", "acceptance"), call("F2", "none")}})
	r := a.do(fix(nil))
	s := a.done(r.IssueID)
	run := s.runs(r.IssueID)[0]
	d := a.detail(run.ID)
	rev := only(t, "独立レビュー", of(d, a.verifier()))
	j := only(t, "指摘への判断", of(d, "judge"))
	if run.Rework != 0 || s.open(domain.AskFinding) != nil || len(s.kept()) != 1 || len(calls("judge")) != 1 ||
		rev.Verdict != domain.Found || !slices.Contains(rev.Findings[0].Touches, "permission") || !slices.Contains(rev.Findings[1].Touches, "loss") ||
		j.Verdict != domain.Pass || j.Calls[0].Outcome != domain.ActLater || j.Calls[1].Outcome != domain.ActNone || j.Calls[1].Reason != "F2 の理由" ||
		only(t, "残した違反", s.issue(r.IssueID).Breaches).By != "sv" {
		t.Errorf("報告 = %+v 判断 = %+v", rev, j)
	}
}

// SV が判断できない場合は尋ね、害を認めたら今回直す。
func TestMixedHarmIsNotLeft(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		touches []string
		sv      h
		rule    string
		view    string
	}{
		"決められない":            {[]string{"acceptance"}, call("F1", "unknown", "acceptance"), "SV が決められない指摘", "決められない。SV が認めた害: 受入条件を満たさない。F1 の理由"},
		"SV だけが害を認めて決められない": {[]string{"acceptance"}, call("F1", "unknown", "acceptance", "permission", "secret", "loss"), "SV が決められない指摘", "決められない。SV が認めた害: 受入条件を満たさない、権限の逸脱、情報の混入、データの消失。F1 の理由"},
		"報告に無い害を認めて決められない":  {[]string{}, call("F1", "unknown", "loss"), "SV が決められない指摘", "決められない。SV が認めた害: データの消失。F1 の理由"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, _ := harness(t, []h{found(h{}, finding("甲", c.touches...))}, [][]h{{c.sv}})
			r := a.do(fix(nil))
			q := a.until("利用者の判断", func(s state) bool { return s.open(domain.AskFinding) != nil }).open(domain.AskFinding)
			rule, rest, ok := strings.Cut(q.Why, "\nSV の見解: ")
			view, _, _ := strings.Cut(rest, "\n")
			if !ok || !strings.Contains(rule, "Flywheel の規則: "+c.rule) || strings.Contains(rule, "F1 の理由") || view != c.view || q.Recommend != "" || strings.Contains(q.Reason, "受入条件") {
				t.Errorf("判断カード = %+v", q)
			}
			if a.state().issue(r.IssueID).Status == domain.Done {
				t.Error("尋ねる前に完了した")
			}
			a.do(h{"action": "answer", "id": q.ID, "answer": "later"})
			s := a.done(r.IssueID)
			if b := s.issue(r.IssueID).Breaches; len(c.touches) == 0 && len(b) != 0 || len(c.touches) > 0 && only(t, "残した違反", b).By != "user" {
				t.Errorf("残した者 = %+v", b)
			}
		})
	}
	t.Run("SV も認めた混入は今回直す", func(t *testing.T) {
		t.Parallel()
		a, calls := harness(t, []h{found(h{}, finding("甲", "acceptance")), {"verdict": "pass", "previous": checks(check("F1", "resolved"))}}, [][]h{{call("F1", "later", "acceptance", "secret")}})
		r := a.do(fix(nil))
		run := a.done(r.IssueID).runs(r.IssueID)[0]
		if p := calls("develop"); run.Rework != 1 || !strings.Contains(p[1].Prompt, "（Flywheel の規則）\n  - SV の見解: 後で直す。") {
			t.Errorf("開発への返し = %s", p[len(p)-1].Prompt)
		}
	})
}

// 受入条件につながる追加検証の不合格は、合格にも、SV だけの先送りにもならない。
func TestFailedProbeOnAcceptanceStillAsks(t *testing.T) {
	t.Parallel()
	a, _ := scripted(t, [][]h{{call("F1", "later")}}, map[string]any{"picks.json": []h{{"reason": "理由", "probes": []h{probe(domain.ProbeProperty,
		h{"touches": []string{"acceptance"}, "command": []string{"sh", "-c", "echo 反例; exit 1"}, "proof": "確かめた"})}}}})
	r := a.do(fix(nil))
	q := a.until("利用者の判断", func(s state) bool { return s.open(domain.AskFinding) != nil }).open(domain.AskFinding)
	a.do(h{"action": "answer", "id": q.ID, "answer": "later"})
	run := a.done(r.IssueID).runs(r.IssueID)[0]
	if got := only(t, "結果", of(a.detail(run.ID), domain.EvidenceProbe)); got.Verdict != domain.Fail || !strings.Contains(only(t, "未確認", run.Unconfirmed), "合格していません") {
		t.Errorf("結果 = %+v 未確認 = %q", got, run.Unconfirmed)
	}
}

// 前の方針で始めた実行は、前の規則のまま利用者に尋ね、判断待ちは再起動しても完了にならない。次の実行から新しい方針になる。
func TestRunStartedUnderStrictRule(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	r := a.do(fix(h{"body": "[[待機]] [[見解の相違]]"}))
	s := a.until("開発の開始", func(s state) bool { x := s.runs(r.IssueID); return len(x) == 1 && len(x[0].Active) > 0 })
	version := s.runs(r.IssueID)[0].MethodVersion
	a.under(version, domain.JudgeStrict)
	q := a.until("前の規則での判断", func(s state) bool { return s.open(domain.AskFinding) != nil }).open(domain.AskFinding)
	if !strings.Contains(q.Why, "レビューは「受入条件を満たさない」と報告し") || !strings.Contains(q.Reason, "受入条件を満たさない") {
		t.Errorf("判断 = %+v", q)
	}
	a.under(version, domain.JudgeStrict) // 再起動
	// 次の実行も、方法の内容が同じなら同じ版の記録を使う。方法を書き換えて、新しい版で始める。
	a.do(h{"action": "method", "id": "demo", "verify": "sv"})
	next := a.do(fix(h{"body": "[[見解の相違]]"}))
	s = a.done(next.IssueID)
	if x := s.open(domain.AskFinding); x == nil || x.ID != q.ID || s.issue(r.IssueID).Status != domain.Running {
		t.Fatalf("判断待ちが遡って変わった: %+v", s.issue(r.IssueID))
	}
	if c := of(a.detail(s.runs(next.IssueID)[0].ID), "judge")[0].Calls[0]; c.Rule != domain.JudgeBySV {
		t.Errorf("次の実行の判断 = %+v", c)
	}
	a.do(h{"action": "answer", "id": q.ID, "answer": "later"})
	a.done(r.IssueID)
	if c := of(a.detail(s.runs(r.IssueID)[0].ID), "judge")[1].Calls[0]; c.Rule != domain.JudgeStrict || c.By != "user" {
		t.Errorf("前の実行の判断 = %+v", c)
	}
}
