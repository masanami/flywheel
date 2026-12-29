package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// Latest に統合する進め方の、受入の基準の点検と、統合した版の評価。
// 担当は開発と別のセッションで、開発の途中経過を受け取らない。独立レビューは待たない。

// continuous は、開発の実行を次の段へ進める。開始版の用意と停止の確認は develop が済ませている。
func (e *Engine) continuous(ctx context.Context, v *view) error {
	r := v.run
	developing := r.Submitted <= r.Round
	checking := r.Planned <= r.SuiteRound
	if developing && r.Stage != stageWork && r.Stage != stageRework {
		return e.state(r.ID, domain.Running, map[bool]string{true: stageRework, false: stageWork}[r.Rework+r.Conflicts > 0])
	}
	if developing {
		if e.due("clash:"+r.ID, clashEvery) {
			if err := e.forecast(ctx, r.ID); err != nil {
				return err
			}
		}
		if a, err := e.ensure(ctx, v, e.developJob(v)); err != nil {
			return err
		} else if a != nil {
			return e.takeSubmission(ctx, v, *a)
		}
	}
	if checking {
		if a, err := e.ensure(ctx, v, e.acceptJob(v)); err != nil {
			return err
		} else if a != nil {
			return e.takeCriteria(v, *a)
		}
	} else if len(r.Concerns) > 0 && len(r.Weighed) == 0 {
		if a, err := e.ensure(ctx, v, e.weighJob(v)); err != nil {
			return err
		} else if a != nil {
			return e.takeWeighings(v, *a)
		}
	}
	if err := e.arrange(ctx, v); err != nil {
		return err
	}
	// 人に確かめることができたら、この回は終える。別の失敗を取り込んで判断を重ねない。
	if now, err := e.load(r.ID); err != nil || now.ask() != nil || !now.run.Active() {
		return err
	}
	// 変更前の失敗は、ベンチマークの題材にできるように確かめておく。完了の条件ではない。
	if r.Suite != nil && !checking && domain.Find(v.evidence, r, domain.EvidenceBefore) == nil {
		if _, err := e.ensure(ctx, v, e.checkJob(v, domain.RoleBefore)); err != nil {
			return err
		}
	}
	if developing {
		return nil
	}
	if !r.Landed() {
		if hits := domain.ProtectedHits(lastFiles(r), v.req.Delegation.Protected, r.AllowedNow()); len(hits) > 0 {
			return e.askPaths(v, hits)
		}
		return e.integrate(ctx, v) // 基準の点検の終わりを待たずに統合する
	}
	if checking || len(r.Concerns) > 0 && len(r.Weighed) == 0 {
		return e.stage(v, stageWork)
	}
	if r.Suite != nil {
		after := domain.Find(v.evidence, r, domain.EvidenceAfter)
		if after == nil {
			if r.Stage != stageVerify {
				return e.state(r.ID, domain.Running, stageVerify)
			}
			_, err := e.ensure(ctx, v, e.checkJob(v, domain.RoleAfter))
			return err
		}
		switch after.Verdict {
		case domain.Unknown: // 確かめる手段の故障。受入の基準は変えず、テストだけを作り直す
			return e.redoSuite(v, "統合した版で受入テストを最後まで実行できませんでした。受入の基準は変えずに、確かめ方だけを直してください。\n"+after.Detail)
		case domain.Fail:
			return e.fix(ctx, v, "統合した版 "+short(r.Revision)+" が受入テストに合格しませんでした。\n"+after.Detail)
		}
	}
	if ok, err := e.probe(ctx, v); err != nil || !ok {
		return err
	}
	ev := domain.Find(v.evidence, r, domain.EvidenceEvaluate)
	if ev == nil || ev.Verdict == domain.Unknown && ev.SuiteBad == "" && v.again(domain.RoleEvaluate, *ev) < 2 {
		if r.Stage != stageEvaluate {
			return e.state(r.ID, domain.Running, stageEvaluate)
		}
		_, err := e.ensure(ctx, v, e.evaluateJob(v))
		return err
	}
	if ev.SuiteBad != "" && r.Suite != nil {
		return e.redoSuite(v, "受入評価の担当が、製品ではなく受入テストの側に誤りがあると報告しました。受入の基準は変えずに直してください。\n"+ev.SuiteBad)
	}
	switch ev.Verdict {
	case domain.Fail:
		return e.fix(ctx, v, "統合した版 "+short(r.Revision)+" が、必須の受入基準を満たしていません。\n"+clip(ev.Summary+"\n"+marks(ev.Marks, true), maxEvidence))
	case domain.Unknown:
		why := ev.Summary + "\n" + marks(ev.Marks, true) + "\nもう一度任せると、提出版と基準はそのままで、確かめられなかった評価だけをやり直します。"
		return e.update(r.ID, func(t *store.Tx, v *view) (bool, error) {
			return true, askStuck(t, v, domain.RoleEvaluate, "必須の受入基準を確かめられません。製品の不合格ではなく、受入の基準も変えていません", why, restoreOption(*v))
		})
	}
	if !domain.Judged(v.evidence, r, *ev) {
		return e.judge(ctx, v, *ev)
	}
	return e.complete(v)
}

// stage は、段の表示だけを合わせる。
func (e *Engine) stage(v *view, name string) error {
	if v.run.Stage == name {
		return nil
	}
	return e.state(v.run.ID, domain.Running, name)
}

// marks は、基準ごとの評価を文章にする。open なら、合格していないものだけ。
func marks(ms []domain.Mark, open bool) string {
	var b strings.Builder
	for _, m := range ms {
		if open && m.Verdict == domain.Pass {
			continue
		}
		fmt.Fprintf(&b, "\n- %s %s（%s）: %s\n  - 根拠: %s\n", m.ID, m.Text, map[bool]string{true: "必須", false: "任意"}[m.Must], map[string]string{domain.Pass: "合格", domain.Fail: "不合格", domain.Unknown: "確かめられない"}[m.Verdict], m.Basis)
		if m.Unconfirmed != "" {
			fmt.Fprintf(&b, "  - 確かめていない範囲: %s\n", m.Unconfirmed)
		}
	}
	return b.String()
}

// ---- 基準の点検 ----

type criteriaOut struct {
	acceptOut
	Criteria []domain.Criterion `json:"criteria"`
	Concerns []domain.Concern   `json:"concerns"`
}

// takeCriteria は、書き出した基準と、あれば新しい受入テストを固定する。作り直しでは、前に固定した基準を変えない。
func (e *Engine) takeCriteria(v *view, a domain.Attempt) error {
	var out criteriaOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return err
	}
	if out.Outcome == "blocked" {
		return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
			if v.run.SuiteRound != a.Round {
				return false, nil
			}
			v.run.SuiteRound++
			why := cmp.Or(out.Blocked, out.Summary)
			v.run.SuiteNote = "前回は、次の理由で進められないという報告でした。補足があれば踏まえて続けてください。\n" + why
			return true, askStuck(t, v, domain.RoleAccept, "受入の担当が、このままでは基準を確かめられないと報告しました", why, nil)
		})
	}
	for i := range out.Criteria {
		out.Criteria[i].ID = fmt.Sprintf("C%d", i+1)
	}
	for i := range out.Concerns {
		out.Concerns[i].ID = fmt.Sprintf("Q%d", i+1)
	}
	first := len(v.run.Criteria) == 0
	if err := domain.CheckCriteria(out.Criteria); first && err != nil {
		return e.redoSuite(v, err.Error()+"。依頼と受入条件から、確かめられる形で書き出してください。")
	}
	var suite *domain.Suite
	if len(out.Command) > 0 && out.Command[0] != "" {
		from := e.work(v.run.ID, fmt.Sprintf("accept-%d", a.Round), "tests")
		hash, files, err := hashTree(from, strings.Join(out.Command, "\x00"))
		if err != nil {
			return err
		}
		if files == 0 {
			return e.redoSuite(v, "command がありますが、tests/ にファイルがありません。新しいテストを作らないなら command を空にしてください。")
		}
		if err := freeze(from, e.suiteDir(hash)); err != nil {
			return err
		}
		suite = &domain.Suite{Round: a.Round, Hash: hash, Command: out.Command, Cases: out.Cases, Expect: out.Expect, Summary: out.Summary}
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if r.SuiteRound != a.Round || r.Planned > a.Round {
			return false, nil
		}
		r.Planned, r.Suite, r.SuiteNote = a.Round+1, suite, ""
		if first {
			r.Criteria, r.Concerns = out.Criteria, out.Concerns
		}
		text := fmt.Sprintf("受入の基準を %d 件書き出しました", len(r.Criteria))
		if suite != nil {
			text += "。新しい受入テストを固定しました"
		}
		if n := len(out.Concerns); first && n > 0 {
			text += fmt.Sprintf("。懸念が %d 件あり、SV が扱いを決めます", n)
		}
		return true, t.Emit(domain.Event{Kind: "run.criteria", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: text})
	})
}

func criteriaList(cs []domain.Criterion) string {
	var b strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&b, "- %s（%s、予定した確かめ方: %s）%s\n", c.ID, map[bool]string{true: "必須", false: "任意"}[c.Must], howName(c.How), c.Text)
	}
	return b.String()
}

func howName(how string) string {
	return cmp.Or(map[string]string{domain.HowSuite: "新しい受入テスト", domain.HowTest: "既存のテスト", domain.HowScreen: "画面か CLI の操作", domain.HowRead: "コードか文書の確認"}[how], how)
}

// ---- 懸念への SV の判断 ----

func (e *Engine) weighJob(v *view) job {
	r := v.run
	dir := e.work(r.ID, "weigh")
	return job{role: domain.RoleWeigh, round: r.Planned, revision: r.Base, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, r.Base, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			refs := e.refDirs(r.Refs)
			return aiCall{prompt: weighPrompt(v, lastError(v, domain.RoleWeigh, r.Planned), refs), workDir: dir, readDirs: refPaths(refs), access: "read",
				task: map[string]any{"role": domain.RoleWeigh, "title": v.issue.Title, "body": v.issue.Body, "concerns": r.Concerns}}, nil
		}}
}

type weighOut struct {
	Weighings []domain.Weighing `json:"weighings"`
}

// readWeighings は、懸念のすべてに答えがある結果だけを受け取る。
func readWeighings(v *view, a domain.Attempt) ([]domain.Weighing, error) {
	var out weighOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return nil, err
	}
	return out.Weighings, domain.CheckWeighings(v.run.Concerns, out.Weighings)
}

// takeWeighings は、懸念への扱いを記録する。範囲内の補足は開発と評価の両方に渡し、要求の変更に当たるものだけを利用者に尋ねる。
func (e *Engine) takeWeighings(v *view, a domain.Attempt) error {
	ws, err := readWeighings(v, a)
	if err != nil {
		return err
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if len(r.Weighed) > 0 || v.ask() != nil || r.Delegation != v.req.Delegation.Version {
			return false, nil
		}
		var asks []string
		for i := range ws {
			w := &ws[i]
			n := slices.IndexFunc(r.Concerns, func(c domain.Concern) bool { return c.ID == w.ID })
			w.Title = r.Concerns[n].Title
			switch w.Action {
			case domain.WeighNote:
				r.Guidance = append(r.Guidance, "受入基準の点検で見つかった「"+w.Title+"」への SV の補足: "+w.Note)
			case domain.WeighAsk:
				asks = append(asks, fmt.Sprintf("%s「%s」\n%s\nSV が決めない理由: %s\n決めてほしいこと: %s", domain.ConcernName(r.Concerns[n].Kind), w.Title, r.Concerns[n].Detail, w.Reason, w.Note))
			}
		}
		r.Weighed = ws
		if err := t.Emit(domain.Event{Kind: "run.weighed", Actor: "sv", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: fmt.Sprintf("受入基準の懸念 %d 件の扱いを決めました", len(ws))}); err != nil {
			return false, err
		}
		if len(asks) == 0 {
			return true, nil
		}
		r.Status, r.Wait = domain.Waiting, "あなたの判断を待っています"
		_, err := work.Ask(t, domain.Decision{Kind: domain.AskQuestion, RequestID: v.req.ID, IssueID: v.issue.ID, RunID: r.ID, Role: domain.RoleWeigh, Delegation: v.req.Delegation.Version,
			Question:    fmt.Sprintf("「%s」の受入条件について、決めてほしいことがあります", v.issue.Title),
			Why:         "独立した受入の担当が、実装と並行して基準を点検して見つけました。要求の変更に当たるため、SV だけでは決めていません。\n\n" + strings.Join(asks, "\n\n"),
			Recommend:   "",
			Reason:      "どちらを選ぶかの推奨はありません。",
			Alternative: "条件を変えたいときは、補足に新しい条件を書いてください。開発と評価の両方に伝わります。",
			Impact:      "待っているのは、この課題と、これを先行課題にする仕事だけです。",
			Options: []domain.Option{{ID: "approve", Label: "いまの受入条件のまま進める", Effect: "補足があれば、開発と評価の両方に伝えて続けます。"},
				{ID: "reject", Label: "見送る", Effect: "この課題を取り下げます。"}}})
		return true, err
	})
}

// ---- 評価 ----

func (e *Engine) evaluateJob(v *view) job {
	r := v.run
	round := count(v.evidence, domain.EvidenceEvaluate)
	for _, x := range v.attempts { // 止めた評価は証拠を残さない。別の版の作業場所と分ける
		if x.Role == domain.RoleEvaluate && (x.Revision != r.Revision || x.Status == domain.AttemptOK) {
			round = max(round, x.Round+1)
		} else if x.Role == domain.RoleEvaluate {
			round = max(round, x.Round)
		}
	}
	dir := e.work(r.ID, fmt.Sprintf("evaluate-%d", round))
	return job{role: domain.RoleEvaluate, round: round, revision: r.Revision, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			// 実際に動かして確かめられるように、使い捨ての写しを渡す。ここでの変更は、どの版にも入らない。
			return e.Git.Checkout(ctx, mirror, r.Revision, dir, "", false)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			diff := dir + "-diff"
			if err := os.MkdirAll(diff, 0o700); err != nil {
				return aiCall{}, err
			}
			own := r.Submissions[len(r.Submissions)-1]
			d := diffText{title: "この課題の変更（開始版から提出版まで）", file: filepath.Join(diff, "submission.diff")}
			var err error
			if d.body, err = e.Git.Diff(context.Background(), mirror, cmp.Or(r.Offered, r.Base), own.Revision); err != nil {
				return aiCall{}, err
			}
			if err := os.WriteFile(d.file, []byte(d.body), 0o600); err != nil {
				return aiCall{}, err
			}
			refs := e.refDirs(r.Refs)
			dirs := append(slices.Concat(refPaths(refs), e.suiteDirs(v)), diff)
			return aiCall{prompt: evaluatePrompt(v, d, e.suiteDir, lastError(v, domain.RoleEvaluate, round), refs), workDir: dir, readDirs: dirs, access: "write",
				task: map[string]any{"role": domain.RoleEvaluate, "title": v.issue.Title, "body": v.issue.Body, "criteria": r.Criteria, "previous": v.carried(), "rework": r.Rework, "repaired": r.Floor[domain.RoleEvaluate] > 0}}, nil
		}}
}

type evaluateOut struct {
	Summary  string                  `json:"summary"`
	Marks    []domain.Mark           `json:"marks"`
	Findings []domain.Finding        `json:"findings"`
	Previous map[string]domain.Check `json:"previous"` // Finding.ID ごと
	SuiteBad string                  `json:"suite_problem"`
}

// evaluateEvidence は、基準ごとの評価を証拠にする。基準の漏れ、根拠の無い合格、基準の追加は受け取らない。
func evaluateEvidence(v *view, a domain.Attempt) (*domain.Evidence, error) {
	var out evaluateOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return nil, err
	}
	if err := domain.CheckMarks(v.run.Criteria, out.Marks); err != nil {
		return nil, err
	}
	ev := &domain.Evidence{RunID: v.run.ID, AttemptID: a.ID, Kind: domain.EvidenceEvaluate, Suite: domain.PlanKey(v.run), Revision: a.Revision, RefsKey: domain.RefsKey(v.run.Refs), Delegation: a.Delegation,
		Model: a.ModelActual, SessionID: a.SessionID, Summary: out.Summary, SuiteBad: strings.TrimSpace(out.SuiteBad)}
	for _, c := range v.run.Criteria {
		m := out.Marks[slices.IndexFunc(out.Marks, func(m domain.Mark) bool { return m.ID == c.ID })]
		m.Text, m.Must = c.Text, c.Must
		ev.Marks = append(ev.Marks, m)
	}
	ev.Verdict = domain.MarkVerdict(ev.Marks)
	fresh := out.Findings
	for _, m := range ev.Marks { // 任意の基準の不合格は、完了を止めずに、直すかを SV が決める
		if !m.Must && m.Verdict == domain.Fail {
			fresh = append(fresh, domain.Finding{Title: "任意の受入基準を満たしていない: " + m.Text, Where: "受入基準 " + m.ID, Condition: m.Text, Impact: m.Basis, Basis: m.Basis, Acceptance: "任意の基準 " + m.ID})
		}
	}
	settle(v, ev, out.Previous, fresh)
	if ev.Verdict == domain.Pass && len(ev.Findings) > 0 {
		ev.Verdict = domain.Found
	}
	ev.Detail = marks(ev.Marks, false)
	return ev, nil
}
