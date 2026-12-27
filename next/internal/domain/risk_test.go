package domain

import (
	"strings"
	"testing"
)

// limited は、軽い指摘だけを残して修正の上限に達した、受け入れられる状態。
func limited() CompletionFacts {
	f := complete()
	f.Run.Submissions = []Submission{{Revision: "r", Files: []string{"a.py"}}}
	f.Evidence[2].ID, f.Evidence[2].Verdict = "V-3", Found
	f.Evidence[2].Findings = []Finding{{ID: "F1", Title: "甲", Condition: "空の入力", Impact: "止まる"}, {ID: "F2", Title: "乙"}}
	f.Evidence = append(f.Evidence, Evidence{ID: "V-4", RunID: "E", Kind: EvidenceJudge, Revision: "r", RefsKey: "a@1;", Delegation: 2, About: "V-3", Verdict: Fail,
		Calls: []Call{{ID: "F1", Action: ActNow, Reason: "直す方がよい"}, {ID: "F2", Action: ActLater}}})
	return f
}

func accept(f *CompletionFacts) {
	risks, _ := ResidualRisks(*f)
	f.Run.Accepted = &Acceptance{RunID: "E", Revision: "r", Delegation: 2, Review: "V-3", Judge: "V-4", Risks: risks, By: "user"}
}

// 受け入れられるのは、必須の証拠が揃い、害の無い指摘だけが残る版。受け入れた後に崩れても完了にしない。
func TestResidualRisks(t *testing.T) {
	f := limited()
	if risks, blocks := ResidualRisks(f); len(blocks) != 0 || len(risks) != 1 || risks[0].ID != "F1" || risks[0].Reason != "直す方がよい" {
		t.Fatalf("受け入れの対象 = %+v %q", risks, blocks)
	}
	if len(Missing(f)) == 0 {
		t.Error("受け入れていないのに完了になる")
	}
	accept(&f)
	if m := Missing(f); len(m) != 0 {
		t.Errorf("受け入れたのに不足 = %q", m)
	}
	f.Request.Paused = true
	if _, blocks := ResidualRisks(f); len(blocks) != 0 || len(Missing(f)) != 1 {
		t.Errorf("停止中の受け入れ = %q %q", blocks, Missing(f))
	}
	for name, c := range map[string]struct {
		edit func(*CompletionFacts)
		want string
	}{
		"受入テストの不合格":    {func(f *CompletionFacts) { f.Evidence[1].Verdict = Fail }, "受入テストの合格"},
		"受入テストの判定不能":   {func(f *CompletionFacts) { f.Evidence[1].Verdict = Unknown }, "受入テストの合格"},
		"別の版の受入テスト":    {func(f *CompletionFacts) { f.Evidence[1].Revision = "old" }, "受入テストの合格"},
		"変更前の結果なし":     {func(f *CompletionFacts) { f.Evidence = f.Evidence[1:] }, "変更前"},
		"調べきれないレビュー":   {func(f *CompletionFacts) { f.Evidence[2].Verdict = Unknown }, "独立レビュー"},
		"同じモデルのレビュー":   {func(f *CompletionFacts) { f.Evidence[2].Model = "opus" }, "別のモデル"},
		"以前の形の重大な指摘":   {func(f *CompletionFacts) { f.Evidence[2].Findings[0].Severity = "critical" }, "重大な指摘"},
		"前の版への判断":      {func(f *CompletionFacts) { f.Evidence[3].Revision = "old" }, "SV の判断"},
		"前の委譲":         {func(f *CompletionFacts) { f.Request.Delegation.Version = 3 }, "委譲"},
		"提出と違う版":       {func(f *CompletionFacts) { f.Run.Submissions[0].Revision = "x" }, "一致しません"},
		"保護した場所の変更":    {func(f *CompletionFacts) { f.Request.Delegation.Protected = []string{"*.py"} }, "a.py"},
		"受入条件の不成立":     {func(f *CompletionFacts) { f.Evidence[2].Findings[0].Touches = []string{TouchAcceptance} }, "受入条件を満たさない"},
		"権限の逸脱":        {func(f *CompletionFacts) { f.Evidence[2].Findings[0].Touches = []string{TouchPermission} }, "権限の逸脱"},
		"SV だけが認めた混入":  {func(f *CompletionFacts) { f.Evidence[3].Calls[0].Touches = []string{TouchSecret} }, "情報の混入"},
		"直ったか不明":       {func(f *CompletionFacts) { f.Evidence[2].Findings[0].State = Unknown }, "確かめられていません"},
		"SV が決められない指摘": {func(f *CompletionFacts) { f.Evidence[3].Calls[1].Action = Unknown }, "決まっていません"},
		"後の版のレビュー": {func(f *CompletionFacts) {
			f.Evidence = append(f.Evidence, Evidence{ID: "V-5", RunID: "E", Kind: EvidenceReview, Revision: "later", RefsKey: "a@1;", Delegation: 2, Verdict: Found, Findings: []Finding{{ID: "F1", Touches: []string{TouchLoss}}}})
		}, "後の提出版"},
		"発生条件の記載なし": {func(f *CompletionFacts) { f.Evidence[2].Findings[0].Condition = " \n" }, "発生条件がレビューに書かれていません"},
		"影響の記載なし":   {func(f *CompletionFacts) { f.Evidence[2].Findings[0].Impact = "" }, "利用者への影響がレビューに書かれていません"},
		"判断の抜け":     {func(f *CompletionFacts) { f.Evidence[3].Calls = f.Evidence[3].Calls[:1] }, "決まっていません"},
		"利用者が後回しにした消失": {func(f *CompletionFacts) {
			f.Evidence[2].Findings[1].Touches, f.Evidence[3].Calls[1].By = []string{TouchLoss}, "user"
		}, "データの消失"},
	} {
		f := limited()
		accept(&f)
		c.edit(&f)
		if _, blocks := ResidualRisks(f); !strings.Contains(strings.Join(blocks, "\n"), c.want) {
			t.Errorf("%s: 断る理由 = %q", name, blocks)
		}
		if len(Missing(f)) == 0 {
			t.Errorf("%s でも完了になる", name)
		}
	}
	// 受け入れは、示した版・委譲・判断・指摘にだけ効き、利用者のものに限る。
	for name, edit := range map[string]func(*Acceptance){
		"別の版":    func(a *Acceptance) { a.Revision = "old" },
		"別の委譲":   func(a *Acceptance) { a.Delegation = 1 },
		"別の判断":   func(a *Acceptance) { a.Judge = "V-1" },
		"別の実行":   func(a *Acceptance) { a.RunID = "E-2" },
		"別の指摘":   func(a *Acceptance) { a.Risks = []Risk{{ID: "F9"}} },
		"SV の答え": func(a *Acceptance) { a.By = "sv" },
	} {
		f := limited()
		accept(&f)
		edit(f.Run.Accepted)
		if len(Missing(f)) == 0 {
			t.Errorf("%s の受け入れで完了になる", name)
		}
	}
}

// 利用者が決めた指摘には、SV が決められなかった理由も残す。
func TestRiskKeepsWhoDecided(t *testing.T) {
	f := limited()
	f.Evidence[3].Calls[0] = Call{ID: "F1", Action: Unknown, Reason: "記録では分からない", By: "sv"}
	own := f.Evidence[3]
	own.ID, own.Calls = "V-5", []Call{{ID: "F1", Action: ActNow, Reason: "利用者が決めた", By: "user"}, {ID: "F2", Action: ActLater, By: "sv"}}
	f.Evidence = append(f.Evidence, own)
	risks, blocks := ResidualRisks(f)
	if len(blocks) != 0 || len(risks) != 1 || risks[0].By != "user" || risks[0].Reason != "利用者が決めた" || risks[0].View != "記録では分からない" {
		t.Errorf("判断した者 = %+v %q", risks, blocks)
	}
}
