package domain

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// ---- 規模 ----

var points = map[string]int{"S": 1, "M": 3, "L": 8, "XL": 20}

// Sizes は規模の並び。
var Sizes = []string{"S", "M", "L", "XL"}

// Points は規模の目安。知らない値は 0。
func Points(size string) int { return points[size] }

// ---- 着手 ----

// StartFacts は、課題に着手できるかを決める事実。
type StartFacts struct {
	Settings Settings
	Request  Request
	Issue    Issue
	Deps     []Issue // Issue.DependsOn の先行課題

	Conflicts []Decision // Issue.Conflicts の判断
}

type StartVerdict struct {
	OK            bool
	NeedsApproval bool // 着手前の個別の判断が必要
	Wait          string
}

// CanStart は委譲・並行する要求との矛盾・個別の承認・先行課題・停止の順に照合する。先行課題を待つ間に承認を済ませられるよう、承認を先に見る。
// 矛盾への答えで課題の条件が変わるので、着手の承認は、答えが出てから尋ねる。
func CanStart(f StartFacts) StartVerdict {
	switch {
	case f.Issue.Status != Todo:
		return StartVerdict{}
	case f.Request.Delegation == nil || f.Request.Status != Adopted:
		return StartVerdict{Wait: "まだ任されていません"}
	}
	if Unsettled(f.Issue, f.Conflicts) {
		return StartVerdict{Wait: "並行する要求と条件が両立しないため、あなたの判断を待っています"}
	}
	if NeedsApproval(f.Settings, f.Request, f.Issue) {
		return StartVerdict{NeedsApproval: true, Wait: "着手の判断を待っています"}
	}
	for _, id := range f.Issue.DependsOn {
		i := slices.IndexFunc(f.Deps, func(d Issue) bool { return d.ID == id })
		if i < 0 {
			return StartVerdict{Wait: "先行課題が見つかりません"}
		}
		switch d := f.Deps[i]; {
		case d.Status == Withdrawn:
			return StartVerdict{Wait: fmt.Sprintf("先行課題「%s」が取り下げられたため、始められません", d.Title)}
		case d.Status != Done || d.Revision == "":
			return StartVerdict{Wait: fmt.Sprintf("先行課題「%s」の完了を待っています", d.Title)}
		}
	}
	if p := PausedBy(f.Settings, f.Request); p != "" {
		return StartVerdict{Wait: p}
	}
	return StartVerdict{OK: true}
}

// NeedsApproval は、着手前に人の承認が要るか。承認は、そのときの委譲の版にだけ効く。
func NeedsApproval(s Settings, r Request, i Issue) bool {
	if r.Delegation == nil {
		return true
	}
	return (r.Delegation.Ask || s.Mode == "careful" || AskAdded(r, i)) && i.Approved != r.Delegation.Version
}

// AddedUnasked は、SV が聞かずに加えた課題か。計画で分けた課題と、利用者が採用した提案は当たらない。
// 印を残していなかった頃の課題は、計画の無い要求なら、承認の無い SV の課題がそれに当たる。
func AddedUnasked(r Request, i Issue) bool {
	return i.Auto || (i.Origin == "sv" && !r.Plan && i.Approved == 0)
}

// AskAdded は、聞かずに加えた課題を、除外事項があるために着手前に尋ねるか。加えた後で除外事項を書いたときに当たる。
func AskAdded(r Request, i Issue) bool {
	return r.Delegation != nil && r.Delegation.Excludes() && AddedUnasked(r, i)
}

// Excludes は、除外事項が書いてあるか。文章なので、個々の仕事が当たるかは規則では決められない。
func (d Delegation) Excludes() bool { return strings.TrimSpace(d.Exclusions) != "" }

// PausedBy は、全体かこの仕事が止められている理由。止められていなければ空。
func PausedBy(s Settings, r Request) string {
	switch {
	case s.Paused:
		return "自律実行を停止中です"
	case r.Paused:
		return "この仕事を停止中です"
	}
	return ""
}

// ---- 起動 ----

// LaunchFacts は、開発の実行の中で新しい処理を起動してよいかを決める事実。
type LaunchFacts struct {
	Settings Settings
	Request  Request
	Issue    Issue
	Run      Run
	Attempts []Attempt // この要求の全部の試行
	Open     []Decision
}

// MayLaunch は起動の直前に、いまの委譲と照合する。空なら起動してよい。limit は上限が理由のとき true。
func MayLaunch(f LaunchFacts) (reason string, limit bool) {
	d := f.Request.Delegation
	switch {
	case d == nil || f.Request.Status == Declined:
		return "委譲がありません", false
	case !f.Run.Active() || f.Issue.Status != Running || f.Issue.RunID != f.Run.ID:
		return "この実行は終わっています", false
	case f.Run.Delegation != d.Version:
		return "委譲の内容が変わったため、範囲を合わせ直しています", false
	}
	if p := PausedBy(f.Settings, f.Request); p != "" {
		return p, false
	}
	if slices.ContainsFunc(f.Open, func(x Decision) bool { return x.Status == Open && x.RunID == f.Run.ID }) {
		return "あなたの判断を待っています", false
	}
	return overLimit(d.TokenLimit, f.Attempts)
}

// MayAdvise は、SV の判断（分割・達成の照合）を起動してよいか。
func MayAdvise(s Settings, r Request, attempts []Attempt) (reason string, limit bool) {
	if r.Delegation == nil || r.Status == Declined {
		return "委譲がありません", false
	}
	if p := PausedBy(s, r); p != "" {
		return p, false
	}
	return overLimit(r.Delegation.TokenLimit, attempts)
}

func overLimit(limit int64, attempts []Attempt) (string, bool) {
	if limit <= 0 {
		return "", false
	}
	var used int64
	for _, a := range attempts {
		if !IsAI(a.Role) || a.Status == AttemptLive || a.NeverRan() {
			continue
		}
		if a.Usage == nil {
			// 測れない分をゼロとみなすと、上限を守ったことにならない。
			return "使用量を計測できない処理があり、トークンの上限を守れるか確かめられません", true
		}
		used += a.Usage.Total()
	}
	if used >= limit {
		return fmt.Sprintf("この仕事のトークンの上限（%d）に達しました（使用 %d）", limit, used), true
	}
	return "", false
}

// ---- 委譲の変更 ----

// ScopeChanged は、進行中の作業を新しい範囲に合わせ直す必要がある変更か。
func ScopeChanged(old, new Delegation) bool {
	return old.Exclusions != new.Exclusions || !slices.Equal(old.Protected, new.Protected) || old.Ask != new.Ask || old.Scope != new.Scope
}

// Allow は、委譲 version の判断で認めた保護対象を加える。
func (r *Run) Allow(paths []string, version int) {
	r.Allowed, r.AllowedIn = append(r.AllowedNow(), paths...), version
}

// AllowedNow は、いまの委譲で認めた保護対象。前の委譲での許可と、どの委譲での許可か分からない古い記録は使わない。
func (r Run) AllowedNow() []string {
	if r.AllowedIn != r.Delegation {
		return nil
	}
	return slices.Clone(r.Allowed)
}

// ProtectedHits は、変更したファイルのうち保護した場所に当たるもの。認めたものは除く。
func ProtectedHits(files, protected, allowed []string) []string {
	var hits []string
	for _, f := range files {
		if slices.Contains(allowed, f) {
			continue
		}
		if slices.ContainsFunc(protected, func(p string) bool { return covers(p, f) }) {
			hits = append(hits, f)
		}
	}
	return hits
}

// covers は、パターンがファイルか、その上のディレクトリに当たるか。大文字小文字の違いで抜けないよう小文字で比べる。
func covers(pattern, file string) bool {
	pattern = strings.ToLower(strings.Trim(path.Clean(strings.TrimSpace(pattern)), "/"))
	file = strings.ToLower(file)
	pattern = strings.TrimSuffix(strings.TrimSuffix(pattern, "/**"), "/*")
	if pattern == "" || pattern == "." || pattern == "**" || pattern == "*" {
		return true
	}
	for p := file; p != "." && p != "/"; p = path.Dir(p) {
		if ok, err := path.Match(pattern, p); p == pattern || (err == nil && ok) {
			return true
		}
		// 区切りの無いパターン（*.sql など）は、どの階層の名前にも当てる。
		if !strings.Contains(pattern, "/") {
			if ok, err := path.Match(pattern, path.Base(p)); err == nil && ok {
				return true
			}
		}
	}
	return false
}

// CheckPattern は保護するパスの書き方を確かめる。
func CheckPattern(p string) error {
	if _, err := path.Match(p, "x"); err != nil {
		return fmt.Errorf("保護するパス %q の書き方が正しくありません", p)
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "..") {
		return fmt.Errorf("保護するパス %q は、リポジトリの中の相対パスで指定してください", p)
	}
	return nil
}

// ---- 完了 ----

// CompletionFacts は、課題を完了にしてよいかを決める事実。
type CompletionFacts struct {
	Settings  Settings
	Request   Request
	Issue     Issue
	Run       Run
	Developer Attempt // 提出版を作った試行
	Evidence  []Evidence
	Open      []Decision
	Verify    string // 開発方法の版に固定した、追加検証の選び方
}

// Missing は完了に足りないもの。空なら完了にしてよい。
// 未実施・判定不能・対象違いは合格に数えない。
func Missing(f CompletionFacts) []string {
	out := missingProof(f)
	if p := PausedBy(f.Settings, f.Request); p != "" {
		out = append(out, p)
	}
	if e := Find(f.Evidence, f.Run, f.Run.Verifier()); e != nil && !Judged(f.Evidence, f.Run, *e) && !RiskAccepted(f) {
		out = append(out, "見つかった指摘のうち、今回直すものの解消と、判断の残りの決着")
	}
	return out
}

// missingProof は、利用者がどう判断しても省けない条件のうち、足りないもの。
func missingProof(f CompletionFacts) []string {
	var out []string
	add := func(s string) { out = append(out, s) }
	r := f.Run
	if f.Request.Delegation == nil || r.Delegation != f.Request.Delegation.Version || f.Request.Status == Declined {
		add("いまの委譲と一致する実行")
	}
	if !r.Active() || f.Issue.Status != Running || f.Issue.RunID != r.ID {
		add("進行中の実行")
	}
	if r.Base == "" || r.Revision == "" {
		return append(out, "開始版と提出版")
	}
	// 独立レビューの指摘を直すかの提案は、別の課題を始めるかの判断なので、この課題の完了を待たせない。
	unanswered := slices.ContainsFunc(f.Open, func(d Decision) bool { return d.Status == Open && d.IssueID == f.Issue.ID && d.Flaw == "" })
	if r.Latest() {
		if out = append(out, missingLatest(f)...); unanswered {
			add("未回答の判断への回答")
		}
		return out
	}
	if r.Suite == nil {
		return append(out, "固定した受入テスト")
	}
	if e := Find(f.Evidence, r, EvidenceBefore); e == nil || !BeforeOK(r, *e) {
		add("変更前の版での受入テストの結果")
	}
	if e := Find(f.Evidence, r, EvidenceAfter); e == nil || e.Verdict != Pass {
		add("提出版での受入テストの合格")
	}
	out = append(out, missingProbes(f)...)
	if e := Find(f.Evidence, r, EvidenceReview); e == nil || (e.Verdict != Pass && e.Verdict != Found) {
		add("提出版の独立レビューの合格")
	} else {
		dev := f.Developer.ModelActual
		if e.Model == "" || dev == "" || SameModel(e.Model, dev) {
			add("開発担当とは別のモデルによるレビュー")
		}
		if e.SessionID == "" || e.SessionID == f.Developer.SessionID {
			add("開発担当とは別のセッションによるレビュー")
		}
		if HasCritical(e.Findings) {
			add("重大な指摘の解消")
		}
	}
	if unanswered {
		add("未回答の判断への回答")
	}
	return out
}

// Find は、いまの提出版（before と pick は開始版）・受入テスト・参照・委譲に一致する証拠のうち最新のもの。
func Find(all []Evidence, r Run, kind string) *Evidence {
	revision := r.Revision
	if kind == EvidenceBefore || kind == EvidencePick {
		revision = r.Base
	}
	for i := len(all) - 1; i >= 0; i-- {
		e := all[i]
		if e.Kind != kind || e.RunID != r.ID || e.Revision != revision || e.RefsKey != RefsKey(r.Refs) {
			continue
		}
		if (kind == EvidenceBefore || kind == EvidenceAfter) && (r.Suite == nil || e.Suite != r.Suite.Hash) {
			continue
		}
		if kind == EvidenceEvaluate && e.Suite != PlanKey(r) {
			continue
		}
		// 開始版の失敗は、委譲の範囲が変わっても事実として変わらない。
		if kind != EvidenceBefore && e.Delegation != r.Delegation {
			continue
		}
		return &e
	}
	return nil
}

// BeforeOK は、変更前の結果が受入テストの想定どおりか。
// 変更前から通るのは、変更が要らなかったとき（先行課題で満たされているなど）か、振る舞いを保つ変更のときだけ認める。
func BeforeOK(r Run, e Evidence) bool {
	switch e.Verdict {
	case Fail:
		return true
	case Pass:
		return r.Revision == r.Base || (r.Suite != nil && r.Suite.Expect == "preserve")
	}
	return false
}

func HasCritical(fs []Finding) bool {
	return slices.ContainsFunc(fs, func(f Finding) bool { return f.Severity == "critical" })
}

// SameModel は、別名（opus と claude-opus-5-6）や日付・文脈長の付いた名前を同じモデルとみなす。
func SameModel(a, b string) bool {
	norm := func(s string) string {
		s, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(s)), "[")
		return s
	}
	a, b = norm(a), norm(b)
	return a == b || (a != "" && b != "" && (strings.Contains(a, b) || strings.Contains(b, a)))
}

// ---- 要求の達成 ----

// AssessFacts は、課題が終わったあとに要求がどこまで実現したかを決める事実。
type AssessFacts struct {
	Request     Request
	Issues      []Issue
	Unconfirmed []string // 終わった実行が未確認と報告したこと
	Open        []Decision
}

const (
	AssessWait   = "wait"   // まだ終わっていない課題か、答えを待つ提案がある
	AssessReuse  = "reuse"  // 1 件の課題の結果をそのまま使い、達成とする
	AssessReview = "review" // SV が目安と成果を照合する
	AssessNone   = "none"   // 成果が無い
)

// Assess は課題の数やポイントだけで達成にしない。
func Assess(f AssessFacts) string {
	done := 0
	for _, i := range f.Issues {
		switch i.Status {
		case Todo, Running:
			return AssessWait
		case Done:
			if i.Restores == "" { // 元の振る舞いへ戻しただけでは、何も実現していない
				done++
			}
		}
	}
	if slices.ContainsFunc(f.Open, func(d Decision) bool { return d.Status == Open && d.RequestID == f.Request.ID }) {
		return AssessWait
	}
	if done == 0 {
		return AssessNone
	}
	if len(f.Issues) == 1 && !f.Request.Plan && len(f.Unconfirmed) == 0 && f.Request.Added == 0 {
		return AssessReuse
	}
	return AssessReview
}

// AssessStale は、照合を始めた後に課題が加わったか。後続候補や提案は、照合の途中でも採れる。
// 照合は、終わっていない課題が無いときにだけ始めるので、いま残っているか、その後に終わった課題は、照合に入っていない。
func AssessStale(r Run, issues []Issue) bool {
	return slices.ContainsFunc(issues, func(i Issue) bool {
		return i.Status == Todo || i.Status == Running || i.EndedAt > r.StartedAt
	})
}

// AllMet は、目安が 1 つ以上あり、すべて確認できたか。
func AllMet(cs []Condition) bool {
	return len(cs) > 0 && !slices.ContainsFunc(cs, func(c Condition) bool { return c.Status != "met" })
}

// MayAdd は、SV が見つけた次の課題を、人に聞かずに加えてよいか。
// 除外事項は文章で、案が当たるかを規則では決められないので、書いてあれば、関係の無さそうな案でも尋ねる。
func MayAdd(s Settings, r Request) bool {
	return r.Delegation != nil && r.Status == Adopted && r.Delegation.Scope == ScopeRequest &&
		!r.Delegation.Excludes() && !r.Delegation.Ask && s.Mode != "careful" && r.Added < MaxAdded
}

// AdoptApart は、提案 d を採ったときに、要求 r に加えず、その課題だけの要求に分けるか。
// 進めていない仕事に加えると、文書を 1 つ直すだけの承認で、仕事の計画や、達成した後の照合からの追加の課題まで始まってしまう。
func AdoptApart(r Request, d Decision) bool {
	fromTalk := d.RunID == "" // 会話から頼まれた文書。SV の提案は、それを求めた仕事の一部になる
	return r.Status != Adopted && (fromTalk || r.Plan && !r.Planned)
}

// ---- 判断 ----

var (
	ErrClosed = errors.New("この判断はすでに終わっています")
	ErrStale  = errors.New("この判断の後に委譲の内容が変わりました。新しい判断を確かめてください")
	ErrOption = errors.New("選択肢にない回答です")
)

// CheckAnswer は回答を受けてよいか。again は、すでに同じ回答を受けている（何もしなくてよい）とき true。
func CheckAnswer(d Decision, r Request, answer string) (again bool, err error) {
	switch d.Status {
	case Answered:
		if d.Answer == answer {
			return true, nil
		}
		return false, fmt.Errorf("%w（%s と回答済み）", ErrClosed, OptionLabel(d, d.Answer))
	case Void:
		return false, fmt.Errorf("%w（%s）", ErrClosed, d.VoidReason)
	}
	if !slices.ContainsFunc(d.Options, func(o Option) bool { return o.ID == answer }) {
		return false, ErrOption
	}
	if r.Status == Declined {
		return false, fmt.Errorf("%w（元の要求は見送られました）", ErrClosed)
	}
	if r.Delegation != nil && d.Delegation != r.Delegation.Version && d.Status != Kept { // 後続候補は、範囲の変更で意味が変わらない
		return false, ErrStale
	}
	return false, nil
}

// WithRetest は、提出版の受入に失敗して開発担当が止まったときだけ、テスト担当にも戻せるようにする。
// 既に開いている判断依頼も、表示と回答の時点で同じ記録を照合する。
func WithRetest(d Decision, r Run, evidence []Evidence) Decision {
	if d.Status != Open || d.Role != RoleDevelop || (d.Kind != AskStuck && d.Kind != AskQuestion) ||
		r.Kind != KindDevelop || !r.Active() || r.ID != d.RunID || r.IssueID != d.IssueID || r.RequestID != d.RequestID ||
		r.Delegation != d.Delegation || r.Submitted == 0 || r.Revision == "" || (d.Revision != "" && d.Revision != r.Revision) ||
		r.Suite == nil || r.Suite.Round != r.SuiteRound || slices.ContainsFunc(d.Options, func(o Option) bool { return o.ID == "retest" }) {
		return d
	}
	if after := Find(evidence, r, EvidenceAfter); after == nil || after.Verdict != Fail {
		return d
	}
	d.Revision = r.Revision
	option := Option{ID: "retest", Label: "受入テスト担当に差し戻す", Effect: "提出版は維持します。補足をテスト担当に渡し、修正したテストで変更前と提出版を検証します。"}
	at := slices.IndexFunc(d.Options, func(o Option) bool { return o.ID == "reject" })
	if at < 0 {
		at = len(d.Options)
	}
	d.Options = slices.Insert(slices.Clone(d.Options), at, option)
	return d
}

// OwnWhy は判断が要る理由。前の版は着手の確認に、後に続く課題があっても「この課題だけが待っている」と書いていたので、それを除く。
func OwnWhy(d Decision) string {
	if d.Kind == AskStart {
		return strings.TrimSuffix(d.Why, "この課題だけが待っています。ほかの仕事は続きます。")
	}
	return d.Why
}

func OptionLabel(d Decision, id string) string {
	for _, o := range d.Options {
		if o.ID == id {
			return o.Label
		}
	}
	return id
}

// ---- 開発方法 ----

// CheckMethod は、開発方法の設定で必須の検証を弱められないようにする。
func CheckMethod(m Method) error {
	for _, a := range []struct {
		name string
		Agent
	}{{"開発", m.Develop}, {"受入テスト", m.Accept}, {"レビュー", m.Review}, {"相談・整理", m.Advise}} {
		if a.Harness == "" || a.Model == "" {
			return fmt.Errorf("開発方法 %s の%sに、ハーネスとモデルを指定してください", m.Name, a.name)
		}
		if a.Minutes < 0 { // 負の時間では、時間切れが働かない
			return fmt.Errorf("開発方法 %s の%sの minutes は 0 以上で指定してください（0 なら既定の 60 分）", m.Name, a.name)
		}
	}
	if SameModel(m.Develop.Model, m.Review.Model) {
		return fmt.Errorf("開発方法 %s は、開発とレビューに別のモデルが必要です", m.Name)
	}
	if m.Verify != "" && m.Verify != VerifyBySV {
		return fmt.Errorf("開発方法 %s の verify は、%s か空で指定してください", m.Name, VerifyBySV)
	}
	if m.Rework < 0 || m.Rework > 10 {
		return fmt.Errorf("開発方法 %s の差し戻しの回数は 0〜10 で指定してください", m.Name)
	}
	return nil
}

// NeverRan は、AI を呼ぶ前に終わった試行か。使用量は発生していない。
func (a Attempt) NeverRan() bool { return a.ErrorKind == "interrupted" || a.ErrorKind == "spawn" }

// Begun は、実行の中で何かを動かしたか。枠を待つだけの実行は、まだ始まっていない。
func Begun(as []Attempt) bool {
	return slices.ContainsFunc(as, func(a Attempt) bool { return !a.NeverRan() })
}
