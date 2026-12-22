package invoker

import "testing"

// このファイルは docs/features/plan-approval-summary.md の 8.2・8.3・8.5 の、計画を作る判断点の指示文の決まりを確かめる。
// 1 行の中の決まりを 1 つでも欠くと、その行の試験が落ちる。禁止語の検査は internal/cli の TestRealPrompts_ContainNoForbiddenTerms が持つ。

func j2SummaryLine(t *testing.T) string {
	return j2JudgmentLine(t, "   - 依頼の要約（request_summary）")
}

func j2DifferencesLine(t *testing.T) string {
	return j2JudgmentLine(t, "   - 違う点（request_differences）")
}

func j2ComparisonLine(t *testing.T) string {
	return j2JudgmentLine(t, "   - 比べ方")
}

func TestInstructions_J2RequestSummary_AC353fb3a6(t *testing.T) {
	requirePhrases(t, "the request summary rule", j2SummaryLine(t),
		"何に困っていて、どうしたいかを", "計画の中身ではなく依頼をもとに", "1〜2 文で書く", "200 字以内", "改行なし")
}

func TestInstructions_J2FourLabelsAndTheirMeanings_AC6a0a4108(t *testing.T) {
	requirePhrases(t, "the labels rule", j2DifferencesLine(t),
		"missing=入らない（頼んだのに無い）", "added=増えた（頼まず増えた作業）",
		"ai_decided=AI が決めた（要求で決めておらず使い勝手・費用・安全などに効く決定）",
		"hard_to_undo=戻しにくい（データの形式の変更など戻すのが難しいもの）")
}

func TestInstructions_J2OneLabelPerDifference_AC5641745e(t *testing.T) {
	requirePhrases(t, "the one-label rule", j2DifferencesLine(t), "1 件に札（kind）を 1 つ付けて", "120 字以内", "20 件まで")
}

func TestInstructions_J2PrefersHardToUndo_AC03355ebf(t *testing.T) {
	requirePhrases(t, "the priority rule", j2DifferencesLine(t), "2 つ以上の札に当たれば hard_to_undo を優先")
}

func TestInstructions_J2WritesDoubtfulOnesAsDifferences_AC1b8cce26(t *testing.T) {
	requirePhrases(t, "the doubt rule", j2DifferencesLine(t), "迷ったら違う点として書く")
}

func TestInstructions_J2EmptyArrayOnlyWhenVerified_AC08b98a6d(t *testing.T) {
	requirePhrases(t, "the empty-array rule", j2DifferencesLine(t), "違う点が無いと確かめたときだけ []", "見比べられなければ null")
}

func TestInstructions_J2SkipsTrivialDecisions_ACddecfff3(t *testing.T) {
	requirePhrases(t, "the trivial-decision rule", j2DifferencesLine(t), "利用者に影響しない細かい決定", "書かない")
}

func TestInstructions_J2SkipsInternalNames_ACf0e406bd(t *testing.T) {
	requirePhrases(t, "the internal-name rule", j2DifferencesLine(t), "内部の名前・番号・ファイルの場所", "書かない")
}

func TestInstructions_J2DoesNotRepeatQuestions_AC3a526f4c(t *testing.T) {
	requirePhrases(t, "the question rule", j2DifferencesLine(t), "答えが要る問いにした点", "書かない")
}

func TestInstructions_J2SkipsWhatTheOwnerAnswerRemoved_ACb24a4ab4(t *testing.T) {
	requirePhrases(t, "the owner-answer rule", j2DifferencesLine(t), "オーナーの回答で外したもの", "書かない")
}

func TestInstructions_J2ChecksWhatIsLeftOut_AC68df86ca(t *testing.T) {
	requirePhrases(t, "the left-out rule", j2ComparisonLine(t),
		"受け持たない受入基準", "達成条件から外した項目", "やらないこと", "取り込み元の残り", "別の課題として登録が要る残り",
		"も確かめ", "依頼にあるものは missing に書く")
}

func TestInstructions_J2DoesNotCountOtherSegments_AC1567f5b3(t *testing.T) {
	requirePhrases(t, "the segment rule", j2ComparisonLine(t), "要求を区切りに分けた課題の依頼は要求の文書のうち課題の受け持つ範囲だけで、ほかの区切りが受け持つものは数えない")
}

func TestInstructions_J2WhatCountsAsTheRequest_ACd91a7c78(t *testing.T) {
	requirePhrases(t, "the request rule", j2ComparisonLine(t),
		"要求の文書（無ければ課題の説明と達成条件。取り込み元の対応があれば上流の Issue の本文も）", "その後のオーナーの回答", "問いと回答", "差し戻しの理由", "仮決めの直し",
		"食い違えば後を優先", "相手は前の版でなく依頼", "回答どおりに変えたことは書かない")
}

func TestInstructions_J2SupervisorAnswersAreNotTheRequest_ACd7195f19(t *testing.T) {
	requirePhrases(t, "the supervisor rule", j2ComparisonLine(t), "スーパーバイザーの答えは依頼に数えない。それと仕様の文書の決定は、依頼にもオーナーの答えにも無く使い勝手・費用・安全などに効くなら ai_decided に書く")
}

func TestInstructions_J2SpecDecisionsAreAIDecided_AC0bb07f52(t *testing.T) {
	requirePhrases(t, "the spec-decision rule", j2ComparisonLine(t),
		"仕様の文書の決定は、依頼にもオーナーの答えにも無く使い勝手・費用・安全などに効くなら ai_decided")
}

func TestInstructions_J2SplitsHardToUndoByWhetherTheRequestSaysIt_ACbbc8bf9b(t *testing.T) {
	requirePhrases(t, "the hard-to-undo rule", j2DifferencesLine(t),
		"戻しにくい作業は、依頼にはっきり書かれていれば書かず、書かれていなければ hard_to_undo に書く")
}

// 区画「下書きづくりの答え」の説明と、足す形の呼び出しでこの 2 欄を求めない旨。
func TestInstructions_J2DescribesTheSpecDraftAnswersSection(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 読むもの"), "- 「下書きづくりの答え」:")
	requirePhrases(t, "the section bullet", line, "問い・答え・答えた者（オーナーかスーパーバイザー）", "オーナーの添え書き")
	requirePhrases(t, "the comparison rule", j2ComparisonLine(t), "「下書きづくりの答え」のオーナー分")
	requirePhrases(t, "the expand section", promptSection(t, j2Instructions(t), "## 足す形の呼び出し"), "request_summary・request_differences・request_decision_changed は書かない")
}

// 分量の調整で縮めた文が、判断の規則を落としていない（成果の検証で同じ head の差分と根拠を参照できるようにする旨）。
func TestInstructions_J2KeepsTheEvidenceReferenceRule(t *testing.T) {
	requirePhrases(t, "the J2 instructions", j2Instructions(t), "成果の検証で同じ head の差分と根拠を参照できるようにする")
}
