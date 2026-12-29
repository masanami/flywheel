package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// ---- レビューに渡す材料 ----

// reviewMaterial は、レビューで優先して見るものと、累積の差分。
type reviewMaterial struct {
	since   string           // 前に調べた提出版。初回は空
	carried []domain.Finding // 解消を確かめていない前の指摘
	diffs   []diffText       // 優先する順
}

type diffText struct {
	title, body string
	file        string // 全文の置き場
}

const inlineDiff = 100_000 // 依頼に直接入れる差分の合計の長さ

// reviewMaterial は、差分の全文を dir に置く。依頼に入りきらない部分があっても、担当は全部を読める。
func (e *Engine) reviewMaterial(v *view, dir string) (*reviewMaterial, error) {
	r := v.run
	m := &reviewMaterial{}
	if v.method.Judge != "" {
		m.carried = v.carried()
		for _, x := range v.evidence {
			if x.Kind == domain.EvidenceReview && x.Revision != r.Revision {
				m.since = x.Revision
			}
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	add := func(title, name, from string) error {
		body, err := e.Git.Diff(context.Background(), mirror, from, r.Revision)
		if err != nil {
			return err
		}
		d := diffText{title: title, body: body, file: filepath.Join(dir, name)}
		m.diffs = append(m.diffs, d)
		return os.WriteFile(d.file, []byte(body), 0o600)
	}
	if m.since != "" {
		if err := add("前に調べた版からの差分", "since-last-review.diff", m.since); err != nil {
			return nil, err
		}
	}
	return m, add("開始版からの差分", "since-base.diff", r.Base)
}

// addDiffs は差分を優先する順に入れる。入りきらないものは黙って省かず、全文の場所と変わったファイルを示す。
func addDiffs(s *sheet, diffs []diffText) {
	left := inlineDiff
	for _, d := range diffs {
		if d.body == "" {
			s.add(d.title, "（変更はありません）")
			continue
		}
		note, body := "", d.body
		if len(body) > left {
			var files []string
			for l := range strings.Lines(body) {
				if f, ok := strings.CutPrefix(l, "diff --git "); ok {
					files = append(files, "- "+strings.TrimSpace(f))
				}
			}
			note = fmt.Sprintf("長いため、ここには一部だけを載せています。全文は %s（%d バイト）にあります。載っていない部分も調べ、調べきれなければ verdict を unknown にしてください。\n変わったファイル:\n%s\n\n", d.file, len(body), clip(strings.Join(files, "\n"), 20_000))
			body = clip(body, left)
		}
		left -= min(left, len(d.body))
		if body != "" && !strings.HasPrefix(body, "\n…") {
			note += "```diff\n" + body + "\n```"
		}
		s.add(d.title, note)
	}
}

// outputSchema は、担当に求める出力の形。再提出のレビューと受入評価には、前の指摘ごとに必須の答えを加え、確かめ忘れを形の上で防ぐ。
func outputSchema(v *view, role string) json.RawMessage {
	name := schemaFor(v.run.Kind, role, v.method.Judge)
	if role == domain.RoleAccept && v.run.Latest() {
		name = "criteria"
	}
	raw := schema(name)
	if role != domain.RoleEvaluate && (role != domain.RoleReview || v.method.Judge == "" || v.run.Kind == domain.KindReview) {
		return raw
	}
	carried := v.carried()
	if len(carried) == 0 {
		return raw
	}
	props, ids := map[string]any{}, []string{}
	for _, f := range carried {
		props[f.ID], ids = schema("recheck"), append(ids, f.ID)
	}
	var form map[string]any
	if err := json.Unmarshal(raw, &form); err != nil {
		panic(err) // 組み込みの形
	}
	form["properties"].(map[string]any)["previous"] = map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": ids,
		"description": "「前回の指摘」が、この版で直ったか"}
	form["required"] = append(form["required"].([]any), "previous")
	out, err := json.Marshal(form)
	if err != nil {
		panic(err)
	}
	return out
}

// foundEvidence は、報告された事実を証拠にする。合否は決めず、問題があれば判断の対象として残す。
func foundEvidence(v *view, ev *domain.Evidence, out reviewOut) *domain.Evidence {
	ev.Summary = out.Summary
	reported := settle(v, ev, out.Previous, out.Findings)
	switch {
	case out.Verdict == domain.Unknown:
		// 調べきれていない。見つけた分は、次のレビューで確かめ直すまで残す
	case (out.Verdict == domain.Pass || reported) && len(ev.Findings) > 0:
		ev.Verdict = domain.Found
	case out.Verdict == domain.Pass:
		ev.Verdict = domain.Pass
	default:
		ev.Summary += "\n（問題があるという報告ですが、指摘の内容がありません）"
	}
	return ev
}

// settle は、前の版の指摘が直ったかという答え、新しい指摘、この版の追加検証の結果を、証拠の指摘にまとめる。
// reported は、担当の報告に指摘の中身があったか。追加検証の結果から Flywheel が加えた指摘は数えない。
func settle(v *view, ev *domain.Evidence, previous map[string]domain.Check, found []domain.Finding) (reported bool) {
	carried, answers := domain.Carried(v.evidence), maps.Clone(previous)
	known, failed := domain.ProbeChecks(carried, v.probeResults())
	if last := domain.LastReview(v.evidence, v.run); last.Revision != ev.Revision { // 同じ版の調べ直しでは、その版で確かめた害を残す
		carried = domain.Renew(carried, v.probeResults())
	}
	if answers == nil {
		answers = map[string]domain.Check{}
	}
	maps.Copy(answers, known) // 追加検証で分かることは、レビュー担当の答えではなく結果で決める
	open, checks, fresh := domain.Recheck(carried, answers, found)
	ev.Checks = checks
	ev.Findings = append(open, domain.Number(v.evidence, append(fresh, failed...))...)
	return len(found) > 0 || slices.ContainsFunc(open, func(f domain.Finding) bool { _, ok := known[f.ID]; return !ok })
}

// report は、判断と修正に要る事実を文章にする。
func report(f domain.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s（%s）\n", f.ID, f.Title, f.Where)
	confirmed, supposed := f.Harms()
	if supposed != "" {
		supposed += "（通常想定する条件で性質が破れた場合。この版で起きるとは、まだ確かめていない）"
	}
	for _, x := range [][2]string{{"発生条件", f.Condition}, {"利用者への影響", f.Impact}, {"再現性と根拠", f.Basis}, {"受入条件との関係", f.Acceptance}, {"起きると確かめた害", orNone(confirmed)}, {"想定した害", supposed}, {"この版での確認（" + map[string]string{domain.StateRemains: "残っている", domain.Unknown: "確かめられない"}[f.State] + "）", f.Now}} {
		if x[1] != "" {
			fmt.Fprintf(&b, "  - %s: %s\n", x[0], x[1])
		}
	}
	return b.String()
}

func reports(fs []domain.Finding) string {
	var b strings.Builder
	for _, f := range fs {
		if f.ID != "" { // 以前の形の指摘は、証拠の詳細に入っている
			b.WriteString("\n- " + report(f))
		}
	}
	return b.String()
}

// ---- SV の判断 ----

// judge は、レビューの指摘を今回直すかを SV に判断させ、その結果で次へ進める。
func (e *Engine) judge(ctx context.Context, v *view, review domain.Evidence) error {
	j := domain.JudgeOf(v.evidence, v.run, review)
	if j == nil {
		if v.run.Stage != stageJudge {
			return e.state(v.run.ID, domain.Running, stageJudge)
		}
		_, err := e.ensure(ctx, v, e.judgeJob(v, review))
		return err
	}
	calls, _ := domain.Judge(review.Findings, j.Calls)
	var fix strings.Builder
	n, from := 0, map[bool]string{true: "受入評価の指摘", false: "独立レビューの指摘"}[v.run.Latest()]
	for i, c := range calls {
		if c.Outcome == domain.ActNow {
			n++
			f := review.Findings[i]
			if f.Probe != "" {
				from = map[bool]string{true: "受入評価と追加検証の指摘", false: "独立レビューと追加検証の指摘"}[v.run.Latest()]
			}
			f.Confirm(c.Touches) // SV が認めた害は、想定ではなく確かめた害として伝える
			why := c.Reason
			if c.Why != "" { // SV が今回直すと答えたのではないので、規則による理由と分ける
				why = c.Why + "（Flywheel の規則）\n  - SV の見解: " + svView(c)
			}
			fmt.Fprintf(&fix, "\n- %s  - 今回直す理由: %s\n", report(f), why)
		}
	}
	if n > 0 {
		text := fmt.Sprintf("提出版 %s の%sのうち、%d 件を今回直します。\n%s", short(v.run.Revision), from, n, fix.String())
		if v.run.Latest() && !v.trial() {
			return e.fix(ctx, v, text)
		}
		return e.rework(v, text)
	}
	i := slices.IndexFunc(calls, func(c domain.Call) bool { return c.Outcome == domain.ActAsk })
	if i < 0 {
		return e.stuck(v, domain.RoleJudge, "レビューの指摘への判断が揃っていません", j.Summary, nil)
	}
	return e.askFinding(v, *j, review.Findings[i], calls[i])
}

func (e *Engine) judgeJob(v *view, review domain.Evidence) job {
	r := v.run
	round := 0
	for _, x := range v.attempts { // 利用者の答えでも証拠は増えるので、試行の側で数える
		if x.Role == domain.RoleJudge && x.About != review.ID {
			round = max(round, x.Round+1)
		} else if x.Role == domain.RoleJudge {
			round = max(round, x.Round)
		}
	}
	dir := e.work(r.ID, fmt.Sprintf("judge-%d", round))
	return job{role: domain.RoleJudge, round: round, revision: r.Revision, about: review.ID, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, r.Revision, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			var kept []domain.Decision
			if v.trial() { // 固定した題材のほかに、後続候補は無い
			} else if err := e.Store.Read(func(t *store.Tx) (err error) {
				kept, err = work.KeptFindings(t, v.req.ID)
				return err
			}); err != nil {
				return aiCall{}, err
			}
			refs := e.refDirs(r.Refs)
			retry := ""
			for _, x := range v.attempts {
				if x.Role == domain.RoleJudge && x.Round == round && x.ErrorKind == "schema" {
					retry = x.Error
				}
			}
			return aiCall{prompt: judgePrompt(v, review, kept, retry, e.suiteDir, refs), workDir: dir, readDirs: slices.Concat(refPaths(refs), e.suiteDirs(v)), access: "read",
				task: map[string]any{"role": domain.RoleJudge, "title": v.issue.Title, "body": v.issue.Body, "findings": review.Findings}}, nil
		}}
}

type judgeOut struct {
	Summary string        `json:"summary"`
	Calls   []domain.Call `json:"calls"`
}

// judgeEvidence は、SV の答えに規則を当てて証拠にする。
func judgeEvidence(v *view, a domain.Attempt) (*domain.Evidence, error) {
	var out judgeOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(v.evidence, func(x domain.Evidence) bool { return x.ID == a.About })
	if i < 0 {
		return nil, fmt.Errorf("対象のレビュー %q がありません", a.About)
	}
	fs := v.evidence[i].Findings
	if err := domain.CheckCalls(fs, out.Calls); err != nil {
		return nil, err
	}
	for i := range out.Calls {
		out.Calls[i].By, out.Calls[i].Rule = "sv", v.method.Judge // 実行を始めたときの方針
	}
	calls, verdict := domain.Judge(fs, out.Calls)
	return &domain.Evidence{RunID: v.run.ID, AttemptID: a.ID, Kind: domain.EvidenceJudge, Revision: a.Revision, RefsKey: domain.RefsKey(v.run.Refs), Delegation: a.Delegation,
		Model: a.ModelActual, SessionID: a.SessionID, About: a.About, Verdict: verdict, Summary: out.Summary, Calls: calls}, nil
}

// svView は、規則を当てる前の SV の答え。SV が認めた害は、理由に書かれていなくても、すべて示す。
func svView(c domain.Call) string {
	view := map[string]string{domain.ActNow: "今回直す", domain.ActLater: "後で直す", domain.ActNone: "対応しない"}[c.Action]
	view = cmp.Or(view, "決められない") + "。"
	if admitted, _ := (domain.Finding{Touches: c.Touches}).Harms(); admitted != "" {
		view += "SV が認めた害: " + admitted + "。"
	}
	return view + c.Reason
}

// askFinding は、SV だけでは決められない指摘を 1 件ずつ利用者に確かめる。
func (e *Engine) askFinding(v *view, j domain.Evidence, f domain.Finding, c domain.Call) error {
	if v.trial() {
		return e.halt(v, domain.HaltFinding, "指摘「"+f.Title+"」への対応を、SV だけでは決められません", c.Why+"\n"+report(f))
	}
	reason := "SV が判断できないか、検証で確かめられなかった点が残っています。どれを選ぶかの推奨はありません。"
	if c.Rule != domain.JudgeBySV {
		reason = "どれを選ぶかの推奨はありません。" + domain.Held(c.Rule) + "に関わる問題と、直ったかなどを確かめられない問題は、Flywheel の規則により、SV の見解だけでは先送りせず、利用者が決めます。"
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		if v.ask() != nil || v.run.Delegation != v.req.Delegation.Version || v.run.Revision != j.Revision {
			return false, nil
		}
		v.run.Status, v.run.Wait = domain.Waiting, "あなたの判断を待っています"
		_, err := work.Ask(t, domain.Decision{Kind: domain.AskFinding, RequestID: v.req.ID, IssueID: v.issue.ID, RunID: v.run.ID, Role: domain.RoleJudge,
			Delegation: v.req.Delegation.Version, Revision: v.run.Revision, Evidence: j.ID, Finding: f.ID,
			Question:    fmt.Sprintf("%s「%s」を、今回直しますか？", map[bool]string{true: map[bool]string{true: "受入評価の指摘", false: "レビューの指摘"}[v.run.Latest()], false: "追加検証の指摘"}[f.Probe == ""], f.Title),
			Why:         "課題を完了にする前に決める必要があります。\n\nFlywheel の規則: " + c.Why + "。\nSV の見解: " + clip(svView(c), 2000) + "\n\n報告された事実:\n" + clip(report(f), 6000),
			Recommend:   "", // 規則で止めたことを、SV の勧めに見せない
			Reason:      reason,
			Alternative: "条件が起きうるか、影響が大きいか分からないなら、今回直す方が向いています。条件が実際には起きない、または影響を受け入れられると分かっているなら、後で直す方が早く完了します。",
			Impact:      cmp.Or(c.Remaining, f.Impact),
			Options: []domain.Option{{ID: "approve", Label: "今回直す", Effect: "指摘と根拠を開発担当に返します。直した版は、あらためて検証します。"},
				{ID: "later", Label: "後で直す", Effect: "後続候補に残し、この指摘では完了を止めません。"},
				{ID: "reject", Label: "見送る", Effect: "この課題を取り下げます。ここまでの記録は残ります。"}}})
		return true, err
	})
}

// askRisk は、修正の上限で残った指摘を示し、直し続けるか、残存リスクを受け入れて完了するかを利用者に尋ねる。
// 続きと見送りの選択肢は、ほかの行き詰まりと同じにする。読んでから選ぶための内容なので、どれだけ長くても省かない。
func askRisk(t *store.Tx, v *view, risks []domain.Risk, extra []domain.Option) error {
	if v.ask() != nil {
		return nil
	}
	r := &v.run
	developer, reviewer, err := v.unconfirmed()
	if err != nil {
		return err
	}
	review := domain.Find(v.evidence, *r, domain.EvidenceReview)
	j := domain.JudgeOf(v.evidence, *r, *review)
	var left, sv, own strings.Builder
	for _, x := range risks {
		fmt.Fprintf(&left, "\n%s %s（%s）\n  - 発生条件: %s\n  - 利用者への影響: %s\n", x.ID, x.Title, x.Where, x.Condition, x.Impact)
		if x.Now != "" {
			fmt.Fprintf(&left, "  - この版での確認: %s\n", x.Now)
		}
		if x.By == "user" {
			fmt.Fprintf(&own, "\n- %s: %s\n  - SV が決められなかった理由: %s", x.ID, x.Reason, cmp.Or(x.View, "記録にありません"))
		} else {
			fmt.Fprintf(&sv, "\n- %s: %s", x.ID, x.Reason)
		}
	}
	// 推奨は SV のものだけを示す。利用者が決めた分を、SV の勧めに見せない。
	recommend, reason := "approve", "SV は、次の指摘を、完了の前に直すよう勧めています。"+sv.String()
	if sv.Len() == 0 {
		recommend, reason = "", "SV の推奨はありません。"
	}
	if own.Len() > 0 {
		reason = strings.TrimSpace(reason + "\n次の指摘は、SV が今回直すかを決められず、前にあなたが今回直すと決めたものです。" + own.String())
	}
	for _, x := range []struct {
		who  string
		list []string
	}{{"開発担当の報告", developer}, {"レビュー担当の報告", reviewer}, {"SV が選んだ追加検証の結果", v.unproven()}} {
		if len(x.list) > 0 {
			left.WriteString("\n未確認のこと（" + x.who + "）:\n  - " + strings.Join(x.list, "\n  - ") + "\n")
		}
	}
	later := 0
	for _, c := range j.Calls {
		if c.Outcome == domain.ActLater {
			later++
		}
	}
	effect := "提出版 " + short(r.Revision) + " を変えずに課題を完了し、続く課題に引き継ぎます。指摘と判断は記録に残ります。"
	if later > 0 {
		effect += fmt.Sprintf("後で直す指摘 %d 件は、後続候補に残します。", later)
	}
	options := []domain.Option{{ID: "approve", Label: "もう一度任せる", Effect: "これまでの作業を引き継いで、続きから試します。補足を書くと担当に伝わります。"},
		{ID: domain.AnswerAccept, Label: "残存リスクを受け入れて完了", Effect: effect + "main への反映や公開は行いません。"}}
	options = append(options, extra...)
	drop := "取り下げます。ここまでの記録は残り、完了にはなりません。"
	if v.run.Integrated != nil {
		drop += "Latest に入った変更は、元の振る舞いへ戻します。"
	}
	options = append(options, domain.Option{ID: "reject", Label: "見送る", Effect: drop})
	r.Status, r.Wait, r.RetryAt = domain.Waiting, "あなたの判断を待っています", 0
	_, err = work.Ask(t, domain.Decision{Kind: domain.AskStuck, RequestID: v.req.ID, IssueID: r.IssueID, RunID: r.ID, Role: domain.RoleDevelop,
		Delegation: v.req.Delegation.Version, Revision: r.Revision, Evidence: j.ID,
		Question: fmt.Sprintf("「%s」に指摘が %d 件残っています。どう進めますか？", v.issue.Title, len(risks)),
		Why: fmt.Sprintf("自動で直す回数の上限（%d 回）に達しました。提出版 %s は受入テストに合格し、独立レビューも終えています。残っている問題:\n%s",
			v.method.Rework, short(r.Revision), left.String()),
		Recommend:   recommend,
		Reason:      reason,
		Alternative: "発生条件が実際の使い方では起きないか、影響を受け入れられるなら、残存リスクを受け入れて完了する方が早く進みます。同じ失敗が続くなら、開発方法の切り替えも選べます。",
		Impact:      "待っているのはこの仕事と、これを先行課題にする仕事だけです。どれを選んでも、main への反映や公開は行いません。",
		Options:     options})
	return err
}

// keepFindings は、後で直すと決めた指摘を後続候補に残す。完了と同じトランザクションで行い、同じ指摘は重ねない。
func keepFindings(t *store.Tx, v *view) ([]domain.Decision, error) {
	r := v.run
	review := domain.Find(v.evidence, r, r.Verifier())
	if review == nil {
		return nil, nil
	}
	j := domain.JudgeOf(v.evidence, r, *review)
	if j == nil {
		return nil, nil
	}
	var out []domain.Decision
	calls, _ := domain.Judge(review.Findings, j.Calls)
	for i, c := range calls {
		if c.Outcome != domain.ActLater {
			continue
		}
		f, seen := review.Findings[i], false
		for k, x := range calls[:i] { // SV が同じとみなしたものと、場所の行まで同じ報告は、先の指摘で残した。判断と理由は証拠に残る
			g := review.Findings[k]
			seen = seen || x.Outcome == domain.ActLater && (x.ID == c.Same || g.Where == f.Where && domain.FindingKey(g) == domain.FindingKey(f))
		}
		if seen {
			continue
		}
		size := c.Size
		if domain.Points(size) == 0 {
			size = "S"
		}
		ask, reason, from := "レビューで見つかった「%s」を直す課題を始めますか？", "独立レビューが根拠とともに報告した問題です。", "独立レビューで見つかり、後で直すことにした問題です"
		goal := "次の条件でも問題が起きないことを確かめられる: "
		if f.Probe != "" { // Flywheel が検証の結果から加えた指摘を、独立した裏付けのあるものに見せない
			ask, from = "追加検証の指摘「%s」に対応する課題を始めますか？", "SV が選んだ追加検証の結果から加え、後で直すことにした指摘です。独立レビューが見つけた問題ではありません"
			reason = "SV が選んだ追加検証が不合格でした。独立レビューが見つけた問題ではありません。性質の破れか検査自体の失敗かは、根拠の出力で確かめてください。"
			if f.Result == domain.Unknown || f.State == domain.Unknown {
				reason = "SV が選んだ追加検証を実施できず、性質が保たれているか分かっていません。問題があると確かめたものではなく、独立レビューが見つけた問題でもありません。"
				goal = "次の条件で追加検証を実施し、結果を確かめられる: "
			}
		}
		if r.Latest() && f.Probe == "" {
			reason, from = "受入評価の担当が、必須の基準とは別に、根拠とともに報告した問題です。", "受入評価で見つかり、後で直すことにした問題です"
		}
		breach := ""
		for _, b := range v.issue.Breaches {
			if b.ID == f.ID {
				breach = breachNote(b)
			}
		}
		d, err := work.KeepFinding(t, c.Same, domain.Decision{Kind: domain.AskProposal, RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Delegation: r.Delegation, Revision: r.Revision,
			Evidence: j.ID, Finding: f.ID, FindingKey: domain.FindingKey(f),
			Question:    fmt.Sprintf(ask, f.Title),
			Why:         "課題「" + v.issue.Title + "」の提出版 " + short(r.Revision) + " に残っています。\n" + breach + "後で直すと決めた理由: " + c.Reason,
			Recommend:   "approve",
			Reason:      reason,
			Alternative: "残る影響を受け入れられるなら、見送って記録だけを残せます。急がなければ、このまま置いておけます。",
			Impact:      "残る影響: " + cmp.Or(c.Remaining, f.Impact) + "\n規模の目安は " + size + "（" + fmt.Sprint(domain.Points(size)) + " pt）。始めると AI の使用量が発生します。",
			Proposal: &domain.Proposal{Title: f.Title, Size: size, Why: c.Reason,
				Body:       from + "（対象の版 " + short(r.Revision) + "）。\n" + breach + "\n" + report(f) + "  - 後で直すと決めた理由: " + c.Reason,
				Acceptance: goal + f.Condition},
			Options: []domain.Option{{ID: "approve", Label: "採用して始める", Effect: "課題に加えて、すぐに着手します。元の課題の成果の上で直します。"},
				{ID: "reject", Label: "見送る", Effect: "始めません。指摘と理由は記録に残ります。"}}})
		if err != nil {
			return nil, err
		}
		if d != nil {
			out = append(out, *d)
		}
	}
	return out, nil
}

// breachNote は、受入条件の違反の報告を残したことと、違反かどうかの見解の説明。
func breachNote(b domain.Breach) string {
	who := "独立レビューが受入条件の違反と報告し、SV も認めています"
	if !b.Admitted {
		who = "独立レビューは受入条件の違反と報告し、SV は違反と認めていません"
	} else if !b.Reported {
		who = "独立レビューは受入条件の違反と報告していませんが、SV が違反と認めています"
	}
	return who + "。課題は、この報告を残したまま完了しています。\n"
}

// retried は、その証拠の後で、もう一度任せると利用者が決めたか。
func (v *view) retried(ev domain.Evidence) bool {
	for _, a := range v.attempts {
		if a.ID == ev.AttemptID {
			return a.Try <= v.run.Floor[a.Role]
		}
	}
	return false
}
