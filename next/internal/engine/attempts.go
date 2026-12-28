package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/talk"
	"github.com/masanami/flywheel/next/internal/work"
)

//go:embed schemas/*.json
var schemas embed.FS

func schema(name string) json.RawMessage {
	b, err := schemas.ReadFile("schemas/" + name + ".json")
	if err != nil {
		panic(err)
	}
	return b
}

// schemaFor は、実行の種類と役割に合う出力の形の名前。judge は、開発方法の版に固定した指摘の扱い。
func schemaFor(kind, role, judge string) string {
	if role == domain.RoleGrade {
		return "review"
	}
	if role == domain.RoleReview && judge == "" && kind != domain.KindReview {
		return "review-severity" // レビュー担当が重大判定をしていた頃に始めた実行
	}
	if role != domain.RoleAdvise {
		return role
	}
	switch kind {
	case domain.KindPlan:
		return "plan"
	case domain.KindConsult, domain.KindResearch, domain.KindDocument, domain.KindChoose:
		return kind
	}
	return "advice"
}

const (
	maxTries     = 3                // 一時的な失敗でやり直す回数
	startTimeout = 20 * time.Second // 起動の記録が残らないとき、起動しなかったと確かめに行くまで
)

// job は、起動する 1 つの処理。
type job struct {
	role     string
	round    int
	revision string
	suite    string
	about    string // 判断の対象にするレビューの証拠か、追加検証の選択の証拠
	probe    string // 動かす追加検証
	slot     string
	// prepare は作業場所を用意する。何度呼んでも同じ結果になる。
	prepare func(ctx context.Context, a *domain.Attempt) error
	// ai は AI への依頼。検査では nil。
	ai func(a *domain.Attempt) (aiCall, error)
	// commands は、Flywheel が直接動かす検査。許可は、起動の直前に読み直した s だけから決める。
	commands func(s domain.Settings, a *domain.Attempt) (attempt.Spec, error)

	// 会話を続けるプロセスへ渡す依頼（相談）で使う。
	agent   *domain.Agent
	session *talk.Session
	deliver func(a *domain.Attempt, dir string) error
}

type aiCall struct {
	prompt   string // 新しい会話で渡す全体
	followUp string // 同じ会話の続きで渡す、変わった分だけ
	task     any
	workDir  string
	readDirs []string
	access   string
}

// ensure は、役割と番号の組の処理が終わっていれば返し、まだなら起動するか待つ（nil を返す）。
func (e *Engine) ensure(ctx context.Context, v *view, j job) (*domain.Attempt, error) {
	var last *domain.Attempt
	fails := 0
	for i := range v.attempts {
		a := &v.attempts[i]
		if a.Role != j.role || a.Round != j.round {
			continue
		}
		last = a
		if a.Status == domain.AttemptFailed && a.Try > v.run.Floor[j.role] && a.ErrorKind != "usage_limit" {
			fails++
		}
	}
	if last != nil {
		switch last.Status {
		case domain.AttemptLive:
			if last.Unsure {
				return nil, e.waiting(v, "", domain.Wait{Role: j.role, Kind: domain.WaitUnsure, Text: "処理が動いているか確かめられません。二重に始めず、終わるのを待っています"})
			}
			return nil, nil
		case domain.AttemptOK:
			return last, nil
		case domain.AttemptFailed:
			if last.Try > v.run.Floor[j.role] {
				limit := maxTries
				switch last.ErrorKind {
				case "auth", "spawn", "timeout", "other", domain.HaltLeak:
					limit = 1 // 同じことを繰り返しても変わらない
				}
				if fails >= limit && v.trial() {
					return nil, e.halt(v, domain.HaltFor(j.role, last.ErrorKind), roleName(j.role)+"を続けられません", last.Error)
				}
				if fails >= limit {
					return nil, e.stuck(v, j.role, roleName(j.role)+"を続けられません", last.Error, nil)
				}
				if at := last.RetryAt; at > time.Now().UnixMilli() {
					return nil, e.waiting(v, "", domain.Wait{Role: j.role, Kind: domain.WaitRetry, Text: "一時的な失敗のため、時間を置いてやり直します: " + firstLine(last.Error), RetryAt: at})
				}
			}
		}
	}
	return nil, e.launch(ctx, v, j)
}

func (e *Engine) launch(ctx context.Context, v *view, j job) error {
	if reason, limit := v.mayLaunch(); reason != "" {
		return e.refuse(v, reason, limit)
	}
	wait := func(kind, on, why string, retryAt int64) error {
		return e.waiting(v, "", domain.Wait{Role: j.role, Kind: kind, On: on, Text: why, RetryAt: retryAt})
	}
	agent, ai := v.method.Agent(j.role), j.ai != nil || j.deliver != nil
	if j.agent != nil {
		agent = *j.agent
	}
	if ai {
		cfg, ok := e.Harness[agent.Harness]
		h := harness.New(agent.Harness)
		if !ok || h == nil {
			return wait(domain.WaitSetup, agent.Harness, fmt.Sprintf("ハーネス %s はこの環境で使えません。設定か開発方法を変えると続きます", agent.Harness), 0)
		}
		if err := h.Available(cfg); err != nil {
			return wait(domain.WaitSetup, agent.Harness, err.Error()+"。使えるようになると続きます", 0)
		}
		l, err := e.Machine.Blocked(agent.Harness)
		if err != nil {
			return err
		}
		if l != nil {
			return wait(domain.WaitLimit, agent.Harness, fmt.Sprintf("%s の利用制限が解けるのを待っています", agent.Harness), l.Until.UnixMilli())
		}
	} else if why := e.holdCheck(v.settings); why != "" {
		return wait(domain.WaitSetup, "", why, 0)
	}
	var held *os.File
	if j.deliver == nil { // 会話の枠は、発言を渡した先で番人が取る
		hold := e.Machine.Hold
		if v.spare() { // 通常の仕事を先に進める
			why, err := e.yield(j.slot)
			if err != nil {
				return err
			}
			if why != "" {
				return wait(domain.WaitOther, "", why, 0)
			}
			hold = e.Machine.HoldSpare
		}
		lease, busy, err := hold(j.slot, e.holder(v.run.ID, j.role))
		if err != nil {
			return err
		}
		if lease == nil {
			return wait(domain.WaitSlot, j.slot, busy, 0)
		}
		// 渡した子がロックを持ち続けるので、こちらは閉じるだけでよい。
		defer func() { _ = lease.Close() }()
		held = lease.File()
	}
	exposed := false
	if ai && v.trial() {
		why, open, err := e.exposure(ctx, v, j.role, agent.Harness)
		if err != nil {
			return err
		}
		if why != "" {
			return wait(domain.WaitSetup, agent.Harness, why, 0)
		}
		exposed = open
	}

	a := domain.Attempt{RunID: v.run.ID, Role: j.role, Round: j.round, Try: 1, Status: domain.AttemptLive,
		Revision: j.revision, Suite: j.suite, About: j.about, Probe: j.probe, Delegation: v.run.Delegation, Unconfined: !ai && !canConfine(), Exposed: exposed}
	if ai {
		a.Harness, a.Model, a.Effort = agent.Harness, agent.Model, agent.Effort
	}
	var cost float64
	refused, limited, stale := "", false, false
	err := e.Store.Write(func(t *store.Tx) error {
		now := &view{}
		if err := now.read(t, v.run.ID); err != nil {
			return err
		}
		// 起動の直前に、いまの委譲と照合する。依頼を読んだ後に範囲を合わせ直していたら、前の範囲の依頼では始めず、読み直しに任せる。
		// 準備の間に止められた実行も、始めない。結果はもう会話に返っている。
		if stale = now.run.Delegation != v.run.Delegation || !now.run.Active(); stale {
			return nil
		}
		if refused, limited = now.mayLaunch(); refused != "" {
			return nil
		}
		if now.spare() { // 枠を取る間に、通常の仕事が始められるようになっていないか
			limit, err := e.Machine.Limit(j.slot)
			if err != nil {
				return err
			}
			if refused, err = trialWait(t, j.slot, limit); err != nil || refused != "" {
				return err
			}
		}
		for _, x := range now.attempts {
			if x.Role != j.role {
				continue
			}
			if x.Status == domain.AttemptLive || (x.Round == j.round && x.Status == domain.AttemptOK) {
				refused = "すでに始まっています"
				return nil
			}
			a.Try = max(a.Try, x.Try+1)
			// 途中で止めた・失敗した会話は続きから。会話を失ったときと、レビューとその判断、追加検証の選択は新しい会話で始める。
			if j.ai != nil && j.role != domain.RoleReview && j.role != domain.RoleJudge && j.role != domain.RolePick && j.role != domain.RoleGrade && !alone(j.role) && x.SessionID != "" {
				a.SessionID, a.Resumed = x.SessionID, true
				if x.ErrorKind == "session" || x.ErrorKind == "auth" || x.ErrorKind == "spawn" || x.ErrorKind == "interrupted" {
					a.SessionID, a.Resumed = "", false
				}
			}
		}
		if (j.role == domain.RoleAccept || j.role == domain.RoleKit) && j.round > 0 {
			a.SessionID, a.Resumed = "", false // 作業場所が変わる
		}
		if j.session != nil { // 会話の識別子は talk が決める。新しい会話なら、応答と一緒に分かる
			a.SessionID, a.Resumed = "", j.session.Kept
			if j.session.Kept {
				a.SessionID = j.session.SessionID
			}
		} else if a.Resumed {
			for _, x := range now.attempts {
				if x.SessionID == a.SessionID && x.CostUSD != nil {
					cost += *x.CostUSD
				}
			}
		} else if j.ai != nil {
			a.SessionID = harness.NewSessionID()
		}
		a.StartedAt = t.Now()
		if err := store.Insert(t, &a); err != nil {
			return err
		}
		if now.run.Status != domain.Running || now.run.Wait != "" {
			now.run.Status = domain.Running
			now.run.SetWaits(now.run.WaitsBut(j.role)) // 並行する担当は、まだ待っている
			return store.Update(t, &now.run)
		}
		return nil
	})
	if errors.Is(err, store.ErrExists) {
		return nil
	}
	if err != nil {
		return err
	}
	if stale || refused == "すでに始まっています" {
		return nil
	}
	if refused != "" {
		return e.refuse(v, refused, limited)
	}
	dir := e.path("attempts", a.ID)
	// 記録した起動は、終了の合図が来ても最後まで行う。途中でやめると、始まらなかった処理が失敗として残る。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	if err := e.boot(ctx, v, j, &a, dir, cost, held); err != nil {
		// 起動前に失敗したと確かめてから、失敗として残す。
		res, serr := attempt.Settle(dir)
		if serr != nil {
			return errors.Join(err, serr)
		}
		res.Error = err.Error()
		if errors.As(err, new(refusal)) {
			res.Status = statusRefused
		} else if errors.Is(err, errHeld) {
			res.Status, res.Error = statusHeld, ""
		}
		return e.finish(v, a, *res)
	}
	return nil
}

// boot は作業場所と起動の内容を用意し、見張りを始める。
func (e *Engine) boot(ctx context.Context, v *view, j job, a *domain.Attempt, dir string, cost float64, lease *os.File) error {
	if err := j.prepare(ctx, a); err != nil {
		return err
	}
	if j.deliver != nil {
		return j.deliver(a, dir)
	}
	if j.ai == nil {
		return e.startCheck(v, j, a, dir, lease)
	}
	call, err := j.ai(a)
	if err != nil {
		return err
	}
	req, err := e.request(v, *a, cost)
	if err != nil {
		return err
	}
	req.Prompt = call.prompt
	if a.Resumed && call.followUp != "" {
		req.Prompt = call.followUp
	}
	if req.Task, err = json.Marshal(call.task); err != nil {
		return err
	}
	req.WorkDir, req.ReadDirs, req.Access = call.workDir, call.readDirs, call.access
	cache := e.cache(v.run.ID, "ai")
	req.WriteDirs = []string{cache}
	req.Env = isolate.AIEnv(a.Harness, nil, cache, false)
	spec, err := harness.New(a.Harness).Spec(req)
	if err != nil {
		return err
	}
	// 準備の間に止められたり範囲が変わったりしていないかを、起動と同じトランザクションで確かめる。
	return e.Store.Read(func(t *store.Tx) error {
		now := &view{}
		if err := now.read(t, v.run.ID); err != nil {
			return err
		}
		if !now.startable(v.run.Delegation) {
			return errHeld
		}
		return attempt.Start(e.Exe, dir, spec, []*os.File{lease})
	})
}

// startable は、委譲 delegation の範囲で用意した処理を、いまも起動してよいか。
func (v *view) startable(delegation int) bool {
	reason, _ := v.mayLaunch()
	return v.run.Active() && v.run.Delegation == delegation && reason == ""
}

// canConfine は、試験で制限できない環境をまねるために置き換える。
var canConfine = isolate.CanConfine

// errHeld は、準備の間に処理を始められなくなったこと。試行は止めたものとし、待つ理由は次の確認で示す。
var errHeld = errors.New("準備の間に、処理を始められなくなりました")

// statusHeld は、errHeld で起動しなかった試行の終わり方。
const statusHeld = "held"

// holdCheck は、いまの設定で検査を始められない理由。
func (e *Engine) holdCheck(s domain.Settings) string {
	if canConfine() || e.Demo || s.AllowUnconfined {
		return ""
	}
	return "この環境では検査の書き込み先と通信を制限できないため、検証を保留しています（未検証）。設定で許可すると続きます"
}

// startCheck は、準備の後に許可を読み直して検査を起動する。照合と起動の間に設定が変わらないよう、1 つのトランザクションで行う。
// 起動するだけで、終わりは待たない。
func (e *Engine) startCheck(v *view, j job, a *domain.Attempt, dir string, lease *os.File) error {
	return e.Store.Read(func(t *store.Tx) error {
		now := &view{}
		if err := now.read(t, v.run.ID); err != nil {
			return err
		}
		if !now.startable(v.run.Delegation) || e.holdCheck(now.settings) != "" {
			return errHeld
		}
		// Linux では隔離の引数を作る時点で存在する場所を隠す。初回も試行の記録を見せない。
		if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
			return err
		}
		spec, err := j.commands(now.settings, a)
		if err != nil {
			return err
		}
		spec.AttemptID = a.ID
		return attempt.Start(e.Exe, dir, spec, []*os.File{lease})
	})
}

// request は、起動と結果の読み取りの両方で同じになる部分。
func (e *Engine) request(v *view, a domain.Attempt, cost float64) (harness.Request, error) {
	agent := v.method.Agent(a.Role)
	if a.Role == domain.RoleGrade {
		agent = v.bench.Grader
	}
	minutes := agent.Minutes
	if minutes <= 0 { // 0 以下のままでは、時間切れが働かない
		minutes = 60
	}
	return harness.Request{AttemptID: a.ID, Dir: e.path("attempts", a.ID), PrivateDir: e.Dir, Hidden: e.hidden(v, a.Role), Exposed: a.Exposed, Model: a.Model, Effort: a.Effort,
		Schema: outputSchema(v, a.Role), SessionID: a.SessionID, Resume: a.Resumed, SessionCostUSD: cost,
		Config: e.Harness[a.Harness], TimeoutS: minutes * 60}, nil
}

// mayLaunch は、この実行で新しい処理を始めてよいか。
func (v *view) mayLaunch() (string, bool) {
	switch v.run.Kind {
	case domain.KindUpstream:
		return domain.PausedBy(v.settings, v.req), false
	case domain.KindDevelop:
		return domain.MayLaunch(domain.LaunchFacts{Settings: v.settings, Request: v.req, Issue: v.issue, Run: v.run, Attempts: v.spent, Open: v.open})
	case domain.KindTrial:
		return v.trialLaunch()
	case domain.KindPlan, domain.KindAssess:
		if v.ask() != nil {
			return "あなたの判断を待っています", false
		}
		return domain.MayAdvise(v.settings, v.req, v.spent)
	case domain.KindReconsider, domain.KindChoose:
		reason, _ := domain.MayAdvise(v.settings, v.req, v.spent) // 上限に達しても、提案や方法の選択のために判断を求めない
		return reason, false
	case domain.KindConsult:
		return "", false // 相談は読むだけで、仕事を進めない
	case domain.KindResearch, domain.KindDocument:
		return domain.MayInquire(v.settings, v.req, v.spent), false // 上限に達しても、別の判断は求めず、理由を会話に示す
	}
	return domain.PausedBy(v.settings, v.req), false // 頼まれた提案と振り返り。全体の停止と、その仕事だけの停止に従う
}

// spare は、空いた枠だけを使い、通常の仕事に譲る実行か。ベンチマークの試行と、独立レビューが当たる。
func (v *view) spare() bool { return v.trial() || v.run.Kind == domain.KindReview }

// alone は、前の答えに引かれないよう、いつも新しい会話で始める役割か。
func alone(role string) bool {
	return role == domain.RoleEvaluate || role == domain.RoleWeigh || role == domain.RoleSort || role == domain.RoleInspect
}

// yield は、試行の処理が枠 slot を通常の仕事に譲る理由。
func (e *Engine) yield(slot string) (why string, err error) {
	limit, err := e.Machine.Limit(slot)
	if err != nil {
		return "", err
	}
	err = e.Store.Read(func(t *store.Tx) (err error) { why, err = trialWait(t, slot, limit); return })
	return why, err
}

func (e *Engine) refuse(v *view, reason string, limit bool) error {
	if limit && v.trial() {
		return e.limitBench(v, reason)
	}
	if !limit {
		kind := domain.WaitOther
		switch {
		case v.settings.Paused || v.req.Paused:
			kind = domain.WaitPaused
		case v.ask() != nil:
			kind = domain.WaitDecision
		}
		return e.waiting(v, "", domain.Wait{Kind: kind, Text: reason})
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		if v.ask() != nil {
			return false, nil
		}
		_, err := work.Ask(t, domain.Decision{Kind: domain.AskLimit, RequestID: v.req.ID, IssueID: v.run.IssueID, RunID: v.run.ID, Delegation: v.req.Delegation.Version, Revision: v.run.Revision,
			Question:    "「" + cmp.Or(v.issue.Title, v.req.Title) + "」を、上限を外して続けますか？",
			Why:         reason + "。次の処理を始める前に止めています。",
			Recommend:   "approve",
			Reason:      "ここまでの作業場所と証拠は残っており、続きから進められます。",
			Alternative: "使用量を抑えることを優先するなら見送りが向いています。上限の値を変えるときは「任せる範囲」から変更できます。",
			Impact:      "この仕事だけに効きます。ほかの仕事の上限は変わりません。",
			Options: []domain.Option{{ID: "approve", Label: "上限を外して続ける", Effect: "この仕事のトークンの上限をなくします。"},
				{ID: "reject", Label: "見送る", Effect: "この課題を取り下げます。提出済みの版は記録に残ります。"}}})
		v.run.Status, v.run.Wait = domain.Waiting, "あなたの判断を待っています"
		return true, err
	})
}

// stuck は、自力で進めなくなったことを人に伝える。extra は選択肢の追加。
func (e *Engine) stuck(v *view, role, title, detail string, extra []domain.Option) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		return true, askStuck(t, v, role, title, detail, extra)
	})
}

func askStuck(t *store.Tx, v *view, role, title, detail string, extra []domain.Option) error {
	if v.ask() != nil {
		return nil
	}
	if v.trial() {
		return haltTrial(t, v, haltAt(role), title, detail)
	}
	v.run.Status, v.run.Wait, v.run.RetryAt = domain.Waiting, "あなたの判断を待っています", 0
	subject := cmp.Or(v.issue.Title, v.req.Title)
	if k := v.run.Kind; k != domain.KindDevelop && k != domain.KindPlan && k != domain.KindAssess {
		// 仕事を待たせない実行（相談・提案・振り返り・出荷候補）は、判断を求めずに失敗として残す。
		v.run.Status, v.run.Wait, v.run.Reason, v.run.EndedAt = domain.Failed, "", title+": "+detail, t.Now()
		if err := failLinked(t, v.run); err != nil {
			return err
		}
		if k == domain.KindReconsider { // 候補は残し、続けて失敗を重ねない
			v.req.HeldUntil = t.Now() + reconsiderAfter.Milliseconds()
			if err := store.Update(t, &v.req); err != nil {
				return err
			}
		}
		return t.Emit(domain.Event{Kind: "run.failed", RequestID: v.run.RequestID, RunID: v.run.ID, Text: subject})
	}
	options := []domain.Option{{ID: "approve", Label: "もう一度任せる", Effect: "これまでの作業を引き継いで、続きから試します。補足を書くと担当に伝わります。"}}
	options = append(options, extra...)
	drop := "取り下げます。ここまでの記録は残り、完了にはなりません。"
	if v.run.Integrated != nil {
		drop += "Latest に入った変更は、元の振る舞いへ戻します。"
	}
	options = append(options, domain.Option{ID: "reject", Label: "見送る", Effect: drop})
	_, err := work.Ask(t, domain.Decision{Kind: domain.AskStuck, RequestID: v.req.ID, IssueID: v.run.IssueID, RunID: v.run.ID, Role: role,
		Delegation: v.req.Delegation.Version, Revision: v.run.Revision,
		Question:    fmt.Sprintf("「%s」をどう進めますか？", subject),
		Why:         title + "。\n" + clip(strings.TrimSpace(detail), 4000),
		Recommend:   "approve",
		Reason:      "一時的な原因か、条件の補足で解ける可能性があります。必要な証拠が揃うまで完了にはしません。",
		Alternative: "同じ失敗が続いているなら、開発方法を切り替えるか、条件を見直して依頼し直す方が早いことがあります。",
		Impact:      "待っているのはこの仕事と、これを先行課題にする仕事だけです。",
		Options:     options})
	return err
}

// ---- 結果の取り込み ----

// collect は、動いている処理を照合し、終わったものの結果を取り込む。取り込んだら true。
func (e *Engine) collect(v *view) (changed bool, err error) {
	for _, a := range v.live() {
		dir := e.path("attempts", a.ID)
		status, res, err := attempt.Inspect(dir)
		if err != nil {
			return changed, err
		}
		switch status {
		case attempt.StatusRunning:
			continue
		case attempt.StatusStarting:
			// 前の管理側が準備の途中で終わったものは、誰も起動しない。少しだけ待って確定させる。
			grace := startTimeout
			if e.orphaned(a) {
				grace = 2 * time.Second
			}
			if time.Since(time.UnixMilli(a.StartedAt)) < grace {
				continue
			}
			fallthrough
		case attempt.StatusDead:
			// 遅れて起動しても何もしないよう、結果を先に確定させる。
			if res, err = attempt.Settle(dir); errors.Is(err, attempt.ErrAlive) {
				continue
			} else if err != nil {
				return changed, err
			}
		case attempt.StatusOrphan:
			if v.run.Kind == domain.KindConsult && !attempt.Own(dir) {
				if err := chatOrphan(dir); err != nil {
					return changed, err
				}
				continue
			}
			if err := attempt.Expire(dir, time.Now()); err != nil {
				return changed, err
			}
			if !a.Unsure {
				a.Unsure = true
				if err := e.Store.Write(func(t *store.Tx) error { return store.Update(t, &a) }); err != nil {
					return changed, err
				}
			}
			continue
		}
		if err := e.finish(v, a, *res); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// finish は終わった処理の結果を 1 度だけ取り込む。検査とレビュー、SV の選択と判断は、同じトランザクションで証拠にする。
func (e *Engine) finish(v *view, a domain.Attempt, res attempt.Result) error {
	held := res.Status == statusHeld
	if held {
		res.Status = "cancelled"
	}
	a.Unsure, a.EndedAt = false, res.EndedAt.UnixMilli()
	var ev *domain.Evidence
	if domain.IsAI(a.Role) {
		var cost float64
		if a.Resumed {
			for _, x := range v.attempts {
				if x.ID != a.ID && x.SessionID == a.SessionID && x.CostUSD != nil {
					cost += *x.CostUSD
				}
			}
		}
		req, err := e.request(v, a, cost)
		if err != nil {
			return err
		}
		var o harness.Outcome
		if v.run.Kind == domain.KindConsult && !attempt.Own(req.Dir) { // 会話を分ける前の版が始めた相談は、1 回ごとの依頼の形で終わる
			o, err = talk.Outcome(req.Dir, res)
		} else {
			o = harness.New(a.Harness).Parse(req, res)
		}
		if err != nil {
			return err
		}
		a.Status, a.Output, a.Text, a.ModelActual, a.CostUSD = domain.AttemptOK, o.Output, clip(o.Text, 20_000), o.ModelActual, o.CostUSD
		a.SessionID = cmp.Or(o.SessionID, a.SessionID)
		if a.SessionID == "" && v.run.Kind == domain.KindConsult && res.Status != "not_started" {
			// 結果を残さずに終わった最初の発言。後で取り違えないよう、この会話に保存された識別子を記録する。
			if s, err := talk.Load(e.chatDir(v.message.Thread())); err == nil && s.Kept && s.Conversation == chatName(v.first) {
				a.SessionID = s.SessionID
			}
		}
		if o.Usage != nil {
			a.Usage = &domain.Usage{Input: o.Usage.InputTokens, Output: o.Usage.OutputTokens, CacheRead: o.Usage.CacheReadTokens, CacheWrite: o.Usage.CacheWriteTokens}
		}
		if f := o.Error; f != nil {
			a.Status, a.ErrorKind, a.Error = domain.AttemptFailed, f.Kind, f.Message
			switch f.Kind {
			case "cancelled":
				a.Status = domain.AttemptCancelled
			case "usage_limit":
				if err := e.Machine.Block(a.Harness, f.Message, f.RetryAt); err != nil {
					return err
				}
			case "transient":
				a.RetryAt = time.Now().Add(20 * time.Second << min(a.Try, 5)).UnixMilli()
			}
		} else if leak, err := leaked(req); err != nil {
			return err
		} else if leak != "" {
			a.Status, a.ErrorKind, a.Error = domain.AttemptFailed, domain.HaltLeak, "試行に見せない場所に触れた形跡が、出力にあります: "+leak
		} else if a.Role == domain.RoleReview {
			ev = reviewEvidence(v, a)
		} else if a.Role == domain.RoleGrade {
			ev = gradeEvidence(v, a)
		} else if a.Role == domain.RoleJudge {
			if ev, err = judgeEvidence(v, a); err != nil { // 判断が揃わない答えは使わず、回数の上限まで聞き直す
				a.Status, a.ErrorKind, a.Error = domain.AttemptFailed, "schema", "SV の判断が揃っていません: "+err.Error()
			}
		} else if a.Role == domain.RoleEvaluate {
			if ev, err = evaluateEvidence(v, a); err != nil {
				a.Status, a.ErrorKind, a.Error = domain.AttemptFailed, "schema", "受入評価の結果に足りないものがあります: "+err.Error()
			}
		} else if a.Role == domain.RoleWeigh {
			if _, err = readWeighings(v, a); err != nil {
				a.Status, a.ErrorKind, a.Error = domain.AttemptFailed, "schema", "SV の判断が揃っていません: "+err.Error()
			}
		} else if a.Role == domain.RoleSort {
			if ev, err = sortEvidence(v, a); err != nil {
				a.Status, a.ErrorKind, a.Error = domain.AttemptFailed, "schema", "SV の判断が揃っていません: "+err.Error()
			}
		} else if a.Role == domain.RoleInspect {
			if ev, err = inspectEvidence(v, a); err != nil {
				a.Status, a.ErrorKind, a.Error = domain.AttemptFailed, "schema", "受入基準の再確認の結果に足りないものがあります: "+err.Error()
			}
		} else if a.Role == domain.RolePick {
			if ev, err = pickEvidence(v, a); err != nil {
				a.Status, a.ErrorKind, a.Error = domain.AttemptFailed, "schema", "追加検証の選択に足りないものがあります: "+err.Error()
			}
		}
	} else {
		a.Status, ev = checkResult(v, a, res)
		if a.Role == domain.RoleProbe && ev != nil {
			if err := e.probeEvidence(v, a, ev); err != nil {
				return err
			}
		}
		if ev == nil && a.Status == domain.AttemptFailed {
			a.ErrorKind, a.Error = res.Status, cmp.Or(res.Error, "検査が結果を残さずに終わりました")
		}
	}
	if res.Status == "not_started" && e.orphaned(a) {
		// 管理側の終了で始まらなかっただけなので、失敗に数えずにやり直す。
		a.Status, a.ErrorKind, a.Error = domain.AttemptCancelled, "interrupted", "Flywheel の終了で、起動の準備が中断しました"
	}
	if held && domain.IsAI(a.Role) { // AI を呼んでいないので、使用量は無く、続ける会話も無い
		a.SessionID, a.ErrorKind, a.Error = "", "interrupted", "起動の準備の間に始められなくなったため、起動していません"
	}
	return e.Store.Write(func(t *store.Tx) error {
		now, err := store.Get[domain.Attempt](t, a.ID)
		if err != nil || now.Status != domain.AttemptLive {
			return err // すでに取り込んだ結果の再送
		}
		a.StopAt, a.Replies = now.StopAt, now.Replies
		if held && a.StopAt == 0 {
			a.StopAt = t.Now()
		}
		if err := errors.Join(store.Update(t, &a), e.unused(t, a)); err != nil {
			return err
		}
		if ev != nil {
			ev.At = t.Now()
			if err := store.Insert(t, ev); err != nil {
				return err
			}
		}
		text := roleName(a.Role) + "が" + map[string]string{domain.AttemptOK: "終わりました", domain.AttemptFailed: "失敗しました", domain.AttemptCancelled: "止まりました"}[a.Status]
		if ev != nil {
			text = roleName(a.Role) + ": " + firstLine(ev.Summary)
		}
		return t.Emit(domain.Event{Kind: "attempt." + a.Status, RequestID: v.run.RequestID, IssueID: v.run.IssueID, RunID: v.run.ID, Text: text})
	})
}

// orphaned は、前の管理側が記録した試行か。
func (e *Engine) orphaned(a domain.Attempt) bool { return a.StartedAt < e.booted.UnixMilli() }

// holder は、枠の使い手の説明。別のワークスペースの同じ番号の実行と取り違えないよう、保存先から決まる値を添える。
func (e *Engine) holder(run, role string) resource.Holder {
	return resource.Holder{Holder: filepath.Base(e.Dir) + " " + run + " " + roleName(role), Owner: e.Owner(), Run: run, Role: role}
}

// Owner は、枠を使うワークスペースとして記す値。
func (e *Engine) Owner() string {
	dir := e.Dir
	if p, err := filepath.Abs(dir); err == nil {
		dir = p
	}
	if p, err := filepath.EvalSymlinks(dir); err == nil {
		dir = p
	}
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:12])
}

func (e *Engine) stop(live []domain.Attempt) error {
	for _, a := range live {
		if a.StopAt == 0 {
			if err := e.Store.Write(func(t *store.Tx) error {
				now, err := store.Get[domain.Attempt](t, a.ID)
				if err != nil || now.Status != domain.AttemptLive {
					return err
				}
				now.StopAt = t.Now()
				return store.Update(t, now)
			}); err != nil {
				return err
			}
		}
		if err := attempt.Cancel(e.path("attempts", a.ID)); err != nil {
			return err
		}
	}
	return nil
}

func roleName(role string) string {
	return map[string]string{domain.RoleDevelop: "開発", domain.RoleAccept: "受入テストの作成", domain.RoleReview: "独立レビュー", domain.RoleAdvise: "整理・相談", domain.RoleJudge: "指摘への対応の判断",
		domain.RoleBefore: "変更前の版での受入テスト", domain.RoleAfter: "提出版での受入テスト", domain.RoleFull: "フル検査",
		domain.RolePick: "追加検証の選択", domain.RoleKit: "追加検証の作成", domain.RoleProbe: "提出版での追加検証", domain.RoleGrade: "共通の評価",
		domain.RoleWeigh: "受入基準の懸念の判断", domain.RoleLight: "軽量検査", domain.RoleEvaluate: "受入評価", domain.RoleSort: "レビューの指摘の仕分け", domain.RoleInspect: "出荷する版での受入基準の確認"}[role]
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "\n…（以下略）"
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return clip(s, 300)
}
