package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// limitedTo は、自動で直す回数を n にした標準の方法で動かす。
func limitedTo(t *testing.T, n string, reviews []h, judges [][]h) (*app, func(string) []stubCall) {
	t.Helper()
	a, calls := harnessOn(t, startByIssue, reviews, judges)
	conf := filepath.Join(a.dir, "methods", "standard", "method.yaml")
	b, err := os.ReadFile(conf)
	must(t, err)
	must(t, os.WriteFile(conf, bytes.Replace(b, []byte("rework: 3"), []byte("rework: "+n), 1), 0o600))
	return a, calls
}

func (a *app) limit() *domain.Decision {
	a.t.Helper()
	return a.until("修正の上限", func(s state) bool { return s.open(domain.AskStuck) != nil }).open(domain.AskStuck)
}

func offered(d *domain.Decision) bool {
	return slices.ContainsFunc(d.Options, func(o domain.Option) bool { return o.Label == "残存リスクを受け入れて完了" })
}

// 上限で残った軽い指摘を、利用者が受け入れて完了する。版・証拠は変わらず、依存する課題が成果を引き継ぐ。
func TestAcceptResidualRisk(t *testing.T) {
	t.Parallel()
	a, calls := limitedTo(t, "1",
		[]h{found(h{}, finding("甲"), finding("乙")), found(checks(check("F1", "remains"), check("F2", "remains")))},
		[][]h{{call("F1", "now"), call("F2", "later")}, {call("F1", "now"), call("F2", "later")}})
	r := a.do(fix(nil))
	next := a.do(fix(h{"title": "続き", "dependsOn": r.IssueID}))
	q := a.limit()
	s := a.state()
	run := s.runs(r.IssueID)[0]
	if !offered(q) || q.Recommend != "approve" || q.Revision != run.Revision || len(run.Submissions) != 2 {
		t.Fatalf("判断 = %+v", q)
	}
	for _, want := range []string{"F1 甲", "甲の条件", "甲の影響", run.Revision[:10]} {
		if !strings.Contains(q.Why, want) {
			t.Errorf("判断に %q が無い: %s", want, q.Why)
		}
	}
	if !strings.Contains(q.Reason, "F1 の理由") || strings.Contains(q.Why, "乙の影響") {
		t.Errorf("SV の根拠 = %s / %s", q.Reason, q.Why)
	}

	// 相談への賛同や再起動では、受け入れたことにならない。
	a.do(h{"action": "consult", "kind": "decision", "targetId": q.ID, "text": "残存リスクを受け入れて完了でよいと思う"})
	a.until("相談の応答", func(s state) bool { return len(s.Messages) > 1 })
	a.kill()
	a.serve()
	if s = a.state(); s.issue(r.IssueID).Status != domain.Running || s.issue(next.IssueID).Status != domain.Todo || s.open(domain.AskStuck) == nil {
		t.Fatalf("答える前に進んだ: %+v", s.Issues)
	}
	before, developed := a.detail(run.ID), len(calls("develop"))

	ok := a.do(h{"action": "answer", "key": "k", "id": q.ID, "answer": domain.AnswerAccept, "note": "社内だけで使う"})
	if again := a.do(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept}); ok.Already || !again.Already {
		t.Errorf("再送 = %+v %+v", ok, again)
	}
	s = a.done(r.IssueID)
	i := s.issue(r.IssueID)
	x := i.Accepted
	if i.Revision != run.Revision || x == nil || x.Revision != run.Revision || x.Decision != q.ID || x.By != "user" || x.At == 0 || x.Note != "社内だけで使う" || len(x.Risks) != 1 || x.Risks[0].Title != "甲" || x.Risks[0].Impact != "甲の影響" {
		t.Fatalf("受け入れの記録 = %+v %+v", i, x)
	}
	after := a.detail(run.ID)
	if len(after.Evidence) != len(before.Evidence) || len(after.Attempts) != len(before.Attempts) {
		t.Errorf("証拠 %d → %d、試行 %d → %d", len(before.Evidence), len(after.Evidence), len(before.Attempts), len(after.Attempts))
	}
	if rev, j := of(after, "review"), of(after, "judge"); rev[1].ID != x.Review || rev[1].Verdict != domain.Found || len(rev[1].Findings) != 2 || j[1].ID != x.Judge || j[1].Verdict != domain.Fail {
		t.Errorf("レビュー %+v 判断 %+v", rev, j)
	}
	if !strings.Contains(s.Home.Headline, "残存リスク") || s.Improve[0].Accepted != 1 || len(s.kept()) != 1 || s.kept()[0].Finding != "F2" {
		t.Errorf("集計 = %s %+v 候補 %+v", s.Home.Headline, s.Improve[0], s.kept())
	}

	s = a.done(next.IssueID)
	if n := s.runs(next.IssueID); len(n) != 1 || n[0].Base != run.Revision || s.issue(next.IssueID).Accepted != nil {
		t.Errorf("続きの課題 = %+v", n)
	}
	s = a.until("達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
	if b := s.request(r.RequestID).Conditions[0].Basis; !strings.Contains(b, "残存リスク") {
		t.Errorf("達成の根拠 = %s", b)
	}
	// 終わった後の再送と別の答えでも、何も増えない。
	if again := a.do(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept}); !again.Already {
		t.Errorf("完了後の再送 = %+v", again)
	}
	a.refused(h{"action": "answer", "id": q.ID, "answer": "approve"}, 409)
	count := map[string]int{}
	for _, e := range a.state().Events {
		if e.IssueID == r.IssueID {
			count[e.Kind]++
		}
	}
	if count["issue.risk_accepted"] != 1 || count["issue.done"] != 1 || count["decision.answered"] != 1 || len(a.state().runs(r.IssueID)) != 1 || len(calls("develop")) != developed+1 {
		t.Errorf("記録 = %v 開発 %d 回", count, len(calls("develop")))
	}
	if s = a.state(); s.issue(r.IssueID).Merged || len(s.Candidates) != 0 || git(t, a.repo, "rev-parse", "main") == run.Revision {
		t.Error("完了だけで反映か公開に進んだ")
	}
}

// 必須条件に関わる問題が残れば選べず、選択肢に無い答えは操作窓口でも断る。ほかの選択肢は変わらない。
func TestResidualRiskNotOffered(t *testing.T) {
	t.Parallel()
	blank := finding("甲")
	blank["condition"], blank["impact"] = "", " "
	unsure := []h{found(h{}, finding("甲"), finding("乙")), found(checks(check("F1", "remains"), check("F2", "unknown")))}
	for name, c := range map[string]struct {
		reviews []h
		judges  [][]h
		why     string
	}{
		"消失":      {[]h{found(h{}, finding("甲", "loss"))}, [][]h{{call("F1", "now")}}, "データの消失"},
		"受入":      {[]h{found(h{}, finding("甲", "acceptance"))}, [][]h{{call("F1", "now", "acceptance")}}, "受入条件を満たさない"},
		"SV が認めた": {[]h{found(h{}, finding("甲"))}, [][]h{{call("F1", "now", "secret")}}, "情報の混入"},
		"決めきれない":  {[]h{found(h{}, finding("甲"), finding("乙"))}, [][]h{{call("F1", "now"), call("F2", "unknown")}}, "決まっていません"},
		"影響の記載なし": {[]h{found(h{}, blank)}, [][]h{{call("F1", "now")}}, "発生条件と利用者への影響がレビューに書かれていません"},
		"直ったか不明":  {unsure, [][]h{{call("F1", "now"), call("F2", "later")}, {call("F1", "now"), call("F2", "now")}}, "確かめられていません"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := "0"
			if len(c.reviews) > 1 {
				n = "1"
			}
			a, _ := limitedTo(t, n, c.reviews, c.judges)
			r := a.do(fix(nil))
			q := a.limit()
			if offered(q) || !strings.Contains(q.Why, c.why) || !strings.Contains(q.Why, "F1 甲") {
				t.Errorf("判断 = %+v", q)
			}
			a.refused(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept}, 400)
			a.do(h{"action": "answer", "id": q.ID, "answer": "reject"})
			if i := a.state().issue(r.IssueID); i.Status != domain.Withdrawn || i.Accepted != nil {
				t.Errorf("見送り = %+v", i)
			}
		})
	}
	// 受入テストに合格しない版には、レビューの指摘が無くても選べない。
	a := startByIssue(t)
	conf := filepath.Join(a.dir, "methods", "demo", "method.yaml")
	b, err := os.ReadFile(conf)
	must(t, err)
	must(t, os.WriteFile(conf, bytes.Replace(b, []byte("rework: 3"), []byte("rework: 0"), 1), 0o600))
	a.do(fix(h{"body": "[[手戻り]]"}))
	if q := a.limit(); offered(q) || !strings.Contains(q.Why, "受入テストの合格") {
		t.Errorf("判断 = %+v", q)
	}
}

// 選択肢を示した後に必須の証拠が崩れたら、操作窓口が断る。判断は残り、ほかの答えを選べる。
func TestAcceptChecksAgain(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*domain.Run, *domain.Evidence){
		"受入の不合格": func(_ *domain.Run, e *domain.Evidence) {
			if e.Kind == domain.EvidenceAfter {
				e.Verdict = domain.Fail
			}
		},
		"害の判明": func(_ *domain.Run, e *domain.Evidence) {
			if e.Kind == domain.EvidenceReview {
				e.Findings[0].Touches = []string{domain.TouchPermission}
			}
		},
		"版の不一致": func(r *domain.Run, _ *domain.Evidence) { r.Revision = r.Base },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, calls := limitedTo(t, "0", []h{found(h{}, finding("甲"))}, [][]h{{call("F1", "now")}})
			r := a.do(fix(nil))
			q := a.limit()
			if !offered(q) {
				t.Fatalf("判断 = %+v", q)
			}
			a.edit(func(tx *store.Tx) error {
				run, err := store.Get[domain.Run](tx, q.RunID)
				must(t, err)
				es, err := store.Under[domain.Evidence](tx, run.ID)
				must(t, err)
				for _, e := range es {
					change(run, &e)
					must(t, store.Update(tx, &e))
				}
				return store.Update(tx, run)
			})
			a.refused(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept}, 409)
			s := a.state()
			if s.issue(r.IssueID).Status != domain.Running || s.open(domain.AskStuck) == nil || s.runs(r.IssueID)[0].Accepted != nil || len(calls("develop")) != 1 {
				t.Errorf("断った後 = %+v", s.issue(r.IssueID))
			}
			a.do(h{"action": "answer", "id": q.ID, "answer": "reject"})
		})
	}
}

// 前の版への判断は、新しい版の受け入れにならない。停止中の受け入れは再開してから完了し、範囲を変えると判断は取り消される。
func TestAcceptOnlyThatRevision(t *testing.T) {
	t.Parallel()
	left := found(checks(check("F1", "remains")))
	now := []h{call("F1", "now")}
	a, calls := limitedTo(t, "0", []h{found(h{}, finding("甲")), left, left}, [][]h{now, now, now})
	r := a.do(fix(nil))
	first := a.limit()
	a.do(h{"action": "answer", "id": first.ID, "answer": "approve", "note": "直し方の補足"})
	second := a.until("次の版の判断", func(s state) bool { d := s.open(domain.AskStuck); return d != nil && d.ID != first.ID }).open(domain.AskStuck)
	if second.Revision == first.Revision || !offered(second) || len(calls("develop")) != 2 || !strings.Contains(calls("develop")[1].Prompt, "直し方の補足") {
		t.Fatalf("もう一度任せた後 = %+v", second)
	}
	a.refused(h{"action": "answer", "id": first.ID, "answer": domain.AnswerAccept}, 409)

	a.do(h{"action": "scope", "id": r.RequestID, "exclusions": "文書"})
	a.refused(h{"action": "answer", "id": second.ID, "answer": domain.AnswerAccept}, 409)
	third := a.until("新しい範囲での判断", func(s state) bool { return s.open(domain.AskStuck) != nil }).open(domain.AskStuck)
	a.do(h{"action": "pause", "id": r.RequestID})
	a.until("停止", func(s state) bool { return s.runs(r.IssueID)[0].Status == domain.Paused })
	a.do(h{"action": "answer", "id": third.ID, "answer": domain.AnswerAccept})
	if s := a.state(); s.issue(r.IssueID).Status == domain.Done {
		t.Error("停止中に完了した")
	}
	a.do(h{"action": "resume", "id": r.RequestID})
	if x := a.done(r.IssueID).issue(r.IssueID); x.Accepted == nil || x.Accepted.Decision != third.ID || x.Revision != third.Revision {
		t.Errorf("受け入れ = %+v", x)
	}
}

// 残りを SV が加えられる仕事でも、受け入れたリスクの修正を勝手に始めない。
func TestAcceptedRiskIsNotStartedByAssess(t *testing.T) {
	t.Parallel()
	report := found(h{}, finding("甲"))
	report["unconfirmed"] = []string{"実際の利用での効果"}
	a, _ := limitedTo(t, "0", []h{report}, [][]h{{call("F1", "now")}})
	must(t, os.WriteFile(filepath.Join(filepath.Dir(a.args[1]), "advice.json"), []byte(`{"summary": "残りがあります", "conditions": [{"text": "説明", "status": "unmet", "basis": ""}],
		"next": [{"title": "甲", "body": "", "acceptance": "", "size": "S", "why": "", "same": ""}]}`), 0o600))
	r := a.do(fix(h{"scope": "request"}))
	q := a.limit()
	if !strings.Contains(q.Why, "実際の利用での効果") {
		t.Errorf("未確認のことが無い: %s", q.Why)
	}
	a.do(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept})
	s := a.until("照合の終わり", func(s state) bool {
		return slices.ContainsFunc(s.request(r.RequestID).Conditions, func(c domain.Condition) bool { return c.Text == "説明" })
	})
	if len(s.Issues) != 1 {
		t.Errorf("課題 = %+v", s.Issues)
	}
}

// 画面で流れを試すための代役でも、上限で受け入れを選べる。
func TestDemoResidualRisk(t *testing.T) {
	t.Parallel()
	a := startByIssue(t)
	r := a.do(fix(h{"body": "[[残存リスク]]"}))
	q := a.limit()
	if !offered(q) {
		t.Fatalf("判断 = %+v", q)
	}
	a.do(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept})
	if x := a.done(r.IssueID).issue(r.IssueID).Accepted; x == nil || x.Revision != q.Revision {
		t.Errorf("受け入れ = %+v", x)
	}
}

// 見解が分かれて利用者が「今回直す」と決めた指摘でも、上限で残れば選べる。前の判断を SV の判断と書かない。
func TestAcceptAfterOwnDecision(t *testing.T) {
	t.Parallel()
	a, _ := limitedTo(t, "0", []h{found(h{}, finding("甲"))}, [][]h{{call("F1", "unknown")}})
	r := a.do(fix(nil))
	ask := a.until("指摘の判断", func(s state) bool { return s.open(domain.AskFinding) != nil }).open(domain.AskFinding)
	a.refused(h{"action": "answer", "id": ask.ID, "answer": domain.AnswerAccept}, 400)
	a.do(h{"action": "answer", "id": ask.ID, "answer": "approve"})
	q := a.limit()
	if !offered(q) || q.Recommend != "" || !strings.HasPrefix(q.Reason, "SV の推奨はありません") || !strings.Contains(q.Reason, "前にあなたが") || !strings.Contains(q.Reason, "決められなかった理由: F1 の理由") {
		t.Fatalf("判断 = %+v", q)
	}
	a.do(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept})
	if x := a.done(r.IssueID).issue(r.IssueID).Accepted; x == nil || x.Risks[0].By != "user" || x.Risks[0].View != "F1 の理由" {
		t.Errorf("受け入れ = %+v", x)
	}
}

// 前の版で利用者が決めた指摘でも、この版で SV が今回直すと判断したなら、SV の推奨として示す。
func TestRiskReasonsFollowCurrentJudgement(t *testing.T) {
	t.Parallel()
	a, _ := limitedTo(t, "1", []h{found(h{}, finding("甲")), found(checks(check("F1", "remains")))}, [][]h{{call("F1", "unknown")}, {call("F1", "now")}})
	a.do(fix(nil))
	ask := a.until("指摘の判断", func(s state) bool { return s.open(domain.AskFinding) != nil }).open(domain.AskFinding)
	a.do(h{"action": "answer", "id": ask.ID, "answer": "approve"})
	if q := a.limit(); !offered(q) || q.Recommend != "approve" || !strings.HasPrefix(q.Reason, "SV は、次の指摘を") || strings.Contains(q.Reason, "あなたが") {
		t.Errorf("判断 = %+v", q)
	}
}

// 前のコミットに戻した提出では、後の版で分かった害を確かめ直していないので、古いレビューの内容では受け入れられない。
func TestRevertedRiskIsNotOffered(t *testing.T) {
	t.Parallel()
	a, calls := limitedTo(t, "2", []h{found(h{}, finding("甲")), found(checks(check("F1", "remains", "loss")))}, [][]h{{call("F1", "now")}, {call("F1", "now", "loss")}})
	must(t, os.WriteFile(filepath.Join(filepath.Dir(a.args[1]), "revert"), []byte("1"), 0o600))
	r := a.do(fix(nil))
	q := a.limit()
	sub := a.state().runs(r.IssueID)[0].Submissions
	if len(sub) != 3 || sub[0].Revision != sub[2].Revision || sub[0].Revision == sub[1].Revision || len(calls("review")) != 2 {
		t.Fatalf("前の版に戻っていない: %+v レビュー %d 回", sub, len(calls("review")))
	}
	if offered(q) || !strings.Contains(q.Why, "後の提出版のレビューで分かった問題") {
		t.Errorf("判断 = %+v", q)
	}
	a.refused(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept}, 400)
	if i := a.state().issue(r.IssueID); i.Status != domain.Running || i.Accepted != nil {
		t.Errorf("課題 = %+v", i)
	}
}

// 判断に要る内容は、どれだけ長くても判断画面に全部出る。未確認のことは、どの担当の報告かを分ける。
func TestRiskIsShownInFull(t *testing.T) {
	t.Parallel()
	long := func(name string) string { return name + strings.Repeat("長い説明。", 1000) + name + "の結び" }
	for _, action := range []string{"now", "unknown"} { // SV が勧めた指摘と、利用者が決めた指摘
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			x := finding("甲")
			x["condition"], x["impact"] = long("条件"), long("影響")
			again := check("F1", "remains")
			again["basis"] = long("確認")
			report := found(checks(again))
			report["unconfirmed"] = []string{long("レビューの未確認"), "負荷を掛けたときの動き"}
			sv := call("F1", action)
			sv["reason"] = long("理由")
			a, _ := limitedTo(t, "1", []h{found(h{}, x), report}, [][]h{{call("F1", "now")}, {sv}})
			b, err := json.Marshal([]string{long("開発の未確認"), "実際の利用での効果"})
			must(t, err)
			must(t, os.WriteFile(filepath.Join(filepath.Dir(a.args[1]), "unconfirmed.json"), b, 0o600))
			r := a.do(fix(nil))
			if action == "unknown" {
				ask := a.until("指摘の判断", func(s state) bool { return s.open(domain.AskFinding) != nil }).open(domain.AskFinding)
				a.do(h{"action": "answer", "id": ask.ID, "answer": "approve", "note": long("補足")})
			}
			q := a.limit()
			for _, want := range []string{long("条件"), long("影響"), long("確認")} {
				if !strings.Contains(q.Why, want) {
					t.Errorf("%.6s が途中で切れた", want)
				}
			}
			if !strings.Contains(q.Reason, long("理由")) || (action == "unknown" && !strings.Contains(q.Reason, long("補足"))) {
				t.Error("判断の理由が途中で切れた")
			}
			_, rest, _ := strings.Cut(q.Why, "未確認のこと（開発担当の報告）")
			dev, rev, ok := strings.Cut(rest, "未確認のこと（レビュー担当の報告）")
			if !offered(q) || !ok || !strings.Contains(dev, long("開発の未確認")) || !strings.Contains(dev, "実際の利用での効果") || !strings.Contains(rev, long("レビューの未確認")) || !strings.Contains(rev, "負荷を掛けたときの動き") {
				t.Errorf("未確認のことが揃っていない（%d バイト、%d バイト）", len(dev), len(rev))
			}
			a.do(h{"action": "answer", "id": q.ID, "answer": domain.AnswerAccept})
			if u := a.done(r.IssueID).runs(r.IssueID)[0].Unconfirmed; len(u) != 4 || u[0] != long("開発の未確認") || u[3] != "負荷を掛けたときの動き" {
				t.Errorf("完了後の未確認 %d 件", len(u))
			}
		})
	}
}
