package core

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

var (
	valueT1 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	valueT2 = time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)
	valueT3 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
)

// firstValues は 1 通目の返事で 3 項目がそろって取れた会話を作り、その会話と、続きの発言の送信に使う識別を返す。
func firstValues(t *testing.T, s *Store, engine string) (sessionID int64, engineSession string) {
	t.Helper()
	ctx := context.Background()
	turn, err := s.PostChatMessageWithEngine(ctx, "1", nil, &ChatSettings{Model: "sonnet", Effort: "high"}, engine)
	must(t, err)
	must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil,
		&ChatUsage{Model: "sonnet-real", Effort: "medium", InputTokens: 25000, ContextWindow: 100000, MeasuredAt: valueT1}))
	return turn.SessionID, turn.EngineSession
}

func chatValuesOf(t *testing.T, s *Store) *ChatSessionUsage {
	t.Helper()
	chat, err := s.ReadChat(context.Background())
	must(t, err)
	if chat.Session == nil {
		t.Fatal("no open session")
	}
	return chat.Session.Usage
}

func wantFirstValues() *ChatSessionUsage {
	return &ChatSessionUsage{
		Model:   &ChatMeasuredText{Value: "sonnet-real", MeasuredAt: valueT1},
		Effort:  &ChatMeasuredText{Value: "medium", MeasuredAt: valueT1},
		Context: &ChatMeasuredContext{InputTokens: 25000, ContextWindow: 100000, MeasuredAt: valueT1},
	}
}

// AC-5c14506a: 発言を送っても（設定が同じでも変えても）、前の値と取得時刻はそのまま。
func TestChatValues_PostingAMessageKeepsTheValuesAndTheirTimes(t *testing.T) {
	t.Parallel()
	for name, settings := range map[string]*ChatSettings{
		"same settings":    {Model: "sonnet", Effort: "high"},
		"changed settings": {Model: "opus", Effort: "low"},
		"no settings":      nil,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newWorkspaceStore(t)
			firstValues(t, s, "claude")
			_, err := s.PostChatMessageWithEngine(context.Background(), "2", nil, settings, "claude")
			must(t, err)
			if got := chatValuesOf(t, s); !reflect.DeepEqual(got, wantFirstValues()) {
				t.Errorf("usage after post = %+v, want %+v", got, wantFirstValues())
			}
		})
	}
}

// AC-5c14506a: 停止・失敗・利用上限・値の無い正常終了のどれで終わっても、前の値と取得時刻は変わらない（値が渡っても同じ）。
func TestChatValues_EndsWithoutNewValuesKeepTheOldOnes(t *testing.T) {
	t.Parallel()
	given := &ChatUsage{Model: "other", Effort: "low", InputTokens: 1, ContextWindow: 2, MeasuredAt: valueT3}
	for _, tc := range []struct {
		state ChatMessageState
		usage *ChatUsage
	}{
		{ChatStateStopped, nil}, {ChatStateFailed, nil}, {ChatStateRateLimited, nil}, {ChatStateDone, nil},
		{ChatStateStopped, given}, {ChatStateFailed, given}, {ChatStateRateLimited, given},
		{ChatStateDone, &ChatUsage{MeasuredAt: valueT3}},
		{ChatStateDone, &ChatUsage{Model: "x"}}, // 取得時刻の無い観測は読まない
	} {
		t.Run(string(tc.state), func(t *testing.T) {
			s, _ := newWorkspaceStore(t)
			firstValues(t, s, "claude")
			turn, err := s.PostChatMessageWithEngine(context.Background(), "2", nil, nil, "claude")
			must(t, err)
			must(t, s.FinishChatReplyWithUsage(context.Background(), turn.ReplyMessageID, tc.state, nil, tc.usage))
			if got := chatValuesOf(t, s); !reflect.DeepEqual(got, wantFirstValues()) {
				t.Errorf("usage = %+v, want %+v", got, wantFirstValues())
			}
		})
	}
}

// AC-5c14506a: 起動の片付け（進行中のまま残った返事を止める）の後も、前の値と取得時刻は残る。
func TestChatValues_StopInterruptedRepliesKeepsTheValues(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	firstValues(t, s, "claude")
	_, err := s.PostChatMessageWithEngine(context.Background(), "2", nil, nil, "claude")
	must(t, err)
	if n, err := s.StopInterruptedChatReplies(context.Background()); err != nil || n != 1 {
		t.Fatalf("stopped %d: %v", n, err)
	}
	if got := chatValuesOf(t, s); !reflect.DeepEqual(got, wantFirstValues()) {
		t.Errorf("usage = %+v, want %+v", got, wantFirstValues())
	}
}

// AC-8456ad37: 一部の項目だけが取れたとき、取れた項目だけが新しくなり、取れなかった項目は前の値と時刻のまま。
func TestChatValues_OnlyTheMeasuredItemsAreReplaced(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		usage ChatUsage
		want  func(u *ChatSessionUsage)
	}{
		"model only": {ChatUsage{Model: "m2", MeasuredAt: valueT2}, func(u *ChatSessionUsage) {
			u.Model = &ChatMeasuredText{Value: "m2", MeasuredAt: valueT2}
		}},
		"no effort": {ChatUsage{Model: "m2", InputTokens: 7, ContextWindow: 70, MeasuredAt: valueT2}, func(u *ChatSessionUsage) {
			u.Model = &ChatMeasuredText{Value: "m2", MeasuredAt: valueT2}
			u.Context = &ChatMeasuredContext{InputTokens: 7, ContextWindow: 70, MeasuredAt: valueT2}
		}},
		"no window": {ChatUsage{Model: "m2", Effort: "low", InputTokens: 7, MeasuredAt: valueT2}, func(u *ChatSessionUsage) {
			u.Model = &ChatMeasuredText{Value: "m2", MeasuredAt: valueT2}
			u.Effort = &ChatMeasuredText{Value: "low", MeasuredAt: valueT2}
		}},
		"context only": {ChatUsage{InputTokens: 0, ContextWindow: 70, MeasuredAt: valueT2}, func(u *ChatSessionUsage) {
			u.Context = &ChatMeasuredContext{InputTokens: 0, ContextWindow: 70, MeasuredAt: valueT2}
		}},
		"effort only": {ChatUsage{Effort: "max", MeasuredAt: valueT2}, func(u *ChatSessionUsage) {
			u.Effort = &ChatMeasuredText{Value: "max", MeasuredAt: valueT2}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newWorkspaceStore(t)
			firstValues(t, s, "claude")
			turn, err := s.PostChatMessageWithEngine(context.Background(), "2", nil, nil, "claude")
			must(t, err)
			u := tc.usage
			must(t, s.FinishChatReplyWithUsage(context.Background(), turn.ReplyMessageID, ChatStateDone, nil, &u))
			want := wantFirstValues()
			tc.want(want)
			if got := chatValuesOf(t, s); !reflect.DeepEqual(got, want) {
				t.Errorf("usage = %+v / %+v / %+v, want %+v / %+v / %+v", got.Model, got.Effort, got.Context, want.Model, want.Effort, want.Context)
			}
		})
	}
}

// 最初の返事で一部だけ取れた会話は、取れなかった項目が nil（値も取得時刻も無い）。何も取れなければ Usage は nil。
func TestChatValues_FirstReplyWithPartialValuesLeavesTheRestUnmeasured(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	turn, err := s.PostChatMessageWithEngine(context.Background(), "1", nil, nil, "codex")
	must(t, err)
	if chatValuesOf(t, s) != nil {
		t.Fatal("usage before any reply is not nil")
	}
	must(t, s.FinishChatReplyWithUsage(context.Background(), turn.ReplyMessageID, ChatStateDone, nil, &ChatUsage{Model: "gpt", MeasuredAt: valueT1}))
	want := &ChatSessionUsage{Model: &ChatMeasuredText{Value: "gpt", MeasuredAt: valueT1}}
	if got := chatValuesOf(t, s); !reflect.DeepEqual(got, want) {
		t.Errorf("usage = %+v, want %+v", got, want)
	}
}

// AC-94c945c4: 新しい会話は値も取得時刻も空から始まる。閉じた後も、続けられずに閉じた後も、前の会話の値は出ない。
func TestChatValues_NewConversationStartsEmpty(t *testing.T) {
	t.Parallel()
	for name, closeIt := range map[string]func(t *testing.T, s *Store, replyID int64){
		"closed": func(t *testing.T, s *Store, replyID int64) {
			must(t, s.FinishChatReplyWithUsage(context.Background(), replyID, ChatStateStopped, nil, nil))
			must(t, s.CloseChat(context.Background()))
		},
		"session lost": func(t *testing.T, s *Store, replyID int64) {
			must(t, s.FinishChatReplyWithUsage(context.Background(), replyID, ChatStateSessionLost, nil, nil))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newWorkspaceStore(t)
			firstValues(t, s, "claude")
			turn, err := s.PostChatMessageWithEngine(context.Background(), "2", nil, nil, "claude")
			must(t, err)
			closeIt(t, s, turn.ReplyMessageID)
			fresh, err := s.PostChatMessageWithEngine(context.Background(), "new", nil, nil, "claude")
			must(t, err)
			if !fresh.NewSession {
				t.Fatal("not a new session")
			}
			if got := chatValuesOf(t, s); got != nil {
				t.Errorf("new conversation usage = %+v, want nil", got)
			}
		})
	}
}

// AC-04f5d066: 閉じた会話を続けると、その会話の最後の値と取得時刻が出る（直前に開いていた会話の値は出ない）。
func TestChatValues_ResumedConversationReturnsItsOwnValues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	_, first := firstValues(t, s, "claude")
	must(t, s.CloseChat(ctx))
	second, err := s.PostChatMessageWithEngine(ctx, "b", nil, nil, "claude")
	must(t, err)
	other := &ChatUsage{Model: "second", Effort: "low", InputTokens: 1, ContextWindow: 9, MeasuredAt: valueT3}
	must(t, s.FinishChatReplyWithUsage(ctx, second.ReplyMessageID, ChatStateDone, nil, other))
	must(t, s.ResumeChatSession(ctx, first, true))
	if got := chatValuesOf(t, s); !reflect.DeepEqual(got, wantFirstValues()) {
		t.Errorf("resumed usage = %+v, want %+v", got, wantFirstValues())
	}
	must(t, s.ResumeChatSession(ctx, second.EngineSession, true))
	want := &ChatSessionUsage{
		Model:   &ChatMeasuredText{Value: "second", MeasuredAt: valueT3},
		Effort:  &ChatMeasuredText{Value: "low", MeasuredAt: valueT3},
		Context: &ChatMeasuredContext{InputTokens: 1, ContextWindow: 9, MeasuredAt: valueT3},
	}
	if got := chatValuesOf(t, s); !reflect.DeepEqual(got, want) {
		t.Errorf("second resumed usage = %+v, want %+v", got, want)
	}
}

func limit(kind string, percent float64, resets, measured time.Time) ChatRateLimit {
	return ChatRateLimit{Kind: kind, UsedPercent: percent, ResetsAt: resets, MeasuredAt: measured}
}

// AC-085226da: 取り直しで片方だけ返った・何も返らなかったときは、返らなかった枠が前の値と時刻のまま。
func TestChatRateLimits_UnreturnedLimitsKeepTheirPreviousValue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	reset := valueT1.Add(5 * time.Hour)
	if got, err := s.ChatRateLimits(ctx, "claude"); err != nil || len(got) != 0 || got == nil {
		t.Fatalf("empty store = %#v, %v", got, err)
	}
	if _, err := s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("weekly_all", 62, reset, valueT1), limit("session", 30, reset, valueT1)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("session", 40, time.Time{}, valueT2)})
	must(t, err)
	want := []ChatRateLimit{limit("session", 40, time.Time{}, valueT2), limit("weekly_all", 62, reset, valueT1)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after one limit = %+v, want %+v", got, want)
	}
	got, err = s.RecordChatRateLimits(ctx, "claude", nil)
	must(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after none = %+v, want %+v", got, want)
	}
}

// 古い取得時刻では置き換えず、同じ時刻は置き換える。
func TestChatRateLimits_OlderMeasurementDoesNotReplace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	_, err := s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("session", 30, valueT2, valueT2)})
	must(t, err)
	got, err := s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("session", 10, valueT1, valueT1)})
	must(t, err)
	if want := []ChatRateLimit{limit("session", 30, valueT2, valueT2)}; !reflect.DeepEqual(got, want) {
		t.Errorf("older replaced: %+v, want %+v", got, want)
	}
	got, err = s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("session", 31, valueT3, valueT2)})
	must(t, err)
	if want := []ChatRateLimit{limit("session", 31, valueT3, valueT2)}; !reflect.DeepEqual(got, want) {
		t.Errorf("same time not replaced: %+v, want %+v", got, want)
	}
}

// 実行エンジンどうしは混ざらない（AC-2374e71c）。
func TestChatRateLimits_EnginesDoNotMix(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	_, err := s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("session", 30, valueT2, valueT1)})
	must(t, err)
	_, err = s.RecordChatRateLimits(ctx, "codex", []ChatRateLimit{limit("session", 70, valueT3, valueT2), limit("weekly_all", 5, time.Time{}, valueT2)})
	must(t, err)
	claude, err := s.ChatRateLimits(ctx, "claude")
	must(t, err)
	codex, err := s.ChatRateLimits(ctx, "codex")
	must(t, err)
	if !reflect.DeepEqual(claude, []ChatRateLimit{limit("session", 30, valueT2, valueT1)}) {
		t.Errorf("claude = %+v", claude)
	}
	if !reflect.DeepEqual(codex, []ChatRateLimit{limit("session", 70, valueT3, valueT2), limit("weekly_all", 5, time.Time{}, valueT2)}) {
		t.Errorf("codex = %+v", codex)
	}
}

// リセット時刻ありの後にリセット時刻なしで置き換えると、リセット時刻は空になる（前の時刻と混ぜない）。
func TestChatRateLimits_MissingResetClearsThePreviousOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	_, err := s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("session", 30, valueT3, valueT1)})
	must(t, err)
	got, err := s.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("session", 31, time.Time{}, valueT2)})
	must(t, err)
	if len(got) != 1 || !got[0].ResetsAt.IsZero() || got[0].UsedPercent != 31 {
		t.Errorf("got %+v", got)
	}
}

// Codex の追加の枠はストアに残らない。追加の枠だけなら書き込みが起きない。
func TestChatRateLimits_AdditionalLimitsAreNotStored(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	got, err := s.RecordChatRateLimits(ctx, "codex", []ChatRateLimit{limit("primary", 10, valueT2, valueT1), limit("x:secondary", 20, valueT2, valueT1)})
	must(t, err)
	if len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM chat_rate_limit`); n != 0 {
		t.Errorf("chat_rate_limit has %d rows", n)
	}
	_, err = s.RecordChatRateLimits(ctx, "codex", []ChatRateLimit{limit("primary", 10, valueT2, valueT1), limit("weekly_all", 20, valueT2, valueT1)})
	must(t, err)
	if n := countRows(t, s, `SELECT COUNT(*) FROM chat_rate_limit`); n != 1 {
		t.Errorf("chat_rate_limit has %d rows, want 1 (the weekly one)", n)
	}
}

// 誤りの入力（知らない実行エンジン・割合の範囲外・取得時刻なし）は何も書かない。
func TestChatRateLimits_InvalidInputWritesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	for name, tc := range map[string]struct {
		engine string
		limits []ChatRateLimit
	}{
		"unknown engine": {"gemini", []ChatRateLimit{limit("session", 1, time.Time{}, valueT1)}},
		"over 100":       {"claude", []ChatRateLimit{limit("weekly_all", 5, time.Time{}, valueT1), limit("session", 100.5, time.Time{}, valueT1)}},
		"negative":       {"claude", []ChatRateLimit{limit("session", -1, time.Time{}, valueT1)}},
		"no time":        {"claude", []ChatRateLimit{limit("session", 1, time.Time{}, time.Time{})}},
	} {
		if _, err := s.RecordChatRateLimits(ctx, tc.engine, tc.limits); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM chat_rate_limit`); n != 0 {
		t.Errorf("rows = %d", n)
	}
}

func TestMergeChatRateLimits(t *testing.T) {
	t.Parallel()
	stored := []ChatRateLimit{limit("session", 30, valueT3, valueT2), limit("weekly_all", 60, valueT3, valueT1)}
	extra := limit("primary", 9, valueT3, valueT3)
	for name, tc := range map[string]struct{ stored, returned, want []ChatRateLimit }{
		"nothing":       {nil, nil, []ChatRateLimit{}},
		"stored only":   {stored, nil, stored},
		"returned only": {nil, []ChatRateLimit{limit("weekly_all", 1, valueT3, valueT3)}, []ChatRateLimit{limit("weekly_all", 1, valueT3, valueT3)}},
		"newer returned wins, other kept": {stored, []ChatRateLimit{limit("session", 50, valueT3, valueT3)},
			[]ChatRateLimit{limit("session", 50, valueT3, valueT3), limit("weekly_all", 60, valueT3, valueT1)}},
		"older returned loses":   {stored, []ChatRateLimit{limit("session", 50, valueT3, valueT1)}, stored},
		"same time keeps stored": {stored, []ChatRateLimit{limit("session", 50, valueT3, valueT2)}, stored},
		"additional limit follows": {stored, []ChatRateLimit{extra, limit("weekly_all", 61, valueT3, valueT2)},
			[]ChatRateLimit{stored[0], limit("weekly_all", 61, valueT3, valueT2), extra}},
	} {
		if got := MergeChatRateLimits(tc.stored, tc.returned); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}

// AC-7b80beb0: 5 つの項目の値と取得時刻が、書き出して空のストアへ読み込んでも変わらない。書き出し直しもバイト単位で同じ。
func TestChatValues_ExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	src, _ := newWorkspaceStore(t)
	firstValues(t, src, "claude")
	_, err := src.RecordChatRateLimits(ctx, "claude", []ChatRateLimit{limit("session", 30, valueT3, valueT1), limit("weekly_all", 62, time.Time{}, valueT2)})
	must(t, err)
	_, err = src.RecordChatRateLimits(ctx, "codex", []ChatRateLimit{limit("session", 11, valueT3, valueT2)})
	must(t, err)
	wantChat, err := src.ReadChat(ctx)
	must(t, err)
	wantClaude, _ := src.ChatRateLimits(ctx, "claude")
	wantCodex, _ := src.ChatRateLimits(ctx, "codex")
	data := mustExport(t, src)

	dst, dir := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatalf("import: %v", err)
	}
	gotChat, err := dst.ReadChat(ctx)
	must(t, err)
	if !reflect.DeepEqual(wantChat, gotChat) {
		t.Errorf("chat differs:\nwant %+v\ngot  %+v", wantChat.Session.Usage, gotChat.Session.Usage)
	}
	if got, _ := dst.ChatRateLimits(ctx, "claude"); !reflect.DeepEqual(got, wantClaude) {
		t.Errorf("claude limits = %+v, want %+v", got, wantClaude)
	}
	if got, _ := dst.ChatRateLimits(ctx, "codex"); !reflect.DeepEqual(got, wantCodex) {
		t.Errorf("codex limits = %+v, want %+v", got, wantCodex)
	}
	must(t, dst.Close())
	reopened, err := OpenWorkspace(dir)
	must(t, err)
	defer func() { _ = reopened.Close() }()
	if again := mustExport(t, reopened); !bytes.Equal(again, data) {
		t.Error("export of the imported store differs from the imported file")
	}
}

// seedLegacyValues は版 v（65〜79）のストアに、値のある会話・effort が空の会話・窓が 0 の会話を閉じた会話として置く。
func seedLegacyValues(t *testing.T, db *store.DB) {
	t.Helper()
	const at = "2026-11-22T00:00:00.000Z"
	err := db.Write(context.Background(), func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO chat_session (id, engine_session, engine_started, started_at, closed_at, actual_model, actual_effort, context_input_tokens, context_window, usage_measured_at)
				VALUES (1, '11111111-1111-4111-8111-111111111111', 1, '` + at + `', '` + at + `', 'sonnet', 'high', 500, 1000, '` + at + `')`,
			`INSERT INTO chat_session (id, engine_session, engine_started, started_at, closed_at, effort, actual_model, context_input_tokens, context_window, usage_measured_at)
				VALUES (2, '22222222-2222-4222-8222-222222222222', 1, '` + at + `', '` + at + `', 'max', 'sonnet', 5, 1000, '` + at + `')`,
			`INSERT INTO chat_session (id, engine_session, engine_started, started_at, closed_at, actual_model, actual_effort, context_input_tokens, context_window, usage_measured_at)
				VALUES (3, '33333333-3333-4333-8333-333333333333', 1, '` + at + `', '` + at + `', 'sonnet', 'low', 42, 0, '` + at + `')`,
			`INSERT INTO chat_session (id, engine_session, engine_started, started_at) VALUES (4, '44444444-4444-4444-8444-444444444444', 1, '` + at + `')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// AC-aed9196b・AC-0f08b3be: いま読み込める前の版（65〜79）の書き出しは読み込め、版を上げる移行でも同じ値になる。
// 前に記録された値は、値のある項目にだけ取得時刻が付いて出る。
func TestChatValues_LegacyExportsStillImportAndMigrate(t *testing.T) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	text := func(v string) *ChatMeasuredText { return &ChatMeasuredText{Value: v, MeasuredAt: at} }
	want := map[string]*ChatSessionUsage{
		"11111111-1111-4111-8111-111111111111": {Model: text("sonnet"), Effort: text("high"), Context: &ChatMeasuredContext{InputTokens: 500, ContextWindow: 1000, MeasuredAt: at}},
		"22222222-2222-4222-8222-222222222222": {Model: text("sonnet"), Context: &ChatMeasuredContext{InputTokens: 5, ContextWindow: 1000, MeasuredAt: at}},
		"33333333-3333-4333-8333-333333333333": {Model: text("sonnet"), Effort: text("low")},
		"44444444-4444-4444-8444-444444444444": nil,
	}
	for v := 65; v < chatValueTimesSchemaVersion; v++ {
		t.Run(strconv.Itoa(v), func(t *testing.T) {
			t.Parallel()
			ws := t.TempDir()
			coretest.CreateStoreAtSchema(t, ws, v)
			db, err := store.OpenExisting(storeDBPath(ws), ms[:v])
			if err != nil {
				t.Fatal(err)
			}
			seedLegacyValues(t, db)
			data := mustExport(t, &Store{db: db, workspace: ws})
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			p, err := parseExport(data)
			if err != nil {
				t.Fatal(err)
			}
			if _, has := p.tables["chat_rate_limit"]; has {
				t.Fatalf("the version %d export already has chat_rate_limit", v)
			}
			check := func(t *testing.T, s *Store) {
				t.Helper()
				for id, w := range want {
					must(t, s.ResumeChatSession(ctx, id, true))
					if got := chatValuesOf(t, s); !reflect.DeepEqual(got, w) {
						t.Errorf("%s: usage = %+v, want %+v", id, got, w)
					}
				}
				if limits, err := s.ChatRateLimits(ctx, "claude"); err != nil || len(limits) != 0 {
					t.Errorf("limits = %+v, %v; want none", limits, err)
				}
			}
			t.Run("import", func(t *testing.T) {
				dst, _ := newWorkspaceStore(t)
				if got, err := dst.Import(ctx, data); err != nil || got != v {
					t.Fatalf("import: version %d, err %v", got, err)
				}
				check(t, dst)
			})
			t.Run("migrate", func(t *testing.T) {
				r, err := MigrateWorkspace(ctx, ws)
				if err != nil || r.FromVersion != v || r.ToVersion < chatValueTimesSchemaVersion {
					t.Fatalf("migration %+v: %v", r, err)
				}
				s, err := OpenWorkspace(ws)
				must(t, err)
				defer func() { _ = s.Close() }()
				check(t, s)
			})
		})
	}
}

// 今の版で新しい列か表が欠けた書き出しは断る。前の版で行が null でも panic せず断る。何も書かない。
func TestChatValues_ImportRejectsMalformedExports(t *testing.T) {
	src, _ := newWorkspaceStore(t)
	firstValues(t, src, "claude")
	_, err := src.RecordChatRateLimits(context.Background(), "claude", []ChatRateLimit{limit("session", 30, valueT3, valueT1)})
	must(t, err)
	data := mustExport(t, src)
	dst, dir := newWorkspaceStore(t)
	dropColumn := func(col string) func(d map[string]any) {
		return func(d map[string]any) {
			for _, r := range d["tables"].(map[string]any)["chat_session"].([]any) {
				delete(r.(map[string]any), col)
			}
		}
	}
	for name, mutate := range map[string]func(d map[string]any){
		"no effort time column":  dropColumn("actual_effort_measured_at"),
		"no context time column": dropColumn("context_measured_at"),
		"no rate limit table":    func(d map[string]any) { delete(d["tables"].(map[string]any), "chat_rate_limit") },
		"version 79 with a null session row": func(d map[string]any) {
			d["schema_version"] = chatValueTimesSchemaVersion - 1
			dropColumn("actual_effort_measured_at")(d)
			dropColumn("context_measured_at")(d)
			delete(d["tables"].(map[string]any), "chat_rate_limit")
			d["tables"].(map[string]any)["chat_session"] = []any{nil}
		},
	} {
		t.Run(name, func(t *testing.T) {
			assertImportRejected(t, dst, dir, replaceJSON(t, data, mutate))
		})
	}
}
