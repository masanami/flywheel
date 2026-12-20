package core

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

// docs/features/before-start-evaluation.md の「4. 前と後の分け方」「5. 「着手まで」の画面」を、実ストアで確かめる。
// 変更の行は計画の判断点が実際に作ったもの（instruction_record）、計画の行は計画の判断点が実際に作ったもの（task_plan）を入力にする。
// ローカルの時刻を変える試験は並列にしない。

func setLocalZone(t *testing.T, loc *time.Location) {
	t.Helper()
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })
}

// bsFixture は時計を動かせる計画の判断点の試験の準備。
type bsFixture struct {
	f   *j2Fixture
	inv *hashingInvoker
	now time.Time
}

func newBSFixture(t *testing.T) *bsFixture {
	t.Helper()
	b := &bsFixture{f: newJ2Fixture(t), inv: newHashingInvoker(t, hashA)}
	b.f.s.now = func() time.Time { return b.now }
	return b
}

func at(day, hms string) time.Time {
	ts, err := time.Parse("2006-01-02 15:04:05", day+" "+hms)
	if err != nil {
		panic(err)
	}
	return ts.UTC()
}

// plan は時計を now に合わせ、指示のハッシュを sha にして、計画を作る判断点を呼ぶ。作った課題の識別を返す。
func (b *bsFixture) plan(t *testing.T, now time.Time, sha string) string {
	t.Helper()
	b.now = now
	b.inv.set(sha, nil)
	ch := b.f.newClassified(t, "plan", "P2")
	res, err := b.f.run(t, b.inv, &ch.ID)
	if err != nil || len(res.Items) != 1 || res.Items[0].Result != RunResultSucceeded {
		t.Fatalf("plan: %v %+v", err, res)
	}
	return ch.ID
}

func (b *bsFixture) answer(t *testing.T, id string, status Status, a SurveyAnswer, r *SurveyReason) {
	t.Helper()
	if err := b.f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET status = ? WHERE id = ?`, string(status), mustChallengeNumber(t, id))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if status == StatusDone || status == StatusAwaitingCompletionApproval {
		if _, err := b.f.s.SaveCompletionSurvey(context.Background(), id, a, r); err != nil {
			t.Fatal(err)
		}
	}
}

func mustChallengeNumber(t *testing.T, id string) int64 {
	t.Helper()
	n, ok := parseChallengeID(id)
	if !ok {
		t.Fatalf("bad id %q", id)
	}
	return n
}

func (b *bsFixture) metrics(t *testing.T, change string) *BeforeStartMetrics {
	t.Helper()
	m, err := b.f.s.BeforeStartMetrics(context.Background(), change)
	if err != nil {
		t.Fatalf("BeforeStartMetrics(%q): %v", change, err)
	}
	return m
}

func counts(m *BeforeStartMetrics) string {
	return fmt.Sprintf("%s before=%d after=%d", m.Selected.Date, m.Before.Count, m.After.Count)
}

// AC-be66b0ea・AC-d9ebc373・AC-471b13e8・AC-f66b197e: 変更が 3 つあるとき、最初・真ん中・最後の選択で前と後が正しく分かれる。
// 変更の時刻ちょうどに計画ができた課題は後に入る（計画の判断点は記録の直後、同じ時計の値で計画を作る）。
func TestBeforeStartMetrics_SplitsAtEachOfThreeChanges(t *testing.T) {
	setLocalZone(t, time.UTC)
	b := newBSFixture(t)
	b.plan(t, at("2026-12-01", "10:00:00"), hashA) // 最初の記録（変更に数えない）。計画 1 件
	b.plan(t, at("2026-12-02", "10:00:00"), hashB) // 変更 1。時刻ちょうどの計画 1 件は後に入る
	b.plan(t, at("2026-12-02", "11:00:00"), hashB)
	b.plan(t, at("2026-12-03", "10:00:00"), hashA) // 変更 2
	b.plan(t, at("2026-12-04", "10:00:00"), hashB) // 変更 3
	b.plan(t, at("2026-12-04", "12:00:00"), hashB)
	b.plan(t, at("2026-12-05", "10:00:00"), hashB)

	m := b.metrics(t, "")
	if len(m.Changes) != 3 || m.Changes[0].Date != "2026-12-04" || m.Changes[1].Date != "2026-12-03" || m.Changes[2].Date != "2026-12-02" {
		t.Fatalf("changes are not newest first: %+v", m.Changes)
	}
	if got := counts(m); got != "2026-12-04 before=1 after=3" {
		t.Errorf("default (newest): %s", got)
	}
	for _, c := range []struct{ change, want string }{
		{"2026-12-04", "2026-12-04 before=1 after=3"}, // 最後（いちばん新しい）: 後は次が無いのでいままで
		{"2026-12-03", "2026-12-03 before=2 after=1"}, // 真ん中
		{"2026-12-02", "2026-12-02 before=1 after=2"}, // 最初: 前は記録の始めから
	} {
		if got := counts(b.metrics(t, c.change)); got != c.want {
			t.Errorf("change %s: %s, want %s", c.change, got, c.want)
		}
	}
}

// AC-be66b0ea: 計画を作り直して版が 3 つある課題は、版 1 の時刻で 1 回だけ数える。
func TestBeforeStartMetrics_CountsAPlanWithThreeVersionsOnceAtVersionOne(t *testing.T) {
	setLocalZone(t, time.UTC)
	b := newBSFixture(t)
	b.plan(t, at("2026-12-01", "10:00:00"), hashA)
	id := b.plan(t, at("2026-12-02", "10:00:00"), hashB) // 変更 1。この課題の版 1 は変更の時刻ちょうど
	b.plan(t, at("2026-12-03", "10:00:00"), hashA)       // 変更 2
	n := mustChallengeNumber(t, id)
	if err := b.f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		for v, ts := range map[int]string{2: "2026-12-03T12:00:00.000Z", 3: "2026-12-05T12:00:00.000Z"} {
			if _, err := tx.Exec(`INSERT INTO task_plan (challenge_id, version, body, created_at) VALUES (?, ?, 'b', ?)`, n, v, ts); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ change, want string }{
		{"2026-12-02", "2026-12-02 before=1 after=1"},
		{"2026-12-03", "2026-12-03 before=1 after=1"},
	} {
		if got := counts(b.metrics(t, c.change)); got != c.want {
			t.Errorf("change %s: %s, want %s (versions 2 and 3 must not be counted)", c.change, got, c.want)
		}
	}
}

// AC-208ee272・AC-f0037856: 同じ日の変更は 1 つにまとまり、時刻はその日のいちばん早い変更の時刻、変えたものはすべて入り、
// 同じ対象・種類・文書の重複は 1 つになる。
func TestBeforeStartMetrics_MergesChangesOfTheSameDay(t *testing.T) {
	setLocalZone(t, time.UTC)
	b := newBSFixture(t)
	ctx := context.Background()
	b.plan(t, at("2026-12-01", "10:00:00"), hashA)
	if err := b.f.s.recordInstructionHash(ctx, InstructionTargetChat, recordKindFlywheel, "", hashA); err != nil {
		t.Fatal(err)
	}
	b.plan(t, at("2026-12-02", "09:00:00"), hashB) // 計画の AI（flywheel の更新）
	b.now = at("2026-12-02", "13:00:00")
	if err := b.f.s.recordInstructionHash(ctx, InstructionTargetChat, recordKindFlywheel, "", hashB); err != nil { // 対話の AI
		t.Fatal(err)
	}
	b.plan(t, at("2026-12-02", "15:00:00"), hashA) // 計画の AI（flywheel の更新）の 2 回目 → 重複は 1 つ
	b.plan(t, at("2026-12-02", "08:30:00"), hashA) // 同じ日の早い時刻の計画（版 1）。変更の時刻より前なので前に入る

	m := b.metrics(t, "2026-12-02")
	if len(m.Changes) != 1 {
		t.Fatalf("changes = %+v, want 1 merged change", m.Changes)
	}
	c := m.Changes[0]
	if c.At != "2026-12-02T09:00:00.000Z" {
		t.Errorf("merged time = %s, want the earliest of the day", c.At)
	}
	if len(c.Items) != 2 || c.Items[0].Target != InstructionTargetPlanner || c.Items[1].Target != InstructionTargetChat ||
		c.Items[0].Kind != InstructionKindFlywheelUpdate || c.Items[1].Kind != InstructionKindFlywheelUpdate {
		t.Errorf("items = %+v, want planner and chat once each", c.Items)
	}
}

// AC-208ee272: 日付の境目はサーバーのローカルの時刻で決まる（UTC では同じ日の 2 つが、日本時間では別の日になる）。
func TestBeforeStartMetrics_DayBoundaryUsesTheLocalTime(t *testing.T) {
	setLocalZone(t, time.FixedZone("JST", 9*3600))
	b := newBSFixture(t)
	b.plan(t, at("2026-12-01", "00:00:00"), hashA)
	b.plan(t, at("2026-12-10", "14:59:59"), hashB) // 日本時間で 12-10 の 23:59:59
	b.plan(t, at("2026-12-10", "15:00:00"), hashA) // 日本時間で 12-11 の 00:00:00
	m := b.metrics(t, "")
	if len(m.Changes) != 2 || m.Changes[0].Date != "2026-12-11" || m.Changes[1].Date != "2026-12-10" {
		t.Fatalf("changes = %+v, want 2026-12-11 and 2026-12-10", m.Changes)
	}
	if got := counts(b.metrics(t, "2026-12-11")); got != "2026-12-11 before=1 after=1" {
		t.Errorf("%s", got)
	}
}

// AC-078116a8・AC-1c424326・AC-23eeb68f・AC-c5c5cb8a・AC-00f37aa8: 答えは、いま完了している課題のものだけを数える。
// 完了確認待ち・取り下げ・答えの無い完了は答えた数に入らず、件数には入る。理由ごとに数え、答えが 0 件の側は answered が 0。
func TestBeforeStartMetrics_CountsOnlyAnswersOfCompletedChallenges(t *testing.T) {
	setLocalZone(t, time.UTC)
	b := newBSFixture(t)
	b.plan(t, at("2026-12-01", "10:00:00"), hashA)
	c1 := b.plan(t, at("2026-12-02", "10:00:00"), hashB) // 変更。後の組
	c2 := b.plan(t, at("2026-12-02", "11:00:00"), hashB)
	c3 := b.plan(t, at("2026-12-02", "12:00:00"), hashB)
	c4 := b.plan(t, at("2026-12-02", "13:00:00"), hashB)
	c5 := b.plan(t, at("2026-12-02", "14:00:00"), hashB)
	b.plan(t, at("2026-12-02", "15:00:00"), hashB) // 答えなし・完了していない
	b.answer(t, c1, StatusDone, SurveyGood, nil)
	b.answer(t, c2, StatusDone, SurveyFair, reasonPtr(SurveyReasonTooMuch))
	b.answer(t, c3, StatusDone, SurveyPoor, reasonPtr(SurveyReasonNotEnough))
	b.answer(t, c4, StatusAwaitingCompletionApproval, SurveyGood, nil) // いま完了していない → 数えない
	b.answer(t, c5, StatusDone, SurveyPoor, nil)                       // 答えた後に、いま完了していない状態になった課題
	b.answer(t, c5, StatusWithdrawn, SurveyPoor, nil)

	m := b.metrics(t, "2026-12-02")
	a := m.After
	if a.Count != 6 || a.Answered != 3 || a.Good != 1 || a.Fair != 1 || a.Poor != 1 {
		t.Errorf("after = %+v", a)
	}
	if a.Reasons[SurveyReasonTooMuch] != 1 || a.Reasons[SurveyReasonNotEnough] != 1 || a.Reasons[SurveyReasonWrongDirection] != 0 || a.Reasons[SurveyReasonHardToUse] != 0 || len(a.Reasons) != 4 {
		t.Errorf("reasons = %+v", a.Reasons)
	}
	if m.Before.Count != 1 || m.Before.Answered != 0 {
		t.Errorf("before = %+v, want 1 challenge with no answers", m.Before)
	}
}

// AC-05722b17・AC-30ace46d: 変更が無ければ一覧は空で、選んだ変更と前後は nil。形の違う日付・一覧に無い日付（変更が無いときの日付を含む）は
// ErrValidation。読み取りだけで、ストアの内容は変わらない。
func TestBeforeStartMetrics_EmptyAndInvalidChangeAndReadOnly(t *testing.T) {
	setLocalZone(t, time.UTC)
	b := newBSFixture(t)
	ctx := context.Background()
	m := b.metrics(t, "")
	if m.Changes == nil || len(m.Changes) != 0 || m.Selected != nil || m.Before != nil || m.After != nil {
		t.Fatalf("no changes: %+v", m)
	}
	if _, err := b.f.s.BeforeStartMetrics(ctx, "2026-12-02"); !errors.Is(err, ErrValidation) {
		t.Errorf("a date while there is no change: %v, want ErrValidation", err)
	}
	b.plan(t, at("2026-12-01", "10:00:00"), hashA)
	b.plan(t, at("2026-12-02", "10:00:00"), hashB)
	before, _, err := b.f.s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"2026-12-03", "2026/12/02", "12-02", "2026-12-02T10:00:00Z", "x", "2026-13-01", " 2026-12-02"} {
		if _, err := b.f.s.BeforeStartMetrics(ctx, bad); !errors.Is(err, ErrValidation) {
			t.Errorf("change %q: %v, want ErrValidation", bad, err)
		}
	}
	b.metrics(t, "")
	b.metrics(t, "2026-12-02")
	after, _, err := b.f.s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("the store changed by reading")
	}
}

// 最新の変更の「後」は「いままで」。いまより未来の時刻に計画ができた課題（時計の補正・別の環境の記録）は数えない。
func TestBeforeStartMetrics_DoesNotCountPlansAfterNow(t *testing.T) {
	setLocalZone(t, time.UTC)
	b := newBSFixture(t)
	b.plan(t, at("2026-12-01", "10:00:00"), hashA)
	b.plan(t, at("2026-12-02", "10:00:00"), hashB)
	b.plan(t, at("2026-12-09", "10:00:00"), hashB) // 未来になる計画
	b.now = at("2026-12-05", "10:00:00")
	if got := counts(b.metrics(t, "")); got != "2026-12-02 before=1 after=1" {
		t.Errorf("%s, want the plan after now left out", got)
	}
}
