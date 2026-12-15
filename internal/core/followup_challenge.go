package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// このファイルは「<元の課題>のフォローアップ」の課題（flywheel#1669）を持つ。
// 学びの判断点（J6）の気づきと、スーパーバイザーの手 split_followup が回した条件は、元の課題ごとの
// 「<元の課題の題名>のフォローアップ」の課題の本文（description）に箇条書きで足す。タスクは作らない。
// その課題は出どころ followup・元の課題（followup_of）・優先度 P4・状態 未分類で作り、元の課題を前提の課題として付ける。
// P4 なので、オーナーが優先度を上げるまで、分類・計画・委譲の判断点は自分では進めない（priorityStopsAuto）。
// 同じ元の課題に、まだ計画の前（未分類・分類済）のその課題があれば、新しく作らずにそこへ足す。計画の承認へ進んだ後は、
// 承認した計画の外の項目が黙って増えないように、新しく作る。
// 見分け方は、出どころ followup・followup_of（課題の表の既存の列）と題名。題名も見るのは、旧 followup promote が
// 同じ出どころ・followup_of で作った課題（フォローアップの題名のまま）へ足さないため。新しい列・表・状態は作らない。

// followupChallengeTitleSuffix は「<元の課題の題名>のフォローアップ」の題名の後ろの語。
const followupChallengeTitleSuffix = "のフォローアップ"

// FollowupItem は「<元の課題>のフォローアップ」の課題の本文へ足す 1 項目（題名は 1 行。説明は無ければ空）。
type FollowupItem struct {
	Title  string
	Detail string
}

// followupItemTitleValid は題名が空でなく、1 行であることを返す。
func followupItemTitleValid(title string) bool {
	return strings.TrimSpace(title) != "" && !strings.ContainsAny(title, "\r\n")
}

// followupItemsText は items を本文へ足す箇条書きにする（「- <題名>」。説明があれば次の行から 2 つの空白で字下げして続ける）。
func followupItemsText(items []FollowupItem) string {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(it.Title))
		for _, line := range strings.Split(strings.TrimSpace(it.Detail), "\n") {
			if line = strings.TrimRight(line, " \t\r"); line != "" {
				fmt.Fprintf(&b, "  %s\n", line)
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// openFollowupChallengeOf は元の課題 orig の、足せる「<元の課題>のフォローアップ」の課題（出どころ followup・followup_of が
// orig・題名が「<orig の題名>のフォローアップ」・状態が未分類か分類済）のうち、いちばん新しいものの内部 ID を返す。無ければ ok=false。
func openFollowupChallengeOf(ctx context.Context, tx *sql.Tx, orig *Challenge) (int64, bool, error) {
	var id int64
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM challenge WHERE origin = ? AND followup_of = ? AND title = ? AND status IN (?, ?) ORDER BY id DESC LIMIT 1`,
		string(ChallengeOriginFollowup), orig.ID, orig.Title+followupChallengeTitleSuffix,
		string(StatusUnclassified), string(StatusClassified)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// appendFollowupItems は items を、元の課題 origID の「<元の課題>のフォローアップ」の課題の本文に箇条書きで足す。
// 足せるその課題（openFollowupChallengeOf）が無ければ、優先度 P4・状態 未分類で作り、元の課題を前提の課題として付ける。items が空なら何もしない（課題を作らない）。
// 足した先の課題の内部 ID を返す（items が空なら 0）。呼び出し側のトランザクションの中で使う。
func appendFollowupItems(ctx context.Context, tx *sql.Tx, rec *activityRecorder, origID int64, items []FollowupItem) (int64, error) {
	if len(items) == 0 {
		return 0, nil
	}
	for _, it := range items {
		if !followupItemTitleValid(it.Title) {
			return 0, ErrValidation
		}
	}
	orig, err := loadChallenge(ctx, tx, origID)
	if err != nil {
		return 0, err
	}
	bullets := followupItemsText(items)
	fid, ok, err := openFollowupChallengeOf(ctx, tx, orig)
	if err != nil {
		return 0, err
	}
	if ok {
		return fid, appendToChallengeDescription(ctx, tx, rec, fid, bullets)
	}
	return createFollowupChallenge(ctx, tx, rec, orig, bullets)
}

// createFollowupChallenge は orig の「<元の課題>のフォローアップ」の課題を、本文 description・優先度 P4・状態 未分類で作り、
// orig を前提の課題として付ける。作業ログには課題の create と、前提の dep_add を残す。
func createFollowupChallenge(ctx context.Context, tx *sql.Tx, rec *activityRecorder, orig *Challenge, description string) (int64, error) {
	p := PriorityP4
	return insertDerivedFollowupChallenge(ctx, tx, rec, orig, orig.Title+followupChallengeTitleSuffix, description, &p)
}

// createDeferredCriterionChallenge は、計画で受け持たない受入基準 1 件の課題を、題名 title・本文 description で作る（出どころ followup・
// followup_of は orig・状態 未分類・優先度は orig の値〔無ければ付けない〕）。orig を前提の課題として付け、作業ログには課題の create と、
// 前提の dep_add を残す。既存の「<元の課題>のフォローアップ」の課題には足さない。題名が空・複数行なら ErrValidation。
func createDeferredCriterionChallenge(ctx context.Context, tx *sql.Tx, rec *activityRecorder, orig *Challenge, title, description string) (int64, error) {
	title = strings.TrimSpace(title)
	if !followupItemTitleValid(title) {
		return 0, ErrValidation
	}
	return insertDerivedFollowupChallenge(ctx, tx, rec, orig, title, description, orig.Priority)
}

// insertDerivedFollowupChallenge は orig から派生した課題（出どころ followup・followup_of が orig・状態 未分類）を、題名 title・
// 本文 description で作り、orig を前提の課題として付ける。priority が nil なら優先度は付けない。
// 作業ログには課題の create（出どころ・followup_of・優先度つき）と、前提の dep_add を残す。orig の行・版には触らない。
// 「<元の課題>のフォローアップ」の課題、計画で受け持たない受入基準の課題、仮決めの直しの課題が共有する。
func insertDerivedFollowupChallenge(ctx context.Context, tx *sql.Tx, rec *activityRecorder, orig *Challenge, title, description string, priority *Priority) (int64, error) {
	origID, _ := parseChallengeID(orig.ID)
	followupOf := orig.ID
	cid, _, err := insertChallengeRow(ctx, tx, rec.at, title, description, "", nil, rec.actor, ChallengeOriginFollowup, &followupOf, nil)
	if err != nil {
		return 0, err
	}
	after := createdChallengeAfter(title, description, "", nil, rec.actor)
	after["origin"] = string(ChallengeOriginFollowup)
	after["followup_of"] = followupOf
	if priority != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE challenge SET priority = ? WHERE id = ?`, string(*priority), cid); err != nil {
			return 0, err
		}
		after["priority"] = string(*priority)
	}
	if err := rec.record("challenge", cid, "create", nil, after); err != nil {
		return 0, err
	}
	// 新しい課題から元の課題への辺だけなので、輪にはならない（新しい課題を指す辺はまだ無い）。
	ids, err := writeDependencyEdges(ctx, tx, cid, []int64{origID}, true, formatTimestamp(rec.at))
	if err != nil {
		return 0, err
	}
	if err := rec.record("challenge", cid, ActivityActionDepAdd, nil, map[string]any{"depends_on": ids, "version": 1}); err != nil {
		return 0, err
	}
	return cid, nil
}

// appendToChallengeDescription は課題 cid の本文の末尾に text を足し（本文が空でなければ改行 1 つで続ける）、版を 1 つ上げ、
// 作業ログに edit（本文の前後）を残す。
func appendToChallengeDescription(ctx context.Context, tx *sql.Tx, rec *activityRecorder, cid int64, text string) error {
	current, err := loadChallenge(ctx, tx, cid)
	if err != nil {
		return err
	}
	desc := text
	if strings.TrimSpace(current.Description) != "" {
		desc = strings.TrimRight(current.Description, "\n") + "\n" + text
	}
	newVersion := current.Version + 1
	res, err := tx.ExecContext(ctx, `UPDATE challenge SET description = ?, version = ?, updated_at = ? WHERE id = ? AND version = ?`,
		desc, newVersion, formatTimestamp(rec.at), cid, current.Version)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return fmt.Errorf("core: append to the description of %s: expected to update 1 row, updated %d", current.ID, n)
	}
	return rec.record("challenge", cid, "edit",
		map[string]any{"description": current.Description},
		map[string]any{"description": desc, "version": newVersion})
}
