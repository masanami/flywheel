// Package domain は、仕事の型と業務規則。与えられた事実だけから判断し、DB・時刻・Git・AI・プロセスには触れない。
package domain

import "encoding/json"

// 時刻はすべて UTC のミリ秒。0 は「まだ無い」。

// 要求の状態。
const (
	Considering = "considering" // 検討中（記録だけ）
	Adopted     = "adopted"     // 採用
	Achieved    = "achieved"    // 達成
	Declined    = "declined"    // 見送り
)

// 課題の状態。待ちの理由・段階・試行の失敗は別に持つ。
const (
	Todo      = "todo"
	Running   = "running"
	Done      = "done"
	Withdrawn = "withdrawn"
)

// 実行の状態（Running・Done は課題と共通）。
const (
	Waiting    = "waiting" // 判断・枠・利用制限などを待っている
	Paused     = "paused"
	Failed     = "failed"
	Superseded = "superseded" // 別の開発方法へ切り替えた
	Cancelled  = "cancelled"
)

// Request は実現したい状態。目標もここに含める。
type Request struct {
	ID         string       `json:"id"`
	Title      string       `json:"title"`
	Body       string       `json:"body"`
	Acceptance string       `json:"acceptance,omitempty"` // 利用者と合意した受入条件。課題に分けるときも、計画と照合に渡す
	Status     string       `json:"status"`
	Priority   int          `json:"priority"` // 1 高い、0 通常、-1 低い
	Plan       bool         `json:"plan"`     // 大きな要求。SV が課題に分けてから始める
	Planned    bool         `json:"planned"`
	Delegation *Delegation  `json:"delegation"`
	Past       []Delegation `json:"past,omitempty"` // 以前の委譲の控え
	Paused     bool         `json:"paused"`
	PausedAt   int64        `json:"pausedAt,omitempty"`
	Conditions []Condition  `json:"conditions"` // 達成の目安と、いまの判定
	Assess     bool         `json:"assess"`     // 成果との照合が必要
	Added      int          `json:"added"`      // 委譲の範囲内で SV が追加した課題の数
	CreatedAt  int64        `json:"createdAt"`
	EndedAt    int64        `json:"endedAt,omitempty"`

	Held      []HeldProposal `json:"held,omitempty"`      // 休止か上限のために尋ねていない自動提案
	HeldUntil int64          `json:"heldUntil,omitempty"` // 確かめ直しに失敗した後、次に試す時刻

	Adjusted []Adjustment `json:"adjusted,omitempty"` // 計画のときに、並行する要求と調整したこと
}

// Condition は要求の達成の目安の 1 つ。Status は met（確認済み）・unmet（未達）・unknown（未確認）。
type Condition struct {
	Text   string `json:"text"`
	Status string `json:"status"`
	Basis  string `json:"basis,omitempty"`
}

// 委譲の広さ。
const (
	ScopeIssue   = "issue"   // 依頼した課題だけ
	ScopeRequest = "request" // 要求の達成に必要な追加の課題も含む
)

// Delegation は任せた内容の控え。Version は範囲が変わるたびに増える。
type Delegation struct {
	Version    int      `json:"version"`
	Scope      string   `json:"scope"`
	Exclusions string   `json:"exclusions"` // 除外事項（文章）。実装担当に渡す
	Protected  []string `json:"protected"`  // 変更させないパス。提出のたびに機械的に照合する
	TokenLimit int64    `json:"tokenLimit"` // 0 なら上限なし
	Ask        bool     `json:"ask"`        // 着手前に個別に確かめる
	Method     string   `json:"method"`     // 開発方法の指定。空ならワークスペースの既定
	At         int64    `json:"at"`
}

// MaxAdded は、1 つの委譲で SV が追加できる課題の数。これを超えたら提案として人に戻す。
const MaxAdded = 5

type Issue struct {
	ID         string   `json:"id"`
	RequestID  string   `json:"requestId"`
	Title      string   `json:"title"`
	Body       string   `json:"body"`
	Acceptance string   `json:"acceptance"`
	Status     string   `json:"status"`
	Size       string   `json:"size"` // S|M|L|XL
	Points     int      `json:"points"`
	SizeBy     string   `json:"sizeBy"` // provisional（仮）|ai|user
	DependsOn  []string `json:"dependsOn"`
	Origin     string   `json:"origin"`          // user|sv
	Method     string   `json:"method"`          // この課題だけの開発方法の指定
	Auto       bool     `json:"auto,omitempty"`  // SV が、任された範囲の追加として、聞かずに加えた
	Approved   int      `json:"approved"`        // 着手を承認したときの委譲の版
	RunID      string   `json:"runId,omitempty"` // 最新の実行
	Base       string   `json:"base"`
	Revision   string   `json:"revision"`
	Wait       string   `json:"wait"`
	WaitKind   string   `json:"waitKind,omitempty"` // 委譲・判断・先行課題・停止のほかで待つときだけ、その種類
	Merged     bool     `json:"merged"`             // 提出版が元のリポジトリの既定の枝に入っている
	CreatedAt  int64    `json:"createdAt"`
	StartedAt  int64    `json:"startedAt,omitempty"`
	EndedAt    int64    `json:"endedAt,omitempty"`

	Accepted *Acceptance `json:"accepted,omitempty"` // 残存リスクを受け入れて完了した記録。通常の完了では空
	Breaches []Breach    `json:"breaches,omitempty"` // 受入条件の違反の報告を残して完了した記録。出荷の許可ではない
	Pick     *MethodPick `json:"pick,omitempty"`     // SV が選んだ開発方法。設定が有効で、明示の指定が無いときだけ

	Version  int    `json:"version,omitempty"`  // 受入に合格した Latest の版の番号
	Stand    *Stand `json:"stand,omitempty"`    // 元の枝に反映済みかを、内容でも確かめた結果
	Restores string `json:"restores,omitempty"` // 元の振る舞いへ戻す対象の課題
	Fixes    string `json:"fixes,omitempty"`    // 直す対象の問題（Flaw）
	Incoming string `json:"incoming,omitempty"` // 競合の解消を任された、元の枝のコミット
	Previous string `json:"previous,omitempty"` // やり直しの前の提出版。参考に渡す
	Setback  string `json:"setback,omitempty"`  // 前の提出版を取り除いた理由。やり直す担当に伝える

	Conflicts []string `json:"conflicts,omitempty"` // 並行する要求との矛盾の判断（Decision.ID）。すべて答えが出るまで着手しない
}

// 実行の種類。develop 以外は課題を持たないことがある。
const (
	KindDevelop    = "develop"
	KindPlan       = "plan"
	KindAssess     = "assess"
	KindPropose    = "propose"
	KindReconsider = "reconsider" // 保留した自動提案を、現在の版と記録で確かめ直す
	KindRetrospect = "retrospect"
	KindConsult    = "consult"
	KindRelease    = "release"
	KindResearch   = "research" // 会話から頼まれた調査
	KindDocument   = "document" // 会話から頼まれた、業務知識への記録
	KindTrial      = "trial"    // ベンチマークの試行。課題も要求も持たない
	KindChoose     = "choose"   // 課題の開発方法を、実績と比較結果から SV が選ぶ
	KindReview     = "review"   // 前に見た版から最新の Latest までを、空いた枠でまとめて見る独立レビュー
	KindUpstream   = "upstream" // 元の枝の変更か、以前の進め方の成果を、Latest に取り込む
)

// Run は、どの方法で何を試し、何が起きたかの記録。
type Run struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	RequestID     string `json:"requestId"`
	IssueID       string `json:"issueId"`
	CandidateID   string `json:"candidateId,omitempty"`
	MessageID     string `json:"messageId,omitempty"`
	Status        string `json:"status"`
	Stage         string `json:"stage"`
	Method        string `json:"method"`
	MethodVersion string `json:"methodVersion"`
	MethodReason  string `json:"methodReason"`
	Base          string `json:"base"`
	Revision      string `json:"revision"`
	Head          string `json:"head,omitempty"` // 提案や照合で、元の枝がどの版だったか
	Refs          []Ref  `json:"refs"`
	Delegation    int    `json:"delegation"` // どの版の委譲で動いているか

	Round       int            `json:"round"`      // 開発担当への依頼の番号
	SuiteRound  int            `json:"suiteRound"` // 受入テスト担当への依頼の番号
	Submitted   int            `json:"submitted"`  // 提出を取り込んだ Round + 1
	Suite       *Suite         `json:"suite"`
	Submissions []Submission   `json:"submissions"`
	Rework      int            `json:"rework"` // 検証の不合格で戻した回数
	ReworkFloor int            `json:"reworkFloor"`
	Floor       map[string]int `json:"floor,omitempty"` // 役割ごとの、人が再試行を認めた時点の試行の通し数
	Feedback    string         `json:"feedback,omitempty"`
	SuiteNote   string         `json:"suiteNote,omitempty"`
	Kit         *Kit           `json:"kit,omitempty"`      // 新しく作って固定した追加検証
	KitRound    int            `json:"kitRound,omitempty"` // 追加検証の作成の依頼の番号
	KitNote     string         `json:"kitNote,omitempty"`
	Guidance    []string       `json:"guidance,omitempty"` // 判断への回答に添えられた説明
	Allowed     []string       `json:"allowed,omitempty"`  // 変更を認めた保護対象。AllowedIn の委譲でだけ効く
	AllowedIn   int            `json:"allowedIn,omitempty"`
	Accepted    *Acceptance    `json:"accepted,omitempty"` // 利用者が受け入れた残存リスク。同じ版・委譲・判断にだけ効く

	Considers []string  `json:"considers,omitempty"` // 確かめ直す候補の題名
	Parallel  *Parallel `json:"parallel,omitempty"`  // 計画のときに照合した、並行する要求

	BenchID string      `json:"benchId,omitempty"` // 試行のベンチマーク
	Halt    string      `json:"halt,omitempty"`    // 試行が完了せずに終わった理由の種類
	Pick    *MethodPick `json:"pick,omitempty"`    // SV が選んだ開発方法と、その根拠

	// Latest に統合する進め方（Flow が FlowLatest）で使うもの。Revision は、統合すると、統合した版になる。
	Flow       string      `json:"flow,omitempty"`
	Criteria   []Criterion `json:"criteria,omitempty"`
	Concerns   []Concern   `json:"concerns,omitempty"`
	Weighed    []Weighing  `json:"weighed,omitempty"`    // 懸念への SV の扱い
	Planned    int         `json:"planned,omitempty"`    // 点検の結果を取り込んだ SuiteRound + 1
	Queued     int64       `json:"queued,omitempty"`     // 統合の順番を待ち始めた時刻
	Trial      *Trial      `json:"trial,omitempty"`      // 検査中の仮統合
	Integrated *Integrated `json:"integrated,omitempty"` // 最後に統合した提出版
	Offered    string      `json:"offered,omitempty"`    // 修正のために担当へ渡した Latest の版
	Conflicts  int         `json:"conflicts,omitempty"`  // Latest との競合で戻した回数
	Clash      *Clash      `json:"clash,omitempty"`
	From       int         `json:"from,omitempty"` // 独立レビューの範囲（版の番号）
	To         int         `json:"to,omitempty"`
	Source     string      `json:"source,omitempty"`   // 取り込む元の枝のコミットか、以前の成果
	Ancestor   string      `json:"ancestor,omitempty"` // 取り込むときに共通の版とみなすコミット。空なら履歴から決める

	Summary     string   `json:"summary"`
	Choices     []Choice `json:"choices"` // 担当が委譲の範囲内で決めたこと
	Unconfirmed []string `json:"unconfirmed"`
	Wait        string   `json:"wait"`            // 待つ理由。Waits の先頭の文章。空なら Waits は使わない
	Waits       []Wait   `json:"waits,omitempty"` // 並行する担当ごとの、待つ理由の全部
	RetryAt     int64    `json:"retryAt,omitempty"`
	Reason      string   `json:"reason"`
	StartedAt   int64    `json:"startedAt"`
	EndedAt     int64    `json:"endedAt,omitempty"`
}

func (r Run) Active() bool {
	return r.Status == Running || r.Status == Waiting || r.Status == Paused
}

// Ref は参照専用の資料。開始時に写しを固定し、開発と検証の全員が同じ版を読む。
type Ref struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"` // git|docs
	Source  string `json:"source"`
	Version string `json:"version"`
}

// RefsKey は参照の組の値。証拠がどの組で得られたかを照合する。
func RefsKey(refs []Ref) string {
	key := ""
	for _, r := range refs {
		key += r.Name + "@" + r.Version + ";"
	}
	return key
}

// Suite は固定した受入テスト。
type Suite struct {
	Round   int      `json:"round"`
	Hash    string   `json:"hash"`
	Command []string `json:"command"`
	Cases   []string `json:"cases"`
	Expect  string   `json:"expect"` // change（変更前は失敗する）|preserve（変更前も通る。振る舞いを保つ変更）
	Summary string   `json:"summary"`
}

type Submission struct {
	Round      int      `json:"round"`
	Revision   string   `json:"revision"`
	Files      []string `json:"files"`
	Summary    string   `json:"summary"`
	Delegation int      `json:"delegation"`
	At         int64    `json:"at"`
	Note       *Note    `json:"note,omitempty"` // 変更の経緯の説明。担当が書かなかった提出と、以前の提出には無い
}

type Choice struct {
	What        string `json:"what"`
	Why         string `json:"why"`
	Alternative string `json:"alternative"`
}

// 直接依頼した処理の役割。
const (
	RoleDevelop = "develop"
	RoleAccept  = "accept"
	RoleReview  = "review"
	RoleAdvise  = "advise"
	RoleJudge   = "judge"  // レビューの指摘を、今回直すかの SV の判断
	RolePick    = "pick"   // 追加検証を使うかの SV の選択
	RoleKit     = "kit"    // 選んだ追加検証の作成
	RoleProbe   = "probe"  // 提出版での追加検証
	RoleBefore  = "before" // 開始版での受入テスト（修正前の失敗を確かめる）
	RoleAfter   = "after"  // 提出版での受入テスト
	RoleFull    = "full"
	RoleGrade   = "grade" // 試行の提出版を、どの方法にも同じ担当と基準で評価する

	RoleWeigh    = "weigh"    // 受入基準の懸念への SV の判断
	RoleLight    = "light"    // Latest に入れる前の軽量検査
	RoleEvaluate = "evaluate" // 統合した版の受入評価
	RoleSort     = "sort"     // 独立レビューの指摘への SV の判断
	RoleInspect  = "inspect"  // 出荷する版での、自動化していない受入基準の再確認
)

// IsAI は、その役割を AI のハーネスが担うか。
func IsAI(role string) bool {
	switch role {
	case RoleDevelop, RoleAccept, RoleReview, RoleAdvise, RoleJudge, RolePick, RoleKit, RoleGrade, RoleWeigh, RoleEvaluate, RoleSort, RoleInspect:
		return true
	}
	return false
}

// 試行の状態。
const (
	AttemptLive      = "live"
	AttemptOK        = "ok"
	AttemptFailed    = "failed"
	AttemptCancelled = "cancelled"
)

type Attempt struct {
	ID          string          `json:"id"`
	RunID       string          `json:"runId"`
	Role        string          `json:"role"`
	Round       int             `json:"round"`
	Try         int             `json:"try"`
	Status      string          `json:"status"`
	Unsure      bool            `json:"unsure"` // 生死を確かめられない。二重に起動せず照合を待つ
	Harness     string          `json:"harness"`
	Model       string          `json:"model"`
	ModelActual string          `json:"modelActual"`
	Effort      string          `json:"effort"`
	SessionID   string          `json:"sessionId"`
	Resumed     bool            `json:"resumed"`
	Revision    string          `json:"revision"`
	Suite       string          `json:"suite,omitempty"`
	About       string          `json:"about,omitempty"` // 判断の対象にしたレビューの証拠か、追加検証の選択の証拠
	Probe       string          `json:"probe,omitempty"` // 動かした追加検証（Probe.ID）
	Delegation  int             `json:"delegation"`
	Unconfined  bool            `json:"unconfined,omitempty"`
	Exposed     bool            `json:"exposed,omitempty"` // 見せない場所の読み取りを制限できないまま動かした
	Usage       *Usage          `json:"usage"`             // 取れなければ nil（未計測）
	CostUSD     *float64        `json:"costUsd"`
	ErrorKind   string          `json:"errorKind,omitempty"`
	Error       string          `json:"error,omitempty"`
	RetryAt     int64           `json:"retryAt,omitempty"`
	Output      json.RawMessage `json:"output,omitempty"`
	Text        string          `json:"text,omitempty"`
	StopAt      int64           `json:"stopAt,omitempty"` // 停止を頼んだ時刻。準備の間に止められて起動しなかったときは、起動をやめた時刻
	Replies     []Reply         `json:"replies,omitempty"`
	StartedAt   int64           `json:"startedAt"`
	EndedAt     int64           `json:"endedAt,omitempty"`
}

// Reply は、応答の途中の質問に利用者が出した答え。ここに記録してから、応答中のハーネスへ渡す。
type Reply struct {
	Ask       string            `json:"ask"`
	Answers   map[string]string `json:"answers"` // nil なら答えずに続ける
	MessageID string            `json:"messageId"`
}

type Usage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
}

func (u Usage) Total() int64 { return u.Input + u.Output + u.CacheRead + u.CacheWrite }

// 証拠の種類と判定。
const (
	EvidenceBefore = "before"
	EvidenceAfter  = "after"
	EvidenceReview = "review"
	EvidenceFull   = "full"
	EvidenceJudge  = "judge" // レビューの指摘への対応の判断
	EvidencePick   = "pick"  // 追加検証を使うかの SV の選択。対象は開始版
	EvidenceProbe  = "probe" // 提出版での追加検証の結果
	EvidenceGrade  = "grade" // 試行の提出版への、共通の評価

	EvidenceLight    = "light"    // 仮統合への軽量検査
	EvidenceEvaluate = "evaluate" // 統合した版の受入評価
	EvidenceSort     = "sort"     // 独立レビューの指摘への SV の扱い
	EvidenceInspect  = "inspect"  // 出荷する版での、受入基準の再確認

	Pass    = "pass"
	Fail    = "fail"
	Unknown = "unknown"
	Found   = "found" // レビューが問題を見つけた。今回直すかは EvidenceJudge が決める
)

// Evidence は、ある版について調べて分かったこと。
type Evidence struct {
	ID         string    `json:"id"`
	RunID      string    `json:"runId"`
	AttemptID  string    `json:"attemptId"`
	Kind       string    `json:"kind"`
	Revision   string    `json:"revision"`
	Suite      string    `json:"suite,omitempty"`
	RefsKey    string    `json:"refsKey"`
	Delegation int       `json:"delegation"`
	Verdict    string    `json:"verdict"`
	Summary    string    `json:"summary"`
	Detail     string    `json:"detail"`
	Findings   []Finding `json:"findings,omitempty"` // この版に残る指摘
	Checks     []Check   `json:"checks,omitempty"`   // 前の版の指摘を確かめた結果
	Calls      []Call    `json:"calls,omitempty"`    // 指摘への対応の判断（judge だけ）
	About      string    `json:"about,omitempty"`    // 判断の対象にしたレビューの証拠（judge）か、追加検証の選択の証拠（probe）
	Probes     []Probe   `json:"probes,omitempty"`   // 選んだ追加検証（pick）か、動かした 1 件（probe）
	Model      string    `json:"model,omitempty"`
	SessionID  string    `json:"sessionId,omitempty"`
	Unconfined bool      `json:"unconfined,omitempty"`
	At         int64     `json:"at"`

	Exits    []int     `json:"exits,omitempty"`    // 出荷の検証の、コマンドごとの終了コード（full）
	Marks    []Mark    `json:"marks,omitempty"`    // 受入の基準ごとの評価（evaluate・inspect）
	Sortings []Sorting `json:"sortings,omitempty"` // 指摘への扱い（sort）
	SuiteBad string    `json:"suiteBad,omitempty"` // 製品ではなく、受入テストの側にある問題
}

// Finding は独立レビューの指摘。レビュー担当は事実を報告し、直す時期は決めない。
type Finding struct {
	ID         string   `json:"id,omitempty"` // 実行の中の番号。版をまたいで同じ指摘を指す
	Title      string   `json:"title"`
	Where      string   `json:"where"`
	Condition  string   `json:"condition,omitempty"`  // 発生条件
	Impact     string   `json:"impact,omitempty"`     // 利用者への影響
	Basis      string   `json:"basis,omitempty"`      // 再現性と根拠
	Acceptance string   `json:"acceptance,omitempty"` // 受入条件との関係
	Touches    []string `json:"touches,omitempty"`    // 起きると確かめた害。追加検証の結果では、想定した害も含む
	Supposed   []string `json:"supposed,omitempty"`   // Touches のうち、この版で起きると確かめていないもの。追加検証を選んだときの想定か、前の版で認めたもの
	State      string   `json:"state,omitempty"`      // 前の版からの指摘なら remains|unknown
	Now        string   `json:"now,omitempty"`        // この版で確かめ直したこと
	Probe      string   `json:"probe,omitempty"`      // 追加検証の結果なら ProbeKey。レビュー担当の報告では空
	Result     string   `json:"result,omitempty"`     // その結果: fail|unknown

	// レビュー担当の重大判定で差し戻していた頃の項目。以前の実行の記録にだけある。
	Severity string `json:"severity,omitempty"` // critical|minor
	Detail   string `json:"detail,omitempty"`
}

// 判断依頼の種類。
const (
	AskStart    = "start"    // 着手してよいか
	AskProposal = "proposal" // 委譲の外にある次の課題を採るか
	AskStuck    = "stuck"    // 自力で進めなくなった
	AskPaths    = "paths"    // 保護した場所を変更した
	AskQuestion = "question" // 担当からの問い
	AskLimit    = "limit"    // 上限に達した・上限を確かめられない
	AskFinding  = "finding"  // レビューの指摘を今回直すか、SV だけでは決められない
	AskConflict = "conflict" // 並行する要求と条件が両立しない
)

// 判断依頼の状態。
const (
	Open     = "open"
	Answered = "answered"
	Void     = "cancelled"
	Kept     = "kept" // 後続候補。答えなくても何も待たせず、利用者が採るまで始めない
)

type Decision struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	RequestID   string    `json:"requestId"`
	IssueID     string    `json:"issueId"`
	RunID       string    `json:"runId"`
	Role        string    `json:"role,omitempty"`
	Question    string    `json:"question"`
	Why         string    `json:"why"`         // 今必要な理由
	Recommend   string    `json:"recommend"`   // 推奨する選択肢。空なら推奨は無い
	Reason      string    `json:"reason"`      // 推奨の根拠
	Alternative string    `json:"alternative"` // 別の案が優れる条件
	Impact      string    `json:"impact"`      // 影響する範囲
	Options     []Option  `json:"options"`
	Proposal    *Proposal `json:"proposal,omitempty"`
	Paths       []string  `json:"paths,omitempty"`
	Revision    string    `json:"revision"` // 対象の版
	Delegation  int       `json:"delegation"`
	Evidence    string    `json:"evidence,omitempty"`   // 根拠にした判断の証拠
	Finding     string    `json:"finding,omitempty"`    // 対象の指摘（Finding.ID）
	FindingKey  string    `json:"findingKey,omitempty"` // 同じ指摘を後続候補に重ねないための値
	Adopted     string    `json:"adopted,omitempty"`    // 採用して作った課題
	Other       string    `json:"other,omitempty"`      // 条件が両立しない相手の要求（conflict だけ）
	Flaw        string    `json:"flaw,omitempty"`       // 直すかを尋ねている問題（Flaw.ID）
	Origin      string    `json:"origin,omitempty"`     // 提案の出どころ（ProposalOrigin）
	NotifiedAt  int64     `json:"notifiedAt,omitempty"` // ブラウザ通知で知らせた時刻。通知は承認にならない
	Status      string    `json:"status"`
	Answer      string    `json:"answer"`
	Note        string    `json:"note"`
	VoidReason  string    `json:"voidReason,omitempty"`
	CreatedAt   int64     `json:"createdAt"`
	EndedAt     int64     `json:"endedAt,omitempty"`
}

type Option struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Effect string `json:"effect"`
}

type Proposal struct {
	Title      string `json:"title"`
	Body       string `json:"body"`
	Acceptance string `json:"acceptance"`
	Size       string `json:"size"`
	Why        string `json:"why"`

	// SV が提案の前に確かめたこと。以前の提案には無い。
	Reason      string `json:"reason,omitempty"`      // 採用の理由（現行版での価値と、独立した仕事にする費用）
	Skip        string `json:"skip,omitempty"`        // 見送りの影響
	Checked     string `json:"checked,omitempty"`     // 確認済みの範囲と対象の版
	Unconfirmed string `json:"unconfirmed,omitempty"` // 根拠が足りず、確かめられていないこと
	Standing    string `json:"standing,omitempty"`
	Need        string `json:"need,omitempty"` // 必要性: high|normal|low
}

// Candidate は出荷候補。版・参照・検査の設定の組を固定し、その組について 1 度だけフル検査する。
type Candidate struct {
	ID        string          `json:"id"`
	Key       string          `json:"key"`
	Base      string          `json:"base"`
	Revision  string          `json:"revision"`
	Issues    []CandidateItem `json:"issues"`
	Refs      []Ref           `json:"refs"`
	Check     CandidateCheck  `json:"check"`
	RunID     string          `json:"runId"`
	Status    string          `json:"status"` // checking|passed|failed
	Stale     string          `json:"stale"`  // 対象か参照が変わった理由。空なら最新
	Published bool            `json:"published"`
	CreatedAt int64           `json:"createdAt"`
	EndedAt   int64           `json:"endedAt,omitempty"`

	Version int  `json:"version,omitempty"` // 固定した Latest の版の番号。空なら、成果を集めて作っていた頃の候補
	Auto    bool `json:"auto,omitempty"`    // Flywheel が選んで始めた

	LandWait string `json:"landWait,omitempty"` // 合格したが、枝へ反映できずに待っている理由
}

// CandidateCheck は、候補を作った時点の検査の設定。後で設定が変わっても、この内容で検査する。
type CandidateCheck struct {
	Command string `json:"command"` // 設定した検査。空なら受入テストだけ
	Network bool   `json:"network"`
	Refs    string `json:"refs,omitempty"` // 参照資料の版（RefsKey）。候補では Refs に持つので空。Inputs で比べる
}

// Inputs は、候補を検証したときの検査の設定と参照資料。
func (c Candidate) Inputs() CandidateCheck {
	return CandidateCheck{Command: c.Check.Command, Network: c.Check.Network, Refs: RefsKey(c.Refs)}
}

// Inputs は、参照資料の版が refs のいま検証するときの、検査の設定と参照資料。前の合格と不合格は、これが同じ間だけ使う。
func (s Settings) Inputs(refs string) CandidateCheck {
	return CandidateCheck{Command: s.FullCheck, Network: s.CheckNetwork, Refs: refs}
}

type CandidateItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Revision string `json:"revision"`
	Suite    string `json:"suite"`
	Version  int    `json:"version,omitempty"` // 受入に合格した版の番号
	RunID    string `json:"runId,omitempty"`   // 合格した実行。課題をやり直しても、検証の対象は変わらない
}

// Message は相談の発言。権限は変えない。
type Message struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // 話題の種類: ""（全体）|request|issue|decision|improve
	TargetID string `json:"targetId"`
	Role     string `json:"role"` // user|ai
	Text     string `json:"text"`
	Draft    *Draft `json:"draft,omitempty"` // 依頼の下書き。利用者が送るまで何も始まらない
	Status   string `json:"status"`          // pending|answered|failed（利用者の発言だけ）。依頼なら ordered
	Cause    string `json:"cause,omitempty"` // 応答を得られなかった理由の種類
	Reason   string `json:"reason,omitempty"`
	At       int64  `json:"at"`

	// ConversationID は、会話の最初の発言の ID。空なら、会話を分ける前の版の相談で、ハーネスの会話には結び付いていない。
	ConversationID string `json:"conversationId,omitempty"`
	Carry          bool   `json:"carry,omitempty"`  // 会話の最初の発言で、分ける前の相談を引き継ぐ
	Answer         bool   `json:"answer,omitempty"` // 応答の途中の質問への答え。新しい発言ではない

	Order   *Order  `json:"order,omitempty"`   // 利用者が会話から出した依頼。ハーネスの会話には渡さない
	Report  *Report `json:"report,omitempty"`  // その結果
	Change  *Change `json:"change,omitempty"`  // 開発方法・指示文・業務知識の変更案。利用者が採用するまで変わらない
	Ordered string  `json:"ordered,omitempty"` // この発言の下書きから出した依頼の発言。1 つの下書きからは 1 度だけ依頼できる
}

// StatusOrdered は、相談ではなく依頼として受けた発言。応答は待たない。
const StatusOrdered = "ordered"

// 応答を得られなかった理由の種類。
const (
	CauseSession = "session" // 前の会話を再開できない。発言は実行していない
	CauseUnsent  = "unsent"  // 発言が届いていない
	CauseRefused = "refused" // 利用上限やログインのため、断られた
	CauseUnsure  = "unsure"  // 届いた可能性がある
	CauseUnused  = "unused"  // 質問への答えを伝える前に、質問か応答が終わった
)

// Thread は、この発言を渡す会話の ID。
func (m Message) Thread() string {
	if m.ConversationID == "" {
		return m.ID
	}
	return m.ConversationID
}

type Event struct {
	Seq       int64  `json:"seq"`
	Kind      string `json:"kind"`
	Actor     string `json:"actor"` // user|sv|flywheel
	RequestID string `json:"requestId,omitempty"`
	IssueID   string `json:"issueId,omitempty"`
	RunID     string `json:"runId,omitempty"`
	Text      string `json:"text"`
	At        int64  `json:"at"`
}

// Settings はワークスペースの設定。
type Settings struct {
	Revision        int         `json:"revision"`
	Mode            string      `json:"mode"` // auto（任せる）|careful（着手のたびに確かめる）
	Paused          bool        `json:"paused"`
	PausedAt        int64       `json:"pausedAt,omitempty"`
	Method          string      `json:"method"`
	Branch          string      `json:"branch"`
	FullCheck       string      `json:"fullCheck"`       // 出荷候補に加える検査のコマンド
	CheckNetwork    bool        `json:"checkNetwork"`    // 検査に外部への通信を許す
	AllowUnconfined bool        `json:"allowUnconfined"` // OS の制限を掛けられない環境でも検査を動かす
	Refs            []RefSource `json:"refs"`
	Seen            int64       `json:"seen"` // 確認済みにしたイベントの番号
	SeenAt          int64       `json:"seenAt,omitempty"`

	AutoProposals *AutoProposals `json:"autoProposals,omitempty"` // 無ければ初期値。読むときは Auto を使う
	ChooseMethod  *bool          `json:"chooseMethod,omitempty"`  // 開発方法を SV が選ぶ。無ければ選ばない。読むときは Chooses を使う

	Integration string   `json:"integration,omitempty"` // FlowLatest なら、これから始める課題を Latest に統合する。空なら以前の進め方
	LightCheck  *string  `json:"lightCheck,omitempty"`  // Latest に入れる前の軽量検査のコマンド。空なら、決まるまで変更を統合しない
	Reflect     *Reflect `json:"reflect,omitempty"`     // ローカルの枝への自動反映の許可。無ければ反映しない
}

type RefSource struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Method は開発方法。実行の開始時に、指示文を含む内容全体の版を固定する。
type Method struct {
	Version  string            `json:"version"`
	Name     string            `json:"name" yaml:"name"`
	Title    string            `json:"title" yaml:"title"`
	Purpose  string            `json:"purpose" yaml:"purpose"`
	Develop  Agent             `json:"develop" yaml:"develop"`
	Accept   Agent             `json:"accept" yaml:"accept"`
	Review   Agent             `json:"review" yaml:"review"`
	Advise   Agent             `json:"advise" yaml:"advise"`
	Rework   int               `json:"rework" yaml:"rework"`                     // 人に戻すまでの差し戻しの回数
	Verify   string            `json:"verify,omitempty" yaml:"verify,omitempty"` // 必須の検証に加える検証の選び方（VerifyBySV）。空なら加えない
	Judge    string            `json:"judge,omitempty" yaml:"-"`                 // レビューの指摘の扱いを固定する版。空なら、重大判定で差し戻していた頃の版
	Prompts  map[string]string `json:"prompts" yaml:"-"`
	Recorded int64             `json:"recorded" yaml:"-"`
}

type Agent struct {
	Harness string `json:"harness" yaml:"harness"`
	Model   string `json:"model" yaml:"model"`
	Effort  string `json:"effort" yaml:"effort"`
	Minutes int    `json:"minutes" yaml:"minutes"`
}

func (m Method) Agent(role string) Agent {
	switch role {
	case RoleDevelop:
		return m.Develop
	case RoleAccept, RoleKit, RoleEvaluate, RoleInspect:
		return m.Accept
	case RoleReview:
		return m.Review
	}
	return m.Advise
}

// Light は、軽量検査のコマンド。空なら設定が無い。
func (s Settings) Light() string {
	if s.LightCheck == nil {
		return ""
	}
	return *s.LightCheck
}
