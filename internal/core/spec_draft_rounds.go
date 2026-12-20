package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// このファイルは、下書きづくりの実行ごとの記録（問いにしなかった点と、2 人目の批評をした AI）を、課題の詳細のために読む。
// ストアに表・列は足さない。実行の facts（spec_unasked）と、ステップの記録（contract_run_step）から作る。
// 2 人目の批評をした AI は、AI の自己申告ではなく、走ったステップとその結果から出す。

const (
	// specUnaskedFact は、問いにしなかった点の一覧（JSON の配列の文字列）が載る facts の名前。
	specUnaskedFact = "spec_unasked"

	specCompanyClaude = "Claude"
	specCompanyCodex  = "Codex"
)

// SpecUnaskedKind は、問いにしなかった点の種類の閉集合。
type SpecUnaskedKind string

// SpecUnaskedKind の 3 値。
const (
	SpecUnaskedWriting        SpecUnaskedKind = "writing"
	SpecUnaskedImplementation SpecUnaskedKind = "implementation"
	SpecUnaskedMinor          SpecUnaskedKind = "minor"
)

// Label は種類の表示の語を返す。知らない値は値のまま返す。
func (k SpecUnaskedKind) Label() string {
	switch k {
	case SpecUnaskedWriting:
		return "書き方"
	case SpecUnaskedImplementation:
		return "実装する AI に任せる点"
	case SpecUnaskedMinor:
		return "軽い指摘"
	}
	return string(k)
}

// SpecUnaskedPoint は、問いにせず記録に残した点 1 件。
type SpecUnaskedPoint struct {
	Kind    SpecUnaskedKind `json:"kind"`
	Section string          `json:"section"`
	Point   string          `json:"point"`
	Note    string          `json:"note"`
}

// SpecSecondCritique は、1 回の実行で 2 人目の批評をした AI の記録。
type SpecSecondCritique struct {
	// Rounds は 2 人目の批評が走った回数、Replaced はそのうち、別の会社の AI が使えず代わりの批評で行った回数。
	Rounds, Replaced int
	// Reasons は代えた理由（結果の種類の名前: step_error・step_timeout・invalid_output・failure）。重複なし、初めて出た順。
	Reasons []string
	// Text は読む人に見せる 1 文。
	Text string
}

// SpecDraftRound は、下書きづくりの 1 回の実行の記録。
type SpecDraftRound struct {
	// Attempt は何回目の下書きか（この課題の下書きづくりの実行を古い順に 1 から数えた位置）。
	Attempt int
	// Unasked は問いにしなかった点。UnaskedUnreadable は、記録があるのに形が壊れていて読めなかったとき真（Unasked は空）。
	Unasked           []SpecUnaskedPoint
	UnaskedUnreadable bool
	// SecondCritique は 2 人目の批評の記録。批評のステップが走らなかった実行（古い実行・別のフロー）は nil。
	SecondCritique *SpecSecondCritique
}

// specCritiqueSteps は、下書きづくりのフローごとの 2 人目の批評のステップの名前。
type specCritiqueSteps struct {
	primary, fallback string
	// primaryCompany は 2 人目（別の会社）、fallbackCompany は代わりの批評の会社。
	primaryCompany, fallbackCompany string
}

func specCritiqueStepsOf(flow string) (specCritiqueSteps, bool) {
	switch flow {
	case specDraftFlowName:
		return specCritiqueSteps{"critique-codex", "critique-fallback", specCompanyCodex, specCompanyClaude}, true
	case specDraftCodexFlowName:
		return specCritiqueSteps{"implementability", "implementability-fallback", specCompanyClaude, specCompanyCodex}, true
	}
	return specCritiqueSteps{}, false
}

// specReplaceReasonPhrase は、2 人目の結果の種類を、「<会社> が…ため」の「…」にする語（知らない結果は空）。
func specReplaceReasonPhrase(outcome string) string {
	switch outcome {
	case "step_error":
		return "使えなかった"
	case "step_timeout":
		return "時間切れになった"
	case "invalid_output":
		return "出力の形が合わなかった"
	case flowOutcomeFailure:
		return "批評を終えられなかった"
	}
	return ""
}

type specStepRow struct{ step, outcome, engine string }

// specSecondCritiqueOf は、実行のステップの記録（走った順）から 2 人目の批評の記録を作る（批評が終わった回が無ければ nil）。
// 終わった回だけを数える: 2 人目のステップが ok、または代えた先のステップが ok で終わった回。結果が無い（実行中）・代えた先も終えられなかった回は数えない。
// 2 人目のステップの engine が、いまのフローの定義の会社と合わない実行（Codex 版が 2 人目も Codex だった古い実行）は、記録を作らない。
func specSecondCritiqueOf(flow string, steps []specStepRow) *SpecSecondCritique {
	cs, ok := specCritiqueStepsOf(flow)
	if !ok {
		return nil
	}
	c := &SpecSecondCritique{}
	for i, s := range steps {
		if s.step != cs.primary {
			continue
		}
		if (cs.primaryCompany == specCompanyCodex) != (s.engine == "codex") {
			return nil
		}
		switch {
		case s.outcome == "ok":
			c.Rounds++
		case specReplaceReasonPhrase(s.outcome) != "" && i+1 < len(steps) && steps[i+1].step == cs.fallback && steps[i+1].outcome == "ok":
			c.Rounds++
			c.Replaced++
			if !slices.Contains(c.Reasons, s.outcome) {
				c.Reasons = append(c.Reasons, s.outcome)
			}
		}
	}
	if c.Rounds == 0 {
		return nil
	}
	var phrases []string
	for _, r := range c.Reasons {
		phrases = append(phrases, cs.primaryCompany+" が"+specReplaceReasonPhrase(r))
	}
	switch {
	case c.Replaced == 0:
		c.Text = fmt.Sprintf("2 人目の批評は別の会社の AI（%s）が行った", cs.primaryCompany)
	case c.Replaced == c.Rounds:
		c.Text = fmt.Sprintf("2 人目の批評は %s で行った（%sため）", cs.fallbackCompany, strings.Join(phrases, "・"))
	default:
		c.Text = fmt.Sprintf("2 人目の批評は、%s で行った回があった（%sため。%d 回中 %d 回）", cs.fallbackCompany, strings.Join(phrases, "・"), c.Rounds, c.Replaced)
	}
	return c
}

// parseSpecUnasked は facts の spec_unasked を読む。無ければ空（誤りなし）。形が壊れていれば ok=false。
func parseSpecUnasked(facts map[string]string) (points []SpecUnaskedPoint, ok bool) {
	raw, has := facts[specUnaskedFact]
	if !has {
		return nil, true
	}
	if !strings.HasPrefix(strings.TrimSpace(raw), "[") {
		return nil, false
	}
	// 要素の形（必須の 4 項目・種類が 3 値のどれか）も確かめる。null や欠けた項目は壊れた記録にする。
	var items []struct {
		Kind, Section, Point, Note *string
	}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, false
	}
	for _, it := range items {
		if it.Kind == nil || it.Section == nil || it.Point == nil || it.Note == nil {
			return nil, false
		}
		k := SpecUnaskedKind(*it.Kind)
		if k != SpecUnaskedWriting && k != SpecUnaskedImplementation && k != SpecUnaskedMinor {
			return nil, false
		}
		points = append(points, SpecUnaskedPoint{Kind: k, Section: *it.Section, Point: *it.Point, Note: *it.Note})
	}
	return points, true
}

// loadSpecDraftRounds は課題 cid の下書きづくりの実行（contract_run の kind が spec）を古い順に読み、記録のある実行だけ返す。
// 実行の facts が壊れていても誤りにせず、その実行の分を読めなかった印にする。
func loadSpecDraftRounds(ctx context.Context, tx *sql.Tx, cid int64) ([]SpecDraftRound, error) {
	type runRow struct {
		id          int64
		flow, facts string
	}
	var runs []runRow
	err := forEachRow(ctx, tx, `SELECT id, COALESCE(flow, ''), COALESCE(facts, '') FROM contract_run WHERE challenge_id = ? AND kind = 'spec' ORDER BY id`,
		[]any{cid}, func(rows *sql.Rows) error {
			var r runRow
			if err := rows.Scan(&r.id, &r.flow, &r.facts); err != nil {
				return err
			}
			runs = append(runs, r)
			return nil
		})
	if err != nil {
		return nil, err
	}
	rounds := []SpecDraftRound{}
	for i, r := range runs {
		var steps []specStepRow
		err := forEachRow(ctx, tx, `SELECT step, COALESCE(outcome, ''), COALESCE(engine, '') FROM contract_run_step WHERE contract_run_id = ? ORDER BY seq`,
			[]any{r.id}, func(rows *sql.Rows) error {
				var s specStepRow
				if err := rows.Scan(&s.step, &s.outcome, &s.engine); err != nil {
					return err
				}
				steps = append(steps, s)
				return nil
			})
		if err != nil {
			return nil, err
		}
		round := SpecDraftRound{Attempt: i + 1, SecondCritique: specSecondCritiqueOf(r.flow, steps)}
		var facts map[string]string
		if r.facts != "" {
			if json.Unmarshal([]byte(r.facts), &facts) != nil {
				round.UnaskedUnreadable = true
			}
		}
		if !round.UnaskedUnreadable {
			points, ok := parseSpecUnasked(facts)
			round.Unasked, round.UnaskedUnreadable = points, !ok
		}
		if len(round.Unasked) > 0 || round.UnaskedUnreadable || round.SecondCritique != nil {
			rounds = append(rounds, round)
		}
	}
	return rounds, nil
}
