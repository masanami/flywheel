package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 実行の段階（表示用）。
const (
	stagePrepare = "prepare" // 開始版と参照の固定
	stageWork    = "work"    // 開発と受入テストの作成
	stageVerify  = "verify"  // 固定した版での受入テスト
	stageReview  = "review"  // 別モデルのレビュー
	stageProbe   = "probe"   // SV が選んだ追加検証
	stageJudge   = "judge"   // レビューの指摘を今回直すかの判断
	stageRework  = "rework"  // 修正
)

// develop は開発の実行を、いまの記録から見た次の段へ進める。
func (e *Engine) develop(ctx context.Context, v *view) error {
	if held, err := e.hold(v); held || err != nil {
		return err
	}
	r := v.run
	if r.Delegation != v.req.Delegation.Version {
		return e.realign(v)
	}
	if v.ask() != nil {
		return e.waiting(v, "", domain.Wait{Kind: domain.WaitDecision, Text: "あなたの判断を待っています"})
	}
	if r.Base == "" {
		return e.prepare(ctx, v)
	}
	if r.Latest() && !v.trial() {
		return e.continuous(ctx, v)
	}
	// 開発と受入テストの作成は、同じ要求と開始版から並行して進める。
	developing := r.Submitted <= r.Round
	testing := r.Suite == nil || r.Suite.Round < r.SuiteRound
	if developing || testing {
		stage := stageWork
		if r.Rework > 0 {
			stage = stageRework
		}
		if r.Stage != stage {
			return e.state(r.ID, domain.Running, stage)
		}
	}
	if developing {
		if a, err := e.ensure(ctx, v, e.developJob(v)); err != nil {
			return err
		} else if a != nil {
			return e.takeSubmission(ctx, v, *a)
		}
	}
	if testing {
		if a, err := e.ensure(ctx, v, e.acceptJob(v)); err != nil {
			return err
		} else if a != nil {
			return e.takeSuite(v, *a)
		}
	}
	if err := e.arrange(ctx, v); err != nil {
		return err
	}
	// ここまでで人に確かめることができたら、この回は終える。進めて別の失敗を取り込むと、それについて尋ねる判断は、先の判断があるために作られない。
	if now, err := e.load(r.ID); err != nil || now.ask() != nil {
		return err
	}
	if testing {
		return nil
	}
	// 変更前の失敗は、提出を待たずに確かめておく。
	before := domain.Find(v.evidence, r, domain.EvidenceBefore)
	if before == nil {
		if _, err := e.ensure(ctx, v, e.checkJob(v, domain.RoleBefore)); err != nil {
			return err
		}
	} else if before.Verdict == domain.Unknown {
		return e.redoSuite(v, "変更前の版で受入テストを実行できませんでした。\n"+before.Detail)
	}
	if developing || before == nil {
		return nil
	}
	if !domain.BeforeOK(r, *before) {
		return e.redoSuite(v, "受入テストが変更前の版でも合格しました。変更の効果を確かめられるように作り直してください。振る舞いを保つ変更なら expect を preserve にしてください。\n"+before.Detail)
	}
	if hits := domain.ProtectedHits(lastFiles(r), v.req.Delegation.Protected, r.AllowedNow()); len(hits) > 0 {
		return e.askPaths(v, hits)
	}
	after := domain.Find(v.evidence, r, domain.EvidenceAfter)
	if after == nil {
		if r.Stage != stageVerify {
			return e.state(r.ID, domain.Running, stageVerify)
		}
		_, err := e.ensure(ctx, v, e.checkJob(v, domain.RoleAfter))
		return err
	}
	switch after.Verdict {
	case domain.Unknown:
		return e.redoSuite(v, "提出版で受入テストを最後まで実行できませんでした。\n"+after.Detail)
	case domain.Fail:
		return e.rework(v, "提出版 "+short(r.Revision)+" が受入テストに合格しませんでした。\n"+after.Detail)
	}
	if ok, err := e.probe(ctx, v); err != nil || !ok {
		return err
	}
	review := domain.Find(v.evidence, r, domain.EvidenceReview)
	if review == nil || (review.Verdict == domain.Unknown && v.retried(*review)) {
		if r.Stage != stageReview {
			return e.state(r.ID, domain.Running, stageReview)
		}
		_, err := e.ensure(ctx, v, e.reviewJob(v))
		return err
	}
	switch review.Verdict {
	case domain.Fail:
		return e.rework(v, "提出版 "+short(r.Revision)+" の独立レビューで、直す必要がある指摘がありました。\n"+clip(review.Summary+"\n"+review.Detail, maxEvidence))
	case domain.Unknown:
		return e.stuck(v, domain.RoleReview, "独立レビューで合否を決められませんでした", review.Summary+"\n"+review.Detail+reports(review.Findings), nil)
	}
	if !domain.Judged(v.evidence, r, *review) && !domain.RiskAccepted(v.facts()) {
		return e.judge(ctx, v, *review)
	}
	if v.trial() {
		return e.grade(ctx, v)
	}
	return e.complete(v)
}

func lastFiles(r domain.Run) []string {
	if n := len(r.Submissions); n > 0 {
		return r.Submissions[n-1].Files
	}
	return nil
}

// hold は、停止を頼まれていれば動いているものを止め、止まったことを記録する。
func (e *Engine) hold(v *view) (bool, error) {
	if !v.settings.Paused && !v.req.Paused {
		if v.run.Status == domain.Paused {
			return true, e.state(v.run.ID, domain.Running, "")
		}
		return false, nil
	}
	if live := v.live(); len(live) > 0 {
		if err := e.stop(live); err != nil {
			return true, err
		}
		return true, e.state(v.run.ID, domain.Running, "", domain.Wait{Kind: domain.WaitPaused, Text: "停止を頼みました。動いている処理が止まるのを待っています"})
	}
	return true, e.state(v.run.ID, domain.Paused, "", domain.Wait{Kind: domain.WaitPaused, Text: "停止中です。再開すると、続きから進めます"})
}

// realign は、変わった委譲の範囲に進行中の作業を合わせ直す。前の範囲で得た合否は使わない。
func (e *Engine) realign(v *view) error {
	if live := v.live(); len(live) > 0 {
		if err := e.stop(live); err != nil {
			return err
		}
		return e.state(v.run.ID, domain.Running, "", domain.Wait{Kind: domain.WaitOther, Text: "任せた範囲が変わったため、動いている処理を止めています"})
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if !domain.Begun(v.attempts) && domain.AskAdded(v.req, v.issue) && v.issue.Approved != v.req.Delegation.Version {
			// 枠を待つ間などで、まだ何も動かしていない。未着手に戻し、着手の判断から始める。
			i := v.issue
			if i.StartedAt >= r.StartedAt {
				i.StartedAt = 0
			}
			i.Status, i.Wait, i.WaitKind = domain.Todo, "", ""
			r.SetWaits(nil)
			r.Status, r.Reason, r.RetryAt, r.EndedAt = domain.Cancelled, "始める前に除外事項が変わったため、着手の判断を待ちます", 0, t.Now()
			return true, store.Update(t, &i)
		}
		if r.Base != "" && r.Submitted > r.Round {
			r.Round = r.Submitted
		}
		r.Delegation, r.Status, r.Wait = v.req.Delegation.Version, domain.Running, ""
		if r.Base != "" {
			r.Feedback = "依頼元が任せる範囲を変えました。新しい範囲に合わない変更があれば取り除き、受入条件を満たしているか確かめ直してください。"
		}
		return true, t.Emit(domain.Event{Kind: "run.realigned", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: v.issue.Title})
	})
}

// prepare は開始版と参照の版を固定する。開始版には先行課題の成果を必ず含める。
func (e *Engine) prepare(ctx context.Context, v *view) error {
	later := func(err error) error {
		return e.waiting(v, stagePrepare, domain.Wait{Kind: domain.WaitRetry, Text: "開始版を用意できません。時間を置いてやり直します: " + firstLine(err.Error()), RetryAt: time.Now().Add(15 * time.Second).UnixMilli()})
	}
	if v.run.RetryAt > time.Now().UnixMilli() {
		return nil
	}
	head, err := e.head(ctx, v.settings)
	if err != nil {
		return later(err)
	}
	var base string
	if v.run.Latest() {
		var wait string
		if base, wait, err = e.latestBase(v); err != nil {
			return later(err)
		} else if wait != "" {
			return e.waiting(v, stagePrepare, domain.Wait{Kind: domain.WaitOther, Text: wait})
		}
	} else if base, err = e.combine(ctx, head, v.issue.DependsOn, "先行課題の成果を合わせる"); err != nil {
		var held unsure
		var clash clashed
		switch {
		case errors.As(err, &held):
			return e.waiting(v, stagePrepare, domain.Wait{Kind: domain.WaitDecision, Text: held.Error()})
		case errors.As(err, &clash):
			return e.stuck(v, stagePrepare, "先行課題の成果を、今の "+v.settings.Branch+" に合わせられません", clash.Error(), nil)
		}
		return later(err)
	}
	refs, err := e.pinRefs(ctx, v.settings)
	if err != nil {
		return later(err)
	}
	if err := e.Git.Pin(ctx, mirror, base, "base/"+v.run.ID); err != nil {
		return err
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		if v.run.Base != "" {
			return false, nil
		}
		v.run.Base, v.run.Refs, v.run.Stage, v.run.Status, v.run.Wait, v.run.RetryAt = base, refs, stageWork, domain.Running, "", 0
		v.issue.Base = base
		return true, store.Update(t, &v.issue)
	})
}

// head は、元のリポジトリの写しを新しくして、既定の枝の先頭を返す。
func (e *Engine) head(ctx context.Context, s domain.Settings) (string, error) {
	if err := e.Git.Sync(ctx, e.Repo); err != nil {
		return "", err
	}
	return e.Git.Resolve(ctx, mirror, s.Branch)
}

func (e *Engine) developJob(v *view) job {
	r := v.run
	dir := e.work(r.ID, "develop")
	return job{role: domain.RoleDevelop, round: r.Round, revision: r.Base, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			if err := e.Git.Checkout(ctx, mirror, r.Base, dir, "flywheel/work", false); err != nil || v.issue.Previous == "" && v.issue.Incoming == "" {
				return err
			}
			for name, commit := range map[string]string{"previous": v.issue.Previous, "upstream": v.issue.Incoming} {
				if commit != "" {
					if err := e.Git.Offer(ctx, mirror, commit, dir, name); err != nil {
						return err
					}
				}
			}
			return nil
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			full, follow := developPrompt(v, dir, e.noticeDirs(r), e.refDirs(r.Refs))
			return aiCall{prompt: full, followUp: follow, workDir: dir, readDirs: append(refPaths(e.refDirs(r.Refs)), e.noticeDirs(r)...), access: "write",
				task: map[string]any{"role": domain.RoleDevelop, "title": v.issue.Title, "body": v.issue.Body, "rework": r.Rework, "conflicts": r.Conflicts, "restores": v.issue.Restores, "incoming": v.issue.Incoming}}, nil
		}}
}

type developOut struct {
	Outcome     string          `json:"outcome"`
	Summary     string          `json:"summary"`
	Size        string          `json:"size"`
	Choices     []domain.Choice `json:"choices"`
	Unconfirmed []string        `json:"unconfirmed"`
	Blocked     string          `json:"blocked"`
	Note        *domain.Note    `json:"note"`
	Question    *struct {
		Text        string `json:"text"`
		Why         string `json:"why"`
		Recommended int    `json:"recommended"`
		Reason      string `json:"reason"`
		Alternative string `json:"alternative"`
		Impact      string `json:"impact"`
		Options     []struct {
			Label  string `json:"label"`
			Effect string `json:"effect"`
		} `json:"options"`
	} `json:"question"`
}

// takeSubmission は、開発担当の結果を 1 度だけ取り込み、提出版をコミットで固定する。
func (e *Engine) takeSubmission(ctx context.Context, v *view, a domain.Attempt) error {
	var out developOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return err
	}
	pending := func(v *view) bool { return v.run.Round == a.Round && v.run.Submitted <= a.Round }
	if a.Delegation != v.run.Delegation {
		// 取り込む前に委譲が変わった。前の範囲での結果は使わず、新しい範囲で依頼し直す。
		return e.update(v.run.ID, func(_ *store.Tx, v *view) (bool, error) {
			if !pending(v) || a.Delegation == v.run.Delegation {
				return false, nil
			}
			v.run.Round++
			return true, nil
		})
	}
	// 調べている間に委譲が変わったときも取り込まない。範囲を合わせ直した後に、上で依頼し直す。
	current := func(v *view) bool {
		return pending(v) && v.run.Delegation == a.Delegation && v.req.Delegation.Version == a.Delegation
	}
	if out.Outcome == "question" && out.Question != nil && len(out.Question.Options) > 0 {
		return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
			if !current(v) || v.ask() != nil {
				return false, nil
			}
			v.run.Round++
			if v.trial() {
				return true, haltTrial(t, v, domain.HaltQuestion, "利用者への問いが出ました", out.Question.Text+"\n"+out.Question.Why)
			}
			return true, askQuestion(t, v, out)
		})
	}
	if out.Outcome != "submitted" {
		return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
			if !current(v) {
				return false, nil
			}
			v.run.Round++
			why := cmp.Or(out.Blocked, out.Summary)
			v.run.Feedback = "前回は、次の理由で進められないという報告でした。補足があれば踏まえて続けてください。\n" + why
			return true, askStuck(t, v, domain.RoleDevelop, "開発担当が、このままでは進められないと報告しました", why, nil)
		})
	}

	dir := e.work(v.run.ID, "develop")
	commit, _, err := e.Git.CommitAll(ctx, dir, v.issue.Title)
	if err != nil {
		return e.rework(v, "提出版を固定できませんでした。作業場所を直してください。\n"+clip(err.Error(), maxEvidence))
	}
	ref := fmt.Sprintf("flywheel/%s/%s-%d", cmp.Or(v.issue.ID, "bench"), v.run.ID, a.Round+1)
	if err := e.Git.Import(ctx, mirror, dir, commit, ref); err != nil {
		return err
	}
	if ok, err := e.Git.Contains(ctx, mirror, commit, v.run.Base); err != nil {
		return err
	} else if !ok {
		return e.rework(v, "提出版が開始版 "+short(v.run.Base)+" の履歴を含んでいません。先行する成果を失わないよう、開始版の上に変更を載せ直してください。")
	}
	since := v.run.Base
	if o := v.run.Offered; o != "" { // Latest を合わせて直したなら、ほかの課題の変更を、この担当の変更に数えない
		if in, err := e.Git.Contains(ctx, mirror, commit, o); err != nil {
			return err
		} else if in {
			since = o
		}
	}
	files, err := e.Git.ChangedFiles(ctx, mirror, since, commit)
	if err != nil {
		return err
	}
	if since != v.run.Base { // この課題の前の提出が Latest に入っていても、残る変更はこの課題のもの。いまの範囲で許可を照合する
		left, err := e.Git.ChangedFiles(ctx, mirror, v.run.Base, commit)
		if err != nil {
			return err
		}
		for _, f := range left {
			if !slices.Contains(files, f) && slices.ContainsFunc(v.run.Submissions, func(x domain.Submission) bool { return slices.Contains(x.Files, f) }) {
				files = append(files, f)
			}
		}
		slices.Sort(files)
	}
	if v.issue.Incoming != "" {
		if in, err := e.Git.Contains(ctx, mirror, commit, v.issue.Incoming); err != nil {
			return err
		} else if !in {
			return e.rework(v, "提出版が、取り込む元の枝の変更 "+short(v.issue.Incoming)+" の履歴を含んでいません。`git merge flywheel/upstream` で合わせ、競合を解消してから提出してください。")
		}
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		if !current(v) {
			return false, nil
		}
		r := &v.run
		r.Submitted, r.Revision, r.Summary = a.Round+1, commit, out.Summary
		r.Choices, r.Unconfirmed, r.Feedback = out.Choices, clean(out.Unconfirmed), ""
		if r.Latest() {
			r.Queued, r.Trial = t.Now(), nil
		}
		r.Submissions = append(r.Submissions, domain.Submission{Round: a.Round, Revision: commit, Files: files, Summary: out.Summary, Delegation: a.Delegation, At: t.Now(), Note: out.Note})
		if p := domain.Points(out.Size); p > 0 && v.issue.SizeBy == "provisional" {
			v.issue.Size, v.issue.Points, v.issue.SizeBy = out.Size, p, "ai"
			if err := store.Update(t, &v.issue); err != nil {
				return false, err
			}
		}
		text := "提出版 " + short(commit) + " を固定しました"
		if commit == r.Base {
			text = "開始版 " + short(commit) + " が条件を満たすとして、変更なしで提出しました"
		}
		return true, t.Emit(domain.Event{Kind: "run.submitted", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: text})
	})
}

func askQuestion(t *store.Tx, v *view, out developOut) error {
	q := out.Question
	recommended := min(max(q.Recommended, 0), len(q.Options)-1)
	var options []domain.Option
	for i, o := range q.Options {
		id := fmt.Sprintf("option-%d", i+1)
		if i == recommended {
			id = "approve" // 推奨の案。画面と API のどちらからも同じ値で選べる
		}
		options = append(options, domain.Option{ID: id, Label: o.Label, Effect: o.Effect})
	}
	options = append(options, domain.Option{ID: "reject", Label: "見送る", Effect: "この課題を取り下げます。"})
	v.run.Status, v.run.Wait = domain.Waiting, "あなたの判断を待っています"
	_, err := work.Ask(t, domain.Decision{Kind: domain.AskQuestion, RequestID: v.req.ID, IssueID: v.issue.ID, RunID: v.run.ID, Role: domain.RoleDevelop,
		Delegation: v.req.Delegation.Version, Question: q.Text, Why: q.Why, Recommend: "approve", Reason: q.Reason, Alternative: q.Alternative, Impact: q.Impact, Options: options})
	return err
}

func (e *Engine) askPaths(v *view, hits []string) error {
	if v.trial() {
		return e.halt(v, domain.HaltPaths, "変更しない約束の場所を変えました", strings.Join(hits, "、"))
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		if v.ask() != nil || v.run.Delegation != v.req.Delegation.Version { // 前の範囲との照合を、新しい委譲の判断にしない
			return false, nil
		}
		v.run.Status, v.run.Wait = domain.Waiting, "あなたの判断を待っています"
		_, err := work.Ask(t, domain.Decision{Kind: domain.AskPaths, RequestID: v.req.ID, IssueID: v.issue.ID, RunID: v.run.ID,
			Delegation: v.req.Delegation.Version, Revision: v.run.Revision, Paths: hits,
			Question:    fmt.Sprintf("「%s」で、変更しない約束のファイルを変えてもよいですか？", v.issue.Title),
			Why:         "提出版に、保護した場所の変更が含まれています: " + strings.Join(hits, "、") + "。検証の前に止めています。",
			Recommend:   "reject",
			Reason:      "依頼のときに除外された場所です。触れずに済む直し方を先に試せます。",
			Alternative: "その場所を変えないと受入条件を満たせないと分かっているなら、認める方が早く進みます。",
			Impact:      "認めるのは、この課題のこのファイルだけです。",
			Options: []domain.Option{{ID: "approve", Label: "この変更を認める", Effect: "提出版をこのまま検証します。"},
				{ID: "reject", Label: "触れずに直す", Effect: "開発担当に戻し、保護した場所を元に戻してもらいます。"}}})
		return true, err
	})
}

const maxEvidence = 60_000 // 道具の出力など、要点が先頭にある証拠の長さ

// rework は、失敗の証拠を開発担当に返す。決めた回数を超えたら、続ける前に人に確かめる。
// 証拠は省かずに渡す。今回直す指摘が途中で切れると、依頼していない修正の回数だけが減る。
func (e *Engine) rework(v *view, evidence string) error {
	revision, round := v.run.Revision, v.run.Round
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if r.Revision != revision || r.Round != round {
			return false, nil
		}
		r.Rework++
		r.Round = nextRound(v) // テストの再作成で提出時の回に戻った後は、それ以降に受けた質問や行き詰まりを再利用しない
		r.Feedback, r.Queued, r.Trial = evidence, 0, nil
		if err := t.Emit(domain.Event{Kind: "run.rework", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: firstLine(evidence)}); err != nil {
			return false, err
		}
		if v.trial() && r.Rework > v.method.Rework {
			r.Rework-- // 数えるのは、実際に戻した回数
			return true, haltTrial(t, v, domain.HaltRework, fmt.Sprintf("%d 回直しても検証に合格しません", r.Rework), evidence)
		}
		if r.Rework-r.ReworkFloor > v.method.Rework {
			title := fmt.Sprintf("%d 回直しても検証に合格しません", r.Rework-1)
			extra := []domain.Option{{ID: "retest", Label: "受入テストを作り直す", Effect: "提出版はそのままにして、テストの方を作り直して確かめます。"}}
			if r.Latest() {
				return true, stuckLatest(t, v, title, evidence)
			}
			if round == r.Submitted-1 { // 戻すのは、いまの提出版の問題。提出を固定できなかったときは、前の版の受け入れを尋ねない
				risks, blocks := domain.ResidualRisks(v.facts())
				if len(blocks) == 0 {
					return true, askRisk(t, v, risks, extra)
				}
				title += "。Flywheel の規則により、この提出版は、残存リスクを受け入れて完了にはできません（" + clip(strings.Join(blocks, "、"), 1500) + "）"
			}
			return true, askStuck(t, v, domain.RoleDevelop, title, evidence, extra)
		}
		return true, nil
	})
}

// redoSuite は、受入テスト自体の問題を受入テスト担当に返す。
func (e *Engine) redoSuite(v *view, note string) error {
	if v.trial() { // 受入テストも題材の一部なので、作り直さない
		return e.halt(v, domain.HaltSuite, "固定した受入テストで判定できませんでした", note)
	}
	suite := v.run.SuiteRound
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if r.SuiteRound != suite {
			return false, nil
		}
		if r.SuiteRound-r.Floor["suite"] >= 2 {
			extra := []domain.Option{}
			if e := domain.Find(v.evidence, *r, domain.EvidenceBefore); e != nil && e.Verdict == domain.Pass && !r.Latest() {
				extra = append(extra, domain.Option{ID: "preserve", Label: "振る舞いを保つ変更として進める", Effect: "変更前から合格するテストとして扱い、提出版の合格とレビューで判断します。"})
			}
			return true, askStuck(t, v, domain.RoleAccept, "変更の前後を見分けられる受入テストを用意できません", note, extra)
		}
		r.SuiteRound++
		r.SuiteNote = clip(note, 8000)
		return true, t.Emit(domain.Event{Kind: "run.tests_redo", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: firstLine(note)})
	})
}

// complete は、必要な証拠・版・委譲・未解決事項をもう一度照合し、揃っていれば課題を完了にする。
func (e *Engine) complete(v *view) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if missing := domain.Missing(v.facts()); len(missing) > 0 {
			return true, askStuck(t, v, "", "完了に必要なものが揃っていません", "足りないもの: "+strings.Join(missing, "、"), nil)
		}
		developer, reviewer, err := v.unconfirmed()
		if err != nil {
			return false, err
		}
		if r.Latest() { // 根拠は、基準ごとの評価に残っている
			for _, m := range domain.Find(v.evidence, *r, domain.EvidenceEvaluate).Marks {
				if m.Unconfirmed != "" {
					reviewer = append(reviewer, m.Text+": "+m.Unconfirmed)
				}
				if !m.Must && m.Verdict == domain.Unknown {
					reviewer = append(reviewer, "任意の基準「"+m.Text+"」: "+m.Basis)
				}
			}
			v.issue.Version = r.Integrated.Version
		}
		r.Unconfirmed = clean(slices.Concat(developer, reviewer, v.unproven()))
		r.Status, r.Stage, r.Wait, r.RetryAt, r.EndedAt = domain.Done, domain.Done, "", 0, t.Now()
		i := &v.issue
		i.Status, i.Revision, i.Wait, i.WaitKind, i.EndedAt = domain.Done, r.Revision, "", "", t.Now()
		if review := domain.Find(v.evidence, *r, r.Verifier()); !domain.Judged(v.evidence, *r, *review) {
			i.Accepted = r.Accepted // 指摘が片付いた通常の完了と区別する
		} else if j := domain.JudgeOf(v.evidence, *r, *review); j != nil {
			i.Breaches = domain.Breaches(*review, *j)
		}
		if err := store.Update(t, i); err != nil {
			return false, err
		}
		// 課題を終えてから残す。候補を採ったこの課題でまた後回しにした指摘は、採った候補と重なるとみなさず、新しい候補にする。
		kept, err := keepFindings(t, v)
		if err != nil {
			return false, err
		}
		for _, d := range kept {
			if err := t.Emit(domain.Event{Kind: "finding.kept", Actor: "sv", RequestID: r.RequestID, IssueID: i.ID, RunID: r.ID, Text: d.Proposal.Title}); err != nil {
				return false, err
			}
		}
		if a := i.Accepted; a != nil {
			if err := t.Emit(domain.Event{Kind: "issue.risk_accepted", Actor: a.By, RequestID: r.RequestID, IssueID: i.ID, RunID: r.ID,
				Text: fmt.Sprintf("%s（提出版 %s、指摘 %d 件、判断 %s）", i.Title, short(a.Revision), len(a.Risks), a.Decision)}); err != nil {
				return false, err
			}
		}
		return true, t.Emit(domain.Event{Kind: "issue.done", RequestID: r.RequestID, IssueID: i.ID, RunID: r.ID, Text: i.Title})
	})
}

// facts は、完了にしてよいかを決める事実。
func (v *view) facts() domain.CompletionFacts {
	return domain.CompletionFacts{Settings: v.settings, Request: v.req, Issue: v.issue, Run: v.run, Developer: domain.DeveloperOf(v.run, v.attempts), Evidence: v.evidence, Open: v.open, Verify: v.method.Verify}
}

// unconfirmed は、提出版について確かめられなかったと、開発担当とレビュー担当がそれぞれ報告したこと。
func (v *view) unconfirmed() (developer, reviewer []string, err error) {
	ev := domain.Find(v.evidence, v.run, domain.EvidenceReview) // 受入評価の未確認は、基準ごとに残る
	for _, a := range v.attempts {
		if ev == nil || a.ID != ev.AttemptID {
			continue
		}
		var o reviewOut
		if err := json.Unmarshal(a.Output, &o); err != nil {
			return nil, nil, err
		}
		reviewer = clean(o.Unconfirmed)
	}
	return clean(v.run.Unconfirmed), reviewer, nil
}

func clean(list []string) []string {
	out := []string{}
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func short(rev string) string { return rev[:min(len(rev), 10)] }

// copyTree は、普通のファイルとディレクトリだけを写す。リンクは、外を指せるので写さない。
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		_ = os.Remove(dst)
		return os.WriteFile(dst, b, info.Mode().Perm()|0o600)
	})
}
