package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// このファイルは、スーパーバイザー（SV）の仮決め（オーナーに聞かずに SV が決めて先へ進めたこと）の記録・一覧・認める操作を持つ
// （docs/features/supervisor-provisional-decisions.md の S1）。
//
// 記録は、対処の記録（supervisor_action）を書くのと同じトランザクションの中で、手が結果 executed で終わった後に、
// recordProvisionalDecisions（唯一の書き込み口）が行う。対処の記録を書く共通の口（writeSupervisorAction）は変えない。
// 呼ぶのは 3 か所: applySupervisorHand（split_followup・replan）・recordSupervisorAnswer（子の問いへの answer）・
// recordSpecSupervision（下書きの問いの answer・proceed）。過去の対処の記録からは行を作らない。

// ProvisionalKind は仮決めの種類。
type ProvisionalKind string

// 仮決めの種類の値（対象の手の表 provisionalKindByHand が手から引く）。
const (
	ProvisionalKindAnswer        ProvisionalKind = "answer"
	ProvisionalKindProceed       ProvisionalKind = "proceed"
	ProvisionalKindSplitFollowup ProvisionalKind = "split_followup"
	ProvisionalKindReplan        ProvisionalKind = "replan"
	ProvisionalKindApprovePlan   ProvisionalKind = "approve_plan"
)

// provisionalKindByHand は、仮決めとして記録する手と、その仮決めの種類（対象の手の表。1 か所）。
// 後から種類を足すときは、ここへ行を足す。reverify・send_back・retry は計画や範囲を変えない機械的なやり直し、
// escalate・defer はオーナーの代わりに決めていないので、入れない。approve_plan は任せるモードで SV が行う計画の承認（C-169 S1b）。
var provisionalKindByHand = map[SupervisorHand]ProvisionalKind{
	HandAnswer:        ProvisionalKindAnswer,
	HandProceed:       ProvisionalKindProceed,
	HandSplitFollowup: ProvisionalKindSplitFollowup,
	HandReplan:        ProvisionalKindReplan,
	HandApprovePlan:   ProvisionalKindApprovePlan,
}

// ProvisionalStatus は仮決めの確かめの状態。
type ProvisionalStatus string

// 仮決めの確かめの状態の値（表 provisional_decision の status）。
const (
	ProvisionalStatusPending   ProvisionalStatus = "pending"   // 未確認
	ProvisionalStatusConfirmed ProvisionalStatus = "confirmed" // 認めた
	ProvisionalStatusCorrected ProvisionalStatus = "corrected" // 直した（S2。provisional_correct.go）
)

// 決めたことの定型の文（answer は SV の答えの文そのもの）。
const (
	provisionalDecisionProceed       = "いまの下書きのまま計画へ進めた。"
	provisionalDecisionSplitFollowup = "この条件をフォローアップの課題へ回し、残りの条件で判定させた。"
	provisionalDecisionReplan        = "計画を作り直す（課題を分類済へ戻した）。"
)

// ActivityActionProvisionalConfirm は作業ログ（entity=provisional_decision）の action。仮決めを認めた記録。
const ActivityActionProvisionalConfirm = "provisional_confirm"

var provisionalIDPattern = regexp.MustCompile(`^PD-[1-9][0-9]*$`)

func formatProvisionalDecisionID(id int64) string { return fmt.Sprintf("PD-%d", id) }

func parseProvisionalDecisionID(s string) (int64, bool) {
	if !provisionalIDPattern.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "PD-"), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// ProvisionalDecision は仮決め 1 件。
type ProvisionalDecision struct {
	ID             string // "PD-<n>"
	ChallengeID    string // "C-<n>"
	ChallengeTitle string
	TaskID         *string // "T-<n>"。タスクを指さない対処では nil
	// SupervisorActionID は元の対処の記録（supervisor_action）の ID。
	SupervisorActionID int64
	// QuestionIndex は answer の、対処の記録の questions の中の順番（0 始まり）。ほかの種類では nil。
	QuestionIndex *int
	Kind          ProvisionalKind
	// Questions は確かめるときに読む「何についての判断か」の文の並び（種類ごとの中身は仕様の文書）。
	Questions []string
	Decision  string
	Basis     []SupervisorBasis
	// ByRecommendation は、任せるモードで推奨と同じ答えとして、根拠の件数の検査を外して受けた答えの仮決めなら真（C-162 S2）。
	ByRecommendation bool
	RecordedAt       time.Time
	Status           ProvisionalStatus
	// ReviewClass は区分（記録のときに決めて行に書く。後から変えない）。Summary・Reason・Alternatives は行ごとの表示の値で、
	// 行に書いた値か、無いときの規則（composeProvisionalDisplay）で組み立てた値（Alternatives は nil にしない）。ChallengeStatus は課題のいまの状態。
	ReviewClass     ReviewClass
	Summary         string
	Reason          string
	Alternatives    []string
	ChallengeStatus Status
	// ConfirmedAt 以下は確かめた後だけ値を持つ（未確認では nil）。ConfirmedSession・ConfirmedQuote は方式 relayed のときだけ。
	ConfirmedAt      *time.Time
	ConfirmedRoute   *string
	ConfirmedMethod  *string
	ConfirmedSession *string
	ConfirmedQuote   *string
	// CorrectionText 以下は直した（status が corrected）後だけ値を持つ（S2）。CorrectionText は直しの文（入力のまま）、
	// CorrectionEffect は直した後の操作、CorrectionChallengeID は直しの課題を作ったとき（new_challenge）の課題の "C-<n>"。
	CorrectionText        *string
	CorrectionEffect      *ProvisionalCorrectionEffect
	CorrectionChallengeID *string
}

// provisionalApproval は、計画の承認（種類 approve_plan）の仮決めの行に写す承認の結果。種類 approve_plan の行だけが使う。
type provisionalApproval struct {
	// Size は承認した計画の大きさ（S・M・L）。
	Size string
	// FiledChallengeIDs は承認と同じ書き込みで起票した課題の ID（"C-<n>"）を作った順に並べたもの。起票が無ければ空。
	FiledChallengeIDs []string
}

// provisionalDecisionApprovePlan は種類 approve_plan の行の決めたことの文（起票した課題があれば、その件数と ID を続ける）。
func provisionalDecisionApprovePlan(version int64, filed []string) string {
	d := fmt.Sprintf("計画の版 %d を承認した。", version)
	if len(filed) > 0 {
		d += fmt.Sprintf("受け持たない受入基準 %d 件を %s へ起票した。", len(filed), strings.Join(filed, "・"))
	}
	return d
}

// provisionalRow は挿入する 1 行。reviewClass は記録するときに決めた区分、summary・reason・alternatives は監督役が書いた値か
// flywheel が選択肢から作ったほかの案（無ければ空・nil で、列は NULL にする）。
type provisionalRow struct {
	questionIndex    *int
	kind             ProvisionalKind
	questions        []string
	decision         string
	byRecommendation bool
	reviewClass      ReviewClass
	summary          string
	reason           string
	alternatives     []string
}

// provisionalRecordOptions は recordProvisionalDecisions の、手ごとの追加の入力。
type provisionalRecordOptions struct {
	// Remaining は proceed の行だけが使う（残っていた下書きの問いの文の全部）。
	Remaining []string
	// Approval は approve_plan の行だけが使う（ほかの手では nil）。
	Approval *provisionalApproval
	// ByRecommendation は種類 answer の行だけが使う（i 番目の問いの答えが、根拠の件数の検査を外して受けた推奨と同じ答えなら真。nil・範囲外は偽）。
	ByRecommendation []bool
	// Declared は監督役の出力の最上位の申告。proceed の区分と、split_followup・replan の要約・理由・ほかの案が使う
	// （answer は答えごとの申告を対処の記録の questions から読み、approve_plan は使わない）。
	Declared SVDeclaration
}

// reviewPendingCondition は「未確認の見てほしいもの」の SQL の条件（p は provisional_decision の別名）。件数（status・概況・対話の欄の文）と
// 既定の一覧が同じ数え方になるよう、1 か所に置く（§12）。
const reviewPendingCondition = `p.status = 'pending' AND p.review_class = 'review'`

// withNote は決めたことの文に、添え書きが空でなければ改行を挟んで足す。
func withNote(decision, note string) string {
	if strings.TrimSpace(note) == "" {
		return decision
	}
	return decision + "\n" + note
}

// recordProvisionalDecisions は、書いたばかりの対処の記録 actionID から、仮決めの行を tx の中で書く（唯一の書き込み口）。
// 結果が executed でない記録・手が無い記録・手が対象の表に無い記録では、何も書かない。remaining は proceed の行だけが使う
// （残っていた下書きの問いの文の全部）。approval は approve_plan の行だけが使う（ほかの手では nil を渡す）。byRecommendation は種類 answer の行だけが使う
// （i 番目の問いの答えが、根拠の件数の検査を外して受けた推奨と同じ答えなら真。nil・範囲外は偽。ほかの種類の行は常に偽）。
// 区分は §8 の表の順で決めて行に書く（approve_plan・split_followup・replan は flywheel の固定、answer は対処の記録の questions に持たせた区分、proceed は申告）。
// 誤りは、呼び出し側のトランザクションを巻き戻すために返す。
func recordProvisionalDecisions(ctx context.Context, tx *sql.Tx, actionID int64, opts provisionalRecordOptions) error {
	remaining, approval, byRecommendation := opts.Remaining, opts.Approval, opts.ByRecommendation
	list, err := querySupervisorActions(ctx, tx, `WHERE id = ?`, actionID)
	if err != nil {
		return err
	}
	if len(list) != 1 {
		return fmt.Errorf("core: supervisor_action %d not found while recording a provisional decision", actionID)
	}
	a := list[0]
	if a.Result != ActionExecuted || a.Hand == nil {
		return nil
	}
	kind, ok := provisionalKindByHand[*a.Hand]
	if !ok {
		return nil
	}
	var rows []provisionalRow
	switch kind {
	case ProvisionalKindApprovePlan:
		if a.PlanVersion == nil || approval == nil {
			return fmt.Errorf("core: supervisor_action %d: approve_plan needs a plan version and an approval result", actionID)
		}
		// 計画の承認の代行は記録だけに固定する。要約・理由・ほかの案は行に書かず、読むときに組み立てる。
		rows = append(rows, provisionalRow{kind: kind, reviewClass: ReviewClassRecordOnly,
			questions: []string{fmt.Sprintf("計画の版 %d（大きさ %s）を承認してよいか", *a.PlanVersion, approval.Size)},
			decision:  withNote(provisionalDecisionApprovePlan(*a.PlanVersion, approval.FiledChallengeIDs), a.Note)})
	case ProvisionalKindAnswer:
		for i, q := range a.Questions {
			idx := i
			// 区分・要約・理由・ほかの案は、答えたときに対処の記録の questions へ持たせた値（人あてのゲートも同じ）。区分が無い要素は見てほしいもの。
			class := ReviewClassReview
			if q.ReviewClass == string(ReviewClassRecordOnly) {
				class = ReviewClassRecordOnly
			}
			rows = append(rows, provisionalRow{questionIndex: &idx, kind: kind, questions: []string{q.Question}, decision: q.Answer,
				byRecommendation: i < len(byRecommendation) && byRecommendation[i],
				reviewClass:      class, summary: q.Summary, reason: q.Reason, alternatives: q.Alternatives})
		}
	case ProvisionalKindProceed:
		rows = append(rows, provisionalRow{kind: kind, questions: remaining, decision: withNote(provisionalDecisionProceed, a.Note),
			reviewClass: opts.Declared.declaredReviewClass(), summary: collapseToOneLine(string(opts.Declared.Summary)),
			reason: strings.TrimSpace(string(opts.Declared.Reason)), alternatives: opts.Declared.normalizedAlternatives()})
	case ProvisionalKindSplitFollowup:
		texts := make([]string, len(a.Conditions))
		for i, c := range a.Conditions {
			texts[i] = c.Text
		}
		// 範囲や費用が変わりうるので、申告に関わらず見てほしいものに固定する（要約・理由・ほかの案は申告を使う）。
		rows = append(rows, provisionalRow{kind: kind, questions: texts, decision: withNote(provisionalDecisionSplitFollowup, a.Note),
			reviewClass: ReviewClassReview, summary: collapseToOneLine(string(opts.Declared.Summary)),
			reason: strings.TrimSpace(string(opts.Declared.Reason)), alternatives: opts.Declared.normalizedAlternatives()})
	case ProvisionalKindReplan:
		rows = append(rows, provisionalRow{kind: kind, questions: []string{a.Findings}, decision: withNote(provisionalDecisionReplan, a.Note),
			reviewClass: ReviewClassReview, summary: collapseToOneLine(string(opts.Declared.Summary)),
			reason: strings.TrimSpace(string(opts.Declared.Reason)), alternatives: opts.Declared.normalizedAlternatives()})
	}
	cid, _ := parseChallengeID(a.ChallengeID)
	var taskID any
	if a.TaskID != nil {
		n, _ := parseTaskID(*a.TaskID)
		taskID = n
	}
	for _, r := range rows {
		basis := a.Basis
		if r.kind == ProvisionalKindAnswer {
			basis = a.Questions[*r.questionIndex].Basis
		}
		if basis == nil {
			basis = []SupervisorBasis{}
		}
		basisJSON, err := json.Marshal(basis)
		if err != nil {
			return err
		}
		qs := r.questions
		if qs == nil {
			qs = []string{}
		}
		questionsJSON, err := json.Marshal(qs)
		if err != nil {
			return err
		}
		var idx any
		if r.questionIndex != nil {
			idx = *r.questionIndex
		}
		var alternatives any
		if len(r.alternatives) > 0 {
			b, err := json.Marshal(r.alternatives)
			if err != nil {
				return err
			}
			alternatives = string(b)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO provisional_decision (challenge_id, task_id, supervisor_action_id, question_index, kind, questions, decision, basis, by_recommendation, recorded_at, status,
			     review_class, summary, reason, alternatives)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?)`,
			cid, taskID, a.ID, idx, string(r.kind), string(questionsJSON), r.decision, string(basisJSON), r.byRecommendation, formatTimestamp(a.CreatedAt),
			string(r.reviewClass), emptyAsNull(r.summary), emptyAsNull(r.reason), alternatives); err != nil {
			return err
		}
	}
	return nil
}

const provisionalColumns = `p.id, p.challenge_id, c.title, p.task_id, p.supervisor_action_id, p.question_index, p.kind, p.questions, p.decision, p.basis, p.by_recommendation, p.recorded_at,
	p.status, p.confirmed_at, p.confirmed_route, p.confirmed_method, p.confirmed_session, p.confirmed_quote,
	p.correction, p.correction_effect, p.correction_challenge_id,
	p.review_class, p.summary, p.reason, p.alternatives, c.status, a.note, a.findings, a.plan_version`

func queryProvisionalDecisions(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]ProvisionalDecision, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT `+provisionalColumns+` FROM provisional_decision p JOIN challenge c ON c.id = p.challenge_id JOIN supervisor_action a ON a.id = p.supervisor_action_id `+where+` ORDER BY p.id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ProvisionalDecision{}
	for rows.Next() {
		var (
			d                                  ProvisionalDecision
			id, cid                            int64
			taskID, idx                        sql.NullInt64
			kind, questions, basis, at, status string
			confirmedAt, route, method         sql.NullString
			session, quote                     sql.NullString
			correction, effect                 sql.NullString
			correctionChallenge                sql.NullInt64
			class, challengeStatus             string
			storedSummary, storedReason        sql.NullString
			storedAlternatives                 sql.NullString
			actionNote, actionFindings         string
			planVersion                        sql.NullInt64
		)
		if err := rows.Scan(&id, &cid, &d.ChallengeTitle, &taskID, &d.SupervisorActionID, &idx, &kind, &questions, &d.Decision, &basis, &d.ByRecommendation, &at,
			&status, &confirmedAt, &route, &method, &session, &quote, &correction, &effect, &correctionChallenge,
			&class, &storedSummary, &storedReason, &storedAlternatives, &challengeStatus, &actionNote, &actionFindings, &planVersion); err != nil {
			return nil, err
		}
		d.ID = formatProvisionalDecisionID(id)
		d.ChallengeID = formatChallengeID(cid)
		if taskID.Valid {
			v := formatTaskID(taskID.Int64)
			d.TaskID = &v
		}
		if idx.Valid {
			v := int(idx.Int64)
			d.QuestionIndex = &v
		}
		d.Kind = ProvisionalKind(kind)
		d.Status = ProvisionalStatus(status)
		if err := json.Unmarshal([]byte(questions), &d.Questions); err != nil {
			return nil, fmt.Errorf("provisional_decision.questions is not valid JSON: %w", err)
		}
		if err := json.Unmarshal([]byte(basis), &d.Basis); err != nil {
			return nil, fmt.Errorf("provisional_decision.basis is not valid JSON: %w", err)
		}
		if d.RecordedAt, err = parseTimestamp(at); err != nil {
			return nil, err
		}
		if confirmedAt.Valid {
			t, err := parseTimestamp(confirmedAt.String)
			if err != nil {
				return nil, err
			}
			d.ConfirmedAt = &t
		}
		d.ConfirmedRoute = nullStringPtr(route)
		d.ConfirmedMethod = nullStringPtr(method)
		d.ConfirmedSession = nullStringPtr(session)
		d.ConfirmedQuote = nullStringPtr(quote)
		d.CorrectionText = nullStringPtr(correction)
		if effect.Valid {
			v := ProvisionalCorrectionEffect(effect.String)
			d.CorrectionEffect = &v
		}
		if correctionChallenge.Valid {
			v := formatChallengeID(correctionChallenge.Int64)
			d.CorrectionChallengeID = &v
		}
		d.ReviewClass = ReviewClass(class)
		d.ChallengeStatus = Status(challengeStatus)
		stored := provisionalDisplay{Summary: storedSummary.String, Reason: storedReason.String}
		if storedAlternatives.Valid {
			if err := json.Unmarshal([]byte(storedAlternatives.String), &stored.Alternatives); err != nil {
				return nil, fmt.Errorf("provisional_decision.alternatives is not valid JSON: %w", err)
			}
		}
		var planVersionPtr *int64
		if planVersion.Valid {
			planVersionPtr = &planVersion.Int64
		}
		shown := composeProvisionalDisplay(&d, stored, actionNote, actionFindings, planVersionPtr)
		d.Summary, d.Reason, d.Alternatives = shown.Summary, shown.Reason, shown.Alternatives
		out = append(out, d)
	}
	return out, rows.Err()
}

func nullStringPtr(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	v := s.String
	return &v
}

// ListProvisionalDecisions は仮決めを、記録した順（古い順）にすべて返す（件数の上限は無い。読み取りだけ）。
// all が偽なら未確認（pending）の見てほしいもの（review）だけ、真なら記録だけのものと確かめ済みを含める全部（§12）。無ければ空のスライス。
func (s *Store) ListProvisionalDecisions(ctx context.Context, all bool) ([]ProvisionalDecision, error) {
	var out []ProvisionalDecision
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		if all {
			out, err = queryProvisionalDecisions(ctx, tx, ``)
		} else {
			out, err = queryProvisionalDecisions(ctx, tx, `WHERE `+reviewPendingCondition)
		}
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

func loadProvisionalDecision(ctx context.Context, tx *sql.Tx, id string) (*ProvisionalDecision, int64, error) {
	n, ok := parseProvisionalDecisionID(id)
	if !ok {
		return nil, 0, ErrNotFound
	}
	list, err := queryProvisionalDecisions(ctx, tx, `WHERE p.id = ?`, n)
	if err != nil {
		return nil, 0, err
	}
	if len(list) == 0 {
		return nil, 0, ErrNotFound
	}
	return &list[0], n, nil
}

// errProvisionalNotPending は、認める対象がすでに確かめ済みだったときの誤り（ErrInvalidTransition を包む）。
func errProvisionalNotPending(d *ProvisionalDecision) error {
	return fmt.Errorf("%w: %s is already %s", ErrInvalidTransition, d.ID, d.Status)
}

// PrepareProvisionalConfirm は認める前の本人確認の要約のために、対象の仮決めを返す（読み取りだけ）。
// 形の不正・在らない ID は ErrNotFound、確かめ済みは ErrInvalidTransition（ConfirmProvisionalDecision と同じ規則）。
func (s *Store) PrepareProvisionalConfirm(ctx context.Context, id string) (*ProvisionalDecision, error) {
	var d *ProvisionalDecision
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		d, _, err = loadProvisionalDecision(ctx, tx, id)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	if d.Status != ProvisionalStatusPending {
		return nil, errProvisionalNotPending(d)
	}
	return d, nil
}

// ConfirmProvisionalDecision は未確認の仮決めを認める（状態を confirmed にし、確かめた時刻・経路・方式〔relayed なら会話の識別と発言の要旨〕を残し、
// 作業ログに 1 行 provisional_confirm を書く）。本人確認の対象は仮決めの ID。課題・タスク・委譲・保留の状態は変えない。
// 確かめ済みなら ErrInvalidTransition、在らない ID は ErrNotFound で、何も書かない。
func (s *Store) ConfirmProvisionalDecision(ctx context.Context, id string, att Attestation) (*ProvisionalDecision, error) {
	if !attestationPermits(att, id, actionProvisionalConfirm) {
		return nil, ErrVerificationRejected
	}
	var out *ProvisionalDecision
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionProvisionalConfirm, ""); err != nil {
			return err
		}
		d, n, err := loadProvisionalDecision(ctx, tx, id)
		if err != nil {
			return err
		}
		if d.Status != ProvisionalStatusPending {
			return errProvisionalNotPending(d)
		}
		if err := confirmProvisionalInTx(ctx, tx, rec, att, d, n, nil); err != nil {
			return err
		}
		list, err := queryProvisionalDecisions(ctx, tx, `WHERE p.id = ?`, n)
		if err != nil {
			return err
		}
		if len(list) != 1 {
			return errors.New("core: provisional_decision vanished")
		}
		out = &list[0]
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// confirmProvisionalInTx は、未確認の仮決め d（内部の整数 ID は n）を認める書き込み（状態を confirmed にし、確かめた時刻・経路・方式
// 〔relayed なら会話の識別と発言の要旨〕を残し、作業ログに 1 行 provisional_confirm を書く）。単独の確認（ConfirmProvisionalDecision）と、
// 人の完了の承認でまとめて認める書き込み（ExecuteApproval の apply の中のループ）が共有する。時刻は rec.at（承認の decided_at と同じ値）。
// extra は作業ログの after へ足す値（まとめて認めたときの completion_approval。単独は nil）。登録簿・chatGate の検査は呼び出し側が済ませている。
func confirmProvisionalInTx(ctx context.Context, tx *sql.Tx, rec *activityRecorder, att Attestation, d *ProvisionalDecision, n int64, extra map[string]any) error {
	// 会話の識別と発言の要旨は、手がかりがあるとき（方式 relayed。経路 chat も relayed）だけ値を持つ（承認の行と同じ関数）。
	session, quote := att.relayColumns()
	res, err := tx.ExecContext(ctx,
		`UPDATE provisional_decision SET status = ?, confirmed_at = ?, confirmed_route = ?, confirmed_method = ?, confirmed_session = ?, confirmed_quote = ?
		 WHERE id = ? AND status = ?`,
		string(ProvisionalStatusConfirmed), formatTimestamp(rec.at), string(att.channel), string(att.verification), session, quote,
		n, string(ProvisionalStatusPending))
	if err != nil {
		return err
	}
	if changed, err := res.RowsAffected(); err != nil {
		return err
	} else if changed != 1 {
		return errProvisionalNotPending(d)
	}
	after := map[string]any{"status": string(ProvisionalStatusConfirmed)}
	att.addRelayTo(after)
	for k, v := range extra {
		after[k] = v
	}
	return rec.record("provisional_decision", n, ActivityActionProvisionalConfirm, map[string]any{"status": string(ProvisionalStatusPending)}, after)
}

// pendingReviewDecisions は課題の未確認の見てほしいもの（reviewPendingCondition）を ID の昇順で返す。
// 承認の要約が見せる組と、書き込みの時点で照らす組の両方がこれを使う。
func pendingReviewDecisions(ctx context.Context, tx *sql.Tx, challengeID int64) ([]ProvisionalDecision, error) {
	return queryProvisionalDecisions(ctx, tx, `WHERE p.challenge_id = ? AND `+reviewPendingCondition, challengeID)
}

// ListProvisionalDecisionsForChallenge は課題 1 件の仮決めを、課題の状態に関わらず、記録した順（古い順）に返す（読み取りだけ）。
// all の意味は ListProvisionalDecisions と同じ。仮決めが無ければ空のスライス（課題が在るかは見ない）。課題の ID の形が不正なら ErrNotFound。
func (s *Store) ListProvisionalDecisionsForChallenge(ctx context.Context, challengeID string, all bool) ([]ProvisionalDecision, error) {
	cid, ok := parseChallengeID(challengeID)
	if !ok {
		return nil, ErrNotFound
	}
	var out []ProvisionalDecision
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		if all {
			out, err = queryProvisionalDecisions(ctx, tx, `WHERE p.challenge_id = ?`, cid)
		} else {
			out, err = queryProvisionalDecisions(ctx, tx, `WHERE p.challenge_id = ? AND `+reviewPendingCondition, cid)
		}
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// ConfirmChallengeProvisionalDecisions は、課題 1 件の、見せた未確認の見てほしいもの（ids）をまとめて認める。
// 書き込みの時点のその課題の未確認の見てほしいものの組が ids の組（重複は 1 つとして数える）と違えば、ErrConflict で 1 件も変えない
// （見せた後に増えた・先に確かめられた・見てほしいものでないものを含む、いずれも）。組が空で未確認の見てほしいものがあれば ErrConflict、どちらも空なら ErrValidation。
// 全部を 1 つのトランザクションで書き、作業ログは 1 件ごとに 1 行。本人確認の対象は課題の ID。認めた後の要素を ID の順に返す。
func (s *Store) ConfirmChallengeProvisionalDecisions(ctx context.Context, challengeID string, ids []string, att Attestation) ([]ProvisionalDecision, error) {
	cid, ok := parseChallengeID(challengeID)
	if !ok {
		return nil, ErrNotFound
	}
	shown := map[int64]bool{}
	for _, id := range ids {
		n, ok := parseProvisionalDecisionID(id)
		if !ok {
			return nil, fmt.Errorf("%w: %q は仮決めの ID の形ではありません", ErrValidation, id)
		}
		shown[n] = true
	}
	if !attestationPermits(att, challengeID, actionProvisionalConfirm) {
		return nil, ErrVerificationRejected
	}
	var out []ProvisionalDecision
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionProvisionalConfirm, ""); err != nil {
			return err
		}
		out = nil
		now, err := queryProvisionalDecisions(ctx, tx, `WHERE p.challenge_id = ? AND `+reviewPendingCondition, cid)
		if err != nil {
			return err
		}
		same := len(now) == len(shown)
		for _, d := range now {
			n, _ := parseProvisionalDecisionID(d.ID)
			if !shown[n] {
				same = false
			}
		}
		if !same {
			return fmt.Errorf("%w: %s の未確認の見てほしいものが、見せた後に変わりました。読み直してください（何も変えていません）", ErrConflict, challengeID)
		}
		if len(now) == 0 {
			return fmt.Errorf("%w: %s に認める未確認の見てほしいものがありません", ErrValidation, challengeID)
		}
		for _, d := range now {
			n, _ := parseProvisionalDecisionID(d.ID)
			dd := d
			if err := confirmProvisionalInTx(ctx, tx, rec, att, &dd, n, nil); err != nil {
				return err
			}
			list, err := queryProvisionalDecisions(ctx, tx, `WHERE p.id = ?`, n)
			if err != nil {
				return err
			}
			if len(list) != 1 {
				return errors.New("core: provisional_decision vanished")
			}
			out = append(out, list[0])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
