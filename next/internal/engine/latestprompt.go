package engine

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
)

// Latest に統合する進め方で使う指示文。

const criteriaTask = `あなたは、この課題の受入の担当です。開発と並行して、完成したことを確かめるための基準を、開発担当とは独立に書き出し、点検してください。あとで、別の担当がこの基準で、統合した版を評価します。

- criteria: 要求と受入条件から、確かめられる形の基準を書き出してください。要求に無い条件を足さず、あるものを省かないでください。満たさなければ完成と言えないものだけを must にします。
- how: 基準ごとに、いちばん確かな確かめ方を選んでください。既存のテストで足りるなら test、画面や CLI を操作して見るなら screen、コードや文書を読めば分かるなら read、新しい受入テストが要るなら suite です。新しいテストのファイルは、作る価値があるときだけ作ってください。
- concerns: 依頼や受入条件に、不足（missing）、矛盾（conflict）、過剰（excess）、重大なリスクの見落とし（risk）があれば挙げてください。基準は自分の判断で変えず、SV に扱いを決めてもらいます。無ければ空にします。
- 新しい受入テストを作らないなら、command と cases を空の配列に、expect を preserve にしてください。作るなら、下の「新しい受入テストを作るときの決まり」に従ってください。`

func criteriaPrompt(v *view, refs []place) string {
	s := &sheet{}
	s.WriteString(criteriaTask)
	s.add("新しい受入テストを作るときの決まり（この開発方法の指示）", v.method.Prompts["accept"])
	brief(s, v)
	s.add("任せた範囲", boundary(v))
	if len(v.run.Criteria) > 0 {
		s.add("固定した受入の基準", "この基準は変わりません。同じものを criteria に書き、確かめ方だけを直してください。\n"+criteriaList(v.run.Criteria))
	}
	s.add("参照資料", references(refs))
	s.add("作り直しの理由", v.run.SuiteNote)
	return s.String()
}

const weighTask = `受入の担当が、実装と並行して基準を点検し、下の懸念を挙げました。1 件ずつ扱いを決めてください。

- none: 事実と違うか、対応しなくても要求の結果に影響しない。理由を reason に書く。
- note: 要求の範囲内で解釈を補えば足りる。開発と評価の両方に伝える補足を note に書く。
- ask: 要求や受入条件そのものを変えるか、任せた範囲を越えないと決まらない。何を決めてほしいかを note に、なぜ SV では決められないかを reason に書く。

受入条件を黙って緩めたり、増やしたりしないでください。範囲内で決められることを、利用者に尋ねないでください。`

func weighPrompt(v *view, retry string, refs []place) string {
	s := &sheet{}
	s.WriteString(v.method.Prompts["advise"])
	s.add("今回すること", weighTask)
	brief(s, v)
	s.add("任せた範囲", boundary(v))
	s.add("受入の担当が書き出した基準", criteriaList(v.run.Criteria))
	var b strings.Builder
	for _, c := range v.run.Concerns {
		fmt.Fprintf(&b, "- %s %s: %s\n  - %s\n  - 担当の案: %s\n", c.ID, domain.ConcernName(c.Kind), c.Title, c.Detail, c.Suggest)
	}
	s.add("懸念", b.String())
	s.add("対象の版", "開始版 "+v.run.Base+"（いまの作業ディレクトリ、読むだけ）。開発は並行して進んでいます。")
	s.add("前の答えを使えなかった理由", retry)
	s.add("参照資料", references(refs))
	return s.String()
}

const evaluateTask = `あなたは、受入を評価する担当です。開発担当とは独立に、この版で受入の基準が満たされているかを、1 つずつ確かめてください。

- いまの作業ディレクトリは、この課題を Latest に統合した版の使い捨ての写しです。テストや製品を実際に動かして構いません。ここでの変更は、どの版にも残りません。製品のコードを直して合格させないでください。
- marks に、基準ごとの結果を 1 件ずつ書いてください。基準を足したり、まとめたり、変えたりしないでください。
- how には実際に使った方法を選びます。test 既存のテスト、suite 固定した新しい受入テスト、screen 画面や CLI の操作、read コードか文書の確認。
- basis には、動かしたコマンドや操作とその結果、または読んだ場所と分かったことを書きます。推測は根拠になりません。
- pass は、この版で確かめられたときだけです。満たしていないと確かめたら fail、環境の故障などで確かめられなければ unknown にします。確かめられないことを、製品の不合格にしないでください。確かめ残した範囲は unconfirmed に書きます（無ければ空）。
- 固定した受入テストの側が誤っていると確かめたときだけ、suite_problem に根拠を書いてください。それ以外は空にします。
- findings には、基準とは別に見つけた問題のうち、この課題の変更で起きると確かめたものだけを書いてください。コード全体の独立したレビューは、別に行います。`

func evaluatePrompt(v *view, d diffText, suites func(string) string, retry string, refs []place) string {
	r := v.run
	s := &sheet{}
	s.WriteString(evaluateTask)
	brief(s, v)
	s.add("任せた範囲", boundary(v))
	s.add("受入の基準", criteriaList(r.Criteria))
	s.add("評価する版", fmt.Sprintf("Latest の版 %d、%s（いまの作業ディレクトリ）。ほかの課題の成果も含みます。この課題の提出版は %s です。", r.Integrated.Version, r.Revision, r.Integrated.Source))
	s.add("Flywheel が統合した版で実行した受入テスト", testRecord(v, suites))
	if len(v.probeResults()) > 0 {
		s.add("追加検証（SV が選んだもの。合格していない結果は、SV が別に扱います）", probeRecord(v, suites))
	}
	s.add("開発担当の説明（確かめる対象であり、根拠ではありません）", r.Summary)
	if carried := v.carried(); len(carried) > 0 {
		s.add("前回の指摘", "前の評価で見つかり、解消を確かめていないものです。"+recheckRule+"\n"+reports(carried))
	}
	s.add("前の答えを使えなかった理由", retry)
	s.add("参照資料", references(refs))
	addDiffs(s, []diffText{d})
	return s.String()
}

const inspectTask = `あなたは、出荷する版を確かめる担当です。下の基準は、それぞれの課題を統合したときの版では満たされていました。その後に変更が加わったこの版でも、満たされているかを 1 つずつ確かめてください。

- いまの作業ディレクトリは、出荷する版の使い捨ての写しです。実際に動かして構いません。ここでの変更は、どの版にも残りません。
- marks に、基準ごとの結果を 1 件ずつ書いてください。前の合格は根拠になりません。この版で確かめた手順と結果を basis に書いてください。
- 満たしていないと確かめたら fail、環境の故障などで確かめられなければ unknown にします。
- 後から入った課題の要求が、基準の求める振る舞いを意図して変えたと、その課題の内容とこの版で確かめられたときだけ、pass とし、replacedBy に課題の ID を書いてください。根拠には、どの要求がどう置き換えたかを書きます。後の課題が誤って壊したのなら fail です。どちらか決められなければ unknown にします。置き換えでなければ replacedBy は空にします。
- 「固定した受入テストが不合格」とある基準は、置き換えられたと確かめられないかぎり、pass にできません。`

func inspectPrompt(v *view, c domain.Candidate, cs []domain.Criterion, notes map[string]string, later []domain.Issue, retry string, refs []place) string {
	s := &sheet{}
	s.WriteString(inspectTask)
	s.add("出荷する版", fmt.Sprintf("Latest の版 %d、%s（いまの作業ディレクトリ）", c.Version, c.Revision))
	var b strings.Builder
	for _, x := range cs {
		fmt.Fprintf(&b, "- %s %s\n", x.ID, x.Text)
		if x.Red {
			b.WriteString("  - 固定した受入テストが不合格\n")
		}
		if len(x.Later) > 0 {
			b.WriteString("  - 後から入った課題: " + strings.Join(x.Later, "、") + "\n")
		}
		if n := notes[x.ID]; n != "" {
			b.WriteString("  - " + n + "\n")
		}
	}
	s.add("確かめる基準", b.String())
	b.Reset()
	for _, i := range later {
		fmt.Fprintf(&b, "\n### %s %s\n%s\n受入条件: %s\n", i.ID, i.Title, clip(i.Body, 3000), clip(orNone(i.Acceptance), 2000))
	}
	s.add("後から入った課題の要求", b.String())
	if ev := domain.Find(v.evidence, v.run, domain.EvidenceFull); ev != nil {
		s.add("この版で動かした検査の結果", ev.Verdict+"\n"+clip(ev.Detail, 6000))
	}
	s.add("前の答えを使えなかった理由", retry)
	s.add("参照資料", references(refs))
	return s.String()
}

const surveyTask = `Latest に入った変更をまとめて調べる、独立レビューです。課題の完了はこのレビューを待っていません。受入の評価とは別に、変更の組み合わせで生まれた問題、見落とされた危険、保守を難しくする変更を探してください。

- いまの作業ディレクトリは、レビューを始めたときの最新の版です。この後に加わった変更は、次のレビューで調べます。
- 範囲より前からある問題は、この範囲の変更で悪くなったものだけを報告してください。
- すでに記録した問題と同じものは、挙げないでください。`

func surveyPrompt(v *view, facts string, open []domain.Flaw, d diffText) string {
	r := v.run
	s := &sheet{}
	s.WriteString(v.method.Prompts["review"])
	s.add("今回すること", surveyTask)
	s.add("報告の形", reviewForm)
	s.add("調べる範囲", fmt.Sprintf("Latest の版 %d の次から版 %d（%s、いまの作業ディレクトリ、読むだけ）まで", r.From, r.To, r.Revision))
	s.add("範囲の変更と、受入の評価", facts)
	var b strings.Builder
	for _, x := range open {
		if x.Status == domain.FlawOpen {
			fmt.Fprintf(&b, "- %s（%s）: %s\n", x.Finding.Title, x.Finding.Where, clip(x.Finding.Condition, 400))
		}
	}
	s.add("すでに記録した問題", b.String())
	addDiffs(s, []diffText{d})
	return s.String()
}

const sortTask = `独立レビューが、Latest に入った変更から下の指摘を挙げました。1 件ずつ扱いを決めてください。元の課題は受入の評価に合格して完了しており、完了は取り消しません。

- action: fix いま直す課題にする。improve 急がない改善の候補に残す。none 事実と違うか、直しても得るものがほとんど無い。
- grave: この版で実際に起きると作業ディレクトリで確かめられ、出荷すると利用者に重大な害があるものだけを true にします。true の問題が直るまで、その変更を含む版は出荷されません。可能性だけなら false にします。
- issue: 問題を持ち込んだ課題の ID。範囲の変更から決められなければ空にします。
- title、body、acceptance、size は、直すか改善するときの課題の内容です。none なら空にし、size は S にします。
- reason に、確かめたことと、そう決めた理由を書いてください。`

func sortPrompt(v *view, facts string, review domain.Evidence, retry string) string {
	s := &sheet{}
	s.WriteString(v.method.Prompts["advise"])
	s.add("今回すること", sortTask)
	s.add("対象の版", fmt.Sprintf("Latest の版 %d、%s（いまの作業ディレクトリ、読むだけ）", v.run.To, v.run.Revision))
	s.add("範囲の変更と、受入の評価", facts)
	s.add("独立レビューの要約", review.Summary)
	s.add("指摘", reports(review.Findings))
	s.add("前の答えを使えなかった理由", retry)
	return s.String()
}

// latestNotes は、Latest に統合する進め方で、開発担当に伝えること。
func latestNotes(v *view, notice []string) string {
	r := v.run
	if !r.Latest() || v.trial() {
		return ""
	}
	var b strings.Builder
	b.WriteString("- 提出すると、Flywheel が開発中の最新の版（Latest）に合わせ、軽量検査に合格したら統合します。開始版は、始めたときの Latest です。\n")
	if v.settings.Light() != "" {
		fmt.Fprintf(&b, "- 軽量検査のコマンド: %s\n", v.settings.Light())
	}
	for _, d := range notice {
		fmt.Fprintf(&b, "- 作業の間に Latest が進み、競合しそうになると、%s に知らせを書きます。提出する前に、あるかを確かめて、両立する形にしてください。\n", filepath.Join(d, "latest.md"))
	}
	if v.issue.Restores != "" {
		b.WriteString("- この課題は、Latest に入った変更を元の振る舞いへ戻すものです。対象の変更は、課題の本文にあるコミットの差分です。`git revert -m 1` などで新しいコミットとして戻し、後から入ったほかの変更は残してください。\n")
	}
	if v.issue.Previous != "" {
		b.WriteString("- 前の提出版が枝 flywheel/previous にあります。その変更は Latest からいったん取り除かれました。必要な部分を使い、問題を直してやり直してください。`git merge` では取り除いた変更が戻らないので、差分を当て直してください。\n")
		if v.issue.Setback != "" {
			b.WriteString("\n取り除いた理由（同じ問題を繰り返さないでください）:\n" + v.issue.Setback + "\n")
		}
	}
	if v.issue.Incoming != "" {
		b.WriteString("- 元の枝に外から加わった変更が、枝 flywheel/upstream にあります。`git merge flywheel/upstream`（共通の履歴が無いと断られたら `--allow-unrelated-histories` を付ける）で合わせ、両方の変更の意図を保って競合を解消してください。提出版が、この枝の履歴を含んでいなければ統合できません。\n")
	}
	return b.String()
}

var latestWords = strings.NewReplacer("独立した受入テストと、別モデルのレビュー", "軽量検査と、独立した担当による受入評価", "独立レビュー", "受入評価", "レビュー担当", "評価の担当", "レビューの報告", "評価の報告",
	"レビューの指摘", "評価の指摘", "レビューと見解", "評価と見解", "レビューは", "評価は")

// wording は、課題ごとの独立レビューを待たない進め方に合わせた、共通の指示文。利用者や担当が書いた文章には使わない。
func wording(v *view, s string) string {
	if v.run.Latest() && !v.trial() {
		return latestWords.Replace(s)
	}
	return s
}
