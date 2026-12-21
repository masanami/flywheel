package core

// このファイルは J5（検証）の本体（親要件チケット #98 §J5 検証・§失敗・差し戻しの上限。
// 決定 M3P17・M3P18・M3P19・M3P39・M3P42）を持つ。
//
// 1 件の流れ:
//
//	① 課題・承認済みの計画・直前の委譲の run と成果物を読む
//	② 成果物に PR があれば、その PR のチェックを取得する（GET だけ）。完了していないものが
//	   1 つでもあれば J5 を起動せず、課題の状態と版を変えずに waiting_external として返す。
//	   ただし統合先を使う課題のタスクの検証は待たずに起動する（main へ入れる前に 1 回だけ待つ）。
//	   PR が無ければ CI を調べず、入力に PR が無いことを書く
//	③ 上流の最新の状態と、②で得た head の差分を取得し、その head を取り出した一時の worktree を
//	   作業ディレクトリにして J5 を起動する（judgment_j5_head.go。worktree は終わったら消す）
//	④ 出力を検査し（不正なら run を invalid_output にして課題は変えない）、判定を M1 の
//	   verify（T8〜T10）へ経路 invoker・原因の run の ID つきで写す
//
// CI の完了の判定規則（checkCompleted）は core が持つ。取得と正規化は UpstreamCheckSource
// （internal/adapters/github）が担う。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// NotStartedWaitingExternal は、直前の委譲の成果物の PR のチェックが完了していないため J5 を
// 起動しなかったことを表す（M3P42）。`cycle` の not_started の閉集合（NotStartedReasonValues）に含まれる。
const NotStartedWaitingExternal NotStartedReason = "waiting_external"

// --- J5 の出力スキーマ・検査 ---

type j5RawOutput struct {
	Verdict            string                    `json:"verdict"`
	Reason             *string                   `json:"reason"`
	Feedback           *string                   `json:"feedback"`
	Question           *string                   `json:"question"`
	QuestionTitle      json.RawMessage           `json:"question_title,omitempty"`
	Actual             *[]StageActual            `json:"actual"`
	DeferredConditions *[]j5RawDeferredCondition `json:"deferred_conditions"`
	// ConflictOverriddenFrom は core がコンフリクトの PR のために判定を not_met へ置き換えたときだけ付く、J5 の元の判定
	// （met・uncertain・not_met）。J5 自身の出力には無い（schema に無い）。
	ConflictOverriddenFrom *string `json:"conflict_overridden_from"`
	// Requality は core が J5 を呼ばずに、品質ゲートを回し直させるために書いた出力のときだけ付く（#1535。J5 自身の出力には無い）。
	Requality *j5RawRequality `json:"requality"`
	// CompletionBrief は完了確認の本文（#1576）。使えるかは判定の検査と別に parseCompletionBrief で確かめる。
	CompletionBrief json.RawMessage `json:"completion_brief"`
}

// j5RawDeferredCondition は J5 の出力の条件ごとの判定のうち、区分（J5ConditionStatus）を付けた
// 条件 1 件（#451）。
type j5RawDeferredCondition struct {
	Condition string `json:"condition"`
	Status    string `json:"status"`
}

// J5DeferredCondition は検査を通った、区分を付けた条件 1 件。
type J5DeferredCondition struct {
	Condition string
	Status    J5ConditionStatus
}

// MaxJ5DeferredConditions は J5 の出力の deferred_conditions の個数の上限。
const MaxJ5DeferredConditions = 20

// maxJ5DeferredConditionRunes は区分を付けた条件 1 件の文字数の上限。
const maxJ5DeferredConditionRunes = 2000

// J5HumanActionHoldPreamble は、達成条件の残りが人の操作の後でしか満たせない条件を含むときに
// 置く保留の問いの前置き（#451）。続けて該当の条件を 1 行ずつ並べる。
const J5HumanActionHoldPreamble = "達成条件のうち、人の操作の後でしか満たせない条件が残っています（ほかの条件は満たしています）。次の操作を終えたら回答してください。回答すると達成の確認をやり直します。"

// J5NoReleaseHoldPreamble は、達成条件の残りに「本番反映で満たされる見込み」の条件があるのに、その課題に
// 待っている本番反映（未承認か承認済みで未実行の release）が無いときに置く保留の問いの前置き（#466）。続けて該当の条件を
// 1 行ずつ並べる。完了確認待ちへ進めても、承認で本番反映されるものが無く条件は満たされないまま残る。
const J5NoReleaseHoldPreamble = "main マージが無いので条件を満たせない状態です。達成条件のうち、main マージで満たされる見込みの条件が残っていますが、この課題には承認待ち、または承認済みでまだ実行していない main マージがありません（ほかの条件は満たしています）。次のどれかを回答してください: 「マージ済み」（PR は既定ブランチへ取り込み済み）・「PR が無い」（main マージする PR がまだ無い）・「条件が不要」（その条件は要らない）。回答すると達成の確認をやり直します。"

// j5ValidatedOutput は検査を通った J5 の出力。
type j5ValidatedOutput struct {
	Verdict       J5Verdict
	Reason        string
	Feedback      *string
	Question      *string
	QuestionTitle string
	// Actual は検査済みの実物（無い・0 個は nil）。
	Actual []StageActual
	// Deferred は区分を付けた条件（無い・0 個は nil）。判定（Verdict）はこれを除いた残りの条件で
	// 決まっている。区分の無い旧い出力では nil で、今までどおりに扱う。
	Deferred []J5DeferredCondition
	// ConflictOverriddenFrom は core がコンフリクトの PR のために not_met へ置き換えた出力のときだけ、J5 の元の判定。
	// 空でなければ、差し戻しの上限（decideRework）にも発生（verification_not_met）にも数えない。
	ConflictOverriddenFrom string
	// Requality は core が J5 を呼ばずに、品質ゲートを回し直させるために書いた not_met の出力のときだけ非 nil（#1535）。
	// 差し戻しの上限（decideRework）にも発生（verification_not_met）にも数えない。
	Requality *J5Requality
	// CompletionBrief は出力の completion_brief の生の値（無ければ空）。完了確認待ちへ進む遷移だけが使う。
	CompletionBrief json.RawMessage
}

// conditionsWith は Deferred のうち区分が st の条件の文字列を、出力の順に返す。
func (v *j5ValidatedOutput) conditionsWith(st J5ConditionStatus) []string {
	var out []string
	for _, d := range v.Deferred {
		if d.Status == st {
			out = append(out, d.Condition)
		}
	}
	return out
}

// awaitsHumanAction は、区分の無い条件がすべて満たされ（met）、残りに人の操作の後でしか満たせない
// 条件が 1 つでもあるか（#451）。このときは完了確認待ちへ進めず、進行中にも戻さず、人間待ちの
// 保留へ置く。区分の無い未達・不確かが混じるとき（not_met・uncertain）は今までどおりに扱う。
func (v *j5ValidatedOutput) awaitsHumanAction() bool {
	return v.Verdict == J5VerdictMet && len(v.conditionsWith(J5ConditionAfterHumanAction)) > 0
}

// humanActionHoldQuestion は awaitsHumanAction のときの保留の問い。
func (v *j5ValidatedOutput) humanActionHoldQuestion() string {
	return holdQuestion(J5HumanActionHoldPreamble, v.conditionsWith(J5ConditionAfterHumanAction))
}

// checksPendingRelease は、写すときに課題の待っている本番反映（未承認か承認済みで未実行の release）の有無を確かめる必要が
// あるか（#466）。区分の無い条件がすべて満たされ（met）、残りに本番反映で満たされる見込みの条件があるとき。
func (v *j5ValidatedOutput) checksPendingRelease() bool {
	return v.Verdict == J5VerdictMet && len(v.conditionsWith(J5ConditionAfterRelease)) > 0
}

// holdsForNoRelease は、本番反映で満たされる見込みの条件が残るのに待っている本番反映が無く、完了確認待ちへ
// 進めても満たされないまま残るか。noRelease は課題に待っている本番反映が無いこと。
func (v *j5ValidatedOutput) holdsForNoRelease(noRelease bool) bool {
	return noRelease && v.checksPendingRelease()
}

// heldByDeferred は、区分を付けた条件のために完了確認待ちへ進めず保留へ置くか。
func (v *j5ValidatedOutput) heldByDeferred(noRelease bool) bool {
	return v.awaitsHumanAction() || v.holdsForNoRelease(noRelease)
}

// deferredHoldQuestion は heldByDeferred のときの保留の問い。人の操作の後でしか満たせない条件と、
// 本番反映が無くて満たせない条件が両方あれば、1 つの問いに続けて書く（回答の往復を 1 回にする）。
func (v *j5ValidatedOutput) deferredHoldQuestion(noRelease bool) string {
	var parts []string
	if v.awaitsHumanAction() {
		parts = append(parts, v.humanActionHoldQuestion())
	}
	if v.holdsForNoRelease(noRelease) {
		parts = append(parts, holdQuestion(J5NoReleaseHoldPreamble, v.conditionsWith(J5ConditionAfterRelease)))
	}
	return strings.Join(parts, "\n")
}

// holdQuestion は前置きに、条件を 1 行ずつ並べた問い。
func holdQuestion(preamble string, conds []string) string {
	var b strings.Builder
	b.WriteString(preamble)
	for _, c := range conds {
		b.WriteString("\n- " + c)
	}
	return b.String()
}

// j5OutputSchema は J5 の `--json-schema` に渡すスキーマ（§IF / API「判断点の出力」の J5 の行）。
// 閉集合の値は J5VerdictValues から作る。
func j5OutputSchema() []byte { return j5OutputSchemaForExpected(0) }

func j5OutputSchemaForExpected(expectedCount int) []byte {
	verdicts := make([]string, 0, len(J5VerdictValues))
	for _, v := range J5VerdictValues {
		verdicts = append(verdicts, string(v))
	}
	statuses := make([]string, 0, len(J5ConditionStatusValues))
	for _, v := range J5ConditionStatusValues {
		statuses = append(statuses, string(v))
	}
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"verdict":        map[string]any{"type": "string", "enum": verdicts},
			"reason":         map[string]any{"type": "string"},
			"feedback":       map[string]any{"type": []string{"string", "null"}, "description": "not_met のときは差し戻しの指摘を返す。"},
			"question_title": questionTitleSchema(),
			"question":       map[string]any{"type": []string{"string", "null"}, "description": "uncertain のときは具体的な問いを返す。"},
			"actual": map[string]any{
				"type":     []string{"array", "null"},
				"maxItems": MaxActual,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"scene": map[string]any{"type": "string", "minLength": 1, "maxLength": MaxStageRunes},
						"after": map[string]any{"type": "string", "minLength": 1, "maxLength": MaxStageRunes},
					},
					"required":             []string{"scene", "after"},
					"additionalProperties": false,
				},
			},
			"completion_brief": completionBriefSchema(),
			"deferred_conditions": map[string]any{
				"type":     []string{"array", "null"},
				"maxItems": MaxJ5DeferredConditions,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"condition": map[string]any{"type": "string"},
						"status":    map[string]any{"type": "string", "enum": statuses},
					},
					"required":             []string{"condition", "status"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"verdict", "reason"},
		"additionalProperties": false,
	}
	schema["allOf"] = []any{
		j5SchemaForVerdict(J5VerdictNotMet, "feedback"),
		j5SchemaForVerdict(J5VerdictUncertain, "question"),
	}
	// 実物を使う課題の検証だけ、入力の予想数を型にも反映する。
	// Codex の転送用 strict schema では条件式を省くが、元の schema と core の
	// 再検査で強制する。人の操作など、区分を持つ判定は既存の写像で判断する。
	if expectedCount > 0 {
		actual := schema["properties"].(map[string]any)["actual"].(map[string]any)
		actual["description"] = fmt.Sprintf("met の場合は予想の例と同じ順に確認済みの実物を %d 件返す。確かめられなければ uncertain と問いを返す。", expectedCount)
		schema["if"] = map[string]any{"properties": map[string]any{
			"verdict": map[string]any{"const": string(J5VerdictMet)},
			"deferred_conditions": map[string]any{"anyOf": []any{
				map[string]any{"type": "null"},
				map[string]any{"type": "array", "maxItems": 0},
			}},
		}}
		schema["then"] = map[string]any{
			"required": []string{"actual"},
			"properties": map[string]any{"actual": map[string]any{
				"type": "array", "minItems": expectedCount, "maxItems": expectedCount,
			}},
		}
	}
	b, _ := json.Marshal(schema)
	return b
}

// j5SchemaForVerdict requires the explanation field when its verdict is chosen.
func j5SchemaForVerdict(verdict J5Verdict, field string) map[string]any {
	return map[string]any{
		"if": map[string]any{"properties": map[string]any{"verdict": map[string]any{"const": string(verdict)}}},
		"then": map[string]any{
			"required":   []string{field},
			"properties": map[string]any{field: map[string]any{"type": "string", "minLength": 1}},
		},
	}
}

// validateJ5Output は J5 の出力を検査する。閉集合の外の判定・理由の欠落・
// 判定が not_met なのに差し戻しの指摘が無い／空・判定が uncertain なのに問いが無い／空は ok=false。
func validateJ5Output(data []byte) (*j5ValidatedOutput, bool) {
	v, problem := inspectJ5Output(data)
	return v, problem == ""
}

// inspectJ5Output supplies a deterministic diagnosis for corrective output.
func inspectJ5Output(data []byte) (*j5ValidatedOutput, string) {
	var raw j5RawOutput
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, "JSON が解釈できない、または型が違う"
	}
	verdict := J5Verdict(raw.Verdict)
	switch verdict {
	case J5VerdictMet, J5VerdictNotMet, J5VerdictUncertain:
	default:
		return nil, "verdict が met / not_met / uncertain のいずれでもない"
	}
	if raw.Reason == nil {
		return nil, "reason が欠けている"
	}
	blank := func(p *string) bool { return p == nil || strings.TrimSpace(*p) == "" }
	if verdict == J5VerdictNotMet && blank(raw.Feedback) {
		return nil, "not_met の feedback が欠けている、または空白"
	}
	if verdict == J5VerdictUncertain && blank(raw.Question) {
		return nil, "uncertain の question が欠けている、または空白"
	}
	var actual []StageActual
	if raw.Actual != nil {
		n, err := NormalizeActual(*raw.Actual)
		if err != nil {
			return nil, "actual の項目・文字数・件数が不正"
		}
		actual = n
	}
	deferred, ok := validateJ5DeferredConditions(raw.DeferredConditions)
	if !ok {
		return nil, "deferred_conditions の項目・区分・件数が不正"
	}
	out := &j5ValidatedOutput{Verdict: verdict, Reason: *raw.Reason, Feedback: raw.Feedback, QuestionTitle: decodedQuestionTitle(raw.QuestionTitle), Question: raw.Question, Actual: actual, Deferred: deferred, CompletionBrief: raw.CompletionBrief}
	if raw.ConflictOverriddenFrom != nil {
		out.ConflictOverriddenFrom = *raw.ConflictOverriddenFrom
	}
	if raw.Requality != nil {
		out.Requality = &J5Requality{RecordCommit: raw.Requality.RecordCommit, Head: raw.Requality.Head}
	}
	return out, ""
}

// validateJ5DeferredConditions は deferred_conditions を検査する。無い・null・0 個は nil。
// 個数の上限超え・閉集合の外の区分・空白だけか長すぎる条件は ok=false。条件の前後の空白は除く。
func validateJ5DeferredConditions(raw *[]j5RawDeferredCondition) ([]J5DeferredCondition, bool) {
	if raw == nil || len(*raw) == 0 {
		return nil, true
	}
	if len(*raw) > MaxJ5DeferredConditions {
		return nil, false
	}
	out := make([]J5DeferredCondition, 0, len(*raw))
	for _, d := range *raw {
		st := J5ConditionStatus(d.Status)
		switch st {
		case J5ConditionAfterRelease, J5ConditionAfterHumanAction:
		default:
			return nil, false
		}
		c := strings.TrimSpace(d.Condition)
		if c == "" || utf8.RuneCountInString(c) > maxJ5DeferredConditionRunes {
			return nil, false
		}
		out = append(out, J5DeferredCondition{Condition: c, Status: st})
	}
	return out, true
}

// --- CI の判定規則 ---

// checkCompleted はチェック 1 件が完了しているか。完了していないのは、まだ実行中・待機中・
// 状態が未確定のもの。
func checkCompleted(c UpstreamCheck) bool {
	if c.Status == UpstreamCheckStatusLegacy {
		// 旧式のコミットステータスは、結果が確定していれば完了（pending・未知の値は完了していない）。
		switch c.Conclusion {
		case "success", "failure", "error":
			return true
		}
		return false
	}
	return c.Status == "completed"
}

// pendingPullRequestURL は prs のうち、完了していないチェックを持つ PR の URL（最初の 1 件）を返す。
// 待つのは open かマージ済みの PR だけ（閉じられた未マージの PR のチェックは待たない）。
// 無ければ ""。チェックが 1 件も無い PR は待たない（CI が無い）。
func pendingPullRequestURL(prs []UpstreamPullRequestChecks) string {
	for _, pr := range prs {
		if pr.State != string(artifactStateOpen) && pr.State != string(artifactStateMerged) {
			continue
		}
		for _, c := range pr.Checks {
			if !checkCompleted(c) {
				return pr.URL
			}
		}
	}
	return ""
}

// parsePullRequestURL は PR の URL（https://<host>/<owner>/<repo>/pull/<n>）を repo と番号へ分ける。
func parsePullRequestURL(raw string) (repo string, number int, ok bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", 0, false
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) != 4 || segs[2] != "pull" || segs[0] == "" || segs[1] == "" {
		return "", 0, false
	}
	n, err := strconv.Atoi(segs[3])
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return segs[0] + "/" + segs[1], n, true
}

// fetchPullRequestChecks は成果物の PR（run_artifact の kind が pr の行）のチェックを取得する。
func fetchPullRequestChecks(ctx context.Context, src UpstreamCheckSource, artifacts []runArtifactRow) ([]UpstreamPullRequestChecks, error) {
	var out []UpstreamPullRequestChecks
	for _, a := range artifacts {
		if a.Kind != artifactKindPR {
			continue
		}
		repo, n, ok := parsePullRequestURL(a.Ref)
		if !ok {
			return nil, fmt.Errorf("core: malformed pull request url %q", a.Ref)
		}
		pr, err := src.GetPullRequestChecks(ctx, repo, n)
		if err != nil {
			return nil, fmt.Errorf("core: fetch checks of %s: %w", a.Ref, err)
		}
		out = append(out, pr)
	}
	return out, nil
}

// --- J5 の対象と入力 ---

// j5Context は 1 件の検証の前に読む、課題と承認済みの計画と直前の委譲の事実。
type j5Context struct {
	Challenge Challenge
	Plan      approvedPlan
	Holds     []Hold
	// Rejections は完了確認での差し戻しの理由（古い順。無ければ空）。
	Rejections   []CompletionRejection
	Binding      *sourceBinding
	LastDelegate *runRow
	Artifacts    []runArtifactRow
	// Task は完了の検証の対象のタスク（課題のタスクのうち verifying のものがちょうど 1 個のとき。それ以外は nil）。
	Task *Task
	// Facts は検証するタスクの契約の実行（最後の 1 件）の facts の記録（無ければ nil）。
	Facts map[string]string
	// TaskScope は、統合先を使う課題のタスク 1 個の検証（タスクの単位の J5）のときの、検証の対象（無ければ nil）。
	TaskScope *j5TaskScope
	// SplitConditions は、タスクの検証のとき、スーパーバイザーの手 split_followup がフォローアップへ回した条件の文（判定から外す）。無ければ空。
	SplitConditions []string
	// ChallengeScope は、統合先を使う、検証中の課題の課題の単位の確かめのときの、確かめの入力（無ければ nil）。
	ChallengeScope *j5ChallengeScope
	// Quality は検証するタスクの契約の実行の、フローの品質ゲートの記録（課題の単位の確かめ・タスクが無いとき・実行が無いときは nil）。
	Quality *j5QualityRecord
	// LinuxCI は検証するタスクの契約の実行の、フローの Linux の CI の記録（Quality と同じ条件で、無ければ nil）。
	LinuxCI *j5LinuxCIRecord
	// Promotion は課題の単位の確かめの、上げる依頼の昇格前の検査の記録（それ以外・上げる依頼の実行が無いときは nil）。
	Promotion *j5PromotionRecord
	// ArtifactDescriptionRead は、成果物の説明文（PR の本文）を 1 件でも取得できたか（form: cli の委譲の報告の出どころを決める）。
	ArtifactDescriptionRead bool
}

// j5LastDelegateRunQuery は、完了の検証が読む最後の委譲の実行（課題の単位は課題の最後、タスクの単位はそのタスクの最後の成果物を持つもの）を選ぶ問い合わせ。
// 変化の無かった確認の印付きの行（束の行を含む）は選ばないので、確認をまとめる前と後で選ばれる実行は変わらない。
func j5LastDelegateRunQuery(cid int64, taskID *int64) (string, []any) {
	if taskID != nil {
		// タスクの単位では、そのタスクの最後の委譲の実行のうち成果物を持つもの（取り込みの読み。後の読みは成果物を取り込み直さない）。
		return `SELECT id FROM run WHERE challenge_id = ? AND task_id = ? AND kind IN (?, ?) AND operation_id IS NULL AND observation_unchanged = 0
				ORDER BY EXISTS (SELECT 1 FROM run_artifact a WHERE a.run_id = run.id) DESC, id DESC LIMIT 1`,
			[]any{cid, *taskID, string(runKindDelegate), string(runKindContract)}
	}
	return `SELECT id FROM run WHERE challenge_id = ? AND kind IN (?, ?) AND operation_id IS NULL AND budget_bucket <> 'spec' AND observation_unchanged = 0 ORDER BY id DESC LIMIT 1`,
		[]any{cid, string(runKindDelegate), string(runKindContract)}
}

func (s *Store) loadJ5Context(ctx context.Context, ch Challenge) (*j5Context, error) {
	return s.loadJ5ContextFor(ctx, ch, nil)
}

// loadJ5ContextFor は loadJ5Context の、検証するタスクを指定する版。taskID が非 nil なら、そのタスクの単位の検証の文脈
// （そのタスクの最後の委譲の実行とその成果物。ほかのタスクのものは入れない）を読む。そのタスクが検証の対象でなくなっていれば
// ErrInvalidTransition。
func (s *Store) loadJ5ContextFor(ctx context.Context, ch Challenge, taskID *int64) (*j5Context, error) {
	cid, ok := parseChallengeID(ch.ID)
	if !ok {
		return nil, ErrNotFound
	}
	vc := &j5Context{Challenge: ch}
	var planOK, notEligible bool
	var unavailable error
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		p, gap, detail, err := lookupApprovedPlan(ctx, tx, cid)
		if err != nil {
			return err
		}
		ok := gap == planGapNone
		if gap != planGapNone && gap != planGapNoApproval {
			unavailable = &planUnavailableError{Detail: detail}
		}
		vc.Plan, planOK = p, ok
		if !ok {
			return nil
		}
		if vc.Holds, err = loadHolds(ctx, tx, cid); err != nil {
			return err
		}
		if vc.Rejections, err = loadCompletionRejections(ctx, tx, cid); err != nil {
			return err
		}
		if vc.Binding, err = loadSourceBindingByChallengeID(ctx, tx, cid); err != nil {
			return err
		}
		if taskID != nil {
			scope, err := loadJ5TaskScope(ctx, tx, cid, *taskID)
			if err != nil {
				return err
			}
			if scope == nil {
				notEligible = true
				return nil
			}
			vc.TaskScope, vc.Task = scope, &scope.Task
			if vc.SplitConditions, err = splitConditionsForTask(ctx, tx, cid, *taskID); err != nil {
				return err
			}
		} else {
			if vc.Task, err = loadVerifyingTask(ctx, tx, cid); err != nil {
				return err
			}
			if ch.Status == StatusVerifying {
				if vc.ChallengeScope, err = loadJ5ChallengeScope(ctx, tx, cid); err != nil {
					return err
				}
			}
		}
		if vc.ChallengeScope != nil {
			// 課題の単位の確かめは、タスクごとの検証をやり直さず、上げる依頼の facts を読む。
			vc.Task, vc.Facts = nil, vc.ChallengeScope.Facts
		} else if vc.Facts, err = loadTaskContractFacts(ctx, tx, cid, vc.Task); err != nil {
			return err
		}
		if vc.Quality, err = loadJ5QualityRecord(ctx, tx, cid, vc.Task); err != nil {
			return err
		}
		if vc.LinuxCI, err = loadJ5LinuxCIRecord(ctx, tx, cid, vc.Task, vc.ChallengeScope != nil); err != nil {
			return err
		}
		var lastID int64
		lastQ, lastArgs := j5LastDelegateRunQuery(cid, taskID)
		if vc.ChallengeScope != nil {
			// 課題の単位の確かめでは、上げる依頼が用意した実物（反映の操作の成果物）を読む: 上げる依頼の実行（run.reflect の印）のうち、PR の成果物を取り込んだ最後のもの
			// （上げる依頼が取り消された後〔完了から戻した後〕も、取り込んだ成果物は残る）。
			lastQ = `SELECT id FROM run WHERE challenge_id = ? AND reflect = 1 AND EXISTS (SELECT 1 FROM run_artifact a WHERE a.run_id = run.id AND a.kind = ?) ORDER BY id DESC LIMIT 1`
			lastArgs = []any{cid, string(artifactKindPR)}
		}
		qerr := tx.QueryRowContext(ctx, lastQ, lastArgs...).Scan(&lastID)
		if errors.Is(qerr, sql.ErrNoRows) {
			return nil
		}
		if qerr != nil {
			return qerr
		}
		if vc.ChallengeScope != nil {
			if vc.Promotion, err = loadJ5PromotionRecord(ctx, tx, lastID); err != nil {
				return err
			}
		}
		if vc.LastDelegate, err = loadRunByID(ctx, tx, lastID); err != nil {
			return err
		}
		vc.Artifacts, err = listRunArtifacts(ctx, tx, lastID)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	if !planOK {
		if unavailable != nil {
			return nil, unavailable
		}
		return nil, fmt.Errorf("%w: the challenge has no approved plan", ErrValidation)
	}
	if notEligible {
		return nil, ErrInvalidTransition
	}
	return vc, nil
}

// effectiveDoneCriteria は J5 に渡す達成条件と、その出所の説明を返す。課題の達成条件が空なら、
// 承認済みの計画の構造化した出力の達成条件（M3P19）。どちらも無ければ空。
func (vc *j5Context) effectiveDoneCriteria() (criteria, origin string) {
	if c := strings.TrimSpace(vc.Challenge.DoneCriteria); c != "" {
		return c, "課題の達成条件"
	}
	if vc.Plan.HasSpec {
		var sp j2RawOutput
		if json.Unmarshal([]byte(vc.Plan.Spec), &sp) == nil && sp.DoneCriteria != nil && strings.TrimSpace(*sp.DoneCriteria) != "" {
			return strings.TrimSpace(*sp.DoneCriteria), "承認済みの計画の達成条件（課題の達成条件が空のため）"
		}
	}
	return "", "課題にも承認済みの計画にも達成条件が無い"
}

func formatReconciliationSection(vc *j5Context, prs []UpstreamPullRequestChecks) string {
	if vc.LastDelegate == nil {
		return "直前の委譲の run は無い（人が検証へ進めた課題）。"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "直前の委譲の run: %s（結果: %s）\n", vc.LastDelegate.ID, vc.LastDelegate.Result)
	if len(vc.Artifacts) == 0 {
		b.WriteString("照合で確かめられた成果物: なし")
	} else {
		b.WriteString("照合で確かめられた成果物:\n")
		for _, a := range vc.Artifacts {
			fmt.Fprintf(&b, "- %s: %s", a.Kind, a.Ref)
			if a.State != "" {
				fmt.Fprintf(&b, "（状態: %s、base: %s）", a.State, a.Base)
			}
			b.WriteString("\n")
		}
	}
	if q := formatQualityGateSection(vc.Quality, prs); q != "" {
		b.WriteString("\n\n" + q)
	}
	if l := formatLinuxCISection(vc.LinuxCI, prs); l != "" {
		b.WriteString("\n\n" + l)
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatDelegationReportSection(vc *j5Context) string {
	if vc.ChallengeScope != nil {
		return j5ChallengeCheckDelegationReport
	}
	if vc.LastDelegate == nil {
		return "直前の委譲の報告は無い。"
	}
	if vc.LastDelegate.Kind == runKindContract {
		// form: cli の委譲は子の報告の本文が届かない。成果物の説明文（PR の本文）が取れたら、子がそこに書いた内容を
		// 委譲の報告として読ませる。取れないときは、契約の出力の summary を委譲の報告とする（契約の出力の生の JSON は渡さない）。
		if vc.ArtifactDescriptionRead {
			return "form: cli の接続ツールの委譲のため、子の報告の本文は届いていない。" +
				"「" + labelArtifactDescription + "」の区画（成果物の PR の本文）を、直前の委譲の報告として読む。"
		}
		var out struct {
			Summary string `json:"summary"`
		}
		if err := json.Unmarshal([]byte(vc.LastDelegate.Output), &out); err != nil || strings.TrimSpace(out.Summary) == "" {
			return "form: cli の接続ツールの委譲のため、子の報告の本文は届いておらず、成果物の PR の本文も、接続ツールの要約（summary）も読めなかった（結果: " +
				string(vc.LastDelegate.Result) + "）。報告は読めていない前提で判断する。"
		}
		return "form: cli の接続ツールの委譲のため、子の報告の本文は届いておらず、成果物の PR の本文も読めなかった。接続ツールの要約（summary）を委譲の報告とする:\n" + out.Summary
	}
	if strings.TrimSpace(vc.LastDelegate.Output) == "" {
		return "直前の委譲は報告を返さなかった（結果: " + string(vc.LastDelegate.Result) + "）。"
	}
	return vc.LastDelegate.Output
}

// formatPullRequestSection は PR の状態とチェックの結果。prs が空なら、PR が無いことを書く
// （CI は調べていない。M3P42）。
func formatPullRequestSection(prs []UpstreamPullRequestChecks) string {
	if len(prs) == 0 {
		return "直前の委譲の成果物に PR は無い。CI は調べていない。"
	}
	var b strings.Builder
	for i, pr := range prs {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "PR: %s\nタイトル: %s\n状態: %s\nbase: %s\nhead のコミット: %s\n", pr.URL, pr.Title, pr.State, pr.Base, pr.HeadSHA)
		if len(pr.Checks) == 0 {
			b.WriteString("チェック: なし\n")
			continue
		}
		b.WriteString("チェック:\n")
		for _, c := range pr.Checks {
			if c.Conclusion != "" {
				fmt.Fprintf(&b, "- %s: %s（結論: %s）\n", c.Name, c.Status, c.Conclusion)
			} else {
				fmt.Fprintf(&b, "- %s: %s\n", c.Name, c.Status)
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// prepareJ5 は J5 の入力（データの区画）を組み立てる。取り込み元の対応のある課題では、ここ
// （J5 の起動の直前）で上流の本文・全コメント・参照先を取得する（読んだ記録は付けない）。
// 取得に失敗したら NotStarted（upstream_fetch_failed）を返し、run を作らない。
func prepareJ5(ctx context.Context, upstream UpstreamThreadSource, vc *j5Context, prs []UpstreamPullRequestChecks, headSections, memoryIndex []JudgmentDataSection) ([]JudgmentDataSection, *NotStarted) {
	ch := vc.Challenge
	urgency, priority := "", ""
	if ch.Urgency != nil {
		urgency = string(*ch.Urgency)
	}
	if ch.Priority != nil {
		priority = string(*ch.Priority)
	}
	criteria, origin := vc.effectiveDoneCriteria()
	if criteria == "" {
		criteria = "(なし)"
	}
	sections := []JudgmentDataSection{
		{Label: "課題", Content: fmt.Sprintf("タイトル: %s\n\n説明:\n%s\n\n緊急度: %s\n優先度: %s\n起票者: %s",
			ch.Title, ch.Description, urgency, priority, ch.Reporter)},
		{Label: "達成条件", Content: criteria + "\n\n（出所: " + origin + "）"},
	}
	if vc.TaskScope != nil {
		sections[1].Content += "\n\nこの確認はタスクの検証である。この条件のうち、このタスクの範囲の条件だけを確かめる。"
	}
	if vc.ChallengeScope != nil {
		sections[1].Content += "\n\n" + j5ChallengeCheckNote
		sections = append(sections, challengeCheckSections(vc)...)
	}
	if vc.Task != nil {
		sections = append(sections, JudgmentDataSection{Label: labelTaskSection, Content: formatTaskSection(*vc.Task)})
	}
	if len(vc.SplitConditions) > 0 {
		sections = append(sections, JudgmentDataSection{Label: labelSplitConditionsSection, Content: formatSplitConditionsSection(vc.SplitConditions)})
	}
	if vc.TaskScope != nil && vc.TaskScope.Source != nil {
		sections = append(sections, JudgmentDataSection{Label: labelTaskSourceSection, Content: formatTaskSourceSection(*vc.TaskScope.Source)})
	}
	if t := formatFactsSection(vc.Facts); t != "" {
		sections = append(sections, JudgmentDataSection{Label: labelDelegateFactsSection, Content: t})
	}
	if t := formatCompletionRejectionsSection(vc.Rejections); t != "" {
		sections = append(sections, JudgmentDataSection{Label: CompletionRejectionsSectionLabel, Content: t})
	}
	sections = append(sections, JudgmentDataSection{Label: "承認済みの計画の本文", Content: vc.Plan.Body})
	if vc.Plan.HasSpec {
		sections = append(sections, JudgmentDataSection{Label: "承認済みの計画の構造化した出力", Content: vc.Plan.Spec})
	}
	if vc.TaskScope == nil && len(ch.Expected) > 0 {
		b, err := json.Marshal(ch.Expected)
		if err != nil {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedUpstreamFetchFailed, Detail: err.Error()}
		}
		sections = append(sections, JudgmentDataSection{Label: "予想の例", Content: string(b)})
	}
	sections = append(sections,
		JudgmentDataSection{Label: "直前の委譲の報告", Content: formatDelegationReportSection(vc)},
		JudgmentDataSection{Label: "照合の結果", Content: formatReconciliationSection(vc, prs)},
		JudgmentDataSection{Label: "PR の状態とチェックの結果", Content: formatPullRequestSection(prs)},
	)
	if t := formatMergeabilitySection(prs); t != "" {
		sections = append(sections, JudgmentDataSection{Label: labelPullRequestMergeability, Content: t})
	}
	if t := formatPromotionGateSection(vc.Promotion, prs); t != "" {
		sections = append(sections, JudgmentDataSection{Label: labelPromotionGateSection, Content: t})
	}
	sections = append(sections, headSections...)
	if t := formatHoldsSection(vc.Holds); t != "" {
		sections = append(sections, JudgmentDataSection{Label: "保留の記録", Content: t})
	}
	if t := formatSourceBindingSection(vc.Binding); t != "" {
		sections = append(sections, JudgmentDataSection{Label: "取り込み元の対応", Content: t})
	}
	// タスクの検証は、取り込みのときに記録した値で確かめる（上流を読み直さない）。
	if vc.Binding != nil && vc.TaskScope == nil {
		repo, number, ok := parseExternalKey(vc.Binding.ExternalKey)
		if !ok {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedUpstreamFetchFailed,
				Detail: fmt.Sprintf("malformed external_key %q", vc.Binding.ExternalKey)}
		}
		uc, err := FetchUpstreamContext(ctx, upstream, repo, number)
		if err != nil {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedUpstreamFetchFailed, Detail: err.Error()}
		}
		sections = append(sections, buildUpstreamInput(uc).Sections...)
	}
	sections = append(sections, memoryIndex...)
	return sections, nil
}

// --- J5 の対象の選び方 ---

// selectJ5AutoTargets は ID を省略した `verify --auto` が対象にする課題の内部整数 ID を、
// 優先度→ID の昇順で返す。対象は状態が検証中で、終了していない run を持たず、取り込み元の
// 食い違いで外れない（challengeAutoExclusion。上流が closed でも自身の本番反映で閉じた課題は
// 外さない。#440）課題。食い違いで外した課題は excluded に理由つきで返す（not_started に出す）。
func selectJ5AutoTargets(ctx context.Context, tx *sql.Tx) (out []int64, excluded []NotStarted, err error) {
	challenges, err := loadChallengesByStatusSorted(ctx, tx, StatusVerifying)
	if err != nil {
		return nil, nil, err
	}
	for _, ch := range challenges {
		cid, ok := parseChallengeID(ch.ID)
		if !ok || !cycleScopeAllows(ctx, cid) {
			continue
		}
		active, err := challengeHasActiveRun(ctx, tx, cid)
		if err != nil {
			return nil, nil, err
		}
		if active {
			continue
		}
		ex, err := challengeAutoExclusion(ctx, tx, cid)
		if err != nil {
			return nil, nil, err
		}
		if ex != nil {
			excluded = append(excluded, *ex)
			continue
		}
		out = append(out, cid)
	}
	return out, excluded, nil
}

// --- J5 の出力の写像 ---

// applyJ5 は検査を通った出力を、M1 の verify（T8〜T10）へ経路 invoker・原因の run の ID つきで写す。
// 写す直前に読み直した課題が検証中でない、または検証の入力と版が違うなら、写さず mapped=false を返す。
// held は met なのに完了確認待ちへ進めず保留（T10）へ置いたか（予想と実物の食い違い・人の操作の後でしか
// 満たせない条件・本番反映が無くて満たせない条件）。
//
// vh は met のときに成果物の行へ残す検証の head（J5 の起動の前に取得して入力にしたもの）。
func (s *Store) applyJ5(ctx context.Context, runIDDisplay, challengeIDDisplay string, challengeVersion int, v *j5ValidatedOutput, vh *j5VerifiedHeads, agent *AgentDeclaration) (mapped, held bool, err error) {
	// 操作は事前の読み取りで選ぶ。同じ課題版でも待っている本番反映などが変わっていれば、
	// 書かずに選び直す。異なる版の出力は選び直しても写さない。
	for attempt := 0; attempt < 3; attempt++ {
		mapped, held, err = s.applyJ5Once(ctx, runIDDisplay, challengeIDDisplay, challengeVersion, v, vh, agent)
		if !errors.Is(err, errJ5StaleExpected) {
			return mapped, held, err
		}
	}
	return false, false, ErrConflict
}

// activityKeyVerifiedHeads は J5 の判定の作業ログの after に残す、検証した PR と head の一覧のキー。
const activityKeyVerifiedHeads = "verified_heads"

var errJ5StaleExpected = errors.New("core: expected changed while mapping J5")

// j5VerifiedHeads は J5 の起動の前に取得して入力にした PR ごとの head と、J5 が参照した直前の
// 委譲の run（内部整数 ID）。写す時点で取り直さない。
type j5VerifiedHeads struct {
	RunID int64
	PRs   []UpstreamPullRequestChecks
}

// logEntries は作業ログの after に残す、検証した PR と head の一覧を返す。J5 が中身を読む対象
// （readablePullRequests。open かマージ済みで head を持つ PR）だけを載せる。
func (vh *j5VerifiedHeads) logEntries() []map[string]string {
	if vh == nil {
		return nil
	}
	var out []map[string]string
	for _, pr := range readablePullRequests(vh.PRs) {
		out = append(out, map[string]string{"pr": pr.URL, "head": pr.HeadSHA})
	}
	return out
}

// recordVerifiedHeads は vh.RunID の run の kind=pr の成果物の行のうち、(repo, 番号) が vh.PRs の
// PR と一致する行の verified_head_sha に、その PR の head を書く。head が空の PR は書かない。
func recordVerifiedHeads(ctx context.Context, tx *sql.Tx, vh *j5VerifiedHeads) error {
	if vh == nil || len(vh.PRs) == 0 {
		return nil
	}
	arts, err := listRunArtifacts(ctx, tx, vh.RunID)
	if err != nil {
		return err
	}
	for _, a := range arts {
		if a.Kind != artifactKindPR {
			continue
		}
		arepo, anum, ok := parsePullRequestURL(a.Ref)
		if !ok {
			continue
		}
		for _, pr := range vh.PRs {
			repo, num, ok := parsePullRequestURL(pr.URL)
			if !ok || pr.HeadSHA == "" || num != anum || !strings.EqualFold(repo, arepo) {
				continue
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE run_artifact SET verified_head_sha = ? WHERE id = ?`, pr.HeadSHA, a.ID); err != nil {
				return err
			}
			break
		}
	}
	return nil
}

func j5ActualMismatch(v *j5ValidatedOutput, expected []StageExpected) bool {
	return v.Verdict == J5VerdictMet && len(expected) > 0 && len(expected) != len(v.Actual)
}

func (s *Store) applyJ5Once(ctx context.Context, runIDDisplay, challengeIDDisplay string, challengeVersion int, v *j5ValidatedOutput, vh *j5VerifiedHeads, agent *AgentDeclaration) (mapped, held bool, err error) {
	rt, err := s.j5Operation(ctx, challengeIDDisplay, v)
	if err != nil {
		return false, false, err
	}
	return s.applyJ5Route(ctx, runIDDisplay, challengeIDDisplay, challengeVersion, v, vh, rt, agent)
}

// applyJ5Route は事前に読んだ根拠 rt に従って写す。同じ書き込みトランザクションで検証開始時の課題版を
// 照合し、異なる版には写さない。予想と待っている本番反映が rt とずれたら errJ5StaleExpected を返す。
func (s *Store) applyJ5Route(ctx context.Context, runIDDisplay, challengeIDDisplay string, challengeVersion int, v *j5ValidatedOutput, vh *j5VerifiedHeads, rt j5Route, agent *AgentDeclaration) (mapped, held bool, err error) {
	op, mismatch, noRelease := rt.op, rt.mismatch, rt.noRelease
	_, err = s.transitionAsInvoker(ctx, runIDDisplay, challengeIDDisplay, op, func(ctx context.Context, tc *transitionCtx) error {
		if tc.current.Version != challengeVersion {
			return errReconcileNotEligible
		}
		if j5ActualMismatch(v, tc.current.Expected) != mismatch {
			return errJ5StaleExpected
		}
		if v.checksPendingRelease() {
			now, err := noWaitingRelease(ctx, tc.tx, tc.id)
			if err != nil {
				return err
			}
			if now != noRelease {
				return errJ5StaleExpected
			}
		}
		mapped = true
		// 完了の検証の対象のタスク（run の task_id）。この遷移で作る保留はこのタスクに結び付ける。
		var verifyTask *int64
		if tc.runID != nil {
			t, err := runTaskID(ctx, tc.tx, *tc.runID)
			if err != nil {
				return err
			}
			verifyTask = t
			tc.taskID = t
		}
		// どの判定でも、検証した head を作業ログに残す（成果物の行へ残すのは met だけ）。
		if heads := vh.logEntries(); len(heads) > 0 {
			tc.after[activityKeyVerifiedHeads] = heads
		}
		if v.Requality != nil {
			tc.after[activityKeyRequality] = requalityActivity(*v.Requality)
		}
		if mismatch {
			// 実物は課題へ書かない（前の値のまま）。
			q := ActualMismatchHoldPreamble + fmt.Sprintf("（必要な実物: %d 件、返された実物: %d 件）", len(tc.current.Expected), len(v.Actual)) + " " + v.Reason
			if v.heldByDeferred(noRelease) {
				// 人の操作の後でしか満たせない条件・本番反映が無くて満たせない条件も同じ保留で伝え、
				// 回答の往復を 1 回で済ませる（#451・#466）。
				q += "\n" + v.deferredHoldQuestion(noRelease)
			}
			if err := insertHold(ctx, tc, q); err != nil {
				return err
			}
			return s.insertJ5Occurrence(ctx, tc, OccurrenceKindVerificationUncertain)
		}
		if v.Verdict == J5VerdictUncertain {
			if err := insertHoldStop(ctx, tc, *v.Question, v.uncertainOptions(agent)); err != nil {
				return err
			}
			return s.insertJ5Occurrence(ctx, tc, OccurrenceKindVerificationUncertain)
		}
		if v.heldByDeferred(noRelease) {
			// 残りが人の操作の後でしか満たせない条件を含む（#451）、または本番反映で満たされる見込みの条件だけが
			// 残るのに待っている本番反映が無い（#466）: 完了確認待ちへ進めず、進行中にも戻さず（子を再起動しない）、
			// 該当の条件を理由に書いた保留へ置く（T10）。回答すると検証中へ戻る（T12）。他の T10 と同じく
			// 実物は課題へ書かず、失敗ではないので発生も作らない。
			return insertHold(ctx, tc, v.deferredHoldQuestion(noRelease))
		}
		if v.Actual != nil && (v.Verdict == J5VerdictMet || v.Verdict == J5VerdictNotMet) {
			tc.patchStages(StagePatch{Actual: StageSet(v.Actual)})
		}
		if v.Verdict == J5VerdictNotMet {
			if v.uncounted() {
				// コンフリクトの PR・品質ゲートの回し直しのための core の置き換え: 達成条件の未達ではないので、発生（verification_not_met）に
				// 数えない（完了確認の良し悪し〔completionApprovedIsGood〕を下げない）。
				return moveVerifyingTask(ctx, tc, verifyTask, TaskStatusInProgress)
			}
			if err := moveVerifyingTask(ctx, tc, verifyTask, TaskStatusInProgress); err != nil {
				return err
			}
			return s.insertJ5Occurrence(ctx, tc, OccurrenceKindVerificationNotMet)
		}
		if v.Verdict == J5VerdictMet {
			// 完了確認の本文は、完了確認待ちへ進む遷移（T8）の作業ログに残す（#1576）。
			if err := recordCompletionBrief(tc, v.CompletionBrief); err != nil {
				return err
			}
			// 本番反映で満たされる見込みの条件は、完了確認の要約に出すため作業ログ（T8）へ残す。
			if conds := v.conditionsWith(J5ConditionAfterRelease); len(conds) > 0 {
				tc.after[activityKeyConditionsAfterRelease] = conds
			}
			// マージ可否を確かめられないまま進めたことは、完了確認の要約に出すため作業ログ（T8）へ残す。
			if vh != nil {
				if urls := unconfirmedMergeability(vh.PRs); len(urls) > 0 {
					tc.after[activityKeyMergeabilityUnconfirmed] = urls
				}
			}
			// 課題が完了確認待ちへ進むので、検証したタスクを done にする。
			if err := moveVerifyingTask(ctx, tc, verifyTask, TaskStatusDone); err != nil {
				return err
			}
			// T8 と同じトランザクションで、検証の入力にした head を成果物の行へ残す。
			return recordVerifiedHeads(ctx, tc.tx, vh)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) || errors.Is(err, errReconcileNotEligible) {
			return false, false, nil
		}
		return false, false, err
	}
	return mapped, mismatch || v.heldByDeferred(noRelease), nil
}

// insertJ5Occurrence は J5 の写像（遷移）と同じトランザクションで、J5 の run を参照と原因の run
// とする発生を 1 行作る。周の ID は run の行から引く。
func (s *Store) insertJ5Occurrence(ctx context.Context, tc *transitionCtx, kind OccurrenceKind) error {
	if tc.runID == nil {
		return fmt.Errorf("core: J5 occurrence: transition has no run")
	}
	return s.insertRunOccurrence(ctx, tc.tx, *tc.runID, kind, OccurrenceOutcomeBad, tc.now)
}

// j5Route は出力を写す遷移の操作と、それを選んだ根拠（写す直前に読み直して照合する）。
type j5Route struct {
	op Operation
	// mismatch は met で課題の予想が空でなく、実物の個数が予想の個数と違うこと。
	mismatch bool
	// noRelease は、本番反映で満たされる見込みの条件が残る met のとき（checksPendingRelease）に限り、
	// 課題に待っている本番反映（未承認か承認済みで未実行の release）が無いこと。それ以外は false。
	noRelease bool
}

// noWaitingRelease は課題 cid に待っている本番反映（state が pending か approved の kind=release の
// 不可逆操作。approved は承認済みで未実行）が 1 件も無いか。事前の読み取りと書き込み内の読み直しの両方が
// この関数を使う。
func noWaitingRelease(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	ops, err := loadOperations(ctx, tx, cid)
	if err != nil {
		return false, err
	}
	for _, op := range ops {
		if isWaitingRelease(op) {
			return false, nil
		}
	}
	return true, nil
}

// isApprovedUnexecutedRelease は op が承認済みで未実行の本番反映（state=approved の kind=release）か。
// 完了確認の要約（prepareApproval の HasApprovedRelease）と J5 の待っている本番反映の判定が共有する。
func isApprovedUnexecutedRelease(op IrreversibleOperation) bool {
	return op.Kind == OperationKindRelease && op.State == OperationStateApproved
}

// isWaitingRelease は op が待っている本番反映（未承認〔state=pending〕か、承認済みで未実行の
// kind=release）か。
func isWaitingRelease(op IrreversibleOperation) bool {
	return isApprovedUnexecutedRelease(op) || (op.Kind == OperationKindRelease && op.State == OperationStatePending)
}

// j5Operation は出力を写す遷移の操作を選ぶ。met で課題の予想が空でなく、実物の個数が予想の個数と
// 違うときは、完了の確認へ進めず保留（T10）にする（mismatch=true）。met で本番反映で満たされる見込みの
// 条件が残り、待っている本番反映が無いときも保留にする（noRelease=true。#466）。予想と待っている本番反映は
// 写す直前に読み直す。
func (s *Store) j5Operation(ctx context.Context, challengeIDDisplay string, v *j5ValidatedOutput) (rt j5Route, err error) {
	switch v.Verdict {
	case J5VerdictMet:
		rt.op = OpVerifyMet
	case J5VerdictNotMet:
		return j5Route{op: OpVerifyNotMet}, nil
	default:
		return j5Route{op: OpVerifyUncertain}, nil
	}
	cid, ok := parseChallengeID(challengeIDDisplay)
	if !ok {
		return rt, ErrNotFound
	}
	var expected []StageExpected
	err = classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) error {
		ch, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		expected = ch.Expected
		if v.checksPendingRelease() {
			rt.noRelease, err = noWaitingRelease(ctx, tx, cid)
		}
		return err
	}))
	if err != nil {
		return rt, err
	}
	rt.mismatch = j5ActualMismatch(v, expected)
	if rt.mismatch || v.heldByDeferred(rt.noRelease) {
		rt.op = OpVerifyUncertain
	}
	return rt, nil
}

// finalizeJ5Output は run が succeeded のときに、出力を検査し直して課題へ写す。検査に落ちたら
// run の結果を invalid_output にし、課題は変えない。
func (s *Store) finalizeJ5Output(ctx context.Context, runIDDisplay, challengeIDDisplay string, challengeVersion int, structured []byte, vh *j5VerifiedHeads, agent *AgentDeclaration) (outcome string, status *string, result RunResult, err error) {
	v, ok := validateJ5Output(structured)
	if !ok {
		if err := s.invalidateRunOutput(ctx, runIDDisplay); err != nil {
			return "", nil, "", err
		}
		return "", nil, RunResultInvalidOutput, nil
	}
	mapped, held, err := s.applyJ5(ctx, runIDDisplay, challengeIDDisplay, challengeVersion, v, vh, agent)
	if err != nil {
		return "", nil, "", err
	}
	if !mapped {
		return string(v.Verdict), nil, RunResultSucceeded, nil
	}
	var st string
	switch v.Verdict {
	case J5VerdictMet:
		st = string(StatusAwaitingCompletionApproval)
	case J5VerdictNotMet:
		st = string(StatusInProgress)
	default:
		st = string(StatusAwaitingHuman)
	}
	outcome = string(v.Verdict)
	if held {
		// met だが完了確認待ちへ進めず保留に置いた（実物を予想の例ごとに確かめられなかった・人の操作の後で
		// しか満たせない条件が残る・本番反映が無くて満たせない条件が残る）: uncertain の保留と同じ扱い（成功）。
		outcome, st = string(J5VerdictUncertain), string(StatusAwaitingHuman)
	}
	return outcome, &st, RunResultSucceeded, nil
}

// --- `verify --auto` の本体 ---

// J5AutoInput は Store.VerifyAutoJ5 の入力。
type J5AutoInput struct {
	// ChallengeID が非 nil なら、その課題 1 件だけを対象にする（状態の条件は適用し、上流の状態に
	// よる除外は適用しない）。nil なら selectJ5AutoTargets が選ぶ対象すべて。
	ChallengeID *string
	AgentDecl   *AgentDeclaration
	// Invoker は J5 の起動の実行者。
	Invoker JudgmentInvoker
	// Upstream は J5 の起動の直前の上流の取得（取り込み元の対応の無い課題では呼ばれない）。
	Upstream UpstreamThreadSource
	// Checks は J5 の起動の前の PR のチェックの取得（PR の無い課題では呼ばれない）。
	Checks UpstreamCheckSource
	// Diffs は J5 の起動の前の PR の差分の取得（PR の無い課題では呼ばれない）。
	Diffs UpstreamDiffSource
	// Descriptions は J5 の起動の前の成果物の説明文の取得（読み取りだけ。nil なら説明文の区画を入れない）。
	Descriptions UpstreamDescriptionSource
	// HeadGit は PR の head を取り出す一時の worktree の口。
	HeadGit HeadWorktreeGit
	// Compare はコンフリクトの解消の確かめが、通した中身から確かめ待ちの中身への変わり方を読み直す、2 つのコミットの比較の取得
	// （nil なら読み直せないので、確かめを始めない）。
	Compare UpstreamCompareSource
	// Connectors は PR のリポジトリの元のクローンを引く宣言。nil なら PR の head を取り出さない
	// （差分だけを渡す）。
	Connectors *ConnectorsDeclaration
	// CycleID はこの操作が属する周。空は ErrValidation。
	CycleID string
	// Cycle が非 nil なら枠超過の状態をこの JudgmentCycle と共有する。
	Cycle *JudgmentCycle
	// MergeableRetries・MergeableInterval は、PR の mergeable が null（GitHub が計算中）のとき、J5 の起動の前に
	// 取り直す回数と間隔。0 なら取り直さない。
	MergeableRetries  int
	MergeableInterval time.Duration
	// CompleteWithoutApproval が真なら、課題の検証が「満たした」で完了確認待ちへ進んだ課題を、人の承認を待たずに完了へ進める
	// （completion_auto.go。flywheel#1975）。サイクルの検証の段が真にする。進めない条件に当たった課題は、完了確認待ちに残る。
	CompleteWithoutApproval bool
}

// VerifyAutoJ5 は `flywheel verify --auto [<C-ID>]` の本体（J5）。対象の選び方・CI の待ち・入力・
// 出力の写像は core が持ち、呼び出し元（internal/cli）は宣言の読み込み・invoker と取得の組み立て・
// 周の開始と終了だけを行う。
//
//   - in.ChallengeID が非 nil: 対象は、検証中の課題・進行中の課題（検証中のタスクと、統合先宛てのコンフリクトの解消の確かめ）・完了の課題（反映先宛ての
//     コンフリクトの解消の確かめ）。対象が無ければ ErrInvalidTransition（終わっていない実行のある単位は対象選びで外れるので、確かめでは
//     ErrRunInProgress でなくこちらになる）。検証中の課題で、終了していない run があれば
//     ErrRunInProgress、周の上限で起動できなければ ErrBudgetExceeded を返す。CI の待ち・上流の取得の
//     失敗は、課題を変えずに結果の NotStarted へ入れる。
//   - in.ChallengeID が nil: 対象を順に処理し、起動しなかった課題を NotStarted へ入れる。
func (s *Store) VerifyAutoJ5(ctx context.Context, in J5AutoInput) (*JudgmentAutoResult, error) {
	if in.AgentDecl == nil || in.Invoker == nil || in.Upstream == nil || in.Checks == nil || in.Diffs == nil || in.HeadGit == nil || in.CycleID == "" {
		return nil, ErrValidation
	}
	if in.Cycle != nil && in.Cycle.cycleID != in.CycleID {
		return nil, ErrValidation
	}
	result := &JudgmentAutoResult{}

	if in.ChallengeID != nil {
		ch, err := s.loadChallengeForAuto(ctx, *in.ChallengeID)
		if err != nil {
			return nil, err
		}
		taskHoldsOnly := false
		if ch.Status == StatusAwaitingHuman {
			// タスクを止める保留だけが開いている課題は、保留の無い検証中のタスクを検証する。
			if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) error {
				var err error
				taskHoldsOnly, err = challengeHasOnlyTaskHolds(ctx, tx, challengeIntID(ch))
				return err
			})); err != nil {
				return nil, err
			}
		}
		if ch.Status == StatusInProgress || taskHoldsOnly {
			// 統合先を使う進行中の課題は、検証中のタスクを 1 個ずつ検証する（対象が無ければ ErrInvalidTransition）。
			var targets []j5TaskTarget
			if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) error {
				var err error
				targets, err = selectJ5TaskTargetsOf(ctx, tx, *ch)
				return err
			})); err != nil {
				return nil, err
			}
			fixTargets, err := s.selectFixTargetsOf(ctx, challengeIntID(ch))
			if err != nil {
				return nil, err
			}
			if len(targets) == 0 && len(fixTargets) == 0 {
				return nil, ErrInvalidTransition
			}
			for _, tg := range targets {
				// 先のタスクの保留が課題版を上げることがある。失敗の数えに使う版をタスクごとに取り直す。
				current, err := s.loadChallengeForAuto(ctx, *in.ChallengeID)
				if err != nil {
					return nil, err
				}
				taskID := tg.TaskID
				item, notStarted, err := s.verifyTarget(ctx, in, nil, *current, &taskID)
				if err != nil {
					// 先のタスクの結果を書いた後に、課題が保留になった等で後のタスクが対象でなくなっても、書いた結果を失わない。
					if (errors.Is(err, ErrRunInProgress) || errors.Is(err, ErrInvalidTransition)) && len(result.Items) > 0 {
						continue
					}
					return nil, err
				}
				appendDelegateOutcome(result, item, notStarted)
			}
			// 見直し前の対象の後に、コンフリクトの解消の確かめの対象を処理する。
			if err := s.verifyFixTargets(ctx, in, nil, result, fixTargets); err != nil {
				return nil, err
			}
			return result, nil
		}
		if ch.Status == StatusDone {
			// 完了の課題は、反映先宛てのコンフリクトの解消の確かめだけが対象。
			fixTargets, err := s.selectFixTargetsOf(ctx, challengeIntID(ch))
			if err != nil {
				return nil, err
			}
			if len(fixTargets) == 0 {
				return nil, ErrInvalidTransition
			}
			if err := s.verifyFixTargets(ctx, in, nil, result, fixTargets); err != nil {
				return nil, err
			}
			return result, nil
		}
		if ch.Status != StatusVerifying {
			return nil, ErrInvalidTransition
		}
		item, notStarted, err := s.verifyOne(ctx, in, nil, *ch)
		if err != nil {
			return nil, err
		}
		appendDelegateOutcome(result, item, notStarted)
		return result, nil
	}

	var targetIDs []int64
	var taskTargets []j5TaskTarget
	var fixTargets []j5FixTarget
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		ids, ex, err := selectJ5AutoTargets(ctx, tx)
		targetIDs = ids
		result.NotStarted = append(result.NotStarted, ex...)
		if err != nil {
			return err
		}
		if taskTargets, err = selectJ5TaskTargets(ctx, tx); err != nil {
			return err
		}
		// コンフリクトの解消の確かめの対象の選び方は、見直し前の対象の選び方と別（同じ課題に検証中のタスクと確かめ待ちの別のタスクがあれば、両方が対象）。
		fixTargets, ex, err = selectJ5FixTargets(ctx, tx, nil)
		result.NotStarted = append(result.NotStarted, ex...)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	jc := in.Cycle
	if jc == nil {
		jc = NewJudgmentCycle(in.CycleID)
	}
	for _, cid := range targetIDs {
		ch, err := s.loadChallengeForAuto(ctx, formatChallengeID(cid))
		if err != nil {
			return nil, err
		}
		if ch.Status != StatusVerifying {
			continue // 対象を選んだ後に状態が変わった
		}
		held, skip, err := s.holdForJudgmentFailureLimit(ctx, *ch, JudgmentJ5, StatusVerifying, in.AgentDecl, in.CycleID)
		if err != nil {
			return nil, err
		}
		if skip {
			continue
		}
		if held != nil {
			result.NotStarted = append(result.NotStarted, *held)
			continue
		}
		item, notStarted, err := s.verifyOne(ctx, in, jc, *ch)
		if err != nil {
			// 1 件の課題の問題（承認済みの計画が無い等）で、他の課題の検証を止めない。
			// 計画の承認が済んでいるのに計画を引けない課題は、黙って除外せず not_started に出す。
			var pu *planUnavailableError
			if errors.As(err, &pu) {
				appendDelegateOutcome(result, nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedPlanUnavailable, Detail: pu.Detail})
				continue
			}
			if errors.Is(err, ErrRunInProgress) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrValidation) {
				continue
			}
			return nil, err
		}
		appendDelegateOutcome(result, item, notStarted)
	}
	// 統合先を使う進行中の課題の、検証中のタスク（課題とタスクの組ごと）。
	for _, tg := range taskTargets {
		ch, err := s.loadChallengeForAuto(ctx, formatChallengeID(tg.ChallengeID))
		if err != nil {
			return nil, err
		}
		if ch.Status != StatusInProgress {
			// 対象を選んだ後に状態が変わった（保留など）。タスクを止める保留だけが開いていて、このタスクに保留が無いなら、進める。
			tid := tg.TaskID
			if may, err := s.taskMayProceedFor(ctx, tg.ChallengeID, &tid); err != nil {
				return nil, err
			} else if !may {
				continue
			}
		}
		taskID := tg.TaskID
		item, notStarted, err := s.verifyTarget(ctx, in, jc, *ch, &taskID)
		if err != nil {
			if errors.Is(err, ErrRunInProgress) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrValidation) {
				continue
			}
			var pu *planUnavailableError
			if errors.As(err, &pu) {
				appendDelegateOutcome(result, nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedPlanUnavailable, Detail: pu.Detail})
				continue
			}
			return nil, err
		}
		appendDelegateOutcome(result, item, notStarted)
	}
	// 見直し前の対象（検証中の課題・検証中のタスク）の後に、コンフリクトの解消の確かめの対象。
	if err := s.verifyFixTargets(ctx, in, jc, result, fixTargets); err != nil {
		return nil, err
	}
	return result, nil
}

// challengeIntID は課題 ch の内部整数 ID（ID は読み込み済みの課題のもので、必ず解釈できる）。
func challengeIntID(ch *Challenge) int64 {
	id, _ := parseChallengeID(ch.ID)
	return id
}

// selectFixTargetsOf は課題 cid（内部整数 ID）の、コンフリクトの解消の確かめの対象を選ぶ（ID を指定した個別の操作。取り込み元の食い違いでは外さない）。
func (s *Store) selectFixTargetsOf(ctx context.Context, cid int64) ([]j5FixTarget, error) {
	var out []j5FixTarget
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, _, err = selectJ5FixTargets(ctx, tx, &cid)
		return err
	})
	return out, classifyReadWriteErr(err)
}

// verifyFixTargets はコンフリクトの解消の確かめの対象を順に処理して、結果を result へ足す。1 件の対象の問題（対象でなくなった・終わっていない実行・
// 承認済みの計画が無い）で、ほかの対象を止めない。
func (s *Store) verifyFixTargets(ctx context.Context, in J5AutoInput, jc *JudgmentCycle, result *JudgmentAutoResult, targets []j5FixTarget) error {
	for _, tg := range targets {
		item, notStarted, err := s.verifyFixTarget(ctx, in, jc, tg)
		if err != nil {
			var pu *planUnavailableError
			if errors.As(err, &pu) {
				appendDelegateOutcome(result, nil, &NotStarted{ChallengeID: formatChallengeID(tg.ChallengeID), Reason: NotStartedPlanUnavailable, Detail: pu.Detail})
				continue
			}
			if errors.Is(err, ErrRunInProgress) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrValidation) {
				// ID を指定した操作（jc が nil）は、何も処理できていなければ、始められなかった理由をエラーで返す（先の結果を失わない）。
				if jc == nil && len(result.Items) == 0 && len(result.NotStarted) == 0 {
					return err
				}
				continue
			}
			return err
		}
		appendDelegateOutcome(result, item, notStarted)
	}
	return nil
}

// verifyOne は課題 1 件の CI の確認と J5 を実行する。jc が非 nil なら枠超過・周の上限を NotStarted で
// 返し、nil（ID を指定した個別の操作）ならエラーで返す。item と notStarted はどちらか一方だけが非 nil
// （エラー時は両方 nil）。
func (s *Store) verifyOne(ctx context.Context, in J5AutoInput, jc *JudgmentCycle, ch Challenge) (*JudgmentAutoItem, *NotStarted, error) {
	return s.verifyTarget(ctx, in, jc, ch, nil)
}

// verifyTarget は verifyOne の本体。taskID が非 nil なら、統合先を使う進行中の課題のタスク 1 個の検証（タスクの単位の J5。
// 結果は課題の遷移を使わずに書く）。nil なら課題の検証（検証中の課題）。
func (s *Store) verifyTarget(ctx context.Context, in J5AutoInput, jc *JudgmentCycle, ch Challenge, taskID *int64) (*JudgmentAutoItem, *NotStarted, error) {
	if jc != nil && jc.RateLimited() {
		return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedRateLimited}, nil
	}
	cid, _ := parseChallengeID(ch.ID)
	var active bool
	if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) error {
		if taskID != nil {
			// タスクの単位では、そのタスクの実行と、タスクに結び付かない実行だけを見る（別のタスクの実行とは重ならない）。
			a, err := taskHasActiveRun(ctx, tx, cid, *taskID)
			if err != nil || a {
				active = a
				return err
			}
			active, err = taskLessHasActiveRun(ctx, tx, cid)
			return err
		}
		a, err := challengeHasActiveRun(ctx, tx, cid)
		active = a
		return err
	})); err != nil {
		return nil, nil, err
	}
	if active {
		return nil, nil, ErrRunInProgress // CI の取得や予算の評価より先に（取り違えない）
	}
	vc, err := s.loadJ5ContextFor(ctx, ch, taskID)
	if err != nil {
		return nil, nil, err
	}
	if vc.TaskScope != nil {
		// run を記録した後に保留を作らず中断した場合も、上限を超えて追加起動しない。
		held, err := s.holdTaskJ5FormatLimit(ctx, in, ch, vc.TaskScope)
		if err != nil {
			return nil, nil, err
		}
		if held {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedFailureLimit}, nil
		}
	}

	// 成果物に PR があれば、J5 の前に CI を確かめる。PR が無ければ CI を調べない。
	prs, err := fetchPullRequestChecks(ctx, in.Checks, vc.Artifacts)
	if err != nil {
		return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedUpstreamFetchFailed, Detail: err.Error()}, nil
	}
	// 見るのは中身（受入基準と差分）だけ（flywheel#1975）。品質ゲートの記録が PR の先頭の版でないこと・PR が宛先と衝突していることでは、
	// 「満たしていない」にしない（前は core が J5 の出力を置き換えて差し戻していた。衝突とゲートは、入れる所でフローと反映の段が見る）。
	var (
		j5Budget float64
		sections []JudgmentDataSection
		workDir  string
	)
	// 統合先を使う課題のタスクの検証（vc.TaskScope が非 nil）は、未完了のチェックの終わりを待たない。作業ごとには CI を待たず、
	// main へ入れる前に 1 回だけ待つ（docs/features/ci-wait-once-before-main.md）。失敗したチェックは、統合先へ入れる前の確かめが止める。
	waitsForChecks := vc.TaskScope == nil
	if waitURL := pendingPullRequestURL(prs); waitsForChecks && waitURL != "" {
		return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedWaitingExternal, Detail: waitURL}, nil
	}
	prs = refreshUnknownMergeability(ctx, in.Checks, prs, in.MergeableRetries, in.MergeableInterval)
	// 取り直しは PR を丸ごと差し替える（その間に push があればチェックも変わりうる）ので、CI の完了を確かめ直す。
	if waitURL := pendingPullRequestURL(prs); waitsForChecks && waitURL != "" {
		return nil, &NotStarted{ChallengeID: ch.ID, Reason: NotStartedWaitingExternal, Detail: waitURL}, nil
	}
	// 課題の単位の確かめは、PR の head の昇格前の検査が通った記録が届くまで次へ回す。待っても届かないと確かめたら、保留にする。
	ns, staleQuestion := promotionGateWait(ch.ID, vc.Promotion, prs)
	if staleQuestion != "" {
		held, err := s.holdPromotionGateStale(context.WithoutCancel(ctx), in, ch, staleQuestion)
		if err != nil {
			return nil, nil, err
		}
		if held {
			ns.Detail += "。待っても届かないので、保留にした"
		}
		return nil, ns, nil
	}
	if err := s.markPromotionGateAwaited(ctx, vc.Promotion, ns != nil); err != nil {
		return nil, nil, err
	}
	if ns != nil {
		return nil, ns, nil
	}

	j5Budget = in.AgentDecl.JudgmentBudgetFor(JudgmentJ5)
	if err := s.checkCycleBudget(ctx, in.CycleID, j5Budget); err != nil {
		if reason, ok := cycleRefusal(err); ok && jc != nil {
			return nil, &NotStarted{ChallengeID: ch.ID, Reason: reason}, nil
		}
		return nil, nil, err
	}
	head, notStarted := s.prepareJ5Head(ctx, in, ch.ID, prs)
	if notStarted != nil {
		return nil, notStarted, nil
	}
	defer head.remove(ctx)
	vc.ArtifactDescriptionRead = head.DescriptionRead
	vc.LinuxCI.markMergedIn(ctx, in.Compare, prs) // 記録の版から衝突の無い取り込みだけで動いた head は、今の head の記録として読む
	sections, notStarted = prepareJ5(ctx, in.Upstream, vc, prs, head.Sections, memoryIndexSections(s.workspace, in.AgentDecl))
	if notStarted != nil {
		return nil, notStarted, nil
	}
	workDir = head.WorkDir
	expectedCount := 0
	if vc.TaskScope == nil {
		expectedCount = len(vc.Challenge.Expected)
	}
	planVersion := int64(vc.Plan.Version)
	runIn := RunJudgmentInput{
		ChallengeID:  ch.ID,
		Judgment:     JudgmentJ5,
		MaxBudgetUSD: j5Budget,
		TimeoutSec:   in.AgentDecl.TimeoutSec.Judgment,
		Sections:     sections,
		OutputSchema: j5OutputSchemaForExpected(expectedCount),
		Invoker:      in.Invoker,
		PlanVersion:  &planVersion,
		WorkDir:      workDir,
	}
	if vc.Task != nil {
		runIn.TaskID = taskIDPtr(vc.Task)
	}
	res, notStarted, err := s.runJ5Correctable(ctx, in, jc, runIn, expectedCount, vc.TaskScope != nil, func(ctx context.Context, v *j5ValidatedOutput) (bool, error) {
		if vc.TaskScope != nil {
			return false, nil
		}
		// 実際に人の操作が必要、または未実行の反映がなく不足する条件がある
		// ときは、不一致が重なっていても従来の保留を優先する。
		rt, err := s.j5Operation(ctx, ch.ID, v)
		return !v.heldByDeferred(rt.noRelease), err
	}, func(ctx context.Context, tx *sql.Tx) (bool, error) {
		if vc.TaskScope != nil {
			return j5TaskStillCurrent(ctx, tx, cid, vc.TaskScope)
		}
		current, err := loadChallenge(ctx, tx, cid)
		return err == nil && current != nil && current.Status == StatusVerifying && current.Version == ch.Version, err
	})
	if err != nil || notStarted != nil || res == nil {
		return nil, notStarted, err
	}
	item := &JudgmentAutoItem{ChallengeID: res.ChallengeID, RunID: res.RunID, Result: res.Result}
	if vc.TaskScope != nil && !res.RateLimited && (res.Result == RunResultInvalidOutput || res.Result == RunResultMalformed) {
		// A repeated format failure must not leave a task retrying forever.
		// Count this task only; sibling tasks and their separate proofs are unaffected.
		held, err := s.holdTaskJ5FormatLimit(ctx, in, ch, vc.TaskScope)
		if err != nil {
			return nil, nil, err
		}
		if held {
			status := string(StatusAwaitingHuman)
			item.Status = &status
		}
	}
	if res.Result == RunResultSucceeded {
		var vh *j5VerifiedHeads
		if vc.LastDelegate != nil {
			if lastRunID, ok := parseRunID(vc.LastDelegate.ID); ok {
				vh = &j5VerifiedHeads{RunID: lastRunID, PRs: prs}
			}
		}
		structured := res.StructuredOutput
		var outcome string
		var status *string
		var finalResult RunResult
		// 結果の保留を誰に渡すかは、判断が終わった時点の値で決める（1 件の中では同じ写しを渡す）。
		live := s.liveDeclaration(in.AgentDecl)
		if vc.TaskScope != nil {
			outcome, status, finalResult, err = s.finalizeJ5TaskOutput(ctx, res.RunID, res.ChallengeID, structured, vc.TaskScope, vh, live)
		} else if vc.ChallengeScope != nil {
			outcome, status, finalResult, err = s.finalizeJ5ChallengeOutput(ctx, res.RunID, res.ChallengeID, vc.Challenge.Version, structured, vh, live)
		} else {
			outcome, status, finalResult, err = s.finalizeJ5Output(ctx, res.RunID, res.ChallengeID, vc.Challenge.Version, structured, vh, live)
		}
		if err != nil {
			return nil, nil, err
		}
		item.Outcome, item.Status, item.Result = outcome, status, finalResult
		if in.CompleteWithoutApproval && vc.TaskScope == nil && status != nil && *status == string(StatusAwaitingCompletionApproval) {
			done, err := s.completeAfterVerification(ctx, res.ChallengeID, ReleaseHeadSources{Checks: in.Checks, Compare: in.Compare}, in.AgentDecl, in.Connectors)
			if err != nil {
				return nil, nil, err
			}
			if done {
				st := string(StatusDone)
				item.Status = &st
			}
		}
	}
	return item, nil, nil
}

// --- status.waiting_external ---

// WaitingExternal は CI の完了を待っている検証中の課題 1 件（status.waiting_external.challenges の
// 要素。checks は常に "pending"）。
type WaitingExternal struct {
	ChallengeID string
	PRURL       string
}

// ListWaitingExternal は、状態が検証中で終了していない run を持たず、直前の委譲の成果物の PR の
// チェックが 1 つでも完了していない課題を challenge_id の昇順で返す。チェックは GET だけで取得し、
// 状態・作業ログを変えない。取得に失敗した課題は、待っていると言い切れないため載せない。
func (s *Store) ListWaitingExternal(ctx context.Context, checks UpstreamCheckSource) ([]WaitingExternal, error) {
	if checks == nil {
		return []WaitingExternal{}, nil
	}
	cands, err := s.WaitingExternalCandidates(ctx)
	if err != nil {
		return nil, err
	}
	return ResolveWaitingExternal(ctx, cands, checks), nil
}

// WaitingExternalCandidate は waiting_external の候補（検証中で終了していない run を持たない課題）と、
// その PR の成果物。ストアの読み取りだけで導き、チェックの取得には ResolveWaitingExternal を使う。
type WaitingExternalCandidate struct {
	challengeID string
	artifacts   []runArtifactRow
}

// PullRequests は候補の課題の成果物にある PR（repo "<owner>/<name>" と番号）を返す。読めない URL は飛ばす。
// 呼び出し側が、先頭の PR の取得の結果を待たずに、すべての PR の取得を始められるようにする。
func (c WaitingExternalCandidate) PullRequests() []PullRequestRef {
	var out []PullRequestRef
	for _, a := range c.artifacts {
		if a.Kind != artifactKindPR {
			continue
		}
		if repo, n, ok := parsePullRequestURL(a.Ref); ok {
			out = append(out, PullRequestRef{Repo: repo, Number: n})
		}
	}
	return out
}

// PullRequestRef は PR 1 件の指し先。
type PullRequestRef struct {
	Repo   string
	Number int
}

// WaitingExternalCandidates は ListWaitingExternal のうちストアを読む部分。返した値はストアを
// 参照しないので、ストアの借りを返した後に ResolveWaitingExternal へ渡してよい。
func (s *Store) WaitingExternalCandidates(ctx context.Context) ([]WaitingExternalCandidate, error) {
	var candidates []Challenge
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		all, err := listChallengesInStatuses(ctx, tx, []Status{StatusVerifying})
		if err != nil {
			return err
		}
		for _, ch := range all {
			cid, ok := parseChallengeID(ch.ID)
			if !ok {
				continue
			}
			active, err := challengeHasActiveRun(ctx, tx, cid)
			if err != nil {
				return err
			}
			if !active {
				candidates = append(candidates, ch)
			}
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	var out []WaitingExternalCandidate
	for _, ch := range candidates {
		vc, err := s.loadJ5Context(ctx, ch)
		if err != nil {
			if errors.Is(err, ErrValidation) {
				continue
			}
			return nil, err
		}
		out = append(out, WaitingExternalCandidate{challengeID: ch.ID, artifacts: vc.Artifacts})
	}
	return out, nil
}

// ResolveWaitingExternal は候補の PR のチェックを取得し、1 つでも完了していない課題を返す。
// ストアに触れない。取得に失敗した課題は載せない。
func ResolveWaitingExternal(ctx context.Context, cands []WaitingExternalCandidate, checks UpstreamCheckSource) []WaitingExternal {
	out := []WaitingExternal{}
	if checks == nil {
		return out
	}
	for _, c := range cands {
		prs, err := fetchPullRequestChecks(ctx, checks, c.artifacts)
		if err != nil {
			continue
		}
		if waitURL := pendingPullRequestURL(prs); waitURL != "" {
			out = append(out, WaitingExternal{ChallengeID: c.challengeID, PRURL: waitURL})
		}
	}
	return out
}

// labelDelegateFactsSection は、委譲先が値で返したこと（契約の出力の facts）の区画のラベル（指示文はこの名前で区画を指す）。
const labelDelegateFactsSection = "委譲先が値で返したこと"

// loadTaskContractFacts は、検証するタスク t の契約の実行（最後の 1 件）の facts の記録を返す（記録が無ければ nil）。
func loadTaskContractFacts(ctx context.Context, tx *sql.Tx, cid int64, t *Task) (map[string]string, error) {
	if t == nil {
		return nil, nil
	}
	id := taskIDPtr(t)
	if id == nil {
		return nil, nil
	}
	var raw sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT facts FROM contract_run WHERE challenge_id = ? AND task_id = ? AND kind = 'task' ORDER BY id DESC LIMIT 1`, cid, *id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !raw.Valid) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw.String), &m); err != nil {
		return nil, nil // 記録は core が書く形のはずだが、読めないときは区画を出さない
	}
	return m, nil
}

// formatFactsSection は facts の名前と値を、名前の辞書順に 1 行ずつ並べる（記録が無ければ空）。
func formatFactsSection(f map[string]string) string {
	if f == nil {
		return ""
	}
	names := make([]string, 0, len(f))
	for n := range f {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "- %s: %s\n", n, f[n])
	}
	if b.Len() == 0 {
		return "（値なし）"
	}
	return strings.TrimRight(b.String(), "\n")
}

func (v *j5ValidatedOutput) uncertainOptions(agent *AgentDeclaration) HoldOptionsInput {
	opts := stopHoldOptions(StopKindVerifyUncertain, agent)
	opts.QuestionTitle, opts.FallbackTitle = v.QuestionTitle, verificationTitle
	return opts
}
