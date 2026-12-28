// Package work は仕事の操作。要求・委譲・課題・判断を、権限を照合してから 1 つのトランザクションで更新する。
// AI・Git・プロセスは呼ばない。続きは、記録したイベントと状態を見て engine が進める。
package work

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// Error は操作を受けられない理由。Status は HTTP の状態に対応する。
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func invalid(f string, a ...any) error  { return &Error{400, fmt.Sprintf(f, a...)} }
func conflict(f string, a ...any) error { return &Error{409, fmt.Sprintf(f, a...)} }

// IDs は文字列 1 つでも配列でも受ける。
type IDs []string

func (v *IDs) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*v = nil
		if one != "" {
			*v = IDs{one}
		}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(v))
}

// Action は画面・CLI・試験で共通の操作。
type Action struct {
	Action string `json:"action"`
	Key    string `json:"key"` // 同じ操作の再送を見分ける値（任意）
	ID     string `json:"id"`

	Title      string   `json:"title"`
	Body       string   `json:"body"`
	Acceptance string   `json:"acceptance"`
	Size       string   `json:"size"`
	Priority   *int     `json:"priority"`
	Plan       bool     `json:"plan"`
	DependsOn  IDs      `json:"dependsOn"`
	Ask        *bool    `json:"ask"`
	Scope      string   `json:"scope"`
	Exclusions *string  `json:"exclusions"`
	Protected  []string `json:"protected"`
	TokenLimit *int64   `json:"tokenLimit"`
	Method     string   `json:"method"`

	Answer string `json:"answer"`
	Note   string `json:"note"`
	Seq    int64  `json:"seq"`

	Text     string `json:"text"`
	Kind     string `json:"kind"`
	TargetID string `json:"targetId"`

	// 受け付けた操作は、この形のまま再送と見比べる。後から足す項目は、使わないときに形を変えない。
	ConversationID string `json:"conversationId,omitempty"` // 続ける会話。空なら、その話題の最後の会話。past:<種類>:<対象> は、会話を分ける前の相談の続き
	New            bool   `json:"new,omitempty"`            // 新しい会話で始める

	Settings *domain.Settings `json:"settings"`

	Paused *bool `json:"paused,omitempty"` // 自動提案を休止するか
	Limit  *int  `json:"limit,omitempty"`  // 未回答の自動提案の上限
	IDs    IDs   `json:"ids,omitempty"`    // 通知する判断

	Order     *domain.Draft `json:"order,omitempty"`     // 会話からの依頼の内容
	Draft     string        `json:"draft,omitempty"`     // 依頼にする下書きの発言
	Confirmed bool          `json:"confirmed,omitempty"` // 登録の前の確認を読んだ
	Checked   *string       `json:"checked,omitempty"`   // 確認で示された除外事項。無いか、いまと違えば、もう一度確かめる

	Exposed    bool `json:"exposed,omitempty"`    // ベンチマークを、見せない場所の読み取りを制限できないまま動かしてよい
	FreeMethod bool `json:"freeMethod,omitempty"` // 任せる範囲の変更で、開発方法の指定をやめる

	replay bool // 確認を返した依頼の再送。同じ確認だけを返し、登録しない
}

// Result は操作の結果。
type Result struct {
	OK         bool   `json:"ok"`
	ID         string `json:"id,omitempty"`
	RequestID  string `json:"requestId,omitempty"`
	IssueID    string `json:"issueId,omitempty"`
	DecisionID string `json:"decisionId,omitempty"`

	ConversationID string `json:"conversationId,omitempty"`
	Already        bool   `json:"already,omitempty"` // すでに同じ状態で、何も変えていない

	Claimed []string `json:"claimed,omitempty"` // この操作で通知を受け持った判断

	RunID   string   `json:"runId,omitempty"`   // 会話から頼んだ調査か記録の実行
	Confirm *Confirm `json:"confirm,omitempty"` // 登録せずに返した、登録の前に確かめること。OK は false
}

type Service struct {
	Store *store.Store
	// HasMethod は、その開発方法を今使えるか。
	HasMethod func(name string) error
	// CheckRef は、参照する資料の指定が使えるか。
	CheckRef func(domain.RefSource) error
	// Repo は、保存先に結び付いた元のリポジトリ。自動反映の許可に使う。
	Repo string
}

// Do は 1 つの操作を行う。
func (w *Service) Do(a Action) (Result, error) {
	fn := map[string]func(*store.Tx, Action) (Result, error){
		"record": w.record, "delegate": w.delegate, "answer": w.answer, "scope": w.scope,
		"pause": w.pause, "resume": w.resume, "decline": w.decline, "withdraw": w.withdraw,
		"undepend": w.undepend, "priority": w.priority, "achieve": w.achieve, "switch-method": w.switchMethod,
		"seen": w.seen, "consult": w.consult, "propose": w.advise, "retrospect": w.advise, "settings": w.settings,
		"bench-start": w.benchStart, "bench-stop": w.benchStop, "proposals": w.proposals, "notify": w.notify, "order": w.order, "stop-order": w.stopOrder,
		"start-latest": w.startLatest, "reflect": w.reflect, "stand": w.stand, "flaw": w.flaw, "incoming": w.incoming, "restore": w.restore,
	}[a.Action]
	if fn == nil {
		return Result{}, invalid("知らない操作です: %q", a.Action)
	}
	var out Result
	err := w.Store.Write(func(t *store.Tx) error {
		record, private, err := recordOf(t, a)
		if err != nil {
			return err
		}
		if a.Key != "" {
			req, res, err := t.Command(a.Key)
			if err != nil {
				return err
			}
			if res != "" {
				if req != record {
					return conflict("同じ鍵で別の操作を受けました")
				}
				out = Result{}
				if err := json.Unmarshal([]byte(res), &out); err != nil {
					return err
				}
				if private && out.Confirm != nil { // 確かめる内容は残していないので、届いた依頼から作り直す。登録はしない
					a.replay = true
					if out, err = w.order(t, a); err != nil {
						return err
					}
					out.OK = out.Confirm == nil
				}
				out.Already = true
				return nil
			}
		}
		if out, err = fn(t, a); err != nil {
			return err
		}
		out.OK = out.Confirm == nil
		if a.Key == "" {
			return nil
		}
		kept := out
		if private && kept.Confirm != nil {
			kept.Confirm = &Confirm{}
		}
		b, err := json.Marshal(kept)
		if err != nil {
			return err
		}
		return t.SetCommand(a.Key, record, string(b))
	})
	if errors.Is(err, store.ErrNotFound) {
		err = &Error{404, err.Error()}
	}
	return out, err
}

// ---- 要求と委譲 ----

func newRequest(t *store.Tx, a Action) (*domain.Request, error) {
	title := strings.TrimSpace(a.Title)
	if title == "" {
		return nil, invalid("題名を入力してください")
	}
	if len(title) > 1000 || len(a.Body) > 200_000 || len(a.Acceptance) > 200_000 {
		return nil, invalid("題名か本文が長すぎます")
	}
	r := &domain.Request{Title: title, Body: strings.TrimSpace(a.Body), Acceptance: strings.TrimSpace(a.Acceptance), Status: domain.Considering, Plan: a.Plan,
		Conditions: []domain.Condition{}, CreatedAt: t.Now()}
	if a.Priority != nil {
		r.Priority = clampPriority(*a.Priority)
	}
	return r, nil
}

func clampPriority(p int) int { return max(-1, min(1, p)) }

func (w *Service) record(t *store.Tx, a Action) (Result, error) {
	r, err := newRequest(t, a)
	if err != nil {
		return Result{}, err
	}
	if err := store.Insert(t, r); err != nil {
		return Result{}, err
	}
	return Result{ID: r.ID, RequestID: r.ID}, t.Emit(domain.Event{Kind: "request.recorded", Actor: "user", RequestID: r.ID, Text: r.Title})
}

func (w *Service) delegate(t *store.Tx, a Action) (Result, error) {
	var r *domain.Request
	var err error
	if a.ID != "" {
		if r, err = store.Get[domain.Request](t, a.ID); err != nil {
			return Result{}, err
		}
		if a.Title != "" || a.Body != "" {
			return Result{}, invalid("記録済みの要求を任せるときは、題名と本文を指定できません")
		}
	} else {
		if r, err = newRequest(t, a); err != nil {
			return Result{}, err
		}
		if err := store.Insert(t, r); err != nil {
			return Result{}, err
		}
		if err := t.Emit(domain.Event{Kind: "request.recorded", Actor: "user", RequestID: r.ID, Text: r.Title}); err != nil {
			return Result{}, err
		}
	}
	issues, err := store.Under[domain.Issue](t, r.ID)
	if err != nil {
		return Result{}, err
	}
	switch r.Status {
	case domain.Adopted, domain.Achieved:
		out := Result{ID: r.ID, RequestID: r.ID, Already: true}
		if len(issues) > 0 {
			out.IssueID = issues[0].ID
		}
		return out, nil // 同じ委譲の重なりで、仕事を増やさない
	}
	d := domain.Delegation{Version: 1, Scope: domain.ScopeIssue, Protected: []string{}, At: t.Now()}
	if r.Delegation != nil {
		r.Past = append(r.Past, *r.Delegation)
		d = *r.Delegation
		d.Version++
		d.At = t.Now()
	}
	if a.Plan {
		r.Plan = true
	}
	r.Acceptance = cmp.Or(strings.TrimSpace(a.Acceptance), r.Acceptance) // 記録しただけのときに書いた条件も使う
	if r.Plan && a.Scope == "" {
		d.Scope = domain.ScopeRequest
	}
	if err := w.applyScope(&d, a); err != nil {
		return Result{}, err
	}
	if a.Method != "" {
		if err := w.HasMethod(a.Method); err != nil {
			return Result{}, invalid("%s", err)
		}
		d.Method = a.Method
	}
	r.Delegation, r.Status, r.Paused, r.EndedAt = &d, domain.Adopted, false, 0
	if a.Priority != nil {
		r.Priority = clampPriority(*a.Priority)
	}
	if err := errors.Join(store.Update(t, r), carryProposals(t, *r)); err != nil {
		return Result{}, err
	}
	if err := t.Emit(domain.Event{Kind: "request.delegated", Actor: "user", RequestID: r.ID, Text: r.Title}); err != nil {
		return Result{}, err
	}
	out := Result{ID: r.ID, RequestID: r.ID}
	if r.Plan {
		if len(a.DependsOn) > 0 {
			return Result{}, invalid("課題に分けて任せるときは、先行課題を指定できません")
		}
		r.Planned = false
		return out, store.Update(t, r)
	}
	for _, id := range a.DependsOn {
		if _, err := store.Get[domain.Issue](t, id); err != nil {
			return Result{}, invalid("先行課題 %s がありません", id)
		}
	}
	i, err := AddIssue(t, r, domain.Issue{Title: r.Title, Body: r.Body, Acceptance: r.Acceptance, Size: a.Size, DependsOn: a.DependsOn, Origin: "user"})
	if err != nil {
		return Result{}, err
	}
	out.IssueID = i.ID
	return out, w.askStart(t, r, i, &out)
}

// askStart は、個別の判断が要る課題について、着手の判断依頼を作る。
func (w *Service) askStart(t *store.Tx, r *domain.Request, i *domain.Issue, out *Result) error {
	s, err := t.Settings()
	if err != nil || !domain.NeedsApproval(s, *r, *i) {
		return err
	}
	d, err := AskStart(t, *r, *i)
	if err == nil && out != nil {
		out.DecisionID = d.ID
	}
	return err
}

func (w *Service) applyScope(d *domain.Delegation, a Action) error {
	switch a.Scope {
	case "":
	case domain.ScopeIssue, domain.ScopeRequest:
		d.Scope = a.Scope
	default:
		return invalid("任せる広さ %q は使えません", a.Scope)
	}
	if a.Exclusions != nil {
		d.Exclusions = strings.TrimSpace(*a.Exclusions)
	}
	if a.Protected != nil {
		d.Protected = []string{}
		for _, p := range a.Protected {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if err := domain.CheckPattern(p); err != nil {
				return invalid("%s", err)
			}
			d.Protected = append(d.Protected, p)
		}
	}
	if a.TokenLimit != nil {
		if *a.TokenLimit < 0 {
			return invalid("トークンの上限は 0 以上で指定してください")
		}
		d.TokenLimit = *a.TokenLimit
	}
	if a.Ask != nil {
		d.Ask = *a.Ask
	}
	return nil
}

// AddIssue は要求に課題を加える。
func AddIssue(t *store.Tx, r *domain.Request, i domain.Issue) (*domain.Issue, error) {
	i.RequestID, i.Status, i.CreatedAt = r.ID, domain.Todo, t.Now()
	if i.DependsOn == nil {
		i.DependsOn = []string{}
	}
	i.SizeBy = i.Origin
	if i.Origin == "sv" {
		i.SizeBy = "ai"
	}
	if domain.Points(i.Size) == 0 {
		if i.Size != "" {
			return nil, invalid("規模 %q は使えません", i.Size)
		}
		i.Size, i.SizeBy = "S", "provisional"
	}
	i.Points = domain.Points(i.Size)
	if err := store.Insert(t, &i); err != nil {
		return nil, err
	}
	return &i, t.Emit(domain.Event{Kind: "issue.created", Actor: actor(i.Origin), RequestID: r.ID, IssueID: i.ID, Text: i.Title})
}

func actor(origin string) string { return cmp.Or(origin, "flywheel") }

// scope は任せた範囲を変える。進行中の作業は、engine が新しい範囲に合わせ直す。開発方法の指定は、これから着手する課題に効く。
func (w *Service) scope(t *store.Tx, a Action) (Result, error) {
	r, err := store.Get[domain.Request](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	if r.Delegation == nil {
		return Result{}, conflict("まだ任されていない仕事です")
	}
	d := *r.Delegation
	d.Protected = slices.Clone(d.Protected)
	if err := w.applyScope(&d, a); err != nil {
		return Result{}, err
	}
	switch {
	case a.FreeMethod:
		d.Method = ""
	case a.Method != "" && a.Method != d.Method:
		if err := w.HasMethod(a.Method); err != nil {
			return Result{}, invalid("%s", err)
		}
		d.Method = a.Method
	}
	out := Result{ID: r.ID, RequestID: r.ID}
	changed := domain.ScopeChanged(*r.Delegation, d) // 方法と上限の変更だけなら、進行中の処理と、得た合否はそのまま使う
	if !changed && d.TokenLimit == r.Delegation.TokenLimit && d.Method == r.Delegation.Method {
		out.Already = true
		return out, nil
	}
	if changed {
		r.Past = append(r.Past, *r.Delegation)
		d.Version++
		d.At = t.Now()
	}
	r.Delegation = &d
	if err := errors.Join(store.Update(t, r), carryProposals(t, *r)); err != nil {
		return Result{}, err
	}
	open, err := OpenDecisions(t, r.ID)
	if err != nil {
		return Result{}, err
	}
	for _, q := range open {
		switch {
		case q.Kind == domain.AskProposal || q.Kind == domain.AskConflict: // 新しい範囲に合わせてある。要求同士の矛盾は、範囲が変わっても残る
		case changed || q.Kind == domain.AskLimit:
			err = Void(t, q, "委譲の内容が変わりました")
		}
		if err != nil {
			return Result{}, err
		}
	}
	return out, t.Emit(domain.Event{Kind: "request.scope_changed", Actor: "user", RequestID: r.ID, Text: r.Title})
}

func (w *Service) pause(t *store.Tx, a Action) (Result, error)  { return w.setPaused(t, a, true) }
func (w *Service) resume(t *store.Tx, a Action) (Result, error) { return w.setPaused(t, a, false) }

// setPaused は、ID が無ければワークスペース全体、あればその要求を止める・再開する。
func (w *Service) setPaused(t *store.Tx, a Action, on bool) (Result, error) {
	kind, at := "resumed", int64(0)
	if on {
		kind, at = "paused", t.Now()
	}
	if a.ID == "" {
		s, err := t.Settings()
		if err != nil || s.Paused == on {
			return Result{Already: true}, err
		}
		s.Paused, s.PausedAt = on, at
		s.Revision++
		if err := t.SetSettings(s); err != nil {
			return Result{}, err
		}
		return Result{}, t.Emit(domain.Event{Kind: "workspace." + kind, Actor: "user", Text: "自律実行"})
	}
	r, err := store.Get[domain.Request](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	out := Result{ID: r.ID, RequestID: r.ID}
	if r.Paused == on {
		out.Already = true
		return out, nil
	}
	r.Paused, r.PausedAt = on, at
	if err := store.Update(t, r); err != nil {
		return Result{}, err
	}
	return out, t.Emit(domain.Event{Kind: "request." + kind, Actor: "user", RequestID: r.ID, Text: r.Title})
}

// decline は要求を見送り、終わっていない課題を取り下げる。完了した成果は残る。
func (w *Service) decline(t *store.Tx, a Action) (Result, error) {
	r, err := store.Get[domain.Request](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	out := Result{ID: r.ID, RequestID: r.ID}
	if r.Status == domain.Declined {
		out.Already = true
		return out, nil
	}
	issues, err := store.Under[domain.Issue](t, r.ID)
	if err != nil {
		return Result{}, err
	}
	for _, i := range issues {
		if i.Status == domain.Todo || i.Status == domain.Running {
			if err := Withdraw(t, i, "要求を見送りました"); err != nil {
				return Result{}, err
			}
		}
	}
	return out, Decline(t, r)
}

// Decline は要求を見送りにする。
func Decline(t *store.Tx, r *domain.Request) error {
	r.Status, r.Assess, r.EndedAt, r.Held = domain.Declined, false, t.Now(), nil
	if err := store.Update(t, r); err != nil {
		return err
	}
	all, err := store.Under[domain.Decision](t, r.ID)
	if err != nil {
		return err
	}
	for _, q := range all {
		if q.Status != domain.Open && q.Status != domain.Kept { // 後続候補も、見送った要求では採れなくなる
			continue
		}
		if err := Void(t, q, "要求を見送りました"); err != nil {
			return err
		}
	}
	if err := dropConflicts(t, *r); err != nil {
		return err
	}
	runs, err := store.Under[domain.Run](t, r.ID)
	if err != nil {
		return err
	}
	for _, x := range runs { // 会話から頼んだ調査と記録は、課題の実行とは別に動いている
		if x.Active() && (x.Kind == domain.KindResearch || x.Kind == domain.KindDocument) {
			if err := stopInquiry(t, x, "仕事「"+r.Title+"」を見送ったため、"); err != nil {
				return err
			}
		}
	}
	return t.Emit(domain.Event{Kind: "request.declined", Actor: "user", RequestID: r.ID, Text: r.Title})
}

func (w *Service) withdraw(t *store.Tx, a Action) (Result, error) {
	i, err := store.Get[domain.Issue](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	out := Result{ID: i.ID, IssueID: i.ID, RequestID: i.RequestID}
	switch i.Status {
	case domain.Withdrawn:
		out.Already = true
		return out, nil
	case domain.Done:
		return Result{}, conflict("完了した課題は取り下げられません")
	}
	if err := Withdraw(t, *i, "取り下げました"); err != nil {
		return Result{}, err
	}
	return out, w.settleWithdrawn(t, i.RequestID)
}

// Withdraw は課題を取り下げ、動いている実行を終わらせる。プロセスは engine が止める。
func Withdraw(t *store.Tx, i domain.Issue, reason string) error {
	i.Status, i.Wait, i.WaitKind, i.EndedAt = domain.Withdrawn, "", "", t.Now()
	if err := store.Update(t, &i); err != nil {
		return err
	}
	if err := endRun(t, i.RunID, domain.Cancelled, reason); err != nil {
		return err
	}
	if err := errors.Join(voidFor(t, i, reason), settledByWithdrawal(t, i)); err != nil {
		return err
	}
	return t.Emit(domain.Event{Kind: "issue.withdrawn", Actor: "user", RequestID: i.RequestID, IssueID: i.ID, RunID: i.RunID, Text: i.Title})
}

func voidFor(t *store.Tx, i domain.Issue, reason string) error {
	open, err := OpenDecisions(t, i.RequestID)
	if err != nil {
		return err
	}
	for _, q := range open {
		if q.IssueID == i.ID {
			if err := Void(t, q, reason); err != nil {
				return err
			}
		}
	}
	return nil
}

func endRun(t *store.Tx, id, status, reason string) error {
	if id == "" {
		return nil
	}
	run, err := store.Get[domain.Run](t, id)
	if err != nil || !run.Active() {
		return err
	}
	run.Status, run.Reason, run.Wait, run.RetryAt, run.EndedAt = status, reason, "", 0, t.Now()
	return store.Update(t, run)
}

// settleWithdrawn は、小さな依頼の唯一の課題を見送ったとき、要求も見送りにする。
func (w *Service) settleWithdrawn(t *store.Tx, requestID string) error {
	r, err := store.Get[domain.Request](t, requestID)
	if err != nil || r.Plan || r.Status != domain.Adopted {
		return err
	}
	issues, err := store.Under[domain.Issue](t, r.ID)
	if err != nil || slices.ContainsFunc(issues, func(i domain.Issue) bool { return i.Status != domain.Withdrawn }) {
		return err
	}
	return Decline(t, r)
}

// undepend は、取り下げた先行課題を待たずに進める。
func (w *Service) undepend(t *store.Tx, a Action) (Result, error) {
	i, err := store.Get[domain.Issue](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	if i.Status != domain.Todo {
		return Result{}, conflict("始まった課題の先行課題は変えられません")
	}
	i.DependsOn = slices.DeleteFunc(i.DependsOn, func(id string) bool { return slices.Contains(a.DependsOn, id) })
	if err := store.Update(t, i); err != nil {
		return Result{}, err
	}
	return Result{ID: i.ID, IssueID: i.ID, RequestID: i.RequestID}, t.Emit(domain.Event{Kind: "issue.dependency_removed", Actor: "user", RequestID: i.RequestID, IssueID: i.ID, Text: i.Title})
}

func (w *Service) priority(t *store.Tx, a Action) (Result, error) {
	r, err := store.Get[domain.Request](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	if a.Priority == nil {
		return Result{}, invalid("優先度を指定してください")
	}
	r.Priority = clampPriority(*a.Priority)
	if err := store.Update(t, r); err != nil {
		return Result{}, err
	}
	return Result{ID: r.ID, RequestID: r.ID}, t.Emit(domain.Event{Kind: "request.priority_changed", Actor: "user", RequestID: r.ID, Text: r.Title})
}

// achieve は、利用者が自分で確かめて要求を達成にする。
func (w *Service) achieve(t *store.Tx, a Action) (Result, error) {
	r, err := store.Get[domain.Request](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	out := Result{ID: r.ID, RequestID: r.ID}
	if r.Status == domain.Achieved {
		out.Already = true
		return out, nil
	}
	issues, err := store.Under[domain.Issue](t, r.ID)
	if err != nil {
		return Result{}, err
	}
	if slices.ContainsFunc(issues, func(i domain.Issue) bool { return i.Status == domain.Todo || i.Status == domain.Running }) {
		return Result{}, conflict("終わっていない課題があります。完了か取り下げの後に達成にしてください")
	}
	open, err := OpenDecisions(t, r.ID)
	if err != nil {
		return Result{}, err
	}
	for _, q := range open {
		if err := Void(t, q, "要求を達成にしました"); err != nil {
			return Result{}, err
		}
	}
	return out, Achieve(t, r, "user")
}

// Achieve は要求を達成にする。
func Achieve(t *store.Tx, r *domain.Request, by string) error {
	r.Status, r.Assess, r.EndedAt, r.Held = domain.Achieved, false, t.Now(), nil // 達成した要求の候補は、もう要らない
	if err := store.Update(t, r); err != nil {
		return err
	}
	return t.Emit(domain.Event{Kind: "request.achieved", Actor: by, RequestID: r.ID, Text: r.Title})
}

// switchMethod は、課題を別の開発方法の新しい実行でやり直す。これまでの実行と費用は残る。
func (w *Service) switchMethod(t *store.Tx, a Action) (Result, error) {
	i, err := store.Get[domain.Issue](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	if i.Status != domain.Todo && i.Status != domain.Running {
		return Result{}, conflict("終わった課題の開発方法は変えられません")
	}
	if err := w.HasMethod(a.Method); err != nil {
		return Result{}, invalid("%s", err)
	}
	r, err := store.Get[domain.Request](t, i.RequestID)
	if err != nil {
		return Result{}, err
	}
	if err := endRun(t, i.RunID, domain.Superseded, "開発方法を "+a.Method+" に変えました"); err != nil {
		return Result{}, err
	}
	if i.Status == domain.Running {
		attempts, err := store.Under[domain.Attempt](t, i.RunID)
		if err != nil {
			return Result{}, err
		}
		i.Status, i.Auto = domain.Todo, domain.AddedUnasked(*r, *i)
		if domain.Begun(attempts) || !domain.AskAdded(*r, *i) { // 着手は済んでいるので、開始の判断は聞き直さない
			i.Approved = r.Delegation.Version
		}
		if err := voidFor(t, *i, "開発方法を変えました"); err != nil {
			return Result{}, err
		}
	}
	i.Method, i.Wait, i.WaitKind = a.Method, "", ""
	if err := store.Update(t, i); err != nil {
		return Result{}, err
	}
	return Result{ID: i.ID, IssueID: i.ID, RequestID: i.RequestID}, t.Emit(domain.Event{Kind: "issue.method_changed", Actor: "user", RequestID: i.RequestID, IssueID: i.ID, RunID: i.RunID, Text: i.Title})
}

// ---- 確認・相談・設定 ----

// seen は、利用者が画面で見たところまでを確認済みにする。承認にはならない。
func (w *Service) seen(t *store.Tx, a Action) (Result, error) {
	s, err := t.Settings()
	if err != nil {
		return Result{}, err
	}
	last, err := t.LastSeq()
	if err != nil {
		return Result{}, err
	}
	if a.Seq <= 0 || a.Seq > last {
		return Result{}, invalid("確認した位置が正しくありません")
	}
	if a.Seq <= s.Seen {
		return Result{Already: true}, nil
	}
	s.Seen, s.SeenAt = a.Seq, t.Now()
	return Result{}, t.SetSettings(s)
}

func (w *Service) consult(t *store.Tx, a Action) (Result, error) {
	text := strings.TrimSpace(a.Text)
	if text == "" || len(text) > 50_000 {
		return Result{}, invalid("相談の内容を入力してください（長すぎるときは分けてください）")
	}
	m := &domain.Message{Role: "user", Text: text, Status: "pending", At: t.Now()}
	run := &domain.Run{Kind: domain.KindConsult, Status: domain.Running, Stage: domain.RoleAdvise, StartedAt: t.Now()}
	var err error
	if run.RequestID, run.IssueID, err = say(t, a, m); err != nil {
		return Result{}, err
	}
	run.MessageID = m.ID
	if err := store.Insert(t, run); err != nil {
		return Result{}, err
	}
	return Result{ID: m.ID, ConversationID: m.ConversationID}, t.Emit(domain.Event{Kind: "consult.asked", Actor: "user", RequestID: run.RequestID, IssueID: run.IssueID, RunID: run.ID, Text: text})
}

// say は、発言 m を続ける会話か新しい会話に加え、その話題の要求と課題を返す。相談と依頼で同じ会話になるように、どちらもここで決める。
func say(t *store.Tx, a Action, m *domain.Message) (requestID, issueID string, err error) {
	if a.ConversationID != "" {
		if a.New {
			return "", "", invalid("新しい会話には、続ける会話を指定できません")
		}
	}
	if topic, ok := strings.CutPrefix(a.ConversationID, "past:"); ok {
		// 会話を分ける前の相談の続き。引き継いだ会話があればそれを続け、無ければ引き継いで始める。
		kind, target, _ := strings.Cut(topic, ":")
		if (a.Kind != "" || a.TargetID != "") && (a.Kind != kind || a.TargetID != target) {
			return "", "", conflict("この会話は別の話題のものです")
		}
		past, err := store.Under[domain.Message](t, topic)
		if err != nil {
			return "", "", err
		}
		old := false
		for _, x := range past {
			if x.ConversationID == "" {
				old = true
			} else if x.Carry { // 前の相談がすべて会話に入っていても、引き継いだ会話へつなぐ
				m.ConversationID = x.ConversationID
			}
		}
		if !old && m.ConversationID == "" {
			return "", "", &Error{404, a.ConversationID + " がありません"}
		}
		a.Kind, a.TargetID, m.Carry = kind, target, m.ConversationID == ""
	} else if a.ConversationID != "" {
		// 会話の話題は最初の発言で決まる。別の話題へは、指定が食い違ってもつながない。
		first, err := store.Get[domain.Message](t, a.ConversationID)
		if err != nil {
			return "", "", err
		}
		if first.ConversationID != first.ID {
			return "", "", invalid("%s は会話ではありません", a.ConversationID)
		}
		if (a.Kind != "" || a.TargetID != "") && (a.Kind != first.Kind || a.TargetID != first.TargetID) {
			return "", "", conflict("この会話は別の話題のものです")
		}
		a.Kind, a.TargetID, m.ConversationID = first.Kind, first.TargetID, first.ID
	}
	switch a.Kind {
	case "", "improve":
		a.TargetID = ""
	case "request":
		_, err = store.Get[domain.Request](t, a.TargetID)
		requestID = a.TargetID
	case "issue":
		var i *domain.Issue
		if i, err = store.Get[domain.Issue](t, a.TargetID); err == nil {
			requestID, issueID = i.RequestID, i.ID
		}
	case "decision":
		var d *domain.Decision
		if d, err = store.Get[domain.Decision](t, a.TargetID); err == nil {
			requestID, issueID = d.RequestID, d.IssueID
		}
	default:
		return "", "", invalid("相談の対象 %q は使えません", a.Kind)
	}
	if err != nil {
		return "", "", err
	}
	m.Kind, m.TargetID = a.Kind, a.TargetID
	if m.ConversationID == "" && !m.Carry && !a.New {
		past, err := store.Under[domain.Message](t, a.Kind+":"+a.TargetID)
		if err != nil {
			return "", "", err
		}
		for _, x := range past {
			m.ConversationID = cmp.Or(x.ConversationID, m.ConversationID)
		}
		m.Carry = m.ConversationID == "" && len(past) > 0
	}
	if err := store.Insert(t, m); err != nil {
		return "", "", err
	}
	if m.ConversationID == "" {
		m.ConversationID = m.ID // 新しい会話の ID は、最初の発言の ID
		if err := store.Update(t, m); err != nil {
			return "", "", err
		}
	}
	return requestID, issueID, nil
}

// advise は、次の課題の提案（propose）か振り返り（retrospect）を頼む。結果は提案と文書で、仕事は始めない。
func (w *Service) advise(t *store.Tx, a Action) (Result, error) {
	r, err := store.Get[domain.Request](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	kind := map[string]string{"propose": domain.KindPropose, "retrospect": domain.KindRetrospect}[a.Action]
	run := &domain.Run{Kind: kind, RequestID: r.ID, Status: domain.Running, Stage: domain.RoleAdvise, StartedAt: t.Now()}
	if err := store.Insert(t, run); errors.Is(err, store.ErrExists) {
		return Result{ID: r.ID, RequestID: r.ID, Already: true}, nil
	} else if err != nil {
		return Result{}, err
	}
	return Result{ID: run.ID, RequestID: r.ID}, t.Emit(domain.Event{Kind: kind + ".asked", Actor: "user", RequestID: r.ID, RunID: run.ID, Text: r.Title})
}

func (w *Service) settings(t *store.Tx, a Action) (Result, error) {
	n := a.Settings
	if n == nil {
		return Result{}, invalid("設定の内容がありません")
	}
	s, err := t.Settings()
	if err != nil {
		return Result{}, err
	}
	if n.Revision != s.Revision {
		return Result{}, conflict("設定が別の画面で変わりました。読み直してください")
	}
	if n.Mode != "auto" && n.Mode != "careful" {
		return Result{}, invalid("任せ方 %q は使えません", n.Mode)
	}
	if err := w.HasMethod(n.Method); err != nil {
		return Result{}, invalid("%s", err)
	}
	if strings.TrimSpace(n.Branch) == "" || strings.HasPrefix(n.Branch, "-") {
		return Result{}, invalid("元にする枝を指定してください")
	}
	s.Mode, s.Method, s.Branch, s.FullCheck = n.Mode, n.Method, strings.TrimSpace(n.Branch), strings.TrimSpace(n.FullCheck)
	s.CheckNetwork, s.AllowUnconfined, s.Refs = n.CheckNetwork, n.AllowUnconfined, n.Refs
	if n.AutoProposals != nil { // この項目を知らない前の画面から保存しても、休止と上限は変えない
		if err := setAuto(t, &s, n.AutoProposals.Paused, n.AutoProposals.Limit); err != nil {
			return Result{}, err
		}
	}
	if n.ChooseMethod != nil { // 同じく、知らない画面からの保存では変えない
		s.ChooseMethod = n.ChooseMethod
	}
	if n.LightCheck != nil {
		light := strings.TrimSpace(*n.LightCheck)
		s.LightCheck = &light
	}
	names := map[string]bool{"knowledge": true}
	for _, r := range s.Refs {
		if names[r.Name] {
			return Result{}, invalid("参照の名前 %q が重なっています（knowledge は業務知識に使います）", r.Name)
		}
		names[r.Name] = true
		if err := w.CheckRef(r); err != nil {
			return Result{}, invalid("%s", err)
		}
	}
	if s.Refs == nil {
		s.Refs = []domain.RefSource{}
	}
	s.Revision++
	if err := t.SetSettings(s); err != nil {
		return Result{}, err
	}
	return Result{}, t.Emit(domain.Event{Kind: "settings.changed", Actor: "user", Text: "設定"})
}
