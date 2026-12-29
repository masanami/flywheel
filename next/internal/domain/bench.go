package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// ベンチマークの規則。利用者が選んだ実課題を固定し、開発方法の版ごとに隔離して解き直す。
// 試行は課題も要求も持たないので、実績、要求の達成、出荷候補には入らない。

// ベンチマークの状態。停止は終わりで、再開しない。
const (
	BenchReady   = "ready"   // 作っただけ。利用者が開始するまで何も動かさない
	BenchRunning = "running" // 利用者が開始した
	BenchStopped = "stopped"
	BenchDone    = "done"
)

// 1 つのベンチマークの大きさの上限。
const (
	MaxBenchMethods = 6
	MaxBenchEach    = 10
	MaxBenchTrials  = 30
)

// Bench は 1 つのベンチマーク。
type Bench struct {
	ID         string        `json:"id"`
	Title      string        `json:"title"`
	Status     string        `json:"status"`
	Subject    Subject       `json:"subject"`
	Methods    []BenchMethod `json:"methods"`
	Each       int           `json:"each"`               // 版ごとの試行の数
	Grader     Agent         `json:"grader"`             // 全試行の提出版を同じ基準で評価する担当
	TokenLimit int64         `json:"tokenLimit"`         // ベンチマーク全体の上限。0 なら上限なし
	Notes      []string      `json:"notes"`              // 開始の前に知らせる、比べ方の限界
	Open       []OpenRead    `json:"open,omitempty"`     // 見せない場所の読み取りを制限できないハーネス
	Accepted   []string      `json:"accepted,omitempty"` // そのうち、制限できないまま動かしてよいと利用者が受け入れたもの
	Reason     string        `json:"reason,omitempty"`
	Wait       string        `json:"wait,omitempty"` // 次の試行を始めずに待っている理由
	CreatedAt  int64         `json:"createdAt"`
	StartedAt  int64         `json:"startedAt,omitempty"`
	EndedAt    int64         `json:"endedAt,omitempty"`
}

// OpenRead は、見せない場所の読み取りを制限できないハーネスと、その理由。
type OpenRead struct {
	Harness string `json:"harness"`
	Why     string `json:"why"`
}

// Unaccepted は、読み取りを制限できず、利用者がまだ受け入れていないハーネス。残っている間は、そのハーネスを動かさない。
func (b Bench) Unaccepted() (out []OpenRead) {
	for _, o := range b.Open {
		if !slices.Contains(b.Accepted, o.Harness) {
			out = append(out, o)
		}
	}
	return out
}

// AcceptOpen は、いま示しているハーネスを、読み取りを制限できないまま動かしてよいものにする。後から見つかったものは含まない。
func (b *Bench) AcceptOpen() {
	for _, o := range b.Unaccepted() {
		b.Accepted = append(b.Accepted, o.Harness)
	}
}

// Subject は固定した題材。元の課題は控えで、ベンチマークの途中では読まない。
type Subject struct {
	RequestID string `json:"requestId"`
	IssueID   string `json:"issueId"`
	RunID     string `json:"runId"`

	RequestTitle string `json:"requestTitle"`
	RequestBody  string `json:"requestBody"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	Acceptance   string `json:"acceptance"`
	Size         string `json:"size"`

	Exclusions string   `json:"exclusions"`
	Protected  []string `json:"protected"`
	Guidance   []string `json:"guidance,omitempty"` // 途中で利用者が答えたこと。作るときに含めると決めたものだけ
	Allowed    []string `json:"allowed,omitempty"`  // 同じく、変更を認めた保護対象

	Base         string    `json:"base"`
	Refs         []Ref     `json:"refs"`
	Suite        Suite     `json:"suite"`
	Pick         *Evidence `json:"pick,omitempty"` // 元の課題で選んだ追加検証
	Kit          *Kit      `json:"kit,omitempty"`
	CheckNetwork bool      `json:"checkNetwork"`
}

// BenchMethod は、比べる開発方法の版。内容は methods の記録に残っている。
type BenchMethod struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Develop Agent  `json:"develop"`
	Review  Agent  `json:"review"`
}

// Slot は試行の予定の 1 つ。
type Slot struct {
	N       int    // ベンチマークの中の通し番号。1 から
	Version string // 方法の版
	Nth     int    // その版の何回目か。1 から
}

// Schedule は試行の順番。同じ版を続けず、組ごとに先に始める版をずらす。時間による偏りを、特定の版に寄せない。
func (b Bench) Schedule() []Slot {
	var out []Slot
	for i := range b.Each {
		for k := range b.Methods {
			out = append(out, Slot{N: len(out) + 1, Version: b.Methods[(i+k)%len(b.Methods)].Version, Nth: i + 1})
		}
	}
	return out
}

// TrialID は試行の ID。予定から 1 つに決まるので、再起動しても同じ試行を二重に作らない。
func TrialID(bench string, n int) string { return fmt.Sprintf("%s-T%d", bench, n) }

// IsTrial は、実行の ID がベンチマークの試行のものか。
func IsTrial(runID string) bool { return strings.HasPrefix(runID, "B-") }

// NextTrial は、まだ作っていない最初の試行。全部作っていれば ok は false。
func NextTrial(b Bench, runs []Run) (s Slot, ok bool) {
	for _, s := range b.Schedule() {
		if !slices.ContainsFunc(runs, func(r Run) bool { return r.ID == TrialID(b.ID, s.N) }) {
			return s, true
		}
	}
	return Slot{}, false
}

// CheckBench は、ベンチマークの大きさと担当の指定を確かめる。
func CheckBench(b Bench) error {
	versions := map[string]bool{}
	for _, m := range b.Methods {
		versions[m.Version] = true
	}
	switch {
	case len(b.Methods) < 2 || len(versions) != len(b.Methods):
		return fmt.Errorf("開発方法の版を、異なる 2 つ以上選んでください")
	case len(b.Methods) > MaxBenchMethods:
		return fmt.Errorf("比べる版は %d つまでです", MaxBenchMethods)
	case b.Each < 1 || b.Each > MaxBenchEach:
		return fmt.Errorf("版ごとの試行数は 1〜%d で指定してください", MaxBenchEach)
	case b.Each*len(b.Methods) > MaxBenchTrials:
		return fmt.Errorf("試行は合わせて %d 回までです（いまの指定は %d 回）", MaxBenchTrials, b.Each*len(b.Methods))
	case b.TokenLimit < 0:
		return fmt.Errorf("トークンの上限は 0 以上で指定してください")
	case b.Grader.Harness == "" || b.Grader.Model == "":
		return fmt.Errorf("共通の評価の担当に、ハーネスとモデルを指定してください")
	case b.Grader.Minutes < 0:
		return fmt.Errorf("共通の評価の担当の時間（minutes）は 0 以上で指定してください")
	}
	return nil
}

// PickGrader は共通の評価の担当。どの版の開発モデルとも違うものを、比べる方法の担当から選ぶ。
// 開発とレビューのモデルを入れ替えた版どうしでは、どれとも違うものが無いことがある。そのときは最初の版のレビュー担当にし、clash で知らせる。
func PickGrader(ms []Method) (a Agent, clash bool) {
	if len(ms) == 0 {
		return Agent{}, false
	}
	for _, role := range []string{RoleReview, RoleAdvise, RoleAccept} {
		for _, m := range ms {
			if a := m.Agent(role); !slices.ContainsFunc(ms, func(x Method) bool { return SameModel(x.Develop.Model, a.Model) }) {
				return a, false
			}
		}
	}
	return ms[0].Review, true
}

// SubjectProblem は、その課題を題材にできない理由。できるなら空。
// 受入テストが変更前と後を見分けられると確かめてある、終わった課題だけを使う。
func SubjectProblem(i Issue, r *Run, evidence []Evidence) string {
	switch {
	case i.Status != Done && i.Status != Withdrawn:
		return "まだ終わっていません"
	case r == nil || r.Base == "":
		return "開始版の記録がありません"
	case r.Suite == nil:
		if r.Latest() {
			return "固定した受入テストがありません（新しいテストを作らずに評価した課題です）。同じ条件で試し直せるように、受入テストを固定した課題を選んでください"
		}
		return "固定した受入テストがありません"
	}
	before := Find(evidence, *r, EvidenceBefore)
	if before == nil || before.Verdict == Unknown {
		return "開始版での受入テストの結果がありません"
	}
	if before.Verdict == Pass && r.Suite.Expect != "preserve" {
		return "開始版がすでに受入テストに合格しているため、解けたかを見分けられません"
	}
	return ""
}

// ---- 試行の結果 ----

// 試行が完了せずに終わった理由の種類。
const (
	HaltQuestion = "question" // 利用者への問いが出た
	HaltBlocked  = "blocked"  // 進められないと報告した
	HaltRework   = "rework"   // 直す回数の上限に達した
	HaltPaths    = "paths"    // 保護した場所を変えた
	HaltFinding  = "finding"  // 指摘への対応を、方法の SV だけでは決められない
	HaltReview   = "review"   // 方法のレビューで合否を決められない
	HaltStuck    = "stuck"    // 担当の処理を続けられない（時間切れ、形の合わない出力など）
	HaltHarm     = "harm"     // 共通の評価で、起きると確かめた害がある

	HaltSetup = "setup" // ログインや起動などの環境の失敗
	HaltSuite = "suite" // 固定した受入テストを最後まで動かせない
	HaltGrade = "grade" // 共通の評価が結果を出せない
	HaltLeak  = "leak"  // 見せないと決めた場所に触れた形跡がある
)

// 試行の成否。判定できないものを、成功にも失敗にも数えない。
const (
	TrialLive    = "live"
	TrialPassed  = "passed"
	TrialFailed  = "failed"
	TrialVoid    = "void"    // 方法のせいと言えない理由で、判定できない
	TrialStopped = "stopped" // ベンチマークを止めた
)

// Outcome は試行の成否。
func (r Run) Outcome() string {
	switch {
	case r.Active():
		return TrialLive
	case r.Status == Done:
		return TrialPassed
	case r.Status == Cancelled:
		return TrialStopped
	case slices.Contains([]string{HaltSetup, HaltSuite, HaltGrade, HaltLeak}, r.Halt):
		return TrialVoid
	}
	return TrialFailed
}

// NeedsPerson は、通常の仕事なら利用者の判断を待つところで終わったか。試行では尋ねず、介入が要ったものとして数える。
func (r Run) NeedsPerson() bool {
	return slices.Contains([]string{HaltQuestion, HaltBlocked, HaltRework, HaltPaths, HaltFinding, HaltReview, HaltStuck}, r.Halt)
}

// Harmful は、共通の評価で、起きると確かめた害のある指摘。
func Harmful(e Evidence) (out []Finding) {
	for _, f := range e.Findings {
		if confirmed, _ := f.Harms(); confirmed != "" {
			out = append(out, f)
		}
	}
	return out
}

// HaltFor は、担当 role の処理を続けられないとき、それを何のせいとみなすか。
func HaltFor(role, kind string) string {
	switch {
	case kind == HaltLeak:
		return HaltLeak
	case role == RoleGrade:
		return HaltGrade
	case !IsAI(role):
		return HaltSuite
	case kind == "timeout" || kind == "schema":
		return HaltStuck
	}
	return HaltSetup
}

// ---- 通常業務の優先 ----

// TrialFacts は、ベンチマークの処理をいま始めてよいかを決める事実。Limit は枠の本数。
type TrialFacts struct {
	Slot   string
	Limit  int
	Issues []StartFacts
	Runs   []Run // 通常の実行。試行は含めない
}

// TrialWait は、通常業務を先に進めるために試行を待たせる理由。空なら始めてよい。
// 枠が 2 本以上なら、取る側で 1 本を空けておく。1 本しか無ければ、通常業務が動いている間は始めない。
func TrialWait(f TrialFacts) string {
	for _, i := range f.Issues {
		if i.Issue.WaitKind != WaitSetup && CanStart(i).OK {
			return "着手できる通常の仕事「" + i.Issue.Title + "」を先に進めています"
		}
	}
	for _, r := range f.Runs {
		if !r.Active() {
			continue
		}
		if slices.ContainsFunc(r.Waiting(), func(w Wait) bool { return w.Kind == WaitSlot && w.On == f.Slot }) {
			return "通常の仕事が枠を待っているため、先に進めています"
		}
		if f.Limit < 2 && r.Status == Running {
			return "枠 " + f.Slot + " が 1 本のため、通常の仕事が終わるのを待っています"
		}
	}
	return ""
}

// ---- SV による開発方法の選択 ----

// EnoughRecords は、方法の版を比べるのに要る、終わった実績と判定できた試行の数の合計。
const EnoughRecords = 3

// PickBasis は、選択の根拠にした、版ごとの実績と比較結果。
type PickBasis struct {
	Version   string `json:"version"`
	Method    string `json:"method"`
	Title     string `json:"title"`
	Mock      bool   `json:"mock,omitempty"` // 代役の記録
	Ended     int    `json:"ended"`          // 終わった実績の件数
	Done      int    `json:"done"`
	FirstPass int    `json:"firstPass"`
	Trials    int    `json:"trials"` // ベンチマークで判定できた試行の数
	Passed    int    `json:"passed"`
	Benches   int    `json:"benches"` // 試行のもとになったベンチマークの数
	Rework    int    `json:"rework"`  // 差し戻しの合計
	Person    int    `json:"person"`  // 試行のうち、通常なら利用者の判断を待つところで終わった数
	Tokens    *int64 `json:"tokens"`  // 使用量を全部測れた記録の平均。無ければ nil
	Measured  int    `json:"measured"`
	Purpose   string `json:"purpose,omitempty"`
	Develop   string `json:"develop,omitempty"`
}

// Records は根拠の件数。
func (b PickBasis) Records() int { return b.Ended + b.Trials }

// MethodPick は、課題の開発方法を SV が選んだ記録。
type MethodPick struct {
	Method   string      `json:"method"`
	Version  string      `json:"version"`
	Reason   string      `json:"reason"`
	Fallback bool        `json:"fallback,omitempty"` // 情報が足りないか選べず、既定に戻した
	Basis    []PickBasis `json:"basis"`
	RunID    string      `json:"runId,omitempty"` // 選んだ SV の実行
	At       int64       `json:"at"`
}

// Chooses は、開発方法を SV が選ぶ設定か。設定が増える前の記録では選ばない。
func (s Settings) Chooses() bool { return s.ChooseMethod != nil && *s.ChooseMethod }

// Basis は、いまの版ごとの実績と比較結果を数える。停止した試行と判定できない試行は、根拠にしない。
func Basis(methods []Method, runs []Run, attempts map[string][]Attempt) []PickBasis {
	out := []PickBasis{}
	for _, m := range methods {
		b := PickBasis{Version: m.Version, Method: m.Name, Title: m.Title, Mock: m.Develop.Harness == "demo", Purpose: m.Purpose, Develop: m.Develop.Model}
		benches, sum := map[string]bool{}, int64(0)
		for _, r := range runs {
			if r.MethodVersion != m.Version || r.Active() {
				continue
			}
			switch o := r.Outcome(); {
			case r.Kind == KindDevelop:
				b.Ended++
				if r.Status == Done {
					b.Done++
					if r.Rework == 0 {
						b.FirstPass++
					}
				}
			case r.Kind == KindTrial && (o == TrialPassed || o == TrialFailed):
				b.Trials++
				benches[r.BenchID] = true
				if o == TrialPassed {
					b.Passed++
				}
				if r.NeedsPerson() {
					b.Person++
				}
			default:
				continue
			}
			b.Rework += r.Rework
			if n, ok := measured(attempts[r.ID]); ok {
				b.Measured++
				sum += n
			}
		}
		if b.Benches = len(benches); b.Measured > 0 {
			mean := sum / int64(b.Measured)
			b.Tokens = &mean
		}
		out = append(out, b)
	}
	return out
}

// measured は、方法の処理の使用量の合計。1 つでも測れていなければ ok は false。共通の評価は、方法の使用量ではない。
func measured(as []Attempt) (sum int64, ok bool) {
	for _, a := range as {
		if !IsAI(a.Role) || a.Role == RoleGrade || a.NeverRan() {
			continue
		}
		if a.Usage == nil {
			return 0, false
		}
		sum, ok = sum+a.Usage.Total(), true
	}
	return sum, ok
}

// Choosable は、比べられるだけの記録がある版と、足りなければその理由。代役と実測は混ぜず、既定の方法と同じ側だけを使う。
func Choosable(bs []PickBasis, standard string) (out []PickBasis, why string) {
	i := slices.IndexFunc(bs, func(b PickBasis) bool { return b.Method == standard })
	mock := i >= 0 && bs[i].Mock
	var counts []string
	for _, b := range bs {
		if b.Mock != mock {
			continue
		}
		counts = append(counts, fmt.Sprintf("%s は %d 件", cmp.Or(b.Title, b.Method), b.Records()))
		if b.Records() >= EnoughRecords {
			out = append(out, b)
		}
	}
	if len(out) < 2 {
		return nil, fmt.Sprintf("比べるための情報が足りません。いまの版で、終わった実績と判定できた試行が合わせて %d 件以上ある方法が 2 つ要ります（%s）", EnoughRecords, orNothing(strings.Join(counts, "、")))
	}
	return out, ""
}

// ---- 改善の変更案 ----

// 変更案の状態。
const (
	ChangeOpen     = "open"
	ChangeAdopted  = "adopted"
	ChangeDeclined = "declined"
)

// MaxChange は、変更案の 1 つのファイルの大きさの上限。
const MaxChange = 60_000

// Change は、開発方法・指示文・業務知識の変更案。利用者が採用するまで、ファイルは変わらない。
type Change struct {
	Path   string `json:"path"` // 保存先からの相対パス。methods/<名前>/<ファイル>、methods/<名前>（整理だけ）、knowledge/….md
	Remove bool   `json:"remove,omitempty"`
	Body   string `json:"body"`
	Reason string `json:"reason"`

	Before    string `json:"before,omitempty"` // 案を示したときの内容。採用のときに同じかを照合する
	Fresh     bool   `json:"fresh,omitempty"`  // 案を示したときに無かった
	Status    string `json:"status,omitempty"`
	DecidedAt int64  `json:"decidedAt,omitempty"`
}

// MethodFiles は、変更案で書き換えられる開発方法のファイル。
var MethodFiles = []string{"method.yaml", "develop.md", "accept.md", "review.md", "advise.md"}

// Place は、変更案の対象を分ける。method は開発方法の名前、file はその中のファイルか、業務知識の場所。
func (c Change) Place() (method, file string, err error) {
	parts := strings.Split(c.Path, "/")
	if slices.ContainsFunc(parts, func(p string) bool { return p == "" || strings.HasPrefix(p, ".") || strings.ContainsAny(p, "\\\x00\n") }) {
		return "", "", fmt.Errorf("変更案の場所 %q は使えません", c.Path)
	}
	switch {
	case parts[0] == "methods" && len(parts) == 2 && c.Remove:
		return parts[1], "", nil
	case parts[0] == "methods" && len(parts) == 3 && !c.Remove && slices.Contains(MethodFiles, parts[2]):
		return parts[1], parts[2], nil
	case parts[0] == "knowledge" && len(parts) > 1 && strings.HasSuffix(strings.ToLower(parts[len(parts)-1]), ".md"):
		return "", strings.Join(parts[1:], "/"), nil
	}
	return "", "", fmt.Errorf("変更案の場所 %q は使えません。開発方法の設定と指示文か、業務知識の Markdown だけを変えられます", c.Path)
}

// CheckChange は、受けられない形の変更案を断る。
func CheckChange(c Change) error {
	if _, _, err := c.Place(); err != nil {
		return err
	}
	if !c.Remove && strings.HasPrefix(c.Path, "knowledge/") { // 本文と違い、除くと別のファイルになるので断る。すでにあるものの整理は妨げない
		if _, n := Redact(c.Path); n > 0 {
			return fmt.Errorf("業務知識のファイル名に、個人情報らしい文字が入っています")
		}
	}
	switch {
	case strings.TrimSpace(c.Reason) == "":
		return fmt.Errorf("変更の理由がありません")
	case !c.Remove && strings.TrimSpace(c.Body) == "":
		return fmt.Errorf("変更後の内容がありません")
	case len(c.Body) > MaxChange:
		return fmt.Errorf("変更後の内容が長すぎます")
	}
	return nil
}
