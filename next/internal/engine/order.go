package engine

import (
	"cmp"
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

// 会話から出した依頼の結果を、元の会話に返す。登録は work.order だけが行い、ここでは仕事を増やさない。

func orderName(o domain.Order) string {
	return map[string]string{domain.OrderDevelop: "仕事", domain.OrderResearch: "調査", domain.OrderDocument: "文書化"}[o.OrderKind()] + "「" + o.Title + "」"
}

// attachable は、AI が書いた下書きを会話に添えてよいかを決める。頼まれていない仕事は自動提案と同じなので、休止中と上限では添えない。
func attachable(t *store.Tx, d *domain.Draft) (*domain.Draft, string, error) {
	if d == nil || strings.TrimSpace(d.Title) == "" {
		return nil, "", nil
	}
	if d.Unasked {
		if room, err := work.Room(t); err != nil {
			return nil, "", err
		} else if room == 0 {
			return nil, "頼まれていない仕事の下書きは、自動提案の休止中か上限のため添えていません。必要なら、そのまま頼んでください。", nil
		}
	}
	v := d.Trim()
	return &v, "", nil
}

// concludeOrder は、調査か記録の結果を元の会話に返す。業務知識に書くのは Flywheel で、内容は利用者が確かめた合意と理由だけ。
func (e *Engine) concludeOrder(t *store.Tx, v *view, a domain.Attempt) (string, error) {
	var out struct {
		Summary     string   `json:"summary"`
		Personal    []string `json:"personal"`
		Basis       []string `json:"basis"`
		Unconfirmed []string `json:"unconfirmed"`
	}
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return "", err
	}
	r := &v.run
	rep := domain.Report{Status: domain.Done, Basis: out.Basis, Unconfirmed: out.Unconfirmed, Revision: r.Base}
	text := out.Summary
	fail := func(why string) (string, error) {
		rep.Status, r.Reason, r.Unconfirmed = domain.Failed, why, rep.Unconfirmed
		return why, work.Tell(t, v.message, why, rep)
	}
	if r.Kind == domain.KindDocument {
		out.Summary, _ = domain.Hide(out.Summary, out.Personal)
		for _, list := range [][]string{rep.Basis, rep.Unconfirmed} {
			for i := range list {
				list[i], _ = domain.Hide(list[i], out.Personal)
			}
		}
		d, n := v.message.Order.RedactDraft(out.Personal)
		left, unfound := v.message.Order.Unhidable(out.Personal), v.message.Order.Unfound(out.Personal)
		if x := v.req.Delegation; x != nil && x.Excludes() && x.Exclusions != v.message.Order.Checked {
			return fail("依頼の後に、仕事「" + v.req.Title + "」の除外事項が変わりました。業務知識には何も書いていません。いまの除外事項を確かめて、もう一度依頼してください。")
		}
		if d.Hollow() || len(left)+len(unfound) > 0 {
			text = "個人情報を除くと、残す合意か理由がありません。業務知識には何も書いていません。書き直して、もう一度依頼してください。"
			if len(unfound) > 0 {
				text = "SV が個人情報として挙げた「" + strings.Join(unfound, "」「") + "」が、依頼の文章に同じ形で見つからず、除けたか確かめられません。業務知識には何も書いていません。個人を特定できる文字を消して書き直し、もう一度依頼してください。"
			}
			if len(left) > 0 {
				text = "個人情報らしい「" + strings.Join(left, "」「") + "」を、ほかの語を壊さずに除けません。業務知識には何も書いていません。その文字を使わずに書き直して、もう一度依頼してください。"
			}
			return fail(text)
		}
		file, err := e.writeKnowledge(d, *r)
		if errors.Is(err, errOutside) {
			return fail("業務知識の置き場が、リンクによってワークスペースの外を指しているか、たどれません。外には書けないため、何も書いていません。knowledge と knowledge/decisions をワークスペースの中に置いてから、もう一度依頼してください。")
		} else if err != nil {
			return "", err
		}
		rep.File = file
		text = "確かめた合意と理由を、業務知識 " + file + " に残しました。次に始める仕事から参照します。"
		if n > 0 {
			text += fmt.Sprintf("個人情報らしい文字を %d か所除きました。", n)
		}
		text += "\n\n" + out.Summary
		if isRepo(e.path("knowledge")) {
			rep.Unconfirmed = append(rep.Unconfirmed, "業務知識の置き場は Git リポジトリです。コミットするまで、次の仕事の参照には入りません。")
		}
		if n > 0 { // 除いた文字を、依頼の発言と控えにも残さない
			m := v.message
			o := *m.Order
			m.Text, _ = domain.Hide(m.Text, out.Personal)
			o.Draft, m.Order = d, &o
			if err := store.Update(t, &m); err != nil {
				return "", err
			}
		}
	}
	r.Unconfirmed = rep.Unconfirmed
	return text, work.Tell(t, v.message, text, rep)
}

// errOutside は、業務知識の置き場がワークスペースの外につながっていること。
var errOutside = errors.New("業務知識の置き場がワークスペースの外につながっています")

// decisionsDir は、記録を置く場所を開く。リンクをたどった先がワークスペースの外なら開かない。
// 開いた後は os.Root が、置き場の外への読み書きを拒む。
func (e *Engine) decisionsDir() (*os.Root, error) {
	base, err := filepath.EvalSymlinks(e.Dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	at := ""
	for _, name := range []string{"knowledge", "decisions"} {
		at = filepath.Join(at, name)
		if _, err := root.Lstat(at); errors.Is(err, os.ErrNotExist) {
			if err := root.Mkdir(at, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		real, err := filepath.EvalSymlinks(filepath.Join(base, at))
		if errors.Is(err, os.ErrNotExist) { // 行き先の無いリンク
			return nil, errOutside
		} else if err != nil {
			return nil, err
		}
		if at, err = filepath.Rel(base, real); err != nil || !filepath.IsLocal(at) {
			return nil, errOutside
		}
	}
	return root.OpenRoot(at)
}

// writeKnowledge は、記録を 1 件 1 ファイルで残す。名前と内容は実行から決まるので、取り込みをやり直しても増えない。
// 引き継いだ業務知識などに、同じ名前で内容の違う文書があれば、それを残して別の名前にする。
func (e *Engine) writeKnowledge(d domain.Draft, r domain.Run) (string, error) {
	day := time.UnixMilli(r.StartedAt).Format("2006-01-02")
	dir, err := e.decisionsDir()
	if err != nil {
		return "", err
	}
	defer func() { _ = dir.Close() }()
	text := d.KnowledgeText(day, "Flywheel の実行 "+r.ID)
	draft := fmt.Sprintf(".new-%s-%d", r.ID, time.Now().UnixNano())
	defer func() { _ = dir.Remove(draft) }()
	if err := writeNew(dir, draft, text); err != nil {
		return "", err
	}
	for i := 1; i <= 1000; i++ {
		name := day + "-" + r.ID + ".md"
		if i > 1 {
			name = fmt.Sprintf("%s-%s-%d.md", day, r.ID, i)
		}
		shown := filepath.Join("decisions", name)
		if b, err := dir.ReadFile(name); err == nil && string(b) == text {
			return shown, nil
		}
		err := dir.Link(draft, name) // Rename と違い、すでにある文書を置き換えない
		if err != nil && !errors.Is(err, os.ErrExist) {
			err = writeNew(dir, name, text) // ハードリンクを使えない置き場では、無いときだけ作る
			if err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
		}
		if err == nil {
			return shown, nil
		}
	}
	return "", fmt.Errorf("業務知識 %s-%s に使える名前がありません", day, r.ID)
}

// writeNew は、無いときだけファイルを作る。書き切れなければ残さない。
func writeNew(dir *os.Root, name, text string) error {
	f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = dir.Remove(name)
	}
	return err
}

// reportOrder は、会話から出した依頼の課題や要求が終わったイベントを受けて、結果を元の会話に返す。
func reportOrder(t *store.Tx, ev domain.Event) error {
	switch ev.Kind {
	case "issue.done", "issue.withdrawn", "request.achieved", "request.declined", "decision.answered", "decision.cancelled":
	default:
		return nil
	}
	all, err := store.List[domain.Message](t)
	if err != nil {
		return err
	}
	for _, m := range all {
		if m.Order == nil || m.Order.RunID != "" || m.Order.RequestID != ev.RequestID ||
			slices.ContainsFunc(all, func(x domain.Message) bool { return x.Report != nil && x.Report.Order == m.ID }) {
			continue
		}
		text, rep, err := orderOutcome(t, *m.Order, ev)
		if err != nil {
			return err
		}
		if rep != nil {
			if err := work.Tell(t, m, text, *rep); err != nil {
				return err
			}
		}
	}
	return nil
}

// orderOutcome は、終わった依頼の結果。まだ終わっていなければ nil。
func orderOutcome(t *store.Tx, o domain.Order, ev domain.Event) (string, *domain.Report, error) {
	id := o.IssueID
	if id == "" && o.DecisionID != "" { // 採るかを尋ねていた依頼
		d, err := store.Get[domain.Decision](t, o.DecisionID)
		if err != nil {
			return "", nil, err
		}
		if d.Status == domain.Void || d.Status == domain.Answered && d.Adopted == "" {
			return orderName(o) + "は、始めずに終わりました（" + cmp.Or(d.VoidReason, "見送り") + "）。", &domain.Report{Status: domain.Declined}, nil
		}
		if id = d.Adopted; id == "" {
			return "", nil, nil
		}
	}
	if id == "" { // 課題に分けて進める依頼は、要求が終わったときに返す
		if ev.Kind != "request.achieved" && ev.Kind != "request.declined" {
			return "", nil, nil
		}
		r, err := store.Get[domain.Request](t, o.RequestID)
		if err != nil {
			return "", nil, err
		}
		rep := &domain.Report{Status: domain.Done}
		for _, c := range r.Conditions {
			if c.Status == "met" {
				rep.Basis = append(rep.Basis, c.Text+": "+c.Basis)
			} else {
				rep.Unconfirmed = append(rep.Unconfirmed, c.Text+": "+c.Basis)
			}
		}
		if r.Status == domain.Declined {
			rep.Status = domain.Declined
			return orderName(o) + "は見送りになりました。", rep, nil
		}
		return orderName(o) + "を達成しました。", rep, nil
	}
	i, err := store.Get[domain.Issue](t, id)
	if err != nil || i.Status != domain.Done && i.Status != domain.Withdrawn {
		return "", nil, err
	}
	if i.Status == domain.Withdrawn {
		return orderName(o) + "は取り下げになりました。成果はありません。", &domain.Report{Status: domain.Withdrawn}, nil
	}
	run, err := store.Get[domain.Run](t, i.RunID)
	if err != nil {
		return "", nil, err
	}
	evidence, err := store.Under[domain.Evidence](t, run.ID)
	if err != nil {
		return "", nil, err
	}
	rep := &domain.Report{Status: domain.Done, Revision: run.Revision, Unconfirmed: slices.Clone(run.Unconfirmed)}
	for _, k := range []string{domain.EvidenceBefore, domain.EvidenceAfter, domain.EvidenceEvaluate, domain.EvidenceReview, domain.EvidenceJudge} {
		if x := domain.Find(evidence, *run, k); x != nil {
			rep.Basis = append(rep.Basis, fmt.Sprintf("%s（版 %s）: %s", evidenceName(k), short(x.Revision), firstLine(x.Summary)))
		}
	}
	if x := i.Accepted; x != nil {
		rep.Unconfirmed = append(rep.Unconfirmed, fmt.Sprintf("直っていない指摘 %d 件を、残存リスクとして受け入れています。", len(x.Risks)))
	}
	if n := len(i.Breaches); n > 0 {
		rep.Unconfirmed = append(rep.Unconfirmed, fmt.Sprintf("受入条件の違反の報告 %d 件を、直さずに残しています。", n))
	}
	if i.Version > 0 {
		return orderName(o) + fmt.Sprintf("が Latest の版 %d に入り、独立した担当の受入評価に合格して完了しました。出荷の検証と反映の状況は、最新版の画面で確かめられます。\n\n", i.Version) + run.Summary, rep, nil
	}
	return orderName(o) + "が、受入テストと独立レビューを終えて完了しました。元のリポジトリには反映していません。\n\n" + run.Summary, rep, nil
}

func evidenceName(k string) string {
	if k == domain.EvidenceJudge {
		return roleName(domain.RoleJudge)
	}
	return roleName(k)
}

// ---- 対話からの照会 ----

const maxListed = 100

// overview は、いまの仕事の状態の一覧。相談の AI が、照会に記録のとおりに答えるために渡す。相談そのものでは変わらない。
func overview(t *store.Tx) (string, error) {
	s, err := t.Settings()
	if err != nil {
		return "", err
	}
	rs, err := store.List[domain.Request](t)
	if err != nil {
		return "", err
	}
	is, err := store.List[domain.Issue](t)
	if err != nil {
		return "", err
	}
	ds, err := store.List[domain.Decision](t)
	if err != nil {
		return "", err
	}
	runs, err := store.List[domain.Run](t)
	if err != nil {
		return "", err
	}
	open, err := work.AutoOpen(t)
	if err != nil {
		return "", err
	}
	tally := func(names []string, of map[string]int) string {
		var out []string
		for _, n := range names {
			if of[n] > 0 {
				out = append(out, fmt.Sprintf("%s %d", statusName(n), of[n]))
			}
		}
		return orNone(strings.Join(out, "、"))
	}
	var b strings.Builder
	paused := map[bool]string{true: "停止中", false: "動作中"}
	fmt.Fprintf(&b, "- 自律実行: %s。任せ方: %s\n", paused[s.Paused], map[string]string{"auto": "任せる", "careful": "着手のたびに確かめる"}[s.Mode])
	held := 0
	reqs, all, by := map[string]int{}, map[string]int{}, map[string]map[string]int{}
	for _, r := range rs {
		held += len(r.Held)
		reqs[r.Status]++
		by[r.ID] = map[string]int{}
	}
	for _, i := range is {
		all[i.Status]++
		by[i.RequestID][i.Status]++
	}
	auto := s.Auto()
	fmt.Fprintf(&b, "- 自動提案: %s。未回答 %d 件（上限 %d 件）、保留 %d 件\n", map[bool]string{true: "休止中", false: "有効"}[auto.Paused], open, auto.Limit, held)
	issues := []string{domain.Todo, domain.Running, domain.Done, domain.Withdrawn}
	fmt.Fprintf(&b, "- 課題は %d 件: %s\n", len(is), tally(issues, all))
	fmt.Fprintf(&b, "- 要求は %d 件: %s\n", len(rs), tally([]string{domain.Considering, domain.Adopted, domain.Achieved, domain.Declined}, reqs))
	for _, r := range rs[max(0, len(rs)-maxListed):] {
		stop := ""
		if r.Paused {
			stop = "、停止中"
		}
		fmt.Fprintf(&b, "  - %s「%s」: %s%s（課題: %s）\n", r.ID, clip(firstLine(r.Title), 200), statusName(r.Status), stop, tally(issues, by[r.ID]))
	}
	if n := len(rs) - maxListed; n > 0 {
		fmt.Fprintf(&b, "  - ほかに古い要求が %d 件（一覧には出していない）\n", n)
	}
	var asks []string
	kept := 0
	for _, d := range ds {
		switch d.Status {
		case domain.Open:
			asks = append(asks, fmt.Sprintf("  - %s: %s\n", d.ID, clip(firstLine(d.Question), 300)))
		case domain.Kept:
			kept++
		}
	}
	fmt.Fprintf(&b, "- 判断待ちは %d 件、後で直す候補は %d 件\n%s", len(asks), kept, strings.Join(asks[:min(len(asks), maxListed)], ""))
	var asked []string
	for _, r := range runs {
		if r.Kind != domain.KindResearch && r.Kind != domain.KindDocument {
			continue
		}
		m, err := store.Get[domain.Message](t, r.MessageID)
		if err != nil {
			return "", err
		}
		asked = append(asked, fmt.Sprintf("  - %s %s: %s\n", r.ID, orderName(*m.Order), runState(r)))
	}
	if n := len(asked); n > 0 {
		fmt.Fprintf(&b, "- 会話から頼まれた調査と記録は %d 件\n%s", n, strings.Join(asked[max(0, n-20):], ""))
	}
	return b.String(), nil
}

func runState(r domain.Run) string {
	return cmp.Or(map[string]string{domain.Running: "実行中", domain.Waiting: "待機中", domain.Paused: "停止中", domain.Failed: "失敗", domain.Cancelled: "止めた"}[r.Status], statusName(r.Status))
}

// orders は、この会話から利用者が出した依頼と、返した結果。ハーネスの会話には依頼を渡さないので、記録として伝える。
func orders(t *store.Tx, q domain.Message) (string, error) {
	all, err := store.Under[domain.Message](t, q.Kind+":"+q.TargetID)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, m := range all {
		if m.Thread() != q.Thread() {
			continue
		}
		var b strings.Builder
		if o := m.Order; o != nil {
			fmt.Fprintf(&b, "- 依頼 %s: %s。登録先: %s\n", m.ID, orderName(*o), strings.Join(slices.DeleteFunc([]string{o.RequestID, o.IssueID, o.DecisionID, o.RunID}, func(s string) bool { return s == "" }), "、"))
		}
		if r := m.Report; r != nil {
			fmt.Fprintf(&b, "  - 依頼 %s の結果: %s\n", r.Order, clip(m.Text, 3000))
			for _, x := range r.Basis {
				fmt.Fprintf(&b, "    - 根拠: %s\n", clip(x, 500))
			}
			for _, x := range r.Unconfirmed {
				fmt.Fprintf(&b, "    - 未確認: %s\n", clip(x, 500))
			}
		}
		if b.Len() > 0 {
			parts = append(parts, b.String())
		}
	}
	return newest(parts, 30_000), nil
}

// newest は、古い順に並んだ記録を limit バイトまで、新しいものから選んで古い順のまま返す。省いた分があれば、そのことを示す。
func newest(parts []string, limit int) string {
	from, size := len(parts), 0
	for from > 0 && (from == len(parts) || size+len(parts[from-1]) <= limit) {
		from--
		parts[from] = clipLine(parts[from], limit)
		size += len(parts[from])
	}
	out := strings.Join(parts[from:], "")
	if from > 0 {
		out = fmt.Sprintf("（古い依頼と結果の記録 %d 件は、長いのでここには載せていません。利用者の会話の画面には残っています。次は新しい %d 件です）\n", from, len(parts)-from) + out
	}
	return out
}

func clipLine(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return clip(s, n) + "\n"
}
