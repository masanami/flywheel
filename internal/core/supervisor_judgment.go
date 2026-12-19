package core

// このファイルはスーパーバイザーの判断点（SV。区切り S4b-2）の出力の型・出力スキーマ・検査を持つ。
// 判断点は型つきの値を返すだけで、ストアを書かない。手の実行・段・入力の組み立ては後のタスク。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

// SVOutput はスーパーバイザーの判断点の出力。
// Hand は選んだ手、Findings は調べたこと（必須）、Note は手に添える文、Basis は根拠の場所、Recommendation はオーナーへ上げるときの推奨
// （Hand が escalate のとき必須）、Options はオーナーへ上げるときに付ける選択肢（escalate のときだけ。無くてもよい）、Conditions は
// フォローアップへ回す条件の番号（入力の「回せる条件」の番号。split_followup のとき 1 件以上）。
// Answers は問いへの答え（Hand が answer のとき。問いと同じ件数・同じ並びで、答えない問いの要素は nil〔JSON の null〕。
// nil でない要素は 1 件以上）。委譲先の問いは全部に答える必要があり、nil を含む出力は checkChildAnswers が不備にする。
type SVOutput struct {
	Hand           SupervisorHand    `json:"hand"`
	Findings       string            `json:"findings"`
	Note           string            `json:"note"`
	Basis          []SupervisorBasis `json:"basis"`
	Recommendation string            `json:"recommendation"`
	Options        []SVOption        `json:"options"`
	Conditions     []int             `json:"conditions"`
	Answers        []*SVAnswer       `json:"answers"`
	// SVDeclaration は proceed の区分・要約・理由・ほかの案の申告（出力の最上位に置く。任意で、無い・null・型が違うときも出力は不正にならない）。
	SVDeclaration
	// Explanation は、答える者を限らない関門の待ちを人へ上げるときの説明（任意。無くてもほかの欄は今までどおり受け付ける）。
	// 欄の不足・長さの外れ・混じりものは出力の不備にせず、検査（checkSVExplanation）が説明だけを使わない。
	Explanation *SVExplanation `json:"explanation,omitempty"`
}

// SVExplanation は、監督役が人へ上げる問いに書く説明（docs/features/readable-waiting-question.md の要件 6）。
// 欄が足りないことは出力の不備にしないので、全部の欄を任意にして読む。
type SVExplanation struct {
	Title      string `json:"title"`
	Happened   string `json:"happened"`
	Assessment string `json:"assessment"`
	// おすすめの 2 欄は、欄を省いたこと（nil）と、勧められないので空にしたこと（空文字）を区別する。
	RecommendedOption *string `json:"recommended_option"`
	RecommendedReason *string `json:"recommended_reason"`
}

// SVAnswer は問い 1 件への答え。Answer は、選択肢がある問いでは選んだ選択肢の見出し、無い問いでは回答の文。
// Choice は、下書きの問いで選んだ選択肢の番号（1 から。区画「残った問い」の番号と同じ）。欠け・null は nil で、「番号を持たない」を表す
// （0 と見分けるためにポインタにする）。Choice を持つ答えは、記録へは番号で引いた記録の見出しを写し、Answer の文は使わない。
// 委譲先の問いは Choice を読まない。
// Basis は根拠の場所（core が、ワークスペースの根の下の通常のファイルであることを確かめる）。
type SVAnswer struct {
	Choice *int              `json:"choice,omitempty"`
	Answer string            `json:"answer"`
	Basis  []SupervisorBasis `json:"basis"`
	// SVDeclaration はこの答えの区分・要約・理由・ほかの案の申告（任意）。
	SVDeclaration
}

// SVOption はスーパーバイザーが付ける選択肢 1 つ（見出しと説明だけ。識別は core が並びの順に o1・o2… と振る）。
type SVOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// HoldOptions は選択肢を保留の選択肢へ写す（識別は空のまま。保留を作る入口が振る）。
func (o SVOutput) HoldOptions() []HoldOption {
	out := make([]HoldOption, 0, len(o.Options))
	for _, v := range o.Options {
		out = append(out, HoldOption{Label: v.Label, Description: v.Description})
	}
	return out
}

// svOptionsMin・svOptionsMax はスーパーバイザーが付ける選択肢の件数の範囲（スーパーバイザーの選択肢だけに当てる）。
const (
	svOptionsMin = 2
	svOptionsMax = 6
)

// ErrSVOutputInvalid は、スーパーバイザーの出力が形・必須の項目・閉集合の条件を満たさないことを表す。
var ErrSVOutputInvalid = fmt.Errorf("core: invalid supervisor judgment output")

// svDeclarationSchemaProperties は、区分・要約・理由・ほかの案の欄のスキーマ（出力の最上位と answers の要素に同じキーで置く。どれも任意で、required に入れない）。
// review_class に enum を置かない（知らない値で出力全体が不正にならないよう、値は説明で伝え、core が読むときに見てほしいものへ丸める）。
func svDeclarationSchemaProperties() map[string]any {
	return map[string]any{
		"review_class": map[string]any{"type": []string{"string", "null"},
			"description": "この決定を人が後で見るべきか。review（見てほしいもの）か record_only（記録だけのもの）。迷うときは review"},
		"summary":      map[string]any{"type": []string{"string", "null"}, "description": "何をどう決めたかの 1 行"},
		"reason":       map[string]any{"type": []string{"string", "null"}, "description": "そう決めた理由"},
		"alternatives": map[string]any{"type": []string{"array", "null"}, "items": map[string]any{"type": "string"}, "description": "選ばなかった案の並び"},
	}
}

// svOutputSchema は SV の `--json-schema` に渡すスキーマ。手の値は SupervisorHandValues から作る。
func svOutputSchema() []byte {
	hands := make([]string, 0, len(supervisorHandValues))
	for _, h := range supervisorHandValues {
		hands = append(hands, string(h))
	}
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"hand":           map[string]any{"type": "string", "enum": hands},
			"findings":       map[string]any{"type": "string"},
			"note":           map[string]any{"type": "string"},
			"recommendation": map[string]any{"type": "string"},
			"basis": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":    map[string]any{"type": "string"},
						"locator": map[string]any{"type": "string"},
					},
					"required":             []string{"path", "locator"},
					"additionalProperties": false,
				},
			},
			"options": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"label":       map[string]any{"type": "string"},
						"description": map[string]any{"type": "string"},
					},
					"required":             []string{"label", "description"},
					"additionalProperties": false,
				},
			},
			"conditions": map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1}},
			// 任意。答える者を限らない関門の待ちを上げるときの説明。長さ・混じりものの検査は core が行う（スキーマでは形だけ）。
			"explanation": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":              map[string]any{"type": "string"},
					"happened":           map[string]any{"type": "string"},
					"assessment":         map[string]any{"type": "string"},
					"recommended_option": map[string]any{"type": "string"},
					"recommended_reason": map[string]any{"type": "string"},
				},
				"required":             []string{"title", "happened", "assessment", "recommended_option", "recommended_reason"},
				"additionalProperties": false,
			},
			"answers": map[string]any{
				"type": "array",
				// null は「この問いには答えない」。properties・required はオブジェクトの要素にだけ効く。
				"items": map[string]any{
					"type": []string{"object", "null"},
					"properties": map[string]any{
						// 任意。選んだ選択肢の番号（1 以上の整数）か null（持たない）。
						"choice": map[string]any{"type": []string{"integer", "null"}, "minimum": 1},
						"answer": map[string]any{"type": "string"},
						"basis": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"path":    map[string]any{"type": "string"},
									"locator": map[string]any{"type": "string"},
								},
								"required":             []string{"path", "locator"},
								"additionalProperties": false,
							},
						},
					},
					"required":             []string{"answer", "basis"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"hand", "findings", "note", "basis", "recommendation", "options", "conditions", "answers"},
		"additionalProperties": false,
	}
	props := schema["properties"].(map[string]any)
	maps.Copy(props, svDeclarationSchemaProperties())
	answerProps := props["answers"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	maps.Copy(answerProps, svDeclarationSchemaProperties())
	b, _ := json.Marshal(schema)
	return b
}

// SVOutputSchema は SV の出力スキーマ（JSON）を返す。
func SVOutputSchema() []byte { return svOutputSchema() }

// ParseSVOutput はスーパーバイザーの出力の JSON を読んで検査する。allowed は入力に渡した選べる手の一覧で、hand がその外なら誤り。
// 検査: 未知のキー・手の閉集合の外・空の findings・手ごとの必須（reverify・send_back・replan・defer・approve_plan・proceed は note〔proceed は conditions が空〕、escalate は recommendation、
// split_followup は conditions が 1 件以上で重ならない正の整数）・options は escalate のときだけ（選択肢の形は保留の選択肢と同じ決まり）・
// answers は answer のときだけで、null でない要素が 1 件以上あり、その答えが空でないこと（null の要素は形の誤りにしない）。
// 誤りは ErrSVOutputInvalid（%w）。
func ParseSVOutput(data []byte, allowed []SupervisorHand) (*SVOutput, error) {
	var out SVOutput
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSVOutputInvalid, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: trailing data", ErrSVOutputInvalid)
	}
	if _, ok := ParseSupervisorHand(string(out.Hand)); !ok {
		return nil, fmt.Errorf("%w: unknown hand %q", ErrSVOutputInvalid, out.Hand)
	}
	permitted := false
	for _, h := range allowed {
		if h == out.Hand {
			permitted = true
		}
	}
	if !permitted {
		return nil, fmt.Errorf("%w: hand %q is not among the offered hands", ErrSVOutputInvalid, out.Hand)
	}
	if strings.TrimSpace(out.Findings) == "" {
		return nil, fmt.Errorf("%w: findings is required", ErrSVOutputInvalid)
	}
	switch out.Hand {
	case HandReverify, HandSendBack, HandReplan, HandDefer, HandApprovePlan:
		if strings.TrimSpace(out.Note) == "" {
			return nil, fmt.Errorf("%w: note is required for %s", ErrSVOutputInvalid, out.Hand)
		}
	case HandProceed:
		// 進める訳（残った問いごとに、振る舞いも範囲も変えない訳）が必須。根拠の場所（basis）は求めず、数えも検査もしない。
		if strings.TrimSpace(out.Note) == "" {
			return nil, fmt.Errorf("%w: note is required for %s", ErrSVOutputInvalid, out.Hand)
		}
		if len(out.Conditions) > 0 {
			return nil, fmt.Errorf("%w: conditions are not for %s", ErrSVOutputInvalid, out.Hand)
		}
	case HandEscalate:
		if strings.TrimSpace(out.Recommendation) == "" {
			return nil, fmt.Errorf("%w: recommendation is required for %s", ErrSVOutputInvalid, out.Hand)
		}
	case HandSplitFollowup:
		if strings.TrimSpace(out.Note) == "" || len(out.Conditions) == 0 {
			return nil, fmt.Errorf("%w: note and at least one condition are required for %s", ErrSVOutputInvalid, out.Hand)
		}
		seen := map[int]bool{}
		for _, n := range out.Conditions {
			if n < 1 || seen[n] {
				return nil, fmt.Errorf("%w: condition numbers must be distinct integers from 1", ErrSVOutputInvalid)
			}
			seen[n] = true
		}
	}
	answered := 0
	for i, a := range out.Answers {
		if a == nil {
			continue
		}
		if strings.TrimSpace(a.Answer) == "" {
			return nil, fmt.Errorf("%w: answer %d is empty", ErrSVOutputInvalid, i+1)
		}
		if a.Choice != nil && *a.Choice < 1 { // 出力スキーマの minimum（1）を、スキーマを検証しない経路でも core で確かめる。
			return nil, fmt.Errorf("%w: choice of answer %d must be 1 or more, got %d", ErrSVOutputInvalid, i+1, *a.Choice)
		}
		answered++
	}
	switch {
	case out.Hand == HandAnswer && answered == 0:
		return nil, fmt.Errorf("%w: at least one answer is required for %s", ErrSVOutputInvalid, out.Hand)
	case out.Hand != HandAnswer && len(out.Answers) > 0:
		return nil, fmt.Errorf("%w: answers are only for %s", ErrSVOutputInvalid, HandAnswer)
	}
	if len(out.Options) > 0 {
		if out.Hand != HandEscalate {
			return nil, fmt.Errorf("%w: options are only for escalate", ErrSVOutputInvalid)
		}
		if n := len(out.Options); n < svOptionsMin || n > svOptionsMax {
			return nil, fmt.Errorf("%w: options must be %d to %d, got %d", ErrSVOutputInvalid, svOptionsMin, svOptionsMax, n)
		}
		if _, _, err := resolveHoldOptions(out.HoldOptions()); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSVOutputInvalid, err)
		}
	}
	return &out, nil
}

// checkPlanApprovalOutput は、計画の承認の出番（止まり方 plan_approval）の出力の、この出番だけの規則を確かめる。
// 手は approve_plan か escalate だけ（ほかの手は、選べる手の外として ParseSVOutput が先に断る）。options・conditions・answers に値があれば不正
// （保留の道の escalate は選択肢を持てるが、計画の承認は持てない）。根拠（basis）の件数は求めず、数えない。
func checkPlanApprovalOutput(out *SVOutput) error {
	if out.Hand != HandApprovePlan && out.Hand != HandEscalate {
		return fmt.Errorf("%w: hand %q is not for plan approval", ErrSVOutputInvalid, out.Hand)
	}
	if len(out.Options) > 0 || len(out.Conditions) > 0 || len(out.Answers) > 0 {
		return fmt.Errorf("%w: options, conditions and answers are not for plan approval", ErrSVOutputInvalid)
	}
	return nil
}
