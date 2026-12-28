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

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/talk"
	"github.com/masanami/flywheel/next/internal/work"
)

// 相談は会話ごとに 1 つのハーネスを起動したまま続ける。会話の記憶はハーネスが持ち、再開に要る情報は talk が
// <保存先>/chats/<会話> に持つ。発言 1 つが 1 つの実行と試行になるのは、ほかの依頼と同じ。

func (e *Engine) chatDir(conversation string) string { return e.path("chats", conversation) }

// chatName は、会話の最初の発言から決まる名前。ID は別のワークスペースと重なるので、発言した時刻も合わせる。
func chatName(first domain.Message) string { return fmt.Sprintf("%s@%d", first.ID, first.At) }

// chatRepo は会話の作業場所。続きを開くには同じ場所が要るので、発言ごとには作り直さない。
func (e *Engine) chatRepo(conversation string) string { return e.path("work", conversation, "repo") }

// consult は発言を 1 度だけ会話へ渡し、応答を記録する。
func (e *Engine) consult(ctx context.Context, v *view) error {
	ahead, err := e.ahead(v)
	if err != nil {
		return err
	}
	if ahead {
		return e.waiting(v, "", domain.Wait{Kind: domain.WaitOther, Text: "前の発言への応答を待っています"})
	}
	for _, a := range slices.Backward(v.attempts) {
		switch {
		case a.Status == domain.AttemptLive:
			return e.publish(a)
		case a.Status == domain.AttemptOK:
			return e.apply(v, a)
		case a.ErrorKind != "interrupted": // 渡す前に管理側が終わったもののほかは、届いていないと言い切れない
			return e.failChat(v, a)
		}
	}
	// ここからは、まだ渡していない発言。
	if v.message.ConversationID == "" {
		return e.adopt(v)
	}
	if gone, err := e.lost(v); err != nil || gone {
		return err
	}
	if err := talk.Want(e.chatDir(v.message.Thread())); err != nil {
		return err
	}
	if v.run.MethodVersion == "" {
		return e.pinChat(ctx, v)
	}
	id := v.message.Thread()
	s, err := talk.Load(e.chatDir(id))
	if err != nil {
		return err
	}
	alive, err := talk.Alive(e.chatDir(id))
	if err != nil {
		return err
	}
	agent := v.method.Agent(domain.RoleAdvise)
	if s.Kept || alive { // 会話の途中と、動いているプロセスでは、相手は変えない
		agent.Harness, agent.Model, agent.Effort = s.Harness, s.Model, s.Effort
	}
	return e.launch(ctx, v, job{role: domain.RoleAdvise, revision: v.run.Base, agent: &agent, session: &s,
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Refresh(ctx, mirror, v.run.Base, e.chatRepo(id))
		},
		deliver: func(a *domain.Attempt, dir string) error {
			turn, err := e.turn(v, s, dir)
			if err != nil {
				return err
			}
			cfg, err := harness.Resolve(a.Harness, e.Harness[a.Harness])
			if err != nil {
				return err
			}
			minutes := cmp.Or(agent.Minutes, 60)
			idle := e.ChatIdle
			if idle <= 0 {
				idle = talk.Idle
			}
			cache := e.path("cache", "ai")
			req := harness.Request{Harness: a.Harness, PrivateDir: e.Dir, Secrets: isolate.SecretPaths(e.Dir), Model: a.Model, Effort: a.Effort, Schema: schema("consult"), Access: "read",
				WorkDir: e.chatRepo(id), ReadDirs: refPaths(e.refDirs(v.run.Refs)), WriteDirs: []string{cache}, Env: isolate.AIEnv(a.Harness, nil, cache, false), Config: cfg}
			return talk.Deliver(e.Exe, e.chatDir(id), talk.Spec{Conversation: chatName(v.first), Request: req, Method: v.run.Method, MethodVersion: v.run.MethodVersion, Refs: v.run.Refs,
				Fleet: e.Machine.Home(), Slot: "chat", IdleMS: idle.Milliseconds(), SilenceMS: int64(minutes) * time.Minute.Milliseconds()}, *turn)
		}})
}

// oneShot は、会話を分ける前の版が 1 回ごとの依頼で始めた試行か。会話には結び付いていない。
func (e *Engine) oneShot(a domain.Attempt) bool { return attempt.Own(e.path("attempts", a.ID)) }

// adopt は、前の版で受けたまま、まだ渡していない相談を会話に入れる。同じ話題の以前の相談を引き継いだ会話が
// あればその中で、無ければ引き継いで始める。方法と読む版は、会話に合わせて決め直す。
func (e *Engine) adopt(v *view) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		m := v.message
		all, err := store.Under[domain.Message](t, m.Kind+":"+m.TargetID)
		if err != nil {
			return false, err
		}
		for _, x := range all {
			if x.Carry {
				m.ConversationID = x.ConversationID
			}
		}
		if m.ConversationID == "" { // 前の相談がこれだけでも引き継ぎの印を残す。前の版の相談を開いていた画面が、続きの会話を見つけられる
			m.ConversationID, m.Carry = m.ID, true
		}
		r := &v.run
		r.Method, r.MethodVersion, r.Base, r.Refs, r.Status, r.Wait, r.RetryAt = "", "", "", nil, domain.Running, "", 0
		return true, store.Update(t, &m)
	})
}

// lost は、ハーネスに届いた会話なのに、再開に要る情報が残っていないか、この会話の記録と食い違うかを調べる。
// 別の会話や新しい会話で黙って続けず、発言を渡す前に知らせて終わらせる。
func (e *Engine) lost(v *view) (bool, error) {
	id := v.message.Thread()
	s, broken := talk.Load(e.chatDir(id))
	why := ""
	if broken != nil {
		why = "再開に要る情報を読めません: " + broken.Error()
	}
	err := e.Store.Read(func(t *store.Tx) error {
		runs, err := store.List[domain.Run](t)
		if err != nil {
			return err
		}
		answered, reached := false, false
		var with domain.Run // この会話が保存されたと確かめた、最後の実行と試行。応答に失敗した発言も含む
		var last domain.Attempt
		for _, r := range runs {
			if r.Kind != domain.KindConsult || r.ID == v.run.ID {
				continue
			}
			m, err := store.Get[domain.Message](t, r.MessageID)
			if err != nil {
				return err
			}
			mine := m.Thread() == id
			if mine {
				answered = answered || m.Status == "answered"
				reached = reached || m.Status == "failed" && m.Cause != domain.CauseUnsent
			}
			as, err := store.Under[domain.Attempt](t, r.ID)
			if err != nil {
				return err
			}
			for _, a := range as {
				if mine && a.SessionID != "" && a.ErrorKind != "interrupted" && !e.oneShot(a) {
					with, last = r, a
				}
				if !mine && s.Kept && a.SessionID == s.SessionID {
					why = "保存されていた識別子は、別の会話のものです"
				}
			}
		}
		switch {
		case why != "":
		case !s.Kept:
			if answered || last.ID != "" || reached && s.Launches == 0 {
				why = "再開に要る情報が残っていません"
			}
		case s.SessionID == "" || s.Conversation != chatName(v.first) || last.ID != "" && (last.SessionID != s.SessionID || last.Harness != s.Harness || last.Model != s.Model || last.Effort != s.Effort ||
			with.Method != s.Method || with.MethodVersion != s.MethodVersion):
			why = "保存されていた情報が、この会話の記録と合いません"
		default:
			if _, err := store.Get[domain.Method](t, s.MethodVersion); errors.Is(err, store.ErrNotFound) {
				why = "保存されていた開発方法の版が見つかりません"
			} else if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || why == "" {
		return false, err
	}
	return true, e.failChat(v, domain.Attempt{ErrorKind: "session", Error: why})
}

// ahead は、同じ会話に、まだ応答の終わっていない前の発言があるか。
func (e *Engine) ahead(v *view) (found bool, err error) {
	err = e.Store.Read(func(t *store.Tx) error {
		runs, err := store.List[domain.Run](t)
		if err != nil {
			return err
		}
		for _, r := range runs {
			if r.ID == v.run.ID {
				return nil
			}
			if r.Kind != domain.KindConsult || !r.Active() {
				continue
			}
			m, err := store.Get[domain.Message](t, r.MessageID)
			if err != nil {
				return err
			}
			// 前の版で始めた相談を引き継ぐ会話は、その応答も待つ。
			old := v.first.Carry && m.ConversationID == "" && m.Kind == v.message.Kind && m.TargetID == v.message.TargetID
			if m.Thread() == v.message.Thread() || old {
				found = true
			}
		}
		return nil
	})
	return found, err
}

// pinChat は、この発言で使う方法と読む版を固定する。始まっている会話では、方法は最初のままにする。
func (e *Engine) pinChat(ctx context.Context, v *view) error {
	if v.run.RetryAt > time.Now().UnixMilli() {
		return nil
	}
	dir := e.chatDir(v.message.Thread())
	s, err := talk.Load(dir)
	if err != nil {
		return err
	}
	var m *domain.Method
	name, version := s.Method, s.MethodVersion
	alive, err := talk.Alive(dir)
	if err != nil {
		return err
	}
	if !s.Kept && !alive {
		name = v.settings.Method
		if d := v.req.Delegation; d != nil && d.Method != "" {
			name = d.Method
		}
		if m, err = method.Load(e.path("methods"), name); err != nil {
			return e.waiting(v, "", domain.Wait{Kind: domain.WaitSetup, Text: err.Error()})
		}
		name, version = m.Name, m.Version
	}
	refs := s.Refs // 動いているプロセスが読める場所は、起動したときに決まっている
	base, err := e.head(ctx, v.settings)
	if err == nil && v.settings.Integration == domain.FlowLatest {
		var top *domain.Version
		if top, err = e.newest(); top != nil {
			base = top.Revision
		}
	}
	if err == nil && !alive {
		refs, err = e.pinRefs(ctx, v.settings)
	}
	if err != nil {
		return e.waiting(v, "", domain.Wait{Kind: domain.WaitRetry, Text: "読む版を用意できません。時間を置いてやり直します: " + firstLine(err.Error()), RetryAt: time.Now().Add(15 * time.Second).UnixMilli()})
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		r.Method, r.MethodVersion, r.Base, r.Refs, r.Status, r.Wait, r.RetryAt = name, version, base, refs, domain.Running, "", 0
		if m != nil {
			return true, recordMethod(t, *m)
		}
		return true, nil
	})
}

// turn は会話へ渡す発言を作る。続きの発言には、前に伝えてから変わった記録だけを添える。
func (e *Engine) turn(v *view, s talk.Session, dir string) (*talk.Turn, error) {
	m, err := e.material(v)
	if err != nil {
		return nil, err
	}
	refs := e.refDirs(v.run.Refs)
	facts := append(m.facts, fact{"参照資料", references(refs)}, fact{"リポジトリ", "いまの作業ディレクトリ（版 " + v.run.Base + "、読むだけ）"})
	session := ""
	if s.Kept {
		session = s.SessionID
	}
	by := e.holder(v.run.ID, domain.RoleAdvise)
	t := &talk.Turn{Dir: dir, Session: session, Holder: by.Holder, Owner: by.Owner, Run: by.Run, Facts: map[string]string{}}
	known := s.Kept && len(s.Facts) > 0 // 応答を得たことのない会話には、届いたか分からないので全部を伝え直す
	var changed []fact
	for _, f := range facts {
		t.Facts[f.title] = digest(f.text)
		if !known || s.Facts[f.title] != t.Facts[f.title] {
			changed = append(changed, f)
		}
	}
	t.Prompt = chatPrompt(v, changed, m.question, known)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt.md"), []byte(t.Prompt), 0o600); err != nil {
		return nil, err
	}
	task := map[string]any{"role": domain.RoleAdvise, "kind": v.run.Kind, "topic": v.message.Kind, "text": m.question, "waiting": m.waiting, "done": m.done, "overview": m.overview}
	if v.message.Kind == "improve" {
		ms, err := e.methods()
		if err != nil {
			return nil, err
		}
		files := map[string]string{}
		for _, x := range ms {
			for role, body := range x.Prompts {
				files["methods/"+x.Name+"/"+role+".md"] = body
			}
		}
		task["files"] = files
	}
	t.Task, err = json.Marshal(task)
	return t, err
}

// failChat は、応答を得られなかった発言を終わらせる。届いたかもしれない発言は、送り直さずに利用者へ知らせる。
func (e *Engine) failChat(v *view, a domain.Attempt) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		cause, reason := chatFailure(a)
		m := v.message
		m.Status, m.Cause, m.Reason = "failed", cause, reason
		if err := store.Update(t, &m); err != nil {
			return false, err
		}
		v.run.Status, v.run.Wait, v.run.Reason, v.run.EndedAt = domain.Failed, "", reason+"\n"+a.Error, t.Now()
		return true, t.Emit(domain.Event{Kind: "run.failed", RequestID: v.run.RequestID, IssueID: v.run.IssueID, RunID: v.run.ID, Text: firstLine(m.Text)})
	})
}

func chatFailure(a domain.Attempt) (cause, reason string) {
	detail := firstLine(a.Error)
	switch a.ErrorKind {
	case "session":
		return domain.CauseSession, "前の会話を再開できませんでした。この発言は実行していません。新しい会話としてやり直せます。（" + detail + "）"
	case harness.Strayed:
		return domain.CauseUnsure, "前の会話ではない、別の会話が開きました。この発言は、その会話で実行された可能性があります。二重に実行しないよう、自動では送り直していません。（" + detail + "）"
	case "spawn":
		return domain.CauseUnsent, "会話の処理を始められず、発言は届いていません。（" + detail + "）"
	case "usage_limit":
		return domain.CauseRefused, "利用上限のため、応答を得られませんでした。（" + detail + "）"
	case "auth":
		return domain.CauseRefused, "ハーネスにログインできていないため、応答を得られませんでした。（" + detail + "）"
	}
	return domain.CauseUnsure, "発言は会話に届いた可能性がありますが、応答を受け取れませんでした。二重に実行しないよう、自動では送り直していません。（" + detail + "）"
}

// eachChat は、会話ごとに fn を呼ぶ。1 つの失敗でほかを止めない。
func (e *Engine) eachChat(fn func(dir string) error) {
	entries, err := os.ReadDir(e.path("chats"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		e.Log.Error("会話の一覧を読めません", "err", err)
	}
	for _, d := range entries {
		if err := fn(e.chatDir(d.Name())); err != nil {
			e.Log.Error("会話のプロセスを照合できません", "conversation", d.Name(), "err", err)
		}
	}
}

// ---- 画面の窓口 ----

// ChatState は、会話を続ける仕組みの、いまの様子。
type ChatState struct {
	Harness   string       `json:"harness"`
	SessionID string       `json:"sessionId"`
	Launches  int          `json:"launches"` // ハーネスを起動した回数
	Alive     bool         `json:"alive"`    // プロセスが動いている（応答中か、次の発言を待っている）
	Lost      string       `json:"lost"`     // 再開できなかった理由
	Wait      string       `json:"wait"`     // 応答を始める前に待っている理由
	WaitKind  string       `json:"waitKind"` // その種類
	WaitOn    string       `json:"waitOn"`   // 利用制限なら、そのハーネス。最初の応答までは、会話に Harness が無い
	Ask       *harness.Ask `json:"ask"`      // 答えを待つ質問
}

// Chat は会話の様子を調べる。
func (e *Engine) Chat(conversation string) (ChatState, error) {
	dir := e.chatDir(conversation)
	s, err := talk.Load(dir)
	if err != nil { // 1 つの会話が読めなくても、画面の全体は出す
		s.Lost = "再開に要る情報を読めません"
	}
	out := ChatState{Harness: s.Harness, SessionID: s.SessionID, Launches: s.Launches, Lost: s.Lost}
	if out.Alive, err = talk.Alive(dir); err != nil || !out.Alive {
		return out, err
	}
	var a *domain.Attempt
	if err = e.Store.Read(func(t *store.Tx) error { a, err = speaking(t, conversation); return err }); err != nil || a == nil {
		return out, err
	}
	out.Wait = domain.OwnWait(talk.Waiting(e.path("attempts", a.ID)))
	if out.WaitKind = domain.ChatWaitKind(out.Wait); out.WaitKind == domain.WaitLimit {
		out.WaitOn = a.Harness
	}
	out.Ask, err = talk.Asked(e.path("attempts", a.ID))
	if out.Ask != nil && replied(*a, out.Ask.ID) {
		out.Ask = nil // 答えは受け付けてある
	}
	return out, err
}

// speaking は、会話の応答中の試行。無ければ nil。
func speaking(t *store.Tx, conversation string) (*domain.Attempt, error) {
	runs, err := store.List[domain.Run](t)
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		if r.Kind != domain.KindConsult || !r.Active() {
			continue
		}
		m, err := store.Get[domain.Message](t, r.MessageID)
		if err != nil {
			return nil, err
		}
		if m.Thread() != conversation {
			continue
		}
		as, err := store.Under[domain.Attempt](t, r.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range as {
			if a.Status == domain.AttemptLive {
				return &a, nil
			}
		}
	}
	return nil, nil
}

func replied(a domain.Attempt, ask string) bool {
	return slices.ContainsFunc(a.Replies, func(r domain.Reply) bool { return r.Ask == ask })
}

// ReplyAsk は、応答の途中の質問に答える。答えは会話だけに伝わり、仕事の承認にはならない。
// answers が nil なら、答えずに続けさせる。
// key は再送を見分ける値（任意）で、同じ答えの送り直しには前と同じ結果を返す。
//
// 答え・会話の履歴・操作の鍵を 1 つのトランザクションで残してから、ハーネスへ渡す。
// 渡す前に管理側が終わっても、記録した答えは次の確認で publish が渡す。
func (e *Engine) ReplyAsk(key, conversation, id string, answers map[string]string) (work.Result, error) {
	raw, err := json.Marshal([]any{"consult-answer", conversation, id, answers})
	if err != nil {
		return work.Result{}, err
	}
	closed := &work.Error{Status: 409, Msg: talk.ErrAnswered.Error()}
	var a *domain.Attempt
	err = e.Store.Write(func(t *store.Tx) error {
		if a = nil; key != "" {
			if req, res, err := t.Command(key); err != nil {
				return err
			} else if res != "" && req != string(raw) {
				return &work.Error{Status: 409, Msg: "同じ鍵で別の操作を受けました"}
			} else if res != "" {
				return nil
			}
		}
		now, err := speaking(t, conversation)
		if err != nil {
			return err
		}
		if now == nil {
			return closed
		}
		ask, err := talk.Asked(e.path("attempts", now.ID))
		if err != nil {
			return err
		}
		if ask == nil || ask.ID != id || replied(*now, id) {
			return closed
		}
		asked, said, err := dialogue(ask, answers)
		if err != nil {
			return err
		}
		run, err := store.Get[domain.Run](t, now.RunID)
		if err != nil {
			return err
		}
		m, err := store.Get[domain.Message](t, run.MessageID)
		if err != nil {
			return err
		}
		// 後から会話を読み返せるように、問いと答えも発言として残す。
		q := domain.Message{Kind: m.Kind, TargetID: m.TargetID, ConversationID: m.ConversationID, Role: "ai", Text: asked, At: t.Now()}
		r := domain.Message{Kind: m.Kind, TargetID: m.TargetID, ConversationID: m.ConversationID, Role: "user", Answer: true, Text: said, Status: "answered", At: t.Now()}
		if err := errors.Join(store.Insert(t, &q), store.Insert(t, &r)); err != nil {
			return err
		}
		now.Replies = append(now.Replies, domain.Reply{Ask: id, Answers: answers, MessageID: r.ID})
		if err := store.Update(t, now); err != nil {
			return err
		}
		if a = now; key == "" {
			return nil
		}
		return t.SetCommand(key, string(raw), `{"ok":true}`)
	})
	if err != nil {
		return work.Result{}, err
	}
	if a == nil {
		return work.Result{OK: true, Already: true}, nil
	}
	if err := e.publish(*a); err != nil { // 答えは受け付けた。次の確認で渡し直す
		e.Log.Error("質問への答えを渡せません", "conversation", conversation, "err", err)
	}
	return work.Result{OK: true}, nil
}

// dialogue は、質問と答えを会話の履歴に残す文章にする。
func dialogue(ask *harness.Ask, answers map[string]string) (asked, said string, err error) {
	var q, r strings.Builder
	for _, x := range ask.Questions {
		fmt.Fprintf(&q, "%s\n", x.Text)
		for _, o := range x.Options {
			fmt.Fprintf(&q, "- %s: %s\n", o.Label, o.Description)
		}
		if answers == nil {
			continue
		}
		if strings.TrimSpace(answers[x.Key]) == "" {
			return "", "", &work.Error{Status: 400, Msg: "「" + x.Text + "」への答えがありません"}
		}
		if len(answers) > len(ask.Questions) || len(answers[x.Key]) > 50_000 {
			return "", "", &work.Error{Status: 400, Msg: "答えの内容が正しくありません"}
		}
		fmt.Fprintf(&r, "%s\n", answers[x.Key])
	}
	if answers == nil {
		r.WriteString("（答えずに続ける）")
	}
	return strings.TrimSpace(q.String()), strings.TrimSpace(r.String()), nil
}

// publish は、記録した答えのうち、質問がまだ待っているものをハーネスへ渡す。何度呼んでも 1 度だけ伝わる。
func (e *Engine) publish(a domain.Attempt) error {
	if len(a.Replies) == 0 {
		return nil
	}
	last := a.Replies[len(a.Replies)-1] // 質問は同時に 1 つで、答えるまで次は出ない
	if err := talk.Answer(e.path("attempts", a.ID), last.Ask, last.Answers); !errors.Is(err, talk.ErrAnswered) {
		return err
	}
	return nil
}

// unused は、終わった試行で、ハーネスに伝わらなかった答えに印を付ける。
func (e *Engine) unused(t *store.Tx, a domain.Attempt) error {
	for _, r := range a.Replies {
		if talk.Used(e.path("attempts", a.ID), r.Ask) {
			continue
		}
		m, err := store.Get[domain.Message](t, r.MessageID)
		if err != nil {
			return err
		}
		m.Cause, m.Reason = domain.CauseUnused, "質問か応答が先に終わったため、この答えは伝わっていません。"
		if err := store.Update(t, m); err != nil {
			return err
		}
	}
	return nil
}

// chatOrphan は、番人の居なくなった会話の試行。残ったハーネスの応答は誰も受け取れないので、待たずに止める。
func chatOrphan(dir string) error { return attempt.Cancel(dir) }
