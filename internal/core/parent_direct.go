package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// このファイルは、親が直接行った作業を完了として記録する道（課題 #452）を持つ。
// 対話のセッションの親が直接行う課題は、自動の計画（J2）・委譲から外すために種類が
// 親が直接行う（parent_direct）の保留に置く。親が作業を終えたら CompleteDirect（T17）で
// 成果物の参照を残して完了確認待ちへ進め、完了確認は従来どおりオーナーが行う。
// 完了の検証（J5）は通さない。

// HoldKind は保留（hold）の種類の閉集合。ストアの値は 0014 の hold.kind。
type HoldKind string

const (
	// HoldKindHuman は人の対応を待つ保留（従来のすべての保留。既定）。
	HoldKindHuman HoldKind = "human"
	// HoldKindParentDirect は対話のセッションの親が直接行う課題の保留。
	HoldKindParentDirect HoldKind = "parent_direct"
)

// HoldKindValues は HoldKind の閉集合の写しを返す。
func HoldKindValues() []HoldKind {
	return []HoldKind{HoldKindHuman, HoldKindParentDirect}
}

// ParseHoldKind は s を保留の種類として解釈する（完全一致だけ）。
func ParseHoldKind(s string) (HoldKind, bool) {
	for _, k := range HoldKindValues() {
		if string(k) == s {
			return k, true
		}
	}
	return "", false
}

// DirectCompletion は親が直接行った完了の記録 1 件。ある課題にこの記録が 1 件以上あることが、
// 「親が直接行った」印になる（課題が完了した後も残る）。
type DirectCompletion struct {
	// Artifacts は成果物の参照（URL・PR・Issue コメントなど。run を介さない）。記録した順で、1 件以上。
	Artifacts []string
	// Note は短い説明。無ければ nil。
	Note      *string
	CreatedAt time.Time
	// ActivityID はこの記録を残した遷移（complete_direct）の作業ログの内部整数 ID。J6 が根拠（L-n）に使う。
	// 読み出した記録にだけ入り、対応する作業ログの行が無ければ nil。
	ActivityID *int64
}

// CompleteDirectInput は CompleteDirect の入力。
type CompleteDirectInput struct {
	// Artifacts は成果物の参照。1 件以上で、各要素は前後の空白を除いて空でなく、改行を含まない。
	Artifacts []string
	// Note は短い説明（任意。前後の空白を除いて空なら無いものとする）。
	Note *string
	// Checks は、成果物に書いた PR（URL の形）が開いたままでないかを読む口。PR の URL があるのに nil なら断る。
	Checks UpstreamCheckSource
}

// githubPullRequestURLPattern は、文の中の GitHub の PR の URL。ほかのホストの URL と、URL の形でない参照には当たらない。
var githubPullRequestURLPattern = regexp.MustCompile(`(?i)https?://(?:www\.)?github\.com/[\w.-]+/[\w.-]+/pull/[0-9]+`)

// checkDirectArtifactsLanded は、成果物の参照に書いた GitHub の PR の URL（参照の文の中も見る）が、どれも開いたままでないことを確かめる。
// 開いている PR を受け付けると、完了を承認しても昇格前の検査もマージも行われず、変更が入らないまま完了に見える（flywheel#1916）。
// 読めない PR は、入ったかを確かめられないので断る。URL の形でない参照（o/r#12 など）は、PR か Issue か分からないので見ない。
func checkDirectArtifactsLanded(ctx context.Context, src UpstreamCheckSource, refs []string) error {
	for _, ref := range refs {
		for _, word := range githubPullRequestURLPattern.FindAllString(ref, -1) {
			repo, number, ok := parsePullRequestURL(word)
			if !ok {
				continue
			}
			if src == nil {
				return fmt.Errorf("%w: PR（%s）の状態を確かめる口が無い", ErrValidation, word)
			}
			pr, err := src.GetPullRequestChecks(ctx, repo, number)
			if err != nil {
				return fmt.Errorf("%w: PR（%s）の状態を読めないので、マージ済みか確かめられない。gh の認証と URL を確かめて、もう一度実行する: %w", ErrValidation, word, err)
			}
			if isOpenPR(pr) {
				return fmt.Errorf("%w: PR（%s）がまだ開いている。このまま完了を承認しても、検査もマージも行われない。先に検査を通してマージしてから、もう一度記録する", ErrValidation, word)
			}
		}
	}
	return nil
}

// normalizeDirectArtifacts は成果物の参照の検査と整形（前後の空白を除く）。0 件・空の要素・改行を含む要素は ok=false。
func normalizeDirectArtifacts(refs []string) ([]string, bool) {
	if len(refs) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		r = strings.TrimSpace(r)
		if r == "" || strings.ContainsAny(r, "\r\n") {
			return nil, false
		}
		out = append(out, r)
	}
	return out, true
}

// CompleteDirect は親が直接行った作業を完了として記録し、課題を完了確認待ちへ進める（T17）。
// 使えるのは、対応待ちで、いま開いている保留の種類が親が直接行うの課題だけ（別の種類の保留・
// ほかの状態は ErrInvalidTransition、完了は ErrTerminalState）。成果物の参照が 0 件か不正、または開いたままの PR を指すなら ErrValidation。
// 開いている保留は回答なしで閉じる。完了の検証（J5）は起動しない。
func (s *Store) CompleteDirect(ctx context.Context, ch Channel, id string, in CompleteDirectInput) (*Challenge, *DirectCompletion, error) {
	refs, ok := normalizeDirectArtifacts(in.Artifacts)
	if !ok {
		return nil, nil, ErrValidation
	}
	var note *string
	if in.Note != nil {
		if n := strings.TrimSpace(*in.Note); n != "" {
			note = &n
		}
	}

	if err := checkDirectArtifactsLanded(ctx, in.Checks, refs); err != nil {
		return nil, nil, err
	}

	var out DirectCompletion
	c, err := s.transition(ctx, ch, id, OpCompleteDirect, func(ctx context.Context, tc *transitionCtx) error {
		holdID, kind, err := loadOpenHoldKind(ctx, tc.tx, tc.id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errNoUnansweredHold(tc.current.ID)
			}
			return err
		}
		if kind != HoldKindParentDirect {
			return ErrInvalidTransition
		}
		if _, err := tc.tx.ExecContext(ctx, `UPDATE hold SET closed_at = ? WHERE id = ?`, tc.nowStr, holdID); err != nil {
			return err
		}
		var noteArg any
		if note != nil {
			noteArg = *note
		}
		res, err := tc.tx.ExecContext(ctx,
			`INSERT INTO direct_completion (challenge_id, hold_id, note, created_at) VALUES (?, ?, ?, ?)`,
			tc.id, holdID, noteArg, tc.nowStr)
		if err != nil {
			return err
		}
		dcID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for i, ref := range refs {
			if _, err := tc.tx.ExecContext(ctx,
				`INSERT INTO direct_completion_artifact (direct_completion_id, position, ref) VALUES (?, ?, ?)`,
				dcID, i+1, ref); err != nil {
				return err
			}
		}
		tc.after["artifacts"] = refs
		if note != nil {
			tc.after["note"] = *note
		}
		out = DirectCompletion{Artifacts: refs, Note: note, CreatedAt: tc.now}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return c, &out, nil
}

// loadOpenHoldKind は課題を止める保留のうち、開いている最新の 1 件（タスクを止める保留が別に開いていても読まない）の
// ID と種類を返す。行が無ければ sql.ErrNoRows をそのまま返す。
func loadOpenHoldKind(ctx context.Context, tx *sql.Tx, cid int64) (int64, HoldKind, error) {
	var id int64
	var kind string
	if err := tx.QueryRowContext(ctx,
		`SELECT id, kind FROM hold WHERE challenge_id = ? AND answer IS NULL AND closed_at IS NULL AND `+challengeScopedHoldSQL+` ORDER BY id DESC LIMIT 1`, cid,
	).Scan(&id, &kind); err != nil {
		return 0, "", err
	}
	return id, HoldKind(kind), nil
}

// loadDirectCompletions は課題の直接行った完了の記録を古い順に読む（無ければ空のスライス）。
func loadDirectCompletions(ctx context.Context, tx *sql.Tx, cid int64) ([]DirectCompletion, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT d.id, d.note, d.created_at, a.ref,
		        (SELECT MAX(l.id) FROM activity l WHERE l.entity = 'challenge' AND l.entity_id = d.challenge_id
		           AND l.action = 'complete_direct' AND l.at = d.created_at)
		 FROM direct_completion d LEFT JOIN direct_completion_artifact a ON a.direct_completion_id = d.id
		 WHERE d.challenge_id = ? ORDER BY d.id ASC, a.position ASC`, cid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DirectCompletion{}
	var lastID int64
	for rows.Next() {
		var (
			id        int64
			note, ref sql.NullString
			actID     sql.NullInt64
			createdAt string
		)
		if err := rows.Scan(&id, &note, &createdAt, &ref, &actID); err != nil {
			return nil, err
		}
		if len(out) == 0 || id != lastID {
			t, err := parseTimestamp(createdAt)
			if err != nil {
				return nil, err
			}
			dc := DirectCompletion{Artifacts: []string{}, CreatedAt: t}
			if note.Valid {
				n := note.String
				dc.Note = &n
			}
			if actID.Valid {
				a := actID.Int64
				dc.ActivityID = &a
			}
			out = append(out, dc)
			lastID = id
		}
		if ref.Valid {
			last := &out[len(out)-1]
			last.Artifacts = append(last.Artifacts, ref.String)
		}
	}
	return out, rows.Err()
}

// loadCurrentDirectCompletion は、課題がいま完了確認待ちにいる理由が直接行った完了の記録（T17）であるときだけ
// その記録（最新の 1 件）を返す。判定は課題の記録 challenge.completion_direct（T17 で真、ほかのすべての遷移で偽。
// 完了確認待ちを出るときに消える。遷移のたびに runTransition が書く）で行い、作業ログは読まない。
// 差し戻されて別の道（T8）で戻ってきたときに、前の記録を承認の根拠として見せないための値でもある。
func loadCurrentDirectCompletion(ctx context.Context, tx *sql.Tx, cid int64) (*DirectCompletion, error) {
	direct, err := loadCompletionDirect(ctx, tx, cid)
	if err != nil || !direct {
		return nil, err
	}
	dcs, err := loadDirectCompletions(ctx, tx, cid)
	if err != nil || len(dcs) == 0 {
		return nil, err
	}
	return &dcs[len(dcs)-1], nil
}

// raiseParentDirectHoldOnReject は T15 が親が直接した完了を差し戻して対応待ちへ戻るときに、種類が
// 親が直接行うの保留を同じトランザクションで立てる（#481）。問いの文は差し戻しの理由そのまま、from_status は
// その完了の記録（最新の direct_completion）が閉じた保留の from_status（回答で保留の前の状態へ戻れる）。
// 記録が無い・from_status が保留に入り得る状態でないのは状態の不整合なので、何も書かずエラーにする。
func raiseParentDirectHoldOnReject(ctx context.Context, tc *transitionCtx, reason string) error {
	var from string
	err := tc.tx.QueryRowContext(ctx,
		`SELECT h.from_status FROM direct_completion d JOIN hold h ON h.id = d.hold_id WHERE d.challenge_id = ? ORDER BY d.id DESC LIMIT 1`,
		tc.id).Scan(&from)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("core: challenge %s is flagged as completed directly but has no direct completion", tc.current.ID)
	}
	if err != nil {
		return err
	}
	fromStatus := Status(from)
	valid := false
	for _, st := range HoldEntrySources(Table) {
		valid = valid || st == fromStatus
	}
	if !valid {
		return fmt.Errorf("core: challenge %s: the direct completion's hold has from_status %q, which cannot be a hold's preceding status", tc.current.ID, from)
	}
	_, err = insertHoldKindFrom(ctx, tc, reason, HoldKindParentDirect, fromStatus)
	return err
}
