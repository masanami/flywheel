package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
)

// 学びの判断点（J6）の出力の followups が、元の課題ごとの「<元の課題>のフォローアップ」の課題（P4）の本文に
// 箇条書きで足される（flywheel#1669）ことを、実ストア・偽の判断の IF で検証する。

func j6Followups(n int) []any {
	var fu []any
	for i := 0; i < n; i++ {
		fu = append(fu, map[string]any{"title": "follow " + j6itoa(int64(i)), "description": "desc " + j6itoa(int64(i))})
	}
	return fu
}

// learnFollowups は課題 1 件を学びの対象にして、フォローアップ n 件を返す J6 を走らせる。
func learnFollowups(t *testing.T, n int) (f *j6Fixture, challenge string) {
	t.Helper()
	f = newJ6Fixture(t)
	challenge = f.challenge(t, StatusDone)
	f.learnOnce(t, challenge, n)
	return f, challenge
}

// learnOnce は課題 challenge に発生を 1 件足し、フォローアップ n 件を返す J6 を走らせる。
func (f *j6Fixture) learnOnce(t *testing.T, challenge string, n int) {
	t.Helper()
	o := f.occ(t, challenge, "plan_rejected", "bad", nil)
	f.inv.result = j6Out([]any{j6Cls(o, "context", "prompt")}, nil, nil, j6Followups(n))
	res := f.mustLearn(t, idp(challenge))
	if len(res.Items) != 1 || res.Items[0].Outcome != "learned" {
		t.Fatalf("items = %+v", res.Items)
	}
}

type followupChallengeRow struct {
	ID, Title, Description, Priority, Status, FollowupOf string
}

// followupChallenges は出どころ followup の課題を ID の昇順で返す。
func (f *j6Fixture) followupChallenges(t *testing.T) []followupChallengeRow {
	t.Helper()
	var out []followupChallengeRow
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, title, description, COALESCE(priority, ''), status, COALESCE(followup_of, '') FROM challenge WHERE origin = 'followup' ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id int64
			var r followupChallengeRow
			if err := rows.Scan(&id, &r.Title, &r.Description, &r.Priority, &r.Status, &r.FollowupOf); err != nil {
				return err
			}
			r.ID = formatChallengeID(id)
			out = append(out, r)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *j6Fixture) activityAfter(t *testing.T, q string, args ...any) map[string]any {
	t.Helper()
	var raw string
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error { return tx.QueryRow(q, args...).Scan(&raw) }); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// AC-12（#772）: 出力の型の followups の要素に done_criteria のキーが無い。
func TestJ6OutputSchema_FollowupHasNoDoneCriteria_AC12(t *testing.T) {
	t.Parallel()
	var sch map[string]any
	if err := json.Unmarshal(j6OutputSchema(), &sch); err != nil {
		t.Fatal(err)
	}
	item := sch["properties"].(map[string]any)["followups"].(map[string]any)["items"].(map[string]any)
	props := item["properties"].(map[string]any)
	if _, ok := props["done_criteria"]; ok {
		t.Error("followups items still have done_criteria")
	}
	if _, ok := props["title"]; !ok {
		t.Error("followups items lack title")
	}
	if _, ok := props["description"]; !ok {
		t.Error("followups items lack description")
	}
}

// flywheel#1669: followups を返すと、「<元の課題>のフォローアップ」の課題（P4・未分類・元の課題を前提）が 1 つでき、
// 項目は本文に箇条書きで入る。保留は作らない。
func TestLearnJ6_FollowupsGoToTheFollowupChallenge_1669(t *testing.T) {
	t.Parallel()
	f := newJ6Fixture(t)
	c := f.challenge(t, StatusDone)
	holds := f.count(t, `SELECT COUNT(*) FROM hold`)
	f.learnOnce(t, c, 2)
	rows := f.followupChallenges(t)
	if len(rows) != 1 {
		t.Fatalf("follow-up challenges = %+v, want 1", rows)
	}
	r := rows[0]
	ch, err := f.s.GetChallenge(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != ch.Challenge.Title+"のフォローアップ" || r.Priority != "P4" || r.Status != string(StatusUnclassified) || r.FollowupOf != c {
		t.Errorf("row = %+v", r)
	}
	if want := "- follow 0\n  desc 0\n- follow 1\n  desc 1"; r.Description != want {
		t.Errorf("description = %q, want %q", r.Description, want)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM challenge_dependency WHERE challenge_id = ? AND depends_on_id = ?`, mustParseChallengeID(t, r.ID), mustParseChallengeID(t, c)); got != 1 {
		t.Errorf("dependency on the original = %d, want 1", got)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM hold`); got != holds {
		t.Errorf("hold rows %d → %d, want unchanged", holds, got)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM task`); got != 0 {
		t.Errorf("tasks = %d, want 0 (no task is made)", got)
	}
	// 学びの記録（action=learn）の after.followups は、足した先の課題の ID。
	after := f.activityAfter(t, `SELECT after FROM activity WHERE action = 'learn'`)
	if got, _ := after["followups"].([]any); len(got) != 1 || got[0] != r.ID {
		t.Errorf("after.followups = %v, want [%s]", after["followups"], r.ID)
	}
}

// flywheel#1669: followups が空なら課題を作らない。
func TestLearnJ6_NoFollowupsMakesNoChallenge_1669(t *testing.T) {
	t.Parallel()
	f, _ := learnFollowups(t, 0)
	if rows := f.followupChallenges(t); len(rows) != 0 {
		t.Errorf("follow-up challenges = %+v, want none", rows)
	}
	after := f.activityAfter(t, `SELECT after FROM activity WHERE action = 'learn'`)
	if got, _ := after["followups"].([]any); len(got) != 0 {
		t.Errorf("after.followups = %v, want []", after["followups"])
	}
}

// flywheel#1669: 同じ元の課題の 2 回目の学びは、閉じていない同じ課題の本文に足す。
func TestLearnJ6_SecondLearnAppendsToTheSameChallenge_1669(t *testing.T) {
	t.Parallel()
	f, c := learnFollowups(t, 1)
	f.learnOnce(t, c, 1)
	rows := f.followupChallenges(t)
	if len(rows) != 1 {
		t.Fatalf("follow-up challenges = %+v, want 1", rows)
	}
	if want := "- follow 0\n  desc 0\n- follow 0\n  desc 0"; rows[0].Description != want {
		t.Errorf("description = %q, want %q", rows[0].Description, want)
	}
}

func learnInvalidFollowups(t *testing.T, fu []any) {
	t.Helper()
	f := newJ6Fixture(t)
	c := f.challenge(t, StatusDone)
	o := f.occ(t, c, "plan_rejected", "bad", nil)
	f.inv.result = j6Out([]any{j6Cls(o, "context", "prompt")}, nil, []any{j6Mem("create", "tacit", "m")}, fu)
	res := f.mustLearn(t, idp(c))
	if len(res.Items) != 1 || res.Items[0].Result != RunResultInvalidOutput {
		t.Fatalf("items = %+v, want invalid_output", res.Items)
	}
	if f.count(t, `SELECT COUNT(*) FROM challenge`) != 1 || len(f.memFiles(t)) != 0 ||
		f.unclassified(t) != 1 || f.learnActivities(t) != 0 {
		t.Error("something was written for an invalid output")
	}
}

// AC-20（#772）: title が改行を含む出力は不正な出力で、何も書かない。
func TestLearnJ6_NewlineTitleIsInvalidOutput_AC20(t *testing.T) {
	t.Parallel()
	learnInvalidFollowups(t, []any{map[string]any{"title": "a\nb", "description": "d"}})
}

// AC-21（#772）: title が空の文字列の出力は不正な出力で、何も書かない。
func TestLearnJ6_EmptyTitleIsInvalidOutput_AC21(t *testing.T) {
	t.Parallel()
	learnInvalidFollowups(t, []any{map[string]any{"title": "", "description": "d"}})
}

// AC-22（#772）: followups が 4 件ある出力は不正な出力（見直し前と同じ）。
func TestLearnJ6_FourFollowupsIsInvalidOutput_AC22(t *testing.T) {
	t.Parallel()
	learnInvalidFollowups(t, j6Followups(4))
}

// 書き込みは J6 の写像と同じトランザクション。後の失敗で「<元の課題>のフォローアップ」の課題・作業ログ・記憶が残らない。
func TestLearnJ6_Followups_AtomicWithMapping_772(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		fail func(row activityRow) bool
	}{
		{"the dependency activity fails", func(row activityRow) bool { return row.Action == ActivityActionDepAdd }},
		{"learn activity fails after writing", func(row activityRow) bool { return row.Action == ActivityActionLearn }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newJ6Fixture(t)
			c := f.challenge(t, StatusDone)
			o := f.occ(t, c, "plan_rejected", "bad", nil)
			f.inv.result = j6Out([]any{j6Cls(o, "context", "prompt")}, nil, []any{j6Mem("create", "tacit", "m")}, j6Followups(2))
			boom := errors.New("injected activity failure")
			f.s.insertActivity = func(tx *sql.Tx, row activityRow) error {
				if tc.fail(row) {
					return boom
				}
				return defaultInsertActivity(tx, row)
			}
			occBefore := f.occurrences(t)
			if _, err := f.learn(t, idp(c)); !errors.Is(err, boom) {
				t.Fatalf("err = %v", err)
			}
			if len(f.followupChallenges(t)) != 0 || f.count(t, `SELECT COUNT(*) FROM activity WHERE action IN ('learn', 'dep_add')`) != 0 ||
				len(f.memFiles(t)) != 0 || f.unclassified(t) != 1 || f.occurrences(t) != occBefore {
				t.Error("partial write remained")
			}
		})
	}
}

// AC-31（#772）: 改修提案の判断点（J8）が提案を 1 件返すと、origin が improvement の課題が 1 つ増える（変えていない）。
func TestImproveJ8_OneProposalFilesOneImprovementChallenge_AC31(t *testing.T) {
	t.Parallel()
	f := newJ8Fixture(t)
	p := f.occ(t, 2, j8Row{})
	f.out([]any{j8Proposal("prompt", "T", formatOccurrenceID(p[0]), formatOccurrenceID(p[1]))})
	before := f.count(t, `SELECT COUNT(*) FROM challenge WHERE origin = 'improvement'`)
	res := f.manual(t)
	if len(res.Filed) != 1 {
		t.Fatalf("res = %+v", res)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM challenge WHERE origin = 'improvement'`); got != before+1 {
		t.Errorf("improvement challenges %d → %d, want +1", before, got)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM challenge WHERE origin = 'followup'`); got != 0 {
		t.Errorf("follow-up challenges = %d, want 0", got)
	}
}
