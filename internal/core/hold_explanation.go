package core

// このファイルは、問い（hold）の説明（hold.explanation。docs/features/readable-waiting-question.md の要件 3〜5・9・11・12）を持つ:
// 保存する形・用意した文の組み立て・前に試したことの文。説明は問いと同じ書き込みで保存し、その後は変えない。
// question・options（id・label・description）・照合の値（holdCheckValue）には入れない。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// 説明の出どころ（HoldExplanation.Source）。
const (
	// HoldExplanationSourcePrepared は、止まった種類ごとの用意した文。
	HoldExplanationSourcePrepared = "prepared"
	// HoldExplanationSourceSupervisor は、監督役が書いた説明。
	HoldExplanationSourceSupervisor = "supervisor"
)

// holdExplanationVersion は説明の形の版。
const holdExplanationVersion = 1

// owner_text の選択肢の使い切ったときの行き先（契約の exhausted の値）。
const (
	exhaustedFail = "fail"
	exhaustedGate = "gate"
)

// 用意した文で使う固定の文。
const (
	preparedSituationFallback = "作業の途中で、答えを待って止まっています。"
	preparedEffectFallback    = "説明はありません"
	exhaustedFailEffect       = "やり直せる回数を使い切っているため、選ぶとこの作業は失敗で終わります"
	exhaustedGateEffect       = "やり直せる回数を使い切っているため、選ぶと、進め方を改めて確かめる問いに進みます"
	preparedReasonDefault     = "用意した文を出しています"
	preparedReasonNoSV        = "監督役を使わない設定のため、用意した文を出しています"
	preparedReasonLimit       = "監督役が答えられる回数の上限に達したため、用意した文を出しています"
	preparedReasonSVFailed    = "監督役の呼び出しが失敗したか、出力に不備があったため、用意した文を出しています"
	preparedReasonSVRaised    = "監督役が人へ上げましたが、説明が付かなかったため、用意した文を出しています"
)

// HoldExplanation は問いの説明。保存する形（hold.explanation の JSON）と、画面の API の元の形。
// Happened は「何が起きたか」、Assessment は「見立て」（空は「ありません」）、Recommendation は「おすすめ」（無ければ nil）。
// Options は問いの選択肢と同じ並びで、ID は問いの選択肢の識別。PreparedReason は用意した文にした理由（監督役の説明のときは空）。
type HoldExplanation struct {
	Version        int                            `json:"version"`
	Source         string                         `json:"source"`
	PreparedReason string                         `json:"prepared_reason"`
	Title          string                         `json:"title"`
	Happened       string                         `json:"happened"`
	Assessment     string                         `json:"assessment"`
	Recommendation *HoldExplanationRecommendation `json:"recommendation"`
	Options        []HoldExplanationOption        `json:"options"`
}

// HoldExplanationRecommendation はおすすめ。OptionID は問いの選択肢の識別。
type HoldExplanationRecommendation struct {
	OptionID string `json:"option_id"`
	Reason   string `json:"reason"`
}

// HoldExplanationOption は選択肢 1 つの説明。ID は問いの選択肢の識別、Label は表示名、Effect は選ぶと何が起きるか。
type HoldExplanationOption struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Effect string `json:"effect"`
}

// ContractOwnerText は契約の requested_action.owner_text（フローの定義の文）。Options のキーは渡す値。
type ContractOwnerText struct {
	Situation string
	Options   map[string]ContractOwnerOption
}

// ContractOwnerOption は owner_text の選択肢 1 つ。Exhausted は、使い切った選択肢にだけ入る行き先（fail か gate。無ければ空）。
type ContractOwnerOption struct {
	Label     string
	Effect    string
	Exhausted string
}

// preparedExplanationInput は用意した文の材料。保留を作る入口（insertHoldWithOptions）が、問いと同じ書き込みの中で説明にする。
type preparedExplanationInput struct {
	// Reason は用意した文にした理由（空なら既定の文）。
	Reason       string
	OwnerText    *ContractOwnerText
	PriorAnswers map[string]int
	// SpecDraft があれば、下書きの問いの保留の説明（何が起きたかと選択肢ごとの結果を、この値で決める）。契約の待ちの材料は使わない。
	SpecDraft *specDraftExplanationInput
}

// specDraftExplanationInput は下書きの問いの保留の説明の材料。Effects は選択肢の識別 → 選ぶとどうなるか。
type specDraftExplanationInput struct {
	Happened string
	Effects  map[string]string
}

// preparedFromContract は契約の待ちから用意した文の材料を作る（owner_text・prior_answers が無ければ nil の欄）。
func preparedFromContract(ra *ContractRequestedAction, reason string) *preparedExplanationInput {
	in := &preparedExplanationInput{Reason: reason}
	if ra != nil {
		in.OwnerText, in.PriorAnswers = ra.OwnerText, ra.PriorAnswers
	}
	return in
}

// explanationOptionName は選択肢 value の表示名。owner_text に書かれていればその label、無ければ渡す値そのまま
// （組み込みと同じ語でも、組み込みの表示名は当てない）。
func explanationOptionName(ot *ContractOwnerText, value string) string {
	if ot != nil {
		if o, ok := ot.Options[value]; ok && o.Label != "" {
			return o.Label
		}
	}
	return value
}

// PriorAnswersSentence は「前に試したこと」の文を作る（要件 5）。options は問いの選択肢（並びの順に文へ並べる）。
// 選択肢に無いキー・1 未満の回数は数えない。数えるものが無ければ空文字。監督役の説明でも用意した文でも同じ関数で足す。
// names は渡す値 → 表示名（無ければ渡す値そのまま）。
func PriorAnswersSentence(options []HoldOption, prior map[string]int, names func(value string) string) string {
	var parts []string
	for _, o := range options {
		n := prior[o.Label]
		if n < 1 {
			continue
		}
		name := o.Label
		if names != nil {
			name = names(o.Label)
		}
		parts = append(parts, fmt.Sprintf("「%s」を %d 回", name, n))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "、") + "試しましたが、同じ所で止まりました。"
}

// taskProgressSentence は課題のタスクの進みの文（要件 9 の 1）。数え方は進みの導出（loadProgressSource）と同じ。
// 表示している計画の版が無い・総数（取り消しを除く）が 0 件のときは空文字。
func taskProgressSentence(ctx context.Context, tx *sql.Tx, cid int64) (string, error) {
	total, done, ok, err := countShownPlanTasks(ctx, tx, cid)
	if err != nil || !ok || total == 0 {
		return "", err
	}
	return fmt.Sprintf("この課題の作業 %d 件のうち %d 件は終わっています。", total, done), nil
}

// buildPreparedExplanation は用意した文の説明を作る（保存の前。options は識別を振った後の問いの選択肢）。
func buildPreparedExplanation(ctx context.Context, tx *sql.Tx, cid int64, in *preparedExplanationInput, options []HoldOption, title string) (*HoldExplanation, error) {
	if sd := in.SpecDraft; sd != nil {
		ex := &HoldExplanation{
			Version: holdExplanationVersion, Source: HoldExplanationSourcePrepared, PreparedReason: preparedReasonDefault, Title: title,
			Happened: sd.Happened, Options: []HoldExplanationOption{},
		}
		for _, o := range options {
			effect, ok := sd.Effects[o.ID]
			if !ok {
				effect = preparedEffectFallback
			}
			ex.Options = append(ex.Options, HoldExplanationOption{ID: o.ID, Label: o.Label, Effect: effect})
		}
		return ex, nil
	}
	progress, err := taskProgressSentence(ctx, tx, cid)
	if err != nil {
		return nil, err
	}
	situation := preparedSituationFallback
	if in.OwnerText != nil && in.OwnerText.Situation != "" {
		situation = in.OwnerText.Situation
	}
	name := func(v string) string { return explanationOptionName(in.OwnerText, v) }
	ex := &HoldExplanation{
		Version: holdExplanationVersion, Source: HoldExplanationSourcePrepared, PreparedReason: in.Reason, Title: title,
		Happened: progress + situation + PriorAnswersSentence(options, in.PriorAnswers, name),
		Options:  []HoldExplanationOption{},
	}
	if ex.PreparedReason == "" {
		ex.PreparedReason = preparedReasonDefault
	}
	ex.Options = explanationOptions(in.OwnerText, options)
	return ex, nil
}

// explanationOptions は、問いの選択肢ごとの説明（表示名と、選ぶと何が起きるか）を、フローの定義の文から作る。
// 監督役の説明でも用意した文でも同じ文を使い、監督役の値は使わない。定義に書かれていない選択肢は、渡す値と「説明はありません」。
func explanationOptions(ot *ContractOwnerText, options []HoldOption) []HoldExplanationOption {
	out := []HoldExplanationOption{}
	for _, o := range options {
		eo := HoldExplanationOption{ID: o.ID, Label: o.Label, Effect: preparedEffectFallback}
		if ot != nil {
			if t, ok := ot.Options[o.Label]; ok {
				eo.Label, eo.Effect = t.Label, t.Effect
				switch t.Exhausted {
				case exhaustedFail:
					eo.Effect = exhaustedFailEffect
				case exhaustedGate:
					eo.Effect = exhaustedGateEffect
				}
			}
		}
		out = append(out, eo)
	}
	return out
}

// buildSupervisorExplanation は、検査を通った監督役の説明 sv から保存する説明を作る（保存の前。options は識別を振った後の問いの選択肢）。
// 「何が起きたか」の終わりへ、前に試したことの文を core が足す（用意した文と同じ関数）。おすすめは選択肢の識別へ写す。
func buildSupervisorExplanation(in *preparedExplanationInput, sv *SVExplanation, options []HoldOption) *HoldExplanation {
	name := func(v string) string { return explanationOptionName(in.OwnerText, v) }
	ex := &HoldExplanation{
		Version: holdExplanationVersion, Source: HoldExplanationSourceSupervisor, Title: sv.Title,
		Happened:   sv.Happened + PriorAnswersSentence(options, in.PriorAnswers, name),
		Assessment: sv.Assessment,
		Options:    explanationOptions(in.OwnerText, options),
	}
	if sv.RecommendedOption != nil && *sv.RecommendedOption != "" {
		for _, o := range options {
			if o.Label == *sv.RecommendedOption {
				ex.Recommendation = &HoldExplanationRecommendation{OptionID: o.ID, Reason: *sv.RecommendedReason}
				break
			}
		}
	}
	return ex
}

// marshalHoldExplanation は説明を hold.explanation 列へ入れる JSON にする（nil は NULL）。
func marshalHoldExplanation(ex *HoldExplanation) (any, error) {
	if ex == nil {
		return nil, nil
	}
	b, err := json.Marshal(ex)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// parseHoldExplanation は hold.explanation 列を読む。NULL・空は nil。
func parseHoldExplanation(raw sql.NullString) (*HoldExplanation, error) {
	if !raw.Valid || raw.String == "" {
		return nil, nil
	}
	var ex HoldExplanation
	if err := json.Unmarshal([]byte(raw.String), &ex); err != nil {
		return nil, fmt.Errorf("hold.explanation is not valid JSON: %w", err)
	}
	if ex.Options == nil {
		ex.Options = []HoldExplanationOption{}
	}
	return &ex, nil
}

// holdExplanationEligible は、この契約の待ちから作る保留が説明の対象か（S1: 答える者を限らない関門の待ち）。
// waitsForSupervisor は decider を見ないので、decider も確かめる。組み込みのフローの契約（internal/flow の gateAction）は、
// 答える者を限らない関門（定義が decider: any）も "parent" で出すので、"any" と "parent" を同じに扱う。人あて（"human"）は対象外。
// 予算の関門は waitsForSupervisor が除く（ra.Budget があれば別の写し先）。
func holdExplanationEligible(ra *ContractRequestedAction, artifacts []ContractArtifact) bool {
	return ra != nil && (ra.Decider == "any" || ra.Decider == "parent") && waitsForSupervisor(ra, artifacts)
}

// preparedReasonOfRoute は、監督役の入口が上げた待ちで、説明を用意した文にした理由。今の道で分かるもの
// （呼べなかった理由・呼び出しの失敗や出力の不備・説明の無い「上げる」）を入れる。回数の上限に達したときは、保留を作る入口が差し替える。
func preparedReasonOfRoute(route childRoute) string {
	switch {
	case route.ExplainReason != "":
		return route.ExplainReason
	case route.Reason != "":
		return strings.TrimSuffix(route.Reason, "。") + "ため、用意した文を出しています"
	case route.Escalation != nil && route.Escalation.FailedQuestion:
		return preparedReasonSVFailed
	case route.Escalation != nil:
		return preparedReasonSVRaised
	}
	return preparedReasonDefault
}
