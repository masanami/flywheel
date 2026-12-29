package work

import (
	"fmt"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// OpenDecisions は、要求に関わる未回答の判断依頼。
func OpenDecisions(t *store.Tx, requestID string) ([]domain.Decision, error) {
	all, err := store.Under[domain.Decision](t, requestID)
	return slices.DeleteFunc(all, func(d domain.Decision) bool { return d.Status != domain.Open }), err
}

// Ask は判断依頼を出す。
func Ask(t *store.Tx, d domain.Decision) (*domain.Decision, error) {
	d.Status, d.CreatedAt = domain.Open, t.Now()
	if err := store.Insert(t, &d); err != nil {
		return nil, err
	}
	return &d, t.Emit(domain.Event{Kind: "decision.asked", Actor: "sv", RequestID: d.RequestID, IssueID: d.IssueID, RunID: d.RunID, Text: d.Question})
}

// Void は、答える意味がなくなった判断依頼を取り消す。
func Void(t *store.Tx, d domain.Decision, reason string) error {
	d.Status, d.VoidReason, d.EndedAt = domain.Void, reason, t.Now()
	if err := store.Update(t, &d); err != nil {
		return err
	}
	if d.Kind == domain.AskConflict { // 答えが出なくなった矛盾で、課題を止め続けない
		if err := unhold(t, d.ID); err != nil {
			return err
		}
	}
	return t.Emit(domain.Event{Kind: "decision.cancelled", RequestID: d.RequestID, IssueID: d.IssueID, RunID: d.RunID, Text: d.Question})
}

// AskStart は着手の判断依頼を出す。同じ委譲の版についてすでにあれば、それを返す。
func AskStart(t *store.Tx, r domain.Request, i domain.Issue) (*domain.Decision, error) {
	open, err := OpenDecisions(t, r.ID)
	if err != nil {
		return nil, err
	}
	for _, d := range open {
		if d.Kind == domain.AskStart && d.IssueID == i.ID && d.Delegation == r.Delegation.Version {
			return &d, nil
		}
	}
	why := "依頼のときに、着手前の確認を求められています。"
	switch {
	case r.Delegation.Ask:
	case domain.AskAdded(r, i):
		why = "SV が追加した課題です。その後に除外事項が書かれたため、始めずに待っています。除外事項に当たらないかを確かめてください。\n除外事項: " + r.Delegation.Exclusions
	default:
		why = "いまの設定では、着手のたびに確かめます。"
	}
	return Ask(t, domain.Decision{Kind: domain.AskStart, RequestID: r.ID, IssueID: i.ID, Delegation: r.Delegation.Version,
		Question:    fmt.Sprintf("「%s」の開発を始めますか？", i.Title),
		Why:         why,
		Recommend:   "approve",
		Reason:      startReason(t),
		Alternative: "目的や受入条件がまだ固まっていない、または先に別の仕事を優先したいときは、見送りか相談が向いています。",
		Impact:      "承認すると AI の使用量が発生します。公開や反映は含みません。",
		Options: []domain.Option{
			{ID: "approve", Label: "始める", Effect: "開発と受入テストの作成を並行して始めます。"},
			{ID: "reject", Label: "見送る", Effect: "この課題を取り下げます。これに続く課題は始まりません。"},
		}})
}

func startReason(t *store.Tx) string {
	if s, err := t.Settings(); err == nil && s.Integration == domain.FlowLatest {
		text := "変更は隔離した作業場所で行い、開発中の Latest に統合してから、独立した担当が受入の基準で評価します。"
		if s.Reflect == nil {
			return text + "元のリポジトリは変わりません。"
		}
		return text + "元のリポジトリの枝 " + s.Reflect.Branch + " に入るのは、出荷の検証に合格した版だけです。"
	}
	return "変更は隔離した作業場所で行い、受入テストと別モデルのレビューに合格した版だけを提出します。元のリポジトリは変わりません。"
}

func (w *Service) answer(t *store.Tx, a Action) (Result, error) {
	d, err := store.Get[domain.Decision](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	r, err := store.Get[domain.Request](t, d.RequestID)
	if err != nil {
		return Result{}, err
	}
	out := Result{ID: d.ID, RequestID: d.RequestID, IssueID: d.IssueID, DecisionID: d.ID}
	if a.Answer == "retest" && d.Status == domain.Open && d.RunID != "" {
		run, err := store.Get[domain.Run](t, d.RunID)
		if err != nil {
			return Result{}, err
		}
		evidence, err := store.Under[domain.Evidence](t, d.RunID)
		if err != nil {
			return Result{}, err
		}
		*d = domain.WithRetest(*d, *run, evidence)
	}
	again, err := domain.CheckAnswer(*d, *r, a.Answer)
	if err == domain.ErrOption {
		return Result{}, invalid("%s", err)
	} else if err != nil {
		return Result{}, conflict("%s", err)
	}
	if again {
		out.Already = true
		if d.Adopted != "" { // 採ったときと同じ課題を返す。元の課題との関連は判断の記録に残る
			i, err := store.Get[domain.Issue](t, d.Adopted)
			if err != nil {
				return Result{}, err
			}
			out.RequestID, out.IssueID = i.RequestID, i.ID
		}
		return out, nil
	}
	if a.Answer == domain.AnswerRevise && strings.TrimSpace(a.Note) == "" {
		return Result{}, invalid("改める条件を、補足に書いてください")
	}
	d.Status, d.Answer, d.Note, d.EndedAt = domain.Answered, a.Answer, strings.TrimSpace(a.Note), t.Now()
	if err := store.Update(t, d); err != nil {
		return Result{}, err
	}
	if err := t.Emit(domain.Event{Kind: "decision.answered", Actor: "user", RequestID: d.RequestID, IssueID: d.IssueID, RunID: d.RunID,
		Text: d.Question + " → " + domain.OptionLabel(*d, a.Answer)}); err != nil {
		return Result{}, err
	}
	if d.Kind == domain.AskProposal {
		return out, w.answerProposal(t, r, d, &out)
	}
	if d.Kind == domain.AskConflict {
		return out, w.answerConflict(t, d)
	}
	if d.IssueID == "" {
		return out, w.answerRequest(t, r, d)
	}
	i, err := store.Get[domain.Issue](t, d.IssueID)
	if err != nil {
		return Result{}, err
	}
	if i.Status == domain.Done || i.Status == domain.Withdrawn {
		return Result{}, conflict("課題はすでに終わっています")
	}
	if a.Answer == "reject" && d.Kind != domain.AskPaths {
		if err := Withdraw(t, *i, "判断により見送りました"); err != nil {
			return Result{}, err
		}
		return out, w.settleWithdrawn(t, i.RequestID)
	}
	if d.Answer == domain.AnswerRestore {
		_, err := Restore(t, i.ID, "user")
		return out, err
	}
	if d.Kind == domain.AskStart {
		i.Auto, i.Approved = domain.AddedUnasked(*r, *i), r.Delegation.Version
		return out, store.Update(t, i)
	}
	return out, w.answerRun(t, r, d)
}

func (w *Service) answerProposal(t *store.Tx, r *domain.Request, d *domain.Decision, out *Result) error {
	if d.Answer != "approve" {
		return nil // 見送った提案は記録に残る。同じ照合を繰り返して聞き直さない
	}
	p := d.Proposal
	apart := domain.AdoptApart(*r, *d)
	if apart {
		var err error
		if r, err = splitOff(t, *r, *p); err != nil {
			return err
		}
	} else {
		if r.Delegation == nil {
			r.Delegation = &domain.Delegation{Version: 1, Scope: domain.ScopeIssue, Protected: []string{}, At: t.Now()}
			if err := carryProposals(t, *r); err != nil {
				return err
			}
		}
		r.Status, r.EndedAt = domain.Adopted, 0
		if err := store.Update(t, r); err != nil {
			return err
		}
	}
	var deps []string
	if d.FindingKey != "" && d.Flaw == "" {
		deps = []string{d.IssueID} // 指摘は、その課題の成果の中にある
	}
	body := p.Body
	if d.Note != "" { // 課題に入れて、開発・受入テスト・レビューの全員に同じ条件を伝える
		body += "\n\n採用したときの利用者の補足:\n" + d.Note
	}
	i, err := AddIssue(t, r, domain.Issue{Title: p.Title, Body: body, Acceptance: p.Acceptance, Size: p.Size, Origin: "sv", DependsOn: deps,
		Approved: r.Delegation.Version, Fixes: d.Flaw}) // 提案の承認は、その課題への着手の許可を兼ねる
	if err != nil {
		return err
	}
	if d.Flaw != "" {
		x, err := store.Get[domain.Flaw](t, d.Flaw)
		if err != nil {
			return err
		}
		x.FixID = i.ID
		if err := store.Update(t, x); err != nil {
			return err
		}
	}
	out.RequestID, out.IssueID, d.Adopted = r.ID, i.ID, i.ID
	if err := store.Update(t, d); err != nil || !apart {
		return err
	}
	return followOrder(t, d.ID, *i)
}

// splitOff は、採用した提案の課題だけを持つ要求を作る。元の要求 r は、利用者が任せるまで始めない。
// 元の要求で決めた制限と停止は引き継ぐ。
func splitOff(t *store.Tx, r domain.Request, p domain.Proposal) (*domain.Request, error) {
	d := domain.Delegation{Protected: []string{}}
	if r.Delegation != nil {
		d = *r.Delegation
	}
	d.Version, d.Scope, d.At = 1, domain.ScopeIssue, t.Now()
	n := &domain.Request{Title: p.Title, Body: p.Body, Acceptance: p.Acceptance, Status: domain.Adopted, Priority: r.Priority, Delegation: &d,
		Paused: r.Paused, PausedAt: r.PausedAt, Conditions: []domain.Condition{}, CreatedAt: t.Now()}
	if err := store.Insert(t, n); err != nil {
		return nil, err
	}
	return n, t.Emit(domain.Event{Kind: "request.delegated", Actor: "user", RequestID: n.ID, Text: n.Title})
}

// followOrder は、判断 id を待っていた会話の依頼を、採用してできた課題に結び直す。結果は、その課題が終わったときに会話へ返る。
func followOrder(t *store.Tx, id string, i domain.Issue) error {
	all, err := store.List[domain.Message](t)
	if err != nil {
		return err
	}
	for _, m := range all {
		if m.Order != nil && m.Order.DecisionID == id {
			o := *m.Order
			o.RequestID, o.IssueID = i.RequestID, i.ID
			m.Order = &o
			if err := store.Update(t, &m); err != nil {
				return err
			}
		}
	}
	return nil
}

// answerRequest は、課題の無い判断（計画や達成の照合の行き詰まり）への回答。
func (w *Service) answerRequest(t *store.Tx, r *domain.Request, d *domain.Decision) error {
	if d.Answer != "reject" {
		if d.Kind == domain.AskLimit {
			if err := liftLimit(t, r); err != nil {
				return err
			}
		}
		_, err := release(t, d.RunID)
		return err
	}
	if err := endRun(t, d.RunID, domain.Cancelled, "判断により見送りました"); err != nil {
		return err
	}
	if r.Plan && !r.Planned {
		return Decline(t, r)
	}
	r.Assess = false // 照合をやめて、達成は未確認のまま残す
	return store.Update(t, r)
}

// release は、行き詰まりの数え方を今から数え直し、実行を続けられるようにする。
func release(t *store.Tx, runID string) (*domain.Run, error) {
	run, err := store.Get[domain.Run](t, runID)
	if err != nil {
		return nil, err
	}
	if !run.Active() {
		return nil, conflict("この実行はすでに終わっています")
	}
	attempts, err := store.Under[domain.Attempt](t, run.ID)
	if err != nil {
		return nil, err
	}
	run.Floor = map[string]int{"suite": run.SuiteRound, "conflict": run.Conflicts}
	for _, a := range attempts {
		run.Floor[a.Role] = max(run.Floor[a.Role], a.Try)
	}
	run.ReworkFloor, run.Wait, run.RetryAt = run.Rework, "", 0
	return run, store.Update(t, run)
}

func liftLimit(t *store.Tx, r *domain.Request) error {
	r.Delegation.TokenLimit = 0
	return store.Update(t, r)
}

// answerRun は、止まっていた実行を続けられるようにする。続きは engine が進める。
func (w *Service) answerRun(t *store.Tx, r *domain.Request, d *domain.Decision) error {
	before, err := store.Get[domain.Run](t, d.RunID)
	if err != nil {
		return err
	}
	run, err := release(t, d.RunID)
	if err != nil {
		return err
	}
	if d.Kind == domain.AskFinding {
		run.Floor, run.ReworkFloor = before.Floor, before.ReworkFloor // 指摘を 1 件決めただけなので、どの回数も数え直さない
		if err := answerFinding(t, d); err != nil {
			return err
		}
	}
	if d.Kind == domain.AskStuck && (d.Role == domain.RolePick || d.Role == domain.RoleKit || d.Role == domain.RoleProbe) {
		// もう一度任せたのは、この担当の処理だけ。直す回数や、受入テストの作り直し、ほかの担当の失敗は数え直さない。
		floor := map[string]int{d.Role: run.Floor[d.Role]}
		for role, n := range before.Floor {
			floor[role] = max(floor[role], n)
		}
		run.Floor, run.ReworkFloor = floor, before.ReworkFloor
	}
	if d.Answer == domain.AnswerAccept {
		run.ReworkFloor = before.ReworkFloor // 直し続けることは認めていない
		return acceptRisk(t, r, d, run)
	}
	if d.Kind == domain.AskLimit {
		if err := liftLimit(t, r); err != nil {
			return err
		}
	}
	if (d.Kind == domain.AskStuck || d.Kind == domain.AskQuestion) && d.Answer == "retest" {
		run.SuiteRound++
		run.SuiteNote = strings.TrimSpace("受入テストの前提を確認し、受入条件を緩めずに作り直してください。\n" + d.Note)
		run.Round = max(0, run.Submitted-1)
		return store.Update(t, run)
	}
	note := d.Note
	switch d.Kind {
	case domain.AskFinding:
		note = "" // 判断の証拠に残し、直すなら指摘と一緒に担当へ返す
	case domain.AskQuestion:
		note = fmt.Sprintf("問い: %s\n回答: %s", d.Question, domain.OptionLabel(*d, d.Answer))
		if d.Note != "" {
			note += "\n補足: " + d.Note
		}
	case domain.AskPaths:
		if d.Answer == "approve" {
			run.Allow(d.Paths, d.Delegation)
		} else {
			run.Round++
			run.Feedback = "次のファイルは変更を認められませんでした。開始版の内容に戻し、触れずに受入条件を満たしてください: " + strings.Join(d.Paths, "、")
		}
	case domain.AskStuck:
		if d.Answer == "preserve" && run.Suite != nil {
			run.Suite.Expect = "preserve"
		}
	}
	if note != "" {
		run.Guidance = append(run.Guidance, note)
	}
	return store.Update(t, run)
}
