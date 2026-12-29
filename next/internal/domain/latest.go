package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// 継続的な統合の規則。提出版を Latest に統合してから受入を評価し、適格な版だけを出荷の検証へ進める。
// ここでは、統合の順番、受入による完了、出荷してよい版、ローカルの枝への反映の可否を、記録された事実だけから決める。

// FlowLatest は、提出版を Latest に統合してから受入を評価する進め方。空なら、提出版を単独で検証していた頃の進め方。
// 実行の開始時に固定し、途中で設定が変わっても、始めたときの規則で終わる。
const FlowLatest = "latest"

// 版の種類。
const (
	VersionStart    = "start"    // 始めたときの元の枝
	VersionIssue    = "issue"    // 課題の提出版を統合した
	VersionUpstream = "upstream" // 元の枝に外から加わった変更を取り込んだ
	VersionLegacy   = "legacy"   // 以前の進め方で完了した課題を引き継いだ
)

// Version は Latest の 1 つの版。番号は 1 つずつ増え、親は必ず 1 つ前の版になる。
type Version struct {
	ID       string `json:"id"`
	N        int    `json:"n"`
	Revision string `json:"revision"`
	Parent   string `json:"parent"` // 1 つ前の版のコミット
	Kind     string `json:"kind"`
	IssueID  string `json:"issueId,omitempty"`
	RunID    string `json:"runId,omitempty"`
	Source   string `json:"source"`             // 統合した提出版か、元の枝のコミット
	Title    string `json:"title"`              // 何が加わったか
	Check    string `json:"check"`              // 軽量検査のコマンド。始めの版では空
	Evidence string `json:"evidence,omitempty"` // 軽量検査の証拠
	TookMs   int64  `json:"tookMs"`             // 提出か検出から統合まで
	Files    int    `json:"files"`
	Lines    int    `json:"lines"`
	At       int64  `json:"at"`
}

// Trial は仮統合。Parent の版に Source を合わせたもので、軽量検査に合格するまで Latest は変わらない。
type Trial struct {
	N        int    `json:"n"` // 親の版の番号
	Parent   string `json:"parent"`
	Source   string `json:"source"`
	Revision string `json:"revision"`
}

// Integrated は、提出版が Latest のどの版になったか。
type Integrated struct {
	Version  int    `json:"version"`
	Revision string `json:"revision"`
	Source   string `json:"source"`
	Round    int    `json:"round"` // 統合した提出の番号（Run.Submitted）
	At       int64  `json:"at"`
}

// Clash は、作業中の変更と Latest の競合の見込み。確定した競合ではない。
type Clash struct {
	Version int      `json:"version"` // 比べた Latest の版
	Files   []string `json:"files"`   // 空なら、見込みは無い
	Titles  []string `json:"titles,omitempty"`
	At      int64    `json:"at"`
}

// Tip は、元の枝について Latest が最後に把握した先頭。From 以降の版は、その内容をすべて含む。
// Same は、内容が元の枝と同じか、枝に入った最も新しい版。その版までは、枝へ新しく届けるものが無い。
type Tip struct {
	Revision string `json:"revision"`
	From     int    `json:"from"`
	Same     int    `json:"same"`
	At       int64  `json:"at"`
}

// Incoming は、元の枝に外から加わり、まだ Latest に入っていない変更。
type Incoming struct {
	Revision string   `json:"revision"`
	State    string   `json:"state"` // checking|conflict|failed|unsure
	Reason   string   `json:"reason"`
	Files    []string `json:"files,omitempty"`
	IssueID  string   `json:"issueId,omitempty"` // 競合の解消を任せた課題
	Clear    bool     `json:"clear,omitempty"`   // 履歴の対応が不明でも合わせてよいと、利用者が決めた
	At       int64    `json:"at"`
}

const (
	IncomingChecking = "checking"
	IncomingConflict = "conflict"
	IncomingFailed   = "failed"
	IncomingUnsure   = "unsure"
)

// ---- 履歴を変えて公開された成果 ----

// 完了した成果が、元の枝に反映済みかの区別。
const (
	StandHistory  = "history"  // 履歴に含まれる
	StandContent  = "content"  // 履歴は違うが、内容の対応を確かめた
	StandAbsent   = "absent"   // 反映されていない
	StandUnsure   = "unsure"   // 決められない。確かめるまで使わない
	StandConflict = "conflict" // 反映されていないが、いまの版と合わせられない
)

// Stand は、その区別と根拠。元の提出版と過去の証拠は書き換えず、対応だけを別に残す。
type Stand struct {
	State  string `json:"state"`
	Head   string `json:"head"`             // 照合した元の枝の先頭
	Commit string `json:"commit,omitempty"` // 対応を確かめたコミット
	Basis  string `json:"basis"`
	By     string `json:"by"` // flywheel|user
	At     int64  `json:"at"`
}

// Reflected は、元の枝に入っていると確かめてあるか。
func (s *Stand) Reflected() bool {
	return s != nil && (s.State == StandHistory || s.State == StandContent)
}

// Current は、head についてもう一度調べなくてよいか。利用者が決めたことは、先頭が進んでも変えない。
func (s *Stand) Current(head string) bool {
	return s != nil && (s.By == "user" || s.Head == head)
}

// ---- 受入の基準と評価 ----

// 確かめ方。
const (
	HowSuite  = "suite"  // 担当が新しく作って固定した受入テスト
	HowTest   = "test"   // 既存のテスト
	HowScreen = "screen" // 画面や CLI を実際に操作した
	HowRead   = "read"   // コードか文書を読んだ
)

// Criterion は受入の基準の 1 つ。実装と独立した担当が、依頼から書き出して点検する。
type Criterion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Must bool   `json:"must"` // 満たさなければ完了にしない
	How  string `json:"how"`  // 予定している確かめ方

	// 出荷の検証だけ。
	Later []string `json:"later,omitempty"` // この基準に合格した後に入った課題。要求を置き換えたとすれば、この中にある
	Red   bool     `json:"red,omitempty"`   // 固定した受入テストが、出荷する版で不合格になった
}

// Concern は、基準を点検して見つけた問題。担当は基準を変えず、SV が決める。
type Concern struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // missing|conflict|excess|risk
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Suggest string `json:"suggest"`
}

// ConcernName は懸念の種類の名前。
func ConcernName(kind string) string {
	return cmp.Or(map[string]string{"missing": "不足", "conflict": "矛盾", "excess": "過剰", "risk": "重大なリスクの見落とし"}[kind], kind)
}

// 懸念への SV の扱い。
const (
	WeighNone = "none" // 対応しない
	WeighNote = "note" // 要求の範囲内の補足として、開発と評価の両方に伝える
	WeighAsk  = "ask"  // 要求の変更や権限に関わるので、利用者に尋ねる
)

// Weighing は、懸念 1 件への SV の扱い。
type Weighing struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Action string `json:"action"`
	Note   string `json:"note"`
	Reason string `json:"reason"`
}

// CheckCriteria は、点検の結果が評価に使える形か。
func CheckCriteria(cs []Criterion) error {
	if len(cs) == 0 || len(cs) > 40 {
		return fmt.Errorf("受入の基準が %d 件です（1〜40 件で書き出します）", len(cs))
	}
	if !slices.ContainsFunc(cs, func(c Criterion) bool { return c.Must }) {
		return fmt.Errorf("必須の基準がありません")
	}
	for i, c := range cs {
		if strings.TrimSpace(c.Text) == "" {
			return fmt.Errorf("%d 件目の基準に内容がありません", i+1)
		}
	}
	return nil
}

// CheckWeighings は、懸念のすべてに 1 つずつ理由のある扱いがあるか。
func CheckWeighings(cs []Concern, ws []Weighing) error {
	seen := map[string]bool{}
	for _, w := range ws {
		switch {
		case !slices.ContainsFunc(cs, func(c Concern) bool { return c.ID == w.ID }):
			return fmt.Errorf("懸念 %q はありません", w.ID)
		case seen[w.ID]:
			return fmt.Errorf("懸念 %s への扱いが重なっています", w.ID)
		case w.Action != WeighNone && w.Action != WeighNote && w.Action != WeighAsk:
			return fmt.Errorf("懸念 %s への扱い %q は使えません", w.ID, w.Action)
		case strings.TrimSpace(w.Reason) == "":
			return fmt.Errorf("懸念 %s への扱いに理由がありません", w.ID)
		case w.Action != WeighNone && strings.TrimSpace(w.Note) == "":
			return fmt.Errorf("懸念 %s に、伝える内容か尋ねる内容がありません", w.ID)
		}
		seen[w.ID] = true
	}
	for _, c := range cs {
		if !seen[c.ID] {
			return fmt.Errorf("懸念 %s への扱いがありません", c.ID)
		}
	}
	return nil
}

// Mark は、基準 1 件の評価。合格には、何をどう確かめたかの根拠が要る。
type Mark struct {
	ID          string `json:"id"` // Criterion.ID。出荷の検証では「課題/基準」
	Text        string `json:"text,omitempty"`
	Must        bool   `json:"must"`
	Verdict     string `json:"verdict"` // pass|fail|unknown
	How         string `json:"how"`
	Basis       string `json:"basis"`                // 確かめた手順と結果
	Unconfirmed string `json:"unconfirmed"`          // 確かめていない範囲
	ReplacedBy  string `json:"replacedBy,omitempty"` // 後の課題の要求が、この基準を意図して置き換えた（出荷の検証だけ）
}

// CheckReplaced は、置き換えられたとする判定が、実際に後から入った課題を示しているか。
// 固定した受入テストが不合格の基準は、置き換えた課題を示さないかぎり合格にできない。
func CheckReplaced(cs []Criterion, ms []Mark) error {
	for _, m := range ms {
		i := slices.IndexFunc(cs, func(c Criterion) bool { return c.ID == m.ID })
		switch {
		case i < 0:
			return fmt.Errorf("基準 %q はありません", m.ID)
		case m.ReplacedBy != "" && !slices.Contains(cs[i].Later, m.ReplacedBy):
			return fmt.Errorf("基準 %s の後に入った課題に %q はありません", m.ID, m.ReplacedBy)
		case cs[i].Red && m.Verdict == Pass && m.ReplacedBy == "":
			return fmt.Errorf("基準 %s は、固定した受入テストがこの版で不合格です。置き換えた課題を示さないかぎり、合格にできません", m.ID)
		}
	}
	return nil
}

// CheckMarks は、評価が基準のすべてに 1 つずつ対応し、合格に根拠があるか。
func CheckMarks(cs []Criterion, ms []Mark) error {
	seen := map[string]bool{}
	for _, m := range ms {
		switch {
		case !slices.ContainsFunc(cs, func(c Criterion) bool { return c.ID == m.ID }):
			return fmt.Errorf("基準 %q はありません。基準を加えたり変えたりはできません", m.ID)
		case seen[m.ID]:
			return fmt.Errorf("基準 %s の評価が重なっています", m.ID)
		case m.Verdict != Pass && m.Verdict != Fail && m.Verdict != Unknown:
			return fmt.Errorf("基準 %s の判定 %q は使えません", m.ID, m.Verdict)
		case strings.TrimSpace(m.Basis) == "":
			return fmt.Errorf("基準 %s の判定に根拠がありません", m.ID)
		case m.Verdict != Unknown && !slices.Contains([]string{HowSuite, HowTest, HowScreen, HowRead}, m.How):
			return fmt.Errorf("基準 %s の確かめ方 %q は使えません", m.ID, m.How)
		}
		seen[m.ID] = true
	}
	for _, c := range cs {
		if !seen[c.ID] {
			return fmt.Errorf("基準 %s の評価がありません", c.ID)
		}
	}
	return nil
}

// MarkVerdict は、基準ごとの評価から全体の判定を決める。必須の基準に不合格があれば不合格、確かめられないものがあれば判定不能。
// 任意の基準は、合否を左右しない。
func MarkVerdict(ms []Mark) string {
	verdict := Pass
	for _, m := range ms {
		switch {
		case !m.Must:
		case m.Verdict == Fail:
			return Fail
		case m.Verdict != Pass:
			verdict = Unknown
		}
	}
	return verdict
}

// PlanKey は、評価がどの点検とテストに基づくかを示す値。確かめ方を作り直したら、前の評価は使わない。
func PlanKey(r Run) string {
	hash := ""
	if r.Suite != nil {
		hash = r.Suite.Hash
	}
	return fmt.Sprintf("plan:%d:%s", r.Planned, hash)
}

// Latest は、この実行が、Latest に統合してから受入を評価する進め方か。
func (r Run) Latest() bool { return r.Flow == FlowLatest }

// Landed は、いまの提出版が Latest に統合済みか。
func (r Run) Landed() bool {
	return r.Integrated != nil && r.Submitted > 0 && r.Integrated.Round == r.Submitted && r.Integrated.Revision == r.Revision
}

// Verifier は、提出版の合否と指摘を持つ証拠の種類。
func (r Run) Verifier() string {
	if r.Latest() && r.Kind == KindDevelop {
		return EvidenceEvaluate
	}
	return EvidenceReview
}

// missingLatest は、Latest に統合する進め方で、利用者がどう判断しても省けない条件のうち、足りないもの。
// 独立レビューは条件に入れない。
func missingLatest(f CompletionFacts) []string {
	r := f.Run
	var out []string
	add := func(s string) { out = append(out, s) }
	if !r.Landed() {
		return append(out, "提出版の Latest への統合")
	}
	if CheckCriteria(r.Criteria) != nil {
		add("独立した担当による受入基準の点検")
	}
	if len(r.Concerns) > 0 && CheckWeighings(r.Concerns, r.Weighed) != nil {
		add("受入基準の懸念への判断")
	}
	if r.Suite != nil {
		if e := Find(f.Evidence, r, EvidenceAfter); e == nil || e.Verdict != Pass {
			add("統合した版での受入テストの合格")
		}
	}
	out = append(out, missingProbes(f)...)
	e := Find(f.Evidence, r, EvidenceEvaluate)
	if e == nil {
		return append(out, "統合した版の受入評価")
	}
	if CheckMarks(r.Criteria, e.Marks) != nil || MarkVerdict(e.Marks) != Pass || (e.Verdict != Pass && e.Verdict != Found) {
		add("必須の受入基準すべての、統合した版での合格")
	}
	if e.SessionID == "" || e.SessionID == f.Developer.SessionID {
		add("開発担当とは別のセッションによる受入評価")
	}
	return out
}

// ---- 統合の順番 ----

// NextInQueue は、次に Latest へ統合する実行。提出した順に 1 つずつ進める。
// 止めた仕事、判断を待つ仕事、直している仕事は、後ろを待たせない。
func NextInQueue(runs []Run, held func(Run) bool) string {
	var next *Run
	for i := range runs {
		r := &runs[i]
		if !r.Active() || r.Queued == 0 || r.Submitted <= r.Round || r.Landed() || held(*r) {
			continue
		}
		if next == nil || r.Queued < next.Queued || r.Queued == next.Queued && r.ID < next.ID {
			next = r
		}
	}
	if next == nil {
		return ""
	}
	return next.ID
}

// ---- 独立レビューで見つかった問題 ----

// 問題の状態。
const (
	FlawOpen      = "open"
	FlawDismissed = "dismissed" // 利用者が、出荷を止めないと決めた
)

// 問題の扱い。
const (
	SortNone    = "none"    // 対応しない
	SortImprove = "improve" // 改善の候補に残す
	SortFix     = "fix"     // 直す課題にする
)

// Flaw は、統合した版で見つかった問題と、SV が決めた扱い。元の課題と、直す課題を結ぶ。
type Flaw struct {
	ID       string          `json:"id"`
	RunID    string          `json:"runId"` // 見つけたレビューか出荷の検証
	Finding  Finding         `json:"finding"`
	Action   string          `json:"action"`
	Grave    bool            `json:"grave"`             // 確認済みの重大な問題。直るまで、含む版を出荷しない
	Since    int             `json:"since"`             // 影響する最初の版
	Seen     int             `json:"seen"`              // 見つけた版
	IssueID  string          `json:"issueId,omitempty"` // 問題を持ち込んだ課題
	FixID    string          `json:"fixId,omitempty"`   // 直す課題
	AskID    string          `json:"askId,omitempty"`   // 直すかを尋ねている提案か、改善の候補
	Size     string          `json:"size"`
	Reason   string          `json:"reason"` // SV の理由
	Status   string          `json:"status"`
	Note     string          `json:"note,omitempty"`
	Actual   bool            `json:"actual"`          // 害が起きると、レビューか出荷の検証で確かめた
	Check    *CandidateCheck `json:"check,omitempty"` // 出荷の検証で見つかったとき、その検査。検査を変えたら検証し直す
	At       int64           `json:"at"`
	ClosedAt int64           `json:"closedAt,omitempty"`
}

// Sorting は、指摘 1 件への SV の扱い。
type Sorting struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	Grave      bool   `json:"grave"`
	IssueID    string `json:"issue"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Acceptance string `json:"acceptance"`
	Size       string `json:"size"`
	Reason     string `json:"reason"`
}

// CheckSortings は、指摘のすべてに 1 つずつ理由のある扱いがあるか。
func CheckSortings(fs []Finding, ss []Sorting, known func(issue string) bool) error {
	seen := map[string]bool{}
	for _, s := range ss {
		switch {
		case !slices.ContainsFunc(fs, func(f Finding) bool { return f.ID == s.ID }):
			return fmt.Errorf("指摘 %q はありません", s.ID)
		case seen[s.ID]:
			return fmt.Errorf("指摘 %s への扱いが重なっています", s.ID)
		case s.Action != SortNone && s.Action != SortImprove && s.Action != SortFix:
			return fmt.Errorf("指摘 %s への扱い %q は使えません", s.ID, s.Action)
		case strings.TrimSpace(s.Reason) == "":
			return fmt.Errorf("指摘 %s への扱いに理由がありません", s.ID)
		case s.Grave && s.Action != SortFix:
			return fmt.Errorf("指摘 %s は重大とされていますが、直す課題になっていません", s.ID)
		case s.Action != SortNone && (strings.TrimSpace(s.Title) == "" || strings.TrimSpace(s.Acceptance) == ""):
			return fmt.Errorf("指摘 %s の課題に、題名か受入条件がありません", s.ID)
		case s.IssueID != "" && !known(s.IssueID):
			return fmt.Errorf("指摘 %s の元の課題 %q はありません", s.ID, s.IssueID)
		}
		seen[s.ID] = true
	}
	for _, f := range fs {
		if !seen[f.ID] {
			return fmt.Errorf("指摘 %s への扱いがありません", f.ID)
		}
	}
	return nil
}

// Grave は、出荷を止める重大な問題か。SV が重大としたものに加え、起きると確かめた権限・情報・データの害は、SV の見解だけで軽くしない。
func Grave(f Finding, s Sorting) bool {
	return s.Grave || len(without(f.Touches, append(slices.Clone(f.Supposed), TouchAcceptance))) > 0
}

// ---- 出荷する版 ----

// ReleaseFacts は、出荷してよい版を決める事実。
type ReleaseFacts struct {
	Versions []Version // 番号の順
	Issues   []Issue
	Flaws    []Flaw
}

// Hold は、ある版を出荷できない理由。
type Hold struct {
	Version int    `json:"version"` // この版から後が当てはまる
	IssueID string `json:"issueId,omitempty"`
	FlawID  string `json:"flawId,omitempty"`
	Kind    string `json:"kind"` // accept|flaw|withdrawn
	Text    string `json:"text"`
}

func (f ReleaseFacts) issue(id string) *Issue {
	if i := slices.IndexFunc(f.Issues, func(i Issue) bool { return i.ID == id }); i >= 0 {
		return &f.Issues[i]
	}
	return nil
}

// restored は、版 n までに、課題 id の版 after より後で、元の振る舞いへ戻して受入に合格しているか。
func (f ReleaseFacts) restored(id string, after, n int) bool {
	return slices.ContainsFunc(f.Issues, func(i Issue) bool {
		return i.Restores == id && i.Status == Done && i.Version > after && i.Version <= n
	})
}

// Holds は、版 n を出荷できない理由の全部。空なら、受入合格済みの変更だけを含み、重大な未解決の問題も無い。
//
// 課題は、版 n までの最後の統合の後の版で、受入に合格していなければならない。直して後の版で合格しても、直す前の版は適格にならない。
// 直す必要が無いと分かり、変更を加えずに合格したときは、評価したその版から適格になる。
func (f ReleaseFacts) Holds(n int) []Hold {
	last := map[string]int{}
	var order []string
	for _, v := range f.Versions {
		if v.N > n || v.IssueID == "" {
			continue
		}
		if last[v.IssueID] == 0 {
			order = append(order, v.IssueID)
		}
		last[v.IssueID] = max(last[v.IssueID], v.N)
	}
	var out []Hold
	for _, id := range order {
		i, at := f.issue(id), last[id]
		if i != nil && i.Status == Done && at <= i.Version && i.Version <= n || f.restored(id, at, n) {
			continue
		}
		h := Hold{Version: at, IssueID: id, Kind: "accept"}
		switch {
		case i == nil:
			h.Text = "課題 " + id + " の記録がありません"
		case i.Status == Withdrawn:
			h.Kind, h.Text = "withdrawn", "「"+i.Title+"」は取り下げられましたが、変更が残っています。元の振る舞いへ戻すまで出荷しません"
		case i.Status == Done && i.Version > n:
			h.Text = fmt.Sprintf("「%s」が受入に合格したのは、後の版 %d です", i.Title, i.Version)
		default:
			h.Text = "「" + i.Title + "」の受入の合格を待っています"
		}
		out = append(out, h)
	}
	for _, x := range f.Flaws {
		if !x.Grave || x.Status == FlawDismissed || n < x.Since {
			continue
		}
		if fix := f.issue(x.FixID); fix != nil && fix.Status == Done && fix.Version > 0 && fix.Version <= n {
			continue
		}
		if x.IssueID != "" && f.restored(x.IssueID, x.Since-1, n) {
			continue
		}
		out = append(out, Hold{Version: x.Since, IssueID: x.IssueID, FlawID: x.ID, Kind: "flaw", Text: "重大な問題「" + x.Finding.Title + "」が直っていません"})
	}
	return out
}

// PickRelease は、after より後で、出荷してよい最新の版の番号。無ければ 0。holds は、先頭の版を選べなかった理由。
func (f ReleaseFacts) PickRelease(after int) (n int, holds []Hold) {
	if len(f.Versions) == 0 {
		return 0, nil
	}
	for i := len(f.Versions) - 1; i >= 0 && f.Versions[i].N > after; i-- {
		h := f.Holds(f.Versions[i].N)
		if len(h) == 0 {
			return f.Versions[i].N, holds
		}
		if holds == nil {
			holds = h
		}
	}
	return 0, holds
}

// Under は、いまの検査の設定と参照資料で検証へ進めるかを決める事実。前の設定か資料で見つかった不合格は、検証し直して確かめるので止めない。
// again は、利用者が同じ検証をもう一度頼んだとき。
func (f ReleaseFacts) Under(check CandidateCheck, again bool) ReleaseFacts {
	f.Flaws = slices.DeleteFunc(slices.Clone(f.Flaws), func(x Flaw) bool { return x.Check != nil && (again || *x.Check != check) })
	return f
}

// CheckedTo は、いまの検査の設定と参照資料で合格したか、元の枝に入った、最も新しい版。出荷の検証は、この後の版にだけ掛ける。
// 元の枝の内容をまだ含まない版は、反映できないので対象にしない。
// 検査の設定か参照資料が変わったら、前に合格した版も検証し直す。
// 合格した後に出荷を止める問題が見つかった版は数えず、手前の適格な版を検証できるようにする。
func (f ReleaseFacts) CheckedTo(cs []Candidate, tip Tip, now CandidateCheck) int {
	n := max(tip.Same, tip.From-1)
	for _, c := range cs {
		if c.Version > 0 && c.Status == "passed" && c.Inputs() == now && len(f.Holds(c.Version)) == 0 {
			n = max(n, c.Version)
		}
	}
	return n
}

// Blocks は、課題 id の未解決のために、受入に合格した後続の成果が出荷を待っているか。先に戻す意味があるかの判断に使う。
func (f ReleaseFacts) Blocks(id string) bool {
	at := 0
	for _, v := range f.Versions {
		if v.IssueID == id {
			at = v.N
		}
	}
	if at == 0 || f.restored(id, at, f.Versions[len(f.Versions)-1].N) {
		return false
	}
	return slices.ContainsFunc(f.Issues, func(i Issue) bool { return i.ID != id && i.Status == Done && i.Version > at && !i.Merged })
}

// ---- ローカルの枝への反映 ----

// Reflect は、検証済みの版をローカルの枝へ自動で反映してよいという、利用者の許可。無ければ反映しない。
// 許可は、記したリポジトリと枝にだけ効く。
type Reflect struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	At     int64  `json:"at"`
}

// 反映の状態。
const (
	LandReady   = "ready"   // コミットを用意し、枝を進めるところ
	LandDone    = "done"    // 枝を進めた
	LandDropped = "dropped" // 進めずにやめた。版は出荷できるまま残る
)

// Landing は、版をローカルの枝へ反映した記録。Flywheel の版と、作ったコミットの対応を残す。
type Landing struct {
	ID          string `json:"id"`
	CandidateID string `json:"candidateId"`
	Version     int    `json:"version"`
	Revision    string `json:"revision"` // 反映した版のコミット
	Repo        string `json:"repo"`
	Branch      string `json:"branch"`
	Expect      string `json:"expect"` // 反映の前の枝の先頭
	Commit      string `json:"commit"` // 枝に加えるコミット
	Message     string `json:"message"`
	Status      string `json:"status"`
	Reason      string `json:"reason,omitempty"` // 待っているか、やめた理由
	At          int64  `json:"at"`
	EndedAt     int64  `json:"endedAt,omitempty"`
}

// LandFacts は、反映の直前に照合する事実。
type LandFacts struct {
	Settings  Settings
	Candidate Candidate
	Release   ReleaseFacts
	Tip       Tip    // Latest が把握している元の枝の先頭
	Head      string // いまの元の枝の先頭
	Refs      string // いまの参照資料の版（RefsKey）
	Source    string // 保存先に結び付いたリポジトリ
}

// RefsSeen は、最後に確かめた参照資料の版。読めなかったときは、その理由。
type RefsSeen struct {
	Key     string `json:"key"`
	Problem string `json:"problem,omitempty"`
}

// Outdated は、候補の合格を now の設定と参照資料では使えない理由。使えるなら空。
func Outdated(c Candidate, now CandidateCheck) string {
	was := c.Inputs()
	switch {
	case was == now:
		return ""
	case was.Refs != now.Refs:
		return "参照資料が検証したときから変わったため、いまの内容で検証し直します"
	}
	return "検査の設定が変わったため、いまの設定で検証し直します"
}

// MayLand は、候補を反映してよいかを決める。空なら反映してよい。
func MayLand(f LandFacts) string {
	r, c := f.Settings.Reflect, f.Candidate
	now := f.Settings.Inputs(f.Refs)
	switch {
	case r == nil:
		return "自動反映は許可されていません"
	case f.Settings.Integration != FlowLatest:
		return "Latest への統合が有効ではありません"
	case r.Repo != f.Source || r.Branch != f.Settings.Branch:
		return "許可した反映先が、いまの対象のリポジトリか枝と違います。設定で許可し直してください"
	case f.Settings.Paused:
		return "自律実行を停止中です"
	case c.Version == 0 || c.Status != "passed":
		return "検証に合格した版ではありません"
	case c.Check.Command == "":
		return "製品の回帰テスト（フル検査）を掛けていない版です"
	case Outdated(c, now) != "":
		return Outdated(c, now)
	}
	v := slices.IndexFunc(f.Release.Versions, func(v Version) bool { return v.N == c.Version })
	if v < 0 || f.Release.Versions[v].Revision != c.Revision {
		return "検証した版の記録が、Latest の版と一致しません"
	}
	if h := f.Release.Under(now, false).Holds(c.Version); len(h) > 0 {
		return h[0].Text
	}
	if f.Head != f.Tip.Revision {
		return "元の枝が進んだため、外から加わった変更を取り込んで検証し直します"
	}
	if f.Tip.From > c.Version {
		return "元の枝に、この版より新しい内容があります。それを含む版を検証してから反映します"
	}
	return ""
}

// ---- 独立レビューの範囲 ----

// ReviewSpan は、次の独立レビューが見る版の範囲。前に見た版の次から、いまの最新版まで。見るものが無ければ ok は false。
func ReviewSpan(versions []Version, reviewed int) (from, to Version, ok bool) {
	if len(versions) == 0 {
		return from, to, false
	}
	from, to = versions[0], versions[len(versions)-1]
	for _, v := range versions {
		if v.N <= reviewed {
			from = v
		}
	}
	return from, to, to.N > from.N
}

// SinceOf は、指摘の影響する最初の版。元の課題が分かれば、その課題が範囲の中で最初に入った版。分からなければ、範囲の最初の変更からとみなす。
func SinceOf(versions []Version, issue string, from, to int) int {
	for _, v := range versions {
		if v.N > from && v.N <= to && issue != "" && v.IssueID == issue {
			return v.N
		}
	}
	return min(from+1, to)
}

// ---- 軽量検査 ----

// LightKey は、軽量検査の証拠がどのコマンドのものかを示す値。
func LightKey(command string, network bool) string {
	return fmt.Sprintf("light:%t:%s", network, command)
}

// LightOf は、その仮統合に、いまの設定の軽量検査を掛けた最新の結果。
func LightOf(all []Evidence, r Run, revision, key string) *Evidence {
	for i := len(all) - 1; i >= 0; i-- {
		if e := all[i]; e.Kind == EvidenceLight && e.RunID == r.ID && e.Revision == revision && e.Suite == key {
			return &e
		}
	}
	return nil
}
