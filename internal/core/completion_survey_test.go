package core

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

// docs/features/before-start-evaluation.md「1. アンケート」。実ストアで答えの保存・断り・書き出しを検証する。

func surveyStore(t *testing.T) *Store {
	t.Helper()
	s, _ := newWorkspaceStore(t)
	registerTestStore(t, s)
	return s
}

func surveyChallenge(t *testing.T, s *Store, status Status) string {
	t.Helper()
	var id int64
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at, version)
			VALUES ('c', ?, 't', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', 3)`, string(status))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return formatChallengeID(id)
}

func surveyCount(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error { return tx.QueryRow(q, args...).Scan(&n) }); err != nil {
		t.Fatal(err)
	}
	return n
}

func reasonPtr(r SurveyReason) *SurveyReason { return &r }

// AC-e0f8b0d5・AC-b2eae8b1・AC-02c482d9・AC-5f709400: 3 つの答えと 4 つの理由の組・理由なしを保存でき、「普通」と「悪い」の間で
// 理由を送り直しても残り、「良い」へ変えると理由が消える。
func TestCompletionSurvey_SavesEveryAnswerReasonPairAndClearsTheReasonOnGood(t *testing.T) {
	ctx := context.Background()
	s := surveyStore(t)
	id := surveyChallenge(t, s, StatusAwaitingCompletionApproval)
	for _, a := range []SurveyAnswer{SurveyFair, SurveyPoor} {
		for _, r := range []SurveyReason{SurveyReasonTooMuch, SurveyReasonNotEnough, SurveyReasonWrongDirection, SurveyReasonHardToUse} {
			got, err := s.SaveCompletionSurvey(ctx, id, a, reasonPtr(r))
			if err != nil || got.Answer != a || got.Reason == nil || *got.Reason != r {
				t.Fatalf("%s/%s: %+v %v", a, r, got, err)
			}
		}
	}
	for _, a := range []SurveyAnswer{SurveyGood, SurveyFair, SurveyPoor} {
		got, err := s.SaveCompletionSurvey(ctx, id, a, nil)
		if err != nil || got.Answer != a || got.Reason != nil {
			t.Fatalf("%s without a reason: %+v %v", a, got, err)
		}
	}
	// 「普通」→「悪い」で、画面が選んでいる理由を一緒に送ると残る。
	if _, err := s.SaveCompletionSurvey(ctx, id, SurveyFair, reasonPtr(SurveyReasonNotEnough)); err != nil {
		t.Fatal(err)
	}
	got, err := s.SaveCompletionSurvey(ctx, id, SurveyPoor, reasonPtr(SurveyReasonNotEnough))
	if err != nil || got.Answer != SurveyPoor || got.Reason == nil || *got.Reason != SurveyReasonNotEnough {
		t.Fatalf("fair→poor keeps the reason: %+v %v", got, err)
	}
	// 「良い」へ変えると理由は null。
	got, err = s.SaveCompletionSurvey(ctx, id, SurveyGood, nil)
	if err != nil || got.Reason != nil {
		t.Fatalf("poor→good clears the reason: %+v %v", got, err)
	}
	stored, err := s.GetCompletionSurvey(ctx, id)
	if err != nil || stored == nil || stored.Answer != SurveyGood || stored.Reason != nil {
		t.Fatalf("stored = %+v %v", stored, err)
	}
	if n := surveyCount(t, s, `SELECT COUNT(*) FROM completion_survey`); n != 1 {
		t.Errorf("rows = %d, want 1 per challenge", n)
	}
}

// AC-46bddf07: 知らない値と「良い」＋理由は断られ、前の答えが残り、作業ログも増えない。
func TestCompletionSurvey_RejectsUnknownValuesAndGoodWithAReasonKeepingThePreviousAnswer(t *testing.T) {
	ctx := context.Background()
	s := surveyStore(t)
	id := surveyChallenge(t, s, StatusAwaitingCompletionApproval)
	if _, err := s.SaveCompletionSurvey(ctx, id, SurveyFair, reasonPtr(SurveyReasonTooMuch)); err != nil {
		t.Fatal(err)
	}
	logs := surveyCount(t, s, `SELECT COUNT(*) FROM activity WHERE action = ?`, ActivityActionSurvey)
	for name, in := range map[string]struct {
		a SurveyAnswer
		r *SurveyReason
	}{
		"unknown answer":   {"great", nil},
		"empty answer":     {"", nil},
		"unknown reason":   {SurveyPoor, reasonPtr("boring")},
		"empty reason":     {SurveyPoor, reasonPtr("")},
		"good with reason": {SurveyGood, reasonPtr(SurveyReasonTooMuch)},
	} {
		if _, err := s.SaveCompletionSurvey(ctx, id, in.a, in.r); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
	}
	got, err := s.GetCompletionSurvey(ctx, id)
	if err != nil || got == nil || got.Answer != SurveyFair || got.Reason == nil || *got.Reason != SurveyReasonTooMuch {
		t.Fatalf("previous answer = %+v %v", got, err)
	}
	if n := surveyCount(t, s, `SELECT COUNT(*) FROM activity WHERE action = ?`, ActivityActionSurvey); n != logs {
		t.Errorf("survey logs %d → %d", logs, n)
	}
}

// AC-882d17a1: 完了確認待ちと完了のほかの状態は、いまの「その状態ではできない」の誤りで断られ、答えの行も作業ログも増えない。
func TestCompletionSurvey_OtherStatusesAreRefusedWithoutAnyRowOrLog(t *testing.T) {
	ctx := context.Background()
	s := surveyStore(t)
	for _, e := range StatusVocabulary {
		st := e.Code
		if st == StatusAwaitingCompletionApproval || st == StatusDone {
			continue
		}
		id := surveyChallenge(t, s, st)
		if _, err := s.SaveCompletionSurvey(ctx, id, SurveyGood, nil); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("%s: err = %v, want ErrInvalidTransition", st, err)
		}
	}
	// 取り下げ（語彙の外の取り下げの状態があればそれも）。
	if n := surveyCount(t, s, `SELECT COUNT(*) FROM completion_survey`); n != 0 {
		t.Errorf("rows = %d, want 0", n)
	}
	if n := surveyCount(t, s, `SELECT COUNT(*) FROM activity WHERE action = ?`, ActivityActionSurvey); n != 0 {
		t.Errorf("survey logs = %d, want 0", n)
	}
	if _, err := s.SaveCompletionSurvey(ctx, "C-9999", SurveyGood, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing challenge: err = %v, want ErrNotFound", err)
	}
	if _, err := s.SaveCompletionSurvey(ctx, "bogus", SurveyGood, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("malformed id: err = %v, want ErrNotFound", err)
	}
}

// AC-0589e4c8・AC-3f8c27f2: 保存は課題の行・状態・版を変えず、前後の値を作業ログに残す。前と同じ組は成功で、行も作業ログも変えない。
// 完了（done）の課題にも保存・変更できる。
func TestCompletionSurvey_DoesNotTouchTheChallengeAndLogsBeforeAndAfter(t *testing.T) {
	ctx := context.Background()
	s := surveyStore(t)
	for _, st := range []Status{StatusAwaitingCompletionApproval, StatusDone} {
		id := surveyChallenge(t, s, st)
		cid, _ := parseChallengeID(id)
		row := func() string {
			var out string
			if err := s.db.Read(ctx, func(tx *sql.Tx) error {
				return tx.QueryRow(`SELECT status || '|' || version || '|' || updated_at || '|' || title FROM challenge WHERE id = ?`, cid).Scan(&out)
			}); err != nil {
				t.Fatal(err)
			}
			return out
		}
		before := row()
		if _, err := s.SaveCompletionSurvey(ctx, id, SurveyFair, nil); err != nil {
			t.Fatal(err)
		}
		first, _ := s.GetCompletionSurvey(ctx, id)
		if _, err := s.SaveCompletionSurvey(ctx, id, SurveyPoor, reasonPtr(SurveyReasonHardToUse)); err != nil {
			t.Fatal(err)
		}
		if got := row(); got != before {
			t.Errorf("%s: challenge row %q → %q", st, before, got)
		}
		var b, a string
		if err := s.db.Read(ctx, func(tx *sql.Tx) error {
			return tx.QueryRow(`SELECT COALESCE(before, ''), after FROM activity WHERE action = ? AND entity_id = ? ORDER BY id DESC LIMIT 1`, ActivityActionSurvey, cid).Scan(&b, &a)
		}); err != nil {
			t.Fatal(err)
		}
		if b != `{"answer":"fair","reason":null}` || a != `{"answer":"poor","reason":"hard_to_use"}` {
			t.Errorf("%s: log before=%s after=%s", st, b, a)
		}
		logs := surveyCount(t, s, `SELECT COUNT(*) FROM activity WHERE action = ? AND entity_id = ?`, ActivityActionSurvey, cid)
		if logs != 2 {
			t.Errorf("%s: logs = %d, want 2", st, logs)
		}
		// 同じ組をもう一度: 成功し、行も作業ログも変わらない。
		s.now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
		again, err := s.SaveCompletionSurvey(ctx, id, SurveyPoor, reasonPtr(SurveyReasonHardToUse))
		if err != nil {
			t.Fatal(err)
		}
		if n := surveyCount(t, s, `SELECT COUNT(*) FROM activity WHERE action = ? AND entity_id = ?`, ActivityActionSurvey, cid); n != logs {
			t.Errorf("%s: repeated save logged: %d → %d", st, logs, n)
		}
		cur, _ := s.GetCompletionSurvey(ctx, id)
		if !again.UpdatedAt.Equal(cur.UpdatedAt) || !cur.AnsweredAt.Equal(first.AnsweredAt) {
			t.Errorf("%s: timestamps changed on a repeated save / answered_at moved: %+v vs %+v", st, cur, first)
		}
	}
}

// AC-5607dbd6: 完了確認待ちから差し戻しても答えは残る（状態の変化で答えを消さない）。
func TestCompletionSurvey_SurvivesAStatusChange(t *testing.T) {
	ctx := context.Background()
	s := surveyStore(t)
	id := surveyChallenge(t, s, StatusAwaitingCompletionApproval)
	cid, _ := parseChallengeID(id)
	if _, err := s.SaveCompletionSurvey(ctx, id, SurveyPoor, reasonPtr(SurveyReasonWrongDirection)); err != nil {
		t.Fatal(err)
	}
	mexec(t, s, `UPDATE challenge SET status = 'in_progress' WHERE id = ?`, cid)
	d, err := s.GetChallengeWithoutReap(ctx, id)
	if err != nil || d.Survey == nil || d.Survey.Answer != SurveyPoor || d.Survey.Reason == nil || *d.Survey.Reason != SurveyReasonWrongDirection {
		t.Fatalf("detail survey = %+v %v", d.Survey, err)
	}
	if _, err := s.SaveCompletionSurvey(ctx, id, SurveyGood, nil); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("in_progress: err = %v", err)
	}
	mexec(t, s, `UPDATE challenge SET status = 'awaiting_completion_approval' WHERE id = ?`, cid)
	d, err = s.GetChallengeWithoutReap(ctx, id)
	if err != nil || d.Survey == nil || d.Survey.Answer != SurveyPoor {
		t.Fatalf("after returning to awaiting_completion_approval: %+v %v", d.Survey, err)
	}
}

// AC-c5e2ca9f: 答えは書き出し・読み込みで元と同じ内容に戻る。AC-c10e92a7: 版 87 までの書き出しは答えの無い状態として読み込める。
func TestCompletionSurvey_ExportImportRoundTripAndLegacyExports(t *testing.T) {
	ctx := context.Background()
	src := surveyStore(t)
	id := surveyChallenge(t, src, StatusDone)
	if _, err := src.SaveCompletionSurvey(ctx, id, SurveyFair, reasonPtr(SurveyReasonNotEnough)); err != nil {
		t.Fatal(err)
	}
	want, _ := src.GetCompletionSurvey(ctx, id)
	data := mustExport(t, src)
	dst, _ := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatal(err)
	}
	got, err := dst.GetCompletionSurvey(ctx, id)
	if err != nil || got == nil || got.Answer != want.Answer || *got.Reason != *want.Reason || !got.AnsweredAt.Equal(want.AnsweredAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("imported = %+v (%v), want %+v", got, err, want)
	}

	// 表の無い書き出し（版 87 以前）。
	legacy := replaceJSON(t, data, func(d map[string]any) {
		d["schema_version"] = float64(completionSurveySchemaVersion - 1)
		delete(d["tables"].(map[string]any), "completion_survey")
	})
	dst2, _ := newWorkspaceStore(t)
	if v, err := dst2.Import(ctx, legacy); err != nil || v != completionSurveySchemaVersion-1 {
		t.Fatalf("legacy import: version %d err %v", v, err)
	}
	if n := surveyCount(t, dst2, `SELECT COUNT(*) FROM completion_survey`); n != 0 {
		t.Errorf("rows = %d, want 0", n)
	}
	// 版 88 の書き出しで表が欠けているときは断る。
	dst3, dir3 := newWorkspaceStore(t)
	assertImportRejected(t, dst3, dir3, replaceJSON(t, data, func(d map[string]any) {
		delete(d["tables"].(map[string]any), "completion_survey")
	}))
}
