package core

// このファイルは #84（親要件チケット #77・docs/features/m3-invoker-delegation.md
// §J1 分類・§クリティカル設計決定 5〈M3H5〉）が持つ、J1（分類）固有の出力の
// 検査・課題への写像・対象の選び方・`classify --auto` の本体
// （Store.ClassifyAutoJ1）を持つ。判断点に依らない共通の部分は
// judgment_common.go に置く。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// --- J1 の出力スキーマ・検査 ---

// j1RawOutput は J1 の構造化出力（`--json-schema` に渡した形）をそのまま
// 受ける生の形（§IF / API「判断点の出力」J1 の行）。
type j1RawOutput struct {
	Verdict       string          `json:"verdict"`
	Priority      *string         `json:"priority"`
	Size          *string         `json:"size"`
	Reason        string          `json:"reason"`
	Question      *string         `json:"question"`
	QuestionTitle json.RawMessage `json:"question_title,omitempty"`
	// Headline・Context は課題カードの「一言で」「位置づけ」（S4。M4H7・M4P35）。
	Headline *string `json:"headline"`
	Context  *string `json:"context"`
	// FitsOneSlice は区切り 1 つに収まるか。mine では必須。
	FitsOneSlice *bool `json:"fits_one_slice"`
	// GoalIDs は課題が向いている目標の ID（"G-<n>"）。入力の「目標」区画にある active の目標から選ぶ。無ければ空か null。
	GoalIDs []string `json:"goal_ids"`
}

// j1ValidatedOutput は core の閉集合・必須の組の検査を通った J1 の出力
// （§invoker の共通の規則「判断点の出力に未知の値・閉集合の外の値…があれば
// invalid_output にする」・§J1「判定が mine の出力は、優先度を必須とする」
// 「判定が uncertain の出力は、問いを必須とする」）。
type j1ValidatedOutput struct {
	Verdict       J1Verdict
	Priority      *Priority
	Size          *JudgmentSize
	Reason        string
	Question      *string
	QuestionTitle string
	// Headline・Context は検査を通った値だけを持つ。mine では必ず非 nil。
	// uncertain・not_mine では空白だけ・上限超えの値を nil（無いもの）にして持つ。
	Headline *string
	Context  *string
	// FitsOneSlice は mine だけが持つ（mine では必ず非 nil。uncertain・not_mine の値は使わないので nil）。
	FitsOneSlice *bool
	// GoalIDs は形（G-<n>）の検査を通った目標の ID（重複なし）。存在・active かは書き込みの時点で見る。
	GoalIDs []string
}

// j1OutputSchema は J1 の `--json-schema` に渡すスキーマを返す（§IF / API
// 「判断点の出力」の J1 の行から機械的に組み立てる。閉集合の値は
// core.J1VerdictValues・core.acceptedPriorityValues・core.JudgmentSizeValues の
// 定義を直接参照し、手で書き写さない）。
func j1OutputSchema() []byte {
	verdicts := make([]string, 0, len(J1VerdictValues))
	for _, v := range J1VerdictValues {
		verdicts = append(verdicts, string(v))
	}
	priorities := make([]any, 0, len(acceptedPriorityValues)+1)
	for _, v := range acceptedPriorityValues {
		priorities = append(priorities, string(v))
	}
	priorities = append(priorities, nil)
	sizes := []any{string(JudgmentSizeS), string(JudgmentSizeM), string(JudgmentSizeL), nil}

	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"verdict":        map[string]any{"type": "string", "enum": verdicts},
			"fits_one_slice": map[string]any{"type": []string{"boolean", "null"}, "description": "区切り 1 つに収まるか"},
			"priority":       map[string]any{"type": []string{"string", "null"}, "enum": priorities},
			"size":           map[string]any{"type": []string{"string", "null"}, "enum": sizes},
			"reason":         map[string]any{"type": "string"},
			"question_title": questionTitleSchema(),
			"question":       map[string]any{"type": []string{"string", "null"}},
			"headline":       map[string]any{"type": []string{"string", "null"}},
			"goal_ids":       map[string]any{"type": []string{"array", "null"}, "items": map[string]any{"type": "string"}, "description": "この課題が向いている目標の ID（入力の「目標」区画の G-<n>。向いていなければ空）"},
			"context":        map[string]any{"type": []string{"string", "null"}, "description": "位置づけ（この課題が全体の計画のどこにあり、なぜ要るか）"},
		},
		"required":             []string{"verdict", "reason"},
		"additionalProperties": false,
	}
	// encoding/json は map[string]any のキーを常にアルファベット順で出力する
	// ため、この関数の戻り値は呼び出しのたびに決定的である。エラーは
	// schema が常に json.Marshal 可能な静的なリテラルであるため起こりえない。
	b, _ := json.Marshal(schema)
	return b
}

// validateJ1Output は data（run の StructuredOutput）を検査する
// （§結果の判別「core が閉集合と必須の組…を検査し直す」）。閉集合の外の値・
// 必須の組（mine→priority・uncertain→question）の欠落・JSON として解釈
// できない場合は ok=false を返す。
func validateJ1Output(data []byte) (*j1ValidatedOutput, bool) {
	var raw j1RawOutput
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, false
	}

	verdict := J1Verdict(raw.Verdict)
	switch verdict {
	case J1VerdictMine, J1VerdictNotMine, J1VerdictUncertain:
	default:
		return nil, false
	}

	var priority *Priority
	if raw.Priority != nil {
		p, ok := ParsePriority(*raw.Priority)
		if !ok {
			return nil, false
		}
		priority = &p
	}

	var size *JudgmentSize
	if raw.Size != nil {
		switch JudgmentSize(*raw.Size) {
		case JudgmentSizeS, JudgmentSizeM, JudgmentSizeL:
			s := JudgmentSize(*raw.Size)
			size = &s
		default:
			return nil, false
		}
	}

	if verdict == J1VerdictMine && priority == nil {
		return nil, false
	}
	if verdict == J1VerdictUncertain && (raw.Question == nil || strings.TrimSpace(*raw.Question) == "") {
		return nil, false
	}

	// 一言で・位置づけ（M4P35）: mine は両方とも検査を通る値が必須。それ以外は
	// 検査を通る値だけを採り、通らない値は「無いもの」として判定を捨てない。
	headline := checkedJ1Text(raw.Headline, CheckHeadline)
	jctx := checkedJ1Text(raw.Context, CheckContext)
	if verdict == J1VerdictMine && (headline == nil || jctx == nil) {
		return nil, false
	}

	var fits *bool
	if verdict == J1VerdictMine {
		if raw.FitsOneSlice == nil {
			return nil, false
		}
		fits = raw.FitsOneSlice
	}

	var goalIDs []string
	seen := map[string]bool{}
	for _, g := range raw.GoalIDs {
		if _, ok := parseGoalID(g); !ok {
			return nil, false
		}
		if !seen[g] {
			seen[g] = true
			goalIDs = append(goalIDs, g)
		}
	}

	return &j1ValidatedOutput{Verdict: verdict, Priority: priority, Size: size, Reason: raw.Reason, QuestionTitle: decodedQuestionTitle(raw.QuestionTitle), Question: raw.Question, Headline: headline, Context: jctx, FitsOneSlice: fits, GoalIDs: goalIDs}, true
}

// checkedJ1Text は s が非 nil で check を通るときだけ s を返す（通らなければ nil）。
func checkedJ1Text(s *string, check func(string) error) *string {
	if s == nil || check(*s) != nil {
		return nil
	}
	return s
}

// --- J1 の対象の選び方 ---

// j1NotMineInfo は、対象の課題が直近の J1 の判定で not_mine となり、その後
// 版が変わっていない（＝自動の対象から外れている）ことを表す。
type j1NotMineInfo struct {
	RunID  string
	Reason string
}

// j1NotMineIfCurrent は challengeID・version の課題が §J1「判定が not_mine
// で、その判定をした時点から課題の版が変わっていない課題は、周の中で自動で
// 選ぶ J1 の対象から外す」に当たるかを判定する。当たらなければ nil を返す
// （直近の succeeded な J1 の run が無い・verdict が not_mine でない・版が
// 変わっている、のいずれか）。
func j1NotMineIfCurrent(ctx context.Context, tx *sql.Tx, challengeID int64, version int) (*j1NotMineInfo, error) {
	latest, err := latestSucceededJudgmentOutput(ctx, tx, challengeID, JudgmentJ1)
	if err != nil || latest == nil {
		return nil, err
	}
	// code-reviewer 指摘（round1 CONFIRMED）: RunJudgment ③（succeeded の記録）
	// と finalizeJ1Output の再検査（invalidateRunOutput への書き換え）は別の
	// 書き込みトランザクションのため、その間（または再検査そのものが失敗
	// した場合）は閉集合外の出力が succeeded のまま残りうる。ここでも
	// validateJ1Output を通し、再検査に落ちる出力を not_mine として扱わない
	// （fail-open で「除外しない」側へ倒す。生の json.Unmarshal と verdict の
	// 素通しの一致だけでは、優先度が閉集合外の壊れた mine 出力さえ
	// not_mine と誤認しうる）。
	validated, ok := validateJ1Output([]byte(latest.Output))
	if !ok || validated.Verdict != J1VerdictNotMine {
		return nil, nil
	}
	if latest.ChallengeVersion != int64(version) {
		return nil, nil
	}
	return &j1NotMineInfo{RunID: latest.RunID, Reason: validated.Reason}, nil
}

// selectJ1AutoTargets は ID を省略した `classify --auto`・`cycle` の分類の段が
// 対象にする課題の内部整数 ID を、優先度→ID の昇順で返す（§判断点の共通の
// 規則）。取り込み元の食い違いで外した課題は excluded に理由つきで返す（not_started に
// 出す。#440）。
func selectJ1AutoTargets(ctx context.Context, tx *sql.Tx) (out []int64, excluded []NotStarted, err error) {
	challenges, err := loadChallengesByStatusSorted(ctx, tx, StatusUnclassified)
	if err != nil {
		return nil, nil, err
	}
	for _, ch := range challenges {
		cid, ok := parseChallengeID(ch.ID)
		// 優先度がもう P4 の未分類の課題（「<元の課題>のフォローアップ」の課題。flywheel#1669）は、自動では分類しない。
		// オーナーが classify --priority で上げるまで待つ（ID を指定した classify --auto は進める）。
		if !ok || !cycleScopeAllows(ctx, cid) || priorityStopsAuto(ch.Priority) {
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
		notMine, err := j1NotMineIfCurrent(ctx, tx, cid, ch.Version)
		if err != nil {
			return nil, nil, err
		}
		if notMine != nil {
			continue
		}
		out = append(out, cid)
	}
	return out, excluded, nil
}

// j1StillEligibleForAuto は、ID を省略した対象選び（selectJ1AutoTargets）が
// cid を選んでから実際に起動するまでの間に、上流・ポリシーの状態や
// not_mine の判定が変わっていないかを、起動の直前に読み直して確かめる
// （`classify --auto` はサイクルの排他ロックを取らないため、並行する別の
// `classify --auto`・`cycle`・取り込みの進行と時間差が生じうる。
// code-reviewer 指摘・round1 PLAUSIBLE）。終了していない run の有無は
// RunJudgment の①トランザクションが最終防衛として検査するためここでは
// 見ない（二重化しない）。
//
// 取り込み元の食い違いで外れたときは、その理由（not_started の 1 要素）を excluded に返す
// （not_mine で外れたときは excluded は nil で eligible だけが偽）。
func (s *Store) j1StillEligibleForAuto(ctx context.Context, cid int64, version int) (eligible bool, excluded *NotStarted, err error) {
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		ex, err := challengeAutoExclusion(ctx, tx, cid)
		if err != nil {
			return err
		}
		if ex != nil {
			excluded = ex
			return nil
		}
		notMine, err := j1NotMineIfCurrent(ctx, tx, cid, version)
		if err != nil {
			return err
		}
		eligible = notMine == nil
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return false, nil, err
	}
	return eligible, excluded, nil
}

// TriageItem は `status` の `needs_human.triage` の 1 件（§IF / API
// 「status.needs_human.triage（S1）: [{"challenge_id", "run_id",
// "reason"}]」）。
type TriageItem struct {
	ChallengeID string
	RunID       string
	Reason      string
}

// listJ1Triage は §J1「判定が not_mine で自動の対象から外れている課題は、
// status の needs_human.triage に、理由と run の ID つきで出る」の一覧を
// challenge_id の昇順で返す（loadChallengesByStatusSorted は目標に向いた課題を先にするので、
// ここで ID の昇順に並べ直す。表示の順に目標を効かせない）。
func listJ1Triage(ctx context.Context, tx *sql.Tx) ([]TriageItem, error) {
	challenges, err := loadChallengesByStatusSorted(ctx, tx, StatusUnclassified)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(challenges, func(i, k int) bool {
		a, _ := parseChallengeID(challenges[i].ID)
		b, _ := parseChallengeID(challenges[k].ID)
		return a < b
	})
	out := make([]TriageItem, 0)
	for _, ch := range challenges {
		cid, ok := parseChallengeID(ch.ID)
		if !ok {
			continue
		}
		info, err := j1NotMineIfCurrent(ctx, tx, cid, ch.Version)
		if err != nil {
			return nil, err
		}
		if info == nil {
			continue
		}
		out = append(out, TriageItem{ChallengeID: ch.ID, RunID: info.RunID, Reason: info.Reason})
	}
	return out, nil
}

// --- J1 の入力の組み立て ---

// judgmentChallengeSection は分類の判断点と区切りを分ける判断点が共有する、区画「課題」の本文。
func judgmentChallengeSection(ch Challenge) string {
	urgency := ""
	if ch.Urgency != nil {
		urgency = string(*ch.Urgency)
	}
	return fmt.Sprintf(
		"タイトル: %s\n\n説明:\n%s\n\n達成条件:\n%s\n\n緊急度: %s\n起票者: %s",
		ch.Title, ch.Description, ch.DoneCriteria, urgency, ch.Reporter,
	)
}

// buildJ1Sections は ch・decl から J1 の標準入力のデータの区画の一覧を組み立
// てる（§J1「J1 の入力は、課題（人間記入欄・緊急度・起票者）・取り込み元の
// 対応の記録（あれば）・ポジション定義の本文・保留の記録である」）。
// 取り込み元の対応の記録（URL・外部キー・上流の状態・ポリシーの状態）は
// source_binding が無い課題（`create` で作った課題）では省く
// （design-reviewer 指摘・round1 CONFIRMED: 当初は課題の記述で足りると
// 判断していたが、取り込んだ課題の description に対応の記録が必ず現れる
// とは限らず、受入基準を満たしていなかった）。
func (s *Store) buildJ1Sections(ctx context.Context, ch Challenge, decl *AgentDeclaration) ([]JudgmentDataSection, error) {
	cid, ok := parseChallengeID(ch.ID)
	if !ok {
		return nil, ErrNotFound
	}

	var holds []Hold
	var sb *sourceBinding
	var goals []Goal
	var requestDoc *RequestDocument
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		gs, err := loadActiveGoals(ctx, tx)
		if err != nil {
			return err
		}
		goals = gs
		if requestDoc, err = loadRequestDocument(ctx, tx, cid); err != nil {
			return err
		}
		hs, err := loadHolds(ctx, tx, cid)
		if err != nil {
			return err
		}
		holds = hs
		b, err := loadSourceBindingByChallengeID(ctx, tx, cid)
		sb = b
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}

	posPath := filepath.Join(s.workspace, decl.PositionFile)
	posContent, err := os.ReadFile(posPath)
	if err != nil {
		return nil, fmt.Errorf("%w: read position_file %q: %w", ErrConfigInvalid, decl.PositionFile, err)
	}

	sections := []JudgmentDataSection{
		{Label: "課題", Content: judgmentChallengeSection(ch)},
		{Label: "ポジション定義", Content: string(posContent)},
	}
	// 要求の文書がある課題は、区画「課題」の次に区画「要求の文書」を足す。無い課題は区画を作らない。
	sections = withRequestDocumentSection(sections, requestDoc, requestDocumentBodyAtJ1)
	// design-reviewer 指摘（round1 CONFIRMED）: §J1「J1 の入力は…取り込み元の
	// 対応の記録（あれば）…である」を満たすため、対応（source_binding）が
	// あれば区画を足す。無い課題（`create` で作った課題）は区画を作らない。
	if sourceText := formatSourceBindingSection(sb); sourceText != "" {
		sections = append(sections, JudgmentDataSection{Label: "取り込み元の対応", Content: sourceText})
	}
	if holdsText := formatHoldsSection(holds); holdsText != "" {
		sections = append(sections, JudgmentDataSection{Label: "保留の記録", Content: holdsText})
	}
	if goalsText := formatGoalsSection(goals); goalsText != "" {
		sections = append(sections, JudgmentDataSection{Label: "目標", Content: goalsText})
	}
	return sections, nil
}

// --- J1 の出力の写像 ---

// invalidateRunOutput は runIDDisplay（"R-<n>"）の run の結果を
// invalid_output へ更新する（§結果の判別「structured_output が無い、または
// その run の出力スキーマと core の閉集合の検査に合わない…invalid_output」の
// 後半: invoker は structured_output の有無と JSON としての形だけを見て
// succeeded と判別するため、core の閉集合・必須の組の再検査に落ちた場合は
// ここで結果を上書きする。§機能全体の設計「① 書き込みトランザクションで…
// run を記録する」の run と同じ行を更新するだけで、課題の状態・版は変えない
// 〈決定済みの設計〉）。
func (s *Store) invalidateRunOutput(ctx context.Context, runIDDisplay string) error {
	return s.invalidateRunOutputWithReason(ctx, runIDDisplay, "")
}

// invalidateRunOutputWithReason は invalidateRunOutput に加え、reason が空でなければ run の error に
// 検査のどれに落ちたかを残す。run に既に error（成果物の保存失敗のメモ等）があれば、消さずに
// その後ろへ "; invalid_output: <reason>" と足す（どの判断点かは reason の先頭に書く）。
func (s *Store) invalidateRunOutputWithReason(ctx context.Context, runIDDisplay, reason string) error {
	id, ok := parseRunID(runIDDisplay)
	if !ok {
		return ErrValidation
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		prev, err := loadRunByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE run SET result = ? WHERE id = ?`, string(runResultInvalidOutput), id); err != nil {
			return err
		}
		if reason != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE run SET error = CASE WHEN error IS NULL OR error = '' THEN ? ELSE error || '; invalid_output: ' || ? END WHERE id = ?`, reason, reason, id); err != nil {
				return err
			}
		}
		if prev == nil || prev.Result == runResultInvalidOutput {
			return nil
		}
		// 再検査で連続失敗に数える結果へ書き換えたので、書き換えと同じトランザクションで judgment_failed を作る。
		return s.insertRunFailureOccurrence(ctx, tx, id, RunResultInvalidOutput, prev.RateLimited, s.currentTime())
	})
	return classifyReadWriteErr(err)
}

// errJ1MappingNotEligible は、写す直前に読み直した課題が J1 の遷移元
// （未分類）でなくなっていたことを表す内部の sentinel（applyJ1Uncertain
// だけが使う。§アーキテクチャ決定③「読み直した状態が遷移元でなくなって
// いれば写さない」）。ErrInvalidTransition・ErrTerminalState と同じく
// mapped=false（エラーではない）として扱う。
var errJ1MappingNotEligible = errors.New("core: j1 mapping is no longer eligible (challenge is not unclassified anymore)")

// applyJ1Mine は判定 mine の出力を課題へ写す（M1 T2。ClassifyChallenge と
// 同じ遷移を、経路 invoker・本人確認 none・原因の run の ID つきで実行する
// （transitionAsInvoker。§機能全体の設計「判断点の出力を core の遷移へ写す
// ときは、M1 の core の公開 API…と同じ遷移を呼ぶ」・self-review 指摘: 以前は
// runTransition の判定順序〈終端検査・Lookup・楽観的 UPDATE・作業ログの
// 記録〉をこの関数と applyJ1Uncertain がそれぞれ複製しており、
// RequiresVerification の不変条件検査を経由しなかった）。T2 の遷移表は
// From: 未分類の1行しか持たないため、Lookup(current.Status, OpClassify) の
// 成功自体が「読み直した状態が未分類である」ことを保証する（§アーキテクチャ
// 決定③はこの Lookup の失敗〈ErrInvalidTransition〉で満たされる）。
// out.FitsOneSlice が偽で、課題が区切りを分ける対象（取り込みで作り、取り込み元の子を持たず、要求の記録を指さない）なら、
// 同じ書き込みで区切りを分ける記録を作る。
func (s *Store) applyJ1Mine(ctx context.Context, runIDDisplay, challengeIDDisplay string, out *j1ValidatedOutput) (mapped bool, err error) {
	priority, headline, jctx := *out.Priority, out.Headline, out.Context
	_, err = s.transitionAsInvoker(ctx, runIDDisplay, challengeIDDisplay, OpClassify, func(ctx context.Context, tc *transitionCtx) error {
		if !*out.FitsOneSlice {
			if err := requestSliceSplit(ctx, tc, out.Reason); err != nil {
				return err
			}
		}
		tc.before["priority"] = nullablePriority(tc.current.Priority)
		tc.after["priority"] = nullablePriority(&priority)
		tc.priority = &priority
		patchJ1Text(tc, headline, jctx)
		if err := attachJ1Goals(ctx, tc, out.GoalIDs); err != nil {
			return err
		}
		mapped = true
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) {
			return false, nil
		}
		return false, err
	}
	return mapped, nil
}

// patchJ1Text は J1 の出力の headline・context（nil は書かない）を段階の欄へ当て、
// classify の作業ログの after に載せる（AC-276。値が現在と同じでも after に載せる）。
func patchJ1Text(tc *transitionCtx, headline, jctx *string) {
	var p StagePatch
	if headline != nil {
		p.Headline = StageSet(headline)
	}
	if jctx != nil {
		p.Context = StageSet(jctx)
	}
	tc.patchStages(p)
	if headline != nil {
		tc.after["headline"] = *headline
	}
	if jctx != nil {
		tc.after["context"] = *jctx
	}
}

// applyJ1NotMine は判定 not_mine の出力のうち headline・context を、遷移を伴わない
// 更新として課題へ書く（状態は変えず、版を 1 上げ、作業ログは action=classify・after に
// headline・context。値が無い、または現在と同じなら何も書かない）。この書き込みで上がる
// 版は、原因の run の challenge_version にも写す（j1NotMineIfCurrent が「その判定の
// 時点から版が変わっていない」と見るため。別の書き込みで版が上がれば自動の対象に戻る）。
// 写す直前に読み直した課題が未分類でなければ書かない（mapped=false）。
func (s *Store) applyJ1NotMine(ctx context.Context, runIDDisplay, challengeIDDisplay string, headline, jctx *string) (mapped bool, err error) {
	if headline == nil && jctx == nil {
		return false, nil
	}
	runIDInt, ok := parseRunID(runIDDisplay)
	if !ok {
		return false, ErrValidation
	}
	cid, ok := parseChallengeID(challengeIDDisplay)
	if !ok {
		return false, ErrNotFound
	}
	actor, err := s.resolveActor()
	if err != nil {
		return false, err
	}
	err = s.mutateAsRun(ctx, actor, ChannelInvoker, VerificationNone, &runIDInt, func(tx *sql.Tx, rec *activityRecorder) error {
		current, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if current.Status != StatusUnclassified {
			return nil
		}
		// run の起動時の版から課題が変わっていれば（走行中の edit・取り込み）、古い内容から
		// 作った値を書かず、run の版も写さない（変更後の課題は自動の対象に戻る）。
		var runVersion int64
		if err := tx.QueryRowContext(ctx, `SELECT challenge_version FROM run WHERE id = ?`, runIDInt).Scan(&runVersion); err != nil {
			return err
		}
		if runVersion != int64(current.Version) {
			return nil
		}
		var p StagePatch
		if headline != nil {
			p.Headline = StageSet(headline)
		}
		if jctx != nil {
			p.Context = StageSet(jctx)
		}
		before := map[string]any{}
		after := map[string]any{}
		next := current.applyPatch(p, before, after)
		if len(after) == 0 {
			return nil
		}
		stageArgs, err := next.args()
		if err != nil {
			return err
		}
		nowStr := formatTimestamp(rec.at)
		newVersion := current.Version + 1
		args := append([]any{newVersion, nowStr}, stageArgs...)
		args = append(args, cid, current.Version)
		res, err := tx.ExecContext(ctx,
			`UPDATE challenge SET version = ?, updated_at = ?, `+stageUpdateSQL+` WHERE id = ? AND version = ?`, args...)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return fmt.Errorf("core: j1 not_mine write %s: expected to update 1 row, updated %d", challengeIDDisplay, n)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE run SET challenge_version = ? WHERE id = ?`, newVersion, runIDInt); err != nil {
			return err
		}
		after["version"] = newVersion
		if err := rec.record("challenge", cid, string(OpClassify), before, after); err != nil {
			return err
		}
		mapped = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return mapped, nil
}

// applyJ1Uncertain は判定 uncertain の出力を課題へ写す（M1 T11。
// HoldChallenge と同じ遷移を transitionAsInvoker 経由で実行する）。T11 の
// 遷移表は未分類・分類済・計画の承認待ち・進行中・検証中の5行を持つため、
// Lookup(current.Status, OpHold) の成功だけでは「読み直した状態が未分類で
// なくなっていれば写さない」を保証できない（J1 の対象は常に未分類の課題
// だけであり、他の3状態からの対応待ちへの遷移は M1 の hold・verify が
// 別に担う）。そのため、写す直前に読み直した状態を明示的に未分類と照合する
// （code-reviewer 指摘・round1 CONFIRMED: この照合が無いと、J1 の実行中に
// 人間が別の操作でこの課題を分類済・進行中・検証中へ進めていても、
// uncertain の出力がその課題を対応待ちへ進め、from_status の食い違う
// 保留を作ってしまっていた）。
func (s *Store) applyJ1Uncertain(ctx context.Context, runIDDisplay, challengeIDDisplay, question, title string, headline, jctx *string) (mapped bool, err error) {
	_, err = s.transitionAsInvoker(ctx, runIDDisplay, challengeIDDisplay, OpHold, func(ctx context.Context, tc *transitionCtx) error {
		if tc.current.Status != StatusUnclassified {
			return errJ1MappingNotEligible
		}
		if err := insertHoldStop(ctx, tc, question, HoldOptionsInput{QuestionTitle: title, FallbackTitle: "この課題を担当するか"}); err != nil {
			return err
		}
		patchJ1Text(tc, headline, jctx)
		mapped = true
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) || errors.Is(err, errJ1MappingNotEligible) {
			return false, nil
		}
		return false, err
	}
	return mapped, nil
}

// finalizeJ1Output は run が succeeded の場合に、core の再検査（閉集合・
// 必須の組）→写像（mine/uncertain/not_mine）を行う（§結果の判別「core が
// 閉集合と必須の組…を検査し直す」・§クリティカル設計決定「invalid_output の
// 写し方」: 再検査に落ちたら run の結果を invalid_output へ更新し、課題は
// 変えない）。outcome は判定の文字列（invalid_output に落ちた場合は空文字列）、
// status は写した後の課題の状態コード（写さなかった／変えなかった場合は
// nil）、result は最終的な run の結果（再検査に落ちれば invalid_output、
// それ以外は succeeded のまま）。呼び出し元（buildJ1Item）はこの result を
// 表示に使う（RunJudgment が返した時点の succeeded をそのまま使うと、ここで
// invalid_output へ更新した事実が J1AutoItem に反映されない）。
func (s *Store) finalizeJ1Output(ctx context.Context, runIDDisplay, challengeIDDisplay string, structuredOutput []byte) (outcome string, status *string, result RunResult, err error) {
	validated, ok := validateJ1Output(structuredOutput)
	if !ok {
		if err := s.invalidateRunOutput(ctx, runIDDisplay); err != nil {
			return "", nil, "", err
		}
		return "", nil, RunResultInvalidOutput, nil
	}

	switch validated.Verdict {
	case J1VerdictMine:
		mapped, err := s.applyJ1Mine(ctx, runIDDisplay, challengeIDDisplay, validated)
		if err != nil {
			return "", nil, "", err
		}
		if mapped {
			st := string(StatusClassified)
			return string(J1VerdictMine), &st, RunResultSucceeded, nil
		}
		return string(J1VerdictMine), nil, RunResultSucceeded, nil
	case J1VerdictUncertain:
		mapped, err := s.applyJ1Uncertain(ctx, runIDDisplay, challengeIDDisplay, *validated.Question, validated.QuestionTitle, validated.Headline, validated.Context)
		if err != nil {
			return "", nil, "", err
		}
		if mapped {
			st := string(StatusAwaitingHuman)
			return string(J1VerdictUncertain), &st, RunResultSucceeded, nil
		}
		return string(J1VerdictUncertain), nil, RunResultSucceeded, nil
	case J1VerdictNotMine:
		// 状態は変えないので status は nil のまま（headline・context の書き込みは版だけを上げる）。
		if _, err := s.applyJ1NotMine(ctx, runIDDisplay, challengeIDDisplay, validated.Headline, validated.Context); err != nil {
			return "", nil, "", err
		}
		return string(J1VerdictNotMine), nil, RunResultSucceeded, nil
	default:
		return "", nil, RunResultSucceeded, nil
	}
}

// --- `classify --auto` の本体 ---

// J1AutoInput は Store.ClassifyAutoJ1 の入力。
type J1AutoInput struct {
	// ChallengeID が非 nil なら、その課題 1 件だけを対象にする（§判断点の
	// 共通の規則「課題の ID を指定した個別の操作は、上の除外を適用しない」）。
	// nil なら、selectJ1AutoTargets が選ぶ対象すべてを処理する。
	ChallengeID *string
	AgentDecl   *AgentDeclaration
	// ConnDecl は委譲先の宣言。区切りを分ける判断点の入力（リポジトリ）と出力の検査が使う。nil（connectors.json が
	// 無い）なら区切りを分ける判断点を呼ばない。
	ConnDecl *ConnectorsDeclaration
	Invoker  JudgmentInvoker
	// CycleID はこの操作が属する周（`BeginCycle` が返した ID）。空文字列は
	// ErrValidation。
	CycleID string
	// Cycle が非 nil なら、ID を省略した対象の処理の枠超過の状態をこの
	// JudgmentCycle と共有する（`cycle` の段〈RunCycle〉が、分類の段と計画の段で
	// 同じ JudgmentCycle を渡し、§枠超過「枠超過を 1 件でも記録した周は、その周の
	// 残りの判断の呼び出しと委譲を起動しない」を段をまたいで守る）。nil なら
	// この呼び出しの中だけの JudgmentCycle を作る（個別の操作。ID を指定した
	// 呼び出しでは使わない）。
	Cycle *JudgmentCycle
}

// J1AutoItem は `classify --auto` が処理した課題 1 件の結果（judgment_batch.go の
// JudgmentAutoItem。`plan --auto` の J2AutoItem と同じ形なので 1 つの型を共有する）。
type J1AutoItem = JudgmentAutoItem

// J1AutoResult は Store.ClassifyAutoJ1 の出力（JudgmentAutoResult）。
type J1AutoResult = JudgmentAutoResult

// ClassifyAutoJ1 は `flywheel classify --auto [<C-ID>]` の本体。対象の選び方・
// 起動・出力の写像は core が持ち、呼び出し元（internal/cli）は宣言の読み込み・
// invoker の組み立て・周の開始と終了だけを行う（P2）。
//
// 分類の判断点の後に、区切りを分ける記録が pending の課題ごとに区切りを分ける判断点を呼ぶ（in.ConnDecl があるとき。
// 結果は同じ Items に足す）。
//
//   - in.ChallengeID が非 nil（ID を指定した個別の操作）: その課題が
//     未分類でも「分類済で記録が pending」でもなければ ErrInvalidTransition（§判断点の共通の規則「判断の
//     呼び出しの対象にするのは、状態がその判断点の遷移元で…課題に限る」は
//     ID 指定でも適用する）。周の上限で起動できなければ ErrBudgetExceeded、
//     終了していない run があれば ErrRunInProgress をそのまま返す（CLI が
//     終了コード 1 の budget_exceeded・run_in_progress へ写す）。
//   - in.ChallengeID が nil（自動の対象）: selectJ1AutoTargets が選んだ対象を
//     順に処理する。枠超過・周の上限で起動できなかった課題は NotStarted へ、
//     並行して他から起動された課題（ErrRunInProgress）は静かにスキップする
//     （終了コードを持つ個別の呼び出しではないため）。
func (s *Store) ClassifyAutoJ1(ctx context.Context, in J1AutoInput) (*J1AutoResult, error) {
	if in.AgentDecl == nil || in.Invoker == nil || in.CycleID == "" {
		return nil, ErrValidation
	}
	if in.Cycle != nil && in.Cycle.cycleID != in.CycleID {
		// run に紐づける周の ID の出所が 2 つある（CycleID と Cycle）ので、食い違いは拒否する。
		return nil, ErrValidation
	}

	result := &J1AutoResult{}
	maxBudget := in.AgentDecl.JudgmentBudgetFor(JudgmentJ1)
	timeoutSec := in.AgentDecl.TimeoutSec.Judgment

	if in.ChallengeID != nil {
		ch, err := s.loadChallengeForAuto(ctx, *in.ChallengeID)
		if err != nil {
			return nil, err
		}
		if ch.Status != StatusUnclassified {
			// 分類済で区切りを分ける記録が pending の課題は、区切りを分ける判断点だけを呼ぶ。
			pending, err := s.sliceSplitIsPending(ctx, ch.ID)
			if err != nil {
				return nil, err
			}
			if !pending || ch.Status != StatusClassified || in.ConnDecl == nil {
				return nil, ErrInvalidTransition
			}
			if err := s.splitOneJ10(ctx, in, nil, *ch, result); err != nil {
				return nil, err
			}
			return result, nil
		}
		sections, err := s.buildJ1Sections(ctx, *ch, in.AgentDecl)
		if err != nil {
			return nil, err
		}
		cycleID := in.CycleID
		res, err := s.RunJudgment(ctx, RunJudgmentInput{
			ChallengeID:  ch.ID,
			Judgment:     JudgmentJ1,
			MaxBudgetUSD: maxBudget,
			TimeoutSec:   timeoutSec,
			Sections:     sections,
			OutputSchema: j1OutputSchema(),
			Invoker:      in.Invoker,
			CycleID:      &cycleID,
		})
		if err != nil {
			return nil, err
		}
		item, err := s.buildJ1Item(ctx, res)
		if err != nil {
			return nil, err
		}
		result.Items = append(result.Items, item)
		if err := s.splitAfterClassifyOne(ctx, in, res, result); err != nil {
			return nil, err
		}
		return result, nil
	}

	var targetIDs []int64
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		ids, ex, err := selectJ1AutoTargets(ctx, tx)
		targetIDs = ids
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
		if ch.Status != StatusUnclassified {
			// 同じ周の中で並行して状態が変わった（例: 人間が classify
			// --priority で先に分類した）。静かに読み飛ばす。
			continue
		}
		// code-reviewer 指摘（round1 PLAUSIBLE）: selectJ1AutoTargets が対象を
		// 選んだ時点と、実際にこの課題を起動する時点の間に、並行する別の
		// `classify --auto`・取り込みが進みうる（このコマンド自身は
		// サイクルの排他ロックを取らない＝§サイクルの排他「個別の操作は
		// サイクルのロックを取らない」）。除外条件（上流の状態・ポリシーの
		// 状態・not_mine）を起動の直前にもう一度確かめる。
		eligible, excluded, err := s.j1StillEligibleForAuto(ctx, cid, ch.Version)
		if err != nil {
			return nil, err
		}
		if excluded != nil {
			result.NotStarted = append(result.NotStarted, *excluded)
			continue
		}
		if !eligible {
			continue
		}
		held, skip, err := s.holdForJudgmentFailureLimit(ctx, *ch, JudgmentJ1, StatusUnclassified, in.AgentDecl, in.CycleID)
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
		sections, err := s.buildJ1Sections(ctx, *ch, in.AgentDecl)
		if err != nil {
			return nil, err
		}
		res, notStarted, err := jc.RunJudgment(ctx, s, RunJudgmentInput{
			ChallengeID:  ch.ID,
			Judgment:     JudgmentJ1,
			MaxBudgetUSD: maxBudget,
			TimeoutSec:   timeoutSec,
			Sections:     sections,
			OutputSchema: j1OutputSchema(),
			Invoker:      in.Invoker,
		})
		if err != nil {
			if errors.Is(err, ErrRunInProgress) || errors.Is(err, ErrConflict) {
				continue
			}
			return nil, err
		}
		if notStarted != nil {
			result.NotStarted = append(result.NotStarted, *notStarted)
			continue
		}
		item, err := s.buildJ1Item(ctx, res)
		if err != nil {
			return nil, err
		}
		result.Items = append(result.Items, item)
	}
	// 分類の判断点をすべて呼んだ後に対象を選ぶ（この段で pending になった課題も含む）。
	if err := s.splitAutoJ10(ctx, in, jc, result); err != nil {
		return nil, err
	}
	return result, nil
}

// loadChallengeForAuto は id（"C-<n>"）の課題を読む（ErrNotFound は
// parseChallengeID・loadChallenge のどちらの理由でも同じ値になる）。
func (s *Store) loadChallengeForAuto(ctx context.Context, id string) (*Challenge, error) {
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}
	var ch *Challenge
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		c, err := loadChallenge(ctx, tx, cid)
		ch = c
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return ch, nil
}

// buildJ1Item は RunJudgment の結果から J1AutoItem を組み立てる。succeeded
// なら finalizeJ1Output で写す。
func (s *Store) buildJ1Item(ctx context.Context, res *RunJudgmentResult) (J1AutoItem, error) {
	item := J1AutoItem{ChallengeID: res.ChallengeID, RunID: res.RunID, Result: res.Result}
	if res.Result == RunResultSucceeded {
		outcome, status, finalResult, err := s.finalizeJ1Output(ctx, res.RunID, res.ChallengeID, res.StructuredOutput)
		if err != nil {
			return J1AutoItem{}, err
		}
		item.Outcome = outcome
		item.Status = status
		item.Result = finalResult
	}
	return item, nil
}
