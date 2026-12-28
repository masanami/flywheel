package work

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// 会話からの依頼。相談とは別の操作で、利用者が明示して送ったときだけ仕事を登録する。
// 相談（consult）と AI の応答からは、ここへ来ない。画面・CLI・後続の改善の相談は、どれもこの操作を使う。

// Confirm は、登録の前に確かめること。返したときは、何も登録していない。
type Confirm struct {
	Doubts []string     `json:"doubts"`
	Order  domain.Draft `json:"order"`            // このまま登録するときの内容
	Lacks  bool         `json:"lacks,omitempty"`  // 足りない項目がある。書き足すまで登録できない
	Drafts []string     `json:"drafts,omitempty"` // 指しているかもしれない、この会話の下書きの発言

	Exclusions string `json:"exclusions,omitempty"` // 業務知識に残す前に確かめる、この仕事の除外事項
}

// order は、下書き（draft）か、入力欄の文章（text）か、編集した内容（order）を、仕事として登録する。
// 曖昧なら登録せずに Confirm を返し、利用者が confirmed を付けて送り直したときに登録する。
func (w *Service) order(t *store.Tx, a Action) (Result, error) {
	var d domain.Draft
	if a.Order != nil {
		d = *a.Order
		d.Unclear = nil // 利用者が送った内容には、AI の但し書きを引き継がない
	}
	text := strings.TrimSpace(a.Text)
	if len(text) > 50_000 {
		return Result{}, invalid("依頼の内容が長すぎます。分けてください")
	}
	free := false
	if a.Draft != "" {
		from, err := store.Get[domain.Message](t, a.Draft)
		if err != nil {
			return Result{}, err
		}
		if from.Draft == nil {
			return Result{}, invalid("%s に依頼の下書きはありません", from.ID)
		}
		at := from.ConversationID
		if at == "" {
			at = "past:" + from.Kind + ":" + from.TargetID
		}
		if a.New || a.ConversationID != "" && a.ConversationID != at || (a.Kind != "" || a.TargetID != "") && (a.Kind != from.Kind || a.TargetID != from.TargetID) {
			return Result{}, conflict("この下書きは別の会話のものです")
		}
		if from.Ordered != "" { // 鍵の違う送り直しでも、同じ下書きからは増やさない
			return ordered(t, from.Ordered)
		}
		a.ConversationID, a.Kind, a.TargetID = at, "", ""
		if a.Order == nil {
			d = *from.Draft
		}
	} else if a.Order == nil || d.Title == "" && d.Body == "" {
		if text == "" {
			return Result{}, invalid("依頼の内容を入力してください")
		}
		free = true
		read := domain.ReadDraft(d.OrderKind(), text)
		if d.Acceptance != "" {
			read.Acceptance = d.Acceptance
		}
		if d.Reason != "" {
			read.Reason = d.Reason
		}
		read.Place = d.Place
		d = read
	}
	d = d.Trim()
	if err := domain.CheckDraft(d); err != nil {
		return Result{}, invalid("%s", err)
	}
	doubts := d.Doubts(free)
	if d.Kind == domain.OrderDocument {
		n := 0
		if d, n = d.RedactDraft(nil); n > 0 {
			doubts = append(doubts, fmt.Sprintf("個人情報か認証情報らしい文字を %d か所除きました。残すのは、除いた後の内容です。", n))
		}
		text, _ = domain.Redact(text) // 発言にも、除いた後の文章だけを残す
		for i := range doubts {
			doubts[i], _ = domain.Redact(doubts[i])
		}
		if copied, err := Copies(t, d); err != nil {
			return Result{}, err
		} else if copied {
			return Result{}, invalid("会話のやり取りがそのまま入っています。会話の写しは文書に残せません。合意と理由だけに絞ってください")
		}
	}
	same, err := duplicate(t, d)
	if err != nil {
		return Result{}, err
	}
	if same != "" {
		doubts = append(doubts, same)
	}
	exclusions := ""
	if d.Kind == domain.OrderDocument && d.Place == domain.PlaceKnowledge {
		r, err := talkedRequest(t, a)
		if err != nil {
			return Result{}, err
		}
		if r != nil && r.Delegation != nil && r.Delegation.Excludes() { // 文章なので当たるかを決められない。利用者が確かめる
			exclusions = r.Delegation.Exclusions
			doubts = append(doubts, "仕事「"+r.Title+"」には除外事項があります。残す内容が当たらないことを確かめてください。\n除外事項: "+exclusions)
		}
	}
	missing := d.Lacks()
	if len(missing) == 0 && d.Kind == domain.OrderDocument && d.Hollow() {
		missing = []string{"個人情報を除いた後にも残る、合意と理由"}
		doubts = append(doubts, "個人情報を除くと、残す合意か理由がありません。書き直してください。")
	}
	lacks := len(missing) > 0
	if lacks && a.Confirmed {
		return Result{}, invalid("文書に残すには、%sが必要です", strings.Join(missing, "、"))
	}
	// 除外事項は、見た内容が送られて、いまと同じときだけ確かめたものとする。ほかの点を確かめた印では代えない。
	unseen := exclusions != "" && (a.Checked == nil || *a.Checked != exclusions)
	if a.replay || len(doubts) > 0 && (!a.Confirmed || unseen) {
		if len(doubts) == 0 { // 前に確かめることがあった依頼の再送
			doubts = append(doubts, "前に確認を求めた依頼です。内容を確かめてください。")
		}
		c := &Confirm{Doubts: doubts, Order: d, Lacks: lacks, Exclusions: exclusions}
		if free {
			if c.Drafts, err = candidates(t, a); err != nil {
				return Result{}, err
			}
		}
		return Result{Confirm: c}, nil
	}
	d.Unclear, d.Unasked = nil, false
	return w.place(t, a, d, text, exclusions)
}

// recordOf は、再送を見分けるために残す操作の記録。文書化の依頼は、個人情報を含むことがあり、後から SV が見つけることもある。
// 文章は残さず、規則で除いた後の内容から作った値だけを残す。private は、その形で残すとき。
func recordOf(t *store.Tx, a Action) (record string, private bool, err error) {
	if a.Action == "order" {
		d := a.Order
		if d == nil && a.Draft != "" {
			from, err := store.Get[domain.Message](t, a.Draft)
			if err != nil {
				return "", false, err
			}
			d = from.Draft
		}
		private = d != nil && d.OrderKind() == domain.OrderDocument
	}
	if private {
		a.Text, _ = domain.Redact(a.Text)
		if a.Order != nil {
			d, _ := a.Order.RedactDraft(nil)
			a.Order = &d
		}
	}
	raw, err := json.Marshal(a)
	if err != nil || !private {
		return string(raw), false, err
	}
	sum := sha256.Sum256(raw)
	return `{"action":"order","kind":"document","sha256":"` + hex.EncodeToString(sum[:]) + `"}`, true, nil
}

// place は、確かめ終えた依頼を、会話の発言と仕事として 1 つのトランザクションで残す。
func (w *Service) place(t *store.Tx, a Action, d domain.Draft, text, exclusions string) (Result, error) {
	if text == "" {
		text = d.Title
	}
	m := &domain.Message{Role: "user", Text: text, Status: domain.StatusOrdered, At: t.Now(), Order: &domain.Order{Draft: d, From: a.Draft, Checked: exclusions}}
	requestID, issueID, err := say(t, a, m)
	if err != nil {
		return Result{}, err
	}
	o := m.Order
	switch {
	case d.Kind == domain.OrderDevelop:
		err = w.entrust(t, a, d, o)
	case d.Kind == domain.OrderDocument && d.Place == domain.PlaceRepo:
		err = w.document(t, a, d, o, requestID)
	default:
		kind := map[string]string{domain.OrderResearch: domain.KindResearch, domain.OrderDocument: domain.KindDocument}[d.Kind]
		run := &domain.Run{Kind: kind, RequestID: requestID, IssueID: issueID, MessageID: m.ID, Status: domain.Running, Stage: domain.RoleAdvise, StartedAt: t.Now()}
		if err = store.Insert(t, run); err == nil {
			o.RunID = run.ID
			err = t.Emit(domain.Event{Kind: kind + ".asked", Actor: "user", RequestID: requestID, IssueID: issueID, RunID: run.ID, Text: about(d)})
		}
	}
	if err != nil {
		return Result{}, err
	}
	if err := store.Update(t, m); err != nil {
		return Result{}, err
	}
	if o.From != "" {
		from, err := store.Get[domain.Message](t, o.From)
		if err != nil {
			return Result{}, err
		}
		from.Ordered = m.ID
		if err := store.Update(t, from); err != nil {
			return Result{}, err
		}
	}
	return orderResult(*m), nil
}

// about は、出来事の記録に残す依頼の名前。業務知識への記録は、後から SV が題名に個人情報を見つけることがあるので、題名を写さない。
func about(d domain.Draft) string {
	if d.Kind == domain.OrderDocument {
		return "決定事項の文書化"
	}
	return d.Title
}

func orderResult(m domain.Message) Result {
	o := m.Order
	return Result{ID: m.ID, ConversationID: m.ConversationID, RequestID: o.RequestID, IssueID: o.IssueID, DecisionID: o.DecisionID, RunID: o.RunID}
}

// ordered は、すでに受けた依頼の結果。
func ordered(t *store.Tx, id string) (Result, error) {
	m, err := store.Get[domain.Message](t, id)
	if err != nil {
		return Result{}, err
	}
	out := orderResult(*m)
	out.Already = true
	return out, nil
}

// entrust は、新しい要求として任せる。範囲・方法・着手前の確認は、画面の「仕事を依頼」と同じ規則に従う。
func (w *Service) entrust(t *store.Tx, a Action, d domain.Draft, o *domain.Order) error {
	a.ID, a.Title, a.Body, a.Acceptance = "", d.Title, d.Body, d.Acceptance
	r, err := w.delegate(t, a)
	o.RequestID, o.IssueID, o.DecisionID = r.RequestID, r.IssueID, r.DecisionID
	return err
}

// document は、リポジトリの文書を変える課題を作る。仕事についての会話なら、その仕事の委譲に従い、含まれなければ始めずに尋ねる。
func (w *Service) document(t *store.Tx, a Action, d domain.Draft, o *domain.Order, requestID string) error {
	d = d.AsIssue()
	if requestID == "" {
		return w.entrust(t, a, d, o)
	}
	r, err := store.Get[domain.Request](t, requestID)
	if err != nil {
		return err
	}
	// 元の仕事の委譲に従うので、ここでの指定は効かない。効いたと思わせずに断る。
	if a.Scope != "" || a.Exclusions != nil || a.Protected != nil || a.TokenLimit != nil || a.Ask != nil || a.Method != "" {
		return invalid("仕事「%s」についての会話から頼む文書は、その仕事で任せた範囲に従います。範囲や着手前の確認は、仕事の画面で変えてください", r.Title)
	}
	if r.Status == domain.Declined { // 見送った仕事には加えられない。元の制限を引き継いだ新しい仕事にし、着手の前に尋ねる
		ask := true
		a.Ask, a.Scope = &ask, domain.ScopeIssue
		if old := r.Delegation; old != nil {
			a.Exclusions, a.Protected, a.TokenLimit, a.Method = &old.Exclusions, old.Protected, &old.TokenLimit, old.Method
		}
		return w.entrust(t, a, d, o)
	}
	s, err := t.Settings()
	if err != nil {
		return err
	}
	o.RequestID = r.ID
	if domain.Entrusted(s, *r) {
		i, err := AddIssue(t, r, domain.Issue{Title: d.Title, Body: d.Body, Acceptance: d.Acceptance, Size: a.Size, Origin: "user"})
		if err == nil {
			o.IssueID = i.ID
		}
		return err
	}
	why := "あなたが会話から頼んだ、文書の更新です。"
	switch r.Status {
	case domain.Adopted:
	case domain.Achieved:
		why += "採用で始めるのは、この文書の課題だけです。達成した仕事「" + r.Title + "」は再開しません。"
	default:
		why += "採用で始めるのは、この文書の課題だけです。仕事「" + r.Title + "」のほかの部分は、任せるまで始めません。"
	}
	q, err := Propose(t, *r, domain.Run{}, domain.Proposal{Title: d.Title, Body: d.Body, Acceptance: d.Acceptance, Size: "S",
		Why: why, Reason: "会話で確かめた合意と理由だけを、通常の課題と検証で文書に反映します。", Skip: "合意は、リポジトリの文書に残りません。"}, domain.OriginUser)
	if err == nil {
		o.DecisionID = q.ID
	}
	return err
}

// topicOf は、依頼を出した会話の話題。
func topicOf(t *store.Tx, a Action) (kind, target string, err error) {
	if topic, ok := strings.CutPrefix(a.ConversationID, "past:"); ok {
		kind, target, _ = strings.Cut(topic, ":")
		return kind, target, nil
	}
	if a.ConversationID != "" {
		first, err := store.Get[domain.Message](t, a.ConversationID)
		if err != nil {
			return "", "", err
		}
		return first.Kind, first.TargetID, nil
	}
	return a.Kind, a.TargetID, nil
}

// talkedRequest は、会話の話題になっている仕事。課題や判断の会話なら、それを含む仕事。仕事の会話でなければ nil。
func talkedRequest(t *store.Tx, a Action) (*domain.Request, error) {
	kind, target, err := topicOf(t, a)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "request":
	case "issue":
		i, err := store.Get[domain.Issue](t, target)
		if err != nil {
			return nil, err
		}
		target = i.RequestID
	case "decision":
		d, err := store.Get[domain.Decision](t, target)
		if err != nil {
			return nil, err
		}
		target = d.RequestID
	default:
		return nil, nil
	}
	if target == "" {
		return nil, nil
	}
	return store.Get[domain.Request](t, target)
}

// conversation は、依頼が続く会話の発言。新しい会話なら無い。
func conversation(t *store.Tx, a Action) ([]domain.Message, error) {
	if a.New {
		return nil, nil
	}
	kind, target, err := topicOf(t, a)
	if err != nil {
		return nil, err
	}
	all, err := store.Under[domain.Message](t, kind+":"+target)
	if a.ConversationID != "" && !strings.HasPrefix(a.ConversationID, "past:") {
		all = slices.DeleteFunc(all, func(m domain.Message) bool { return m.ConversationID != a.ConversationID })
	}
	return all, err
}

// Copies は、内容がどれかの会話の写しか。新しい会話から頼むときや、別の会話から貼ったときも見分ける。
func Copies(t *store.Tx, d domain.Draft) (bool, error) {
	all, err := store.List[domain.Message](t)
	if err != nil {
		return false, err
	}
	talks := map[string][]domain.Message{}
	for _, m := range all {
		id := cmp.Or(m.ConversationID, "past:"+m.Kind+":"+m.TargetID)
		talks[id] = append(talks[id], m)
	}
	for _, said := range talks {
		if d.Copied(said) {
			return true, nil
		}
	}
	return false, nil
}

// candidates は、この会話の、まだ依頼していない下書き。新しい順に 3 件まで。
func candidates(t *store.Tx, a Action) ([]string, error) {
	all, err := conversation(t, a)
	var out []string
	for _, m := range slices.Backward(all) {
		if m.Draft != nil && m.Ordered == "" && len(out) < 3 {
			out = append(out, m.ID)
		}
	}
	return out, err
}

// duplicate は、同じ内容の仕事がまだ終わっていないときの知らせ。鍵を失った画面からの送り直しでも、黙って増やさない。
func duplicate(t *store.Tx, d domain.Draft) (string, error) {
	const more = "もう 1 件増やすときだけ、続けてください。"
	key := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }
	issues, err := store.List[domain.Issue](t)
	if err != nil {
		return "", err
	}
	if d.Kind == domain.OrderDevelop || d.Place == domain.PlaceRepo {
		for _, i := range issues {
			if (i.Status == domain.Todo || i.Status == domain.Running) && key(i.Title) == key(d.Title) {
				return fmt.Sprintf("同じ題名の課題 %s が、まだ終わっていません。%s", i.ID, more), nil
			}
		}
	}
	all, err := store.List[domain.Message](t)
	if err != nil {
		return "", err
	}
	for _, m := range all {
		o := m.Order
		if o == nil || !o.Same(d) {
			continue
		}
		live, err := unfinished(t, *o)
		if err != nil {
			return "", err
		}
		if live {
			return "同じ内容の依頼が、まだ終わっていません。" + more, nil
		}
	}
	return "", nil
}

func unfinished(t *store.Tx, o domain.Order) (bool, error) {
	switch {
	case o.RunID != "":
		r, err := store.Get[domain.Run](t, o.RunID)
		return err == nil && r.Active(), err
	case o.IssueID != "":
		i, err := store.Get[domain.Issue](t, o.IssueID)
		return err == nil && (i.Status == domain.Todo || i.Status == domain.Running), err
	case o.DecisionID != "":
		q, err := store.Get[domain.Decision](t, o.DecisionID)
		return err == nil && q.Status == domain.Open, err
	}
	r, err := store.Get[domain.Request](t, o.RequestID)
	return err == nil && r.Status == domain.Adopted, err
}

// stopOrder は、会話から頼んだ調査か記録をやめる。動いている処理は engine が止める。
func (w *Service) stopOrder(t *store.Tx, a Action) (Result, error) {
	run, err := store.Get[domain.Run](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	if run.Kind != domain.KindResearch && run.Kind != domain.KindDocument {
		return Result{}, invalid("%s は、会話から頼んだ調査や記録ではありません", run.ID)
	}
	if !run.Active() {
		return Result{RunID: run.ID, Already: true}, nil
	}
	return Result{RunID: run.ID}, stopInquiry(t, *run, "")
}

// stopInquiry は、会話から頼んだ調査か記録を終わらせ、止めたことを会話に返す。because は止めた理由の前置き。
func stopInquiry(t *store.Tx, run domain.Run, because string) error {
	reason := "あなたが止めました"
	if because != "" {
		reason = because + "止めました"
	}
	if err := endRun(t, run.ID, domain.Cancelled, reason); err != nil {
		return err
	}
	m, err := store.Get[domain.Message](t, run.MessageID)
	if err != nil {
		return err
	}
	what := map[string]string{domain.KindResearch: "調査", domain.KindDocument: "業務知識への記録"}[run.Kind]
	if err := Tell(t, *m, because+what+"「"+m.Order.Title+"」を止めました。結果はありません。", domain.Report{Status: domain.Cancelled}); err != nil {
		return err
	}
	return t.Emit(domain.Event{Kind: "run.stopped", Actor: "user", RequestID: run.RequestID, IssueID: run.IssueID, RunID: run.ID, Text: about(m.Order.Draft)})
}

// Tell は、依頼 m の結果を元の会話に返す。
func Tell(t *store.Tx, m domain.Message, text string, r domain.Report) error {
	r.Order = m.ID
	return store.Insert(t, &domain.Message{Kind: m.Kind, TargetID: m.TargetID, ConversationID: m.ConversationID, Role: "ai", Text: text, Report: &r, At: t.Now()})
}
