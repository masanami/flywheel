package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// docs/features/chat-session.md の S5「会話を要約して続ける（/compact）」の記録。実ストアで確かめる。

// startedChat は、会話の始まりの行が出た会話（オーナーの発言 1 つ・終わった返事 1 つ・累計 0.5 USD）を作る。
func startedChat(t *testing.T, s *Store) *ChatTurn {
	t.Helper()
	ctx := context.Background()
	turn := mustPost(t, s, "最初の発言", nil)
	must(t, s.MarkChatEngineStarted(ctx, turn.SessionID))
	must(t, s.AppendChatSpeech(ctx, turn.ReplyMessageID, "最初の返事"))
	must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, usd(0.5), &ChatUsage{Model: "m", Effort: "high", InputTokens: 100, ContextWindow: 1000, MeasuredAt: s.currentTime()}))
	return turn
}

func rowCounts(t *testing.T, s *Store) (sessions, messages, additions int) {
	t.Helper()
	return chatCount(t, s, `SELECT COUNT(*) FROM chat_session`), chatCount(t, s, `SELECT COUNT(*) FROM chat_message`), chatCount(t, s, `SELECT COUNT(*) FROM chat_addition`)
}

// 口の断り: 会話が無い・始まりの行がまだ出ていない会話は ErrChatNothingToCompact、返事の進行中・まだ読まれていない追加の指示が
// あれば ErrChatReplying。どれも会話の行・発言の行・追加の指示を変えず、会話も作らない。
func TestChatCompact_RefusalsWriteNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	if _, err := s.StartChatCompact(ctx, ""); !errors.Is(err, ErrChatNothingToCompact) {
		t.Fatalf("no conversation: error = %v, want ErrChatNothingToCompact", err)
	}
	if n, m, a := rowCounts(t, s); n+m+a != 0 {
		t.Fatalf("rows after a refusal with no conversation = %d/%d/%d, want none", n, m, a)
	}

	// 始まりの行がまだ出ていない会話（flywheel の文だけの会話を含む）。
	if _, err := s.RecordChatFlywheelMessage(ctx, "flywheel の文", "claude"); err != nil {
		t.Fatal(err)
	}
	n0, m0, a0 := rowCounts(t, s)
	if _, err := s.StartChatCompact(ctx, ""); !errors.Is(err, ErrChatNothingToCompact) {
		t.Fatalf("not started: error = %v, want ErrChatNothingToCompact", err)
	}
	if n, m, a := rowCounts(t, s); n != n0 || m != m0 || a != a0 {
		t.Fatalf("rows changed after a refusal: %d/%d/%d -> %d/%d/%d", n0, m0, a0, n, m, a)
	}

	// 返事が進行中。
	s2, _ := newWorkspaceStore(t)
	turn := mustPost(t, s2, "発言", nil)
	must(t, s2.MarkChatEngineStarted(ctx, turn.SessionID))
	n0, m0, a0 = rowCounts(t, s2)
	if _, err := s2.StartChatCompact(ctx, "x"); !errors.Is(err, ErrChatReplying) {
		t.Fatalf("replying: error = %v, want ErrChatReplying", err)
	}
	if n, m, a := rowCounts(t, s2); n != n0 || m != m0 || a != a0 {
		t.Fatalf("rows changed after a refusal: %d/%d/%d -> %d/%d/%d", n0, m0, a0, n, m, a)
	}
	// 追加の指示が残っている（返事は終わった）。
	if _, err := s2.AddChatAddition(ctx, "追加", nil); err != nil {
		t.Fatal(err)
	}
	must(t, s2.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, usd(0.1), nil))
	n0, m0, a0 = rowCounts(t, s2)
	if _, err := s2.StartChatCompact(ctx, "x"); !errors.Is(err, ErrChatReplying) {
		t.Fatalf("pending addition: error = %v, want ErrChatReplying", err)
	}
	if n, m, a := rowCounts(t, s2); n != n0 || m != m0 || a != a0 {
		t.Fatalf("rows changed after a refusal: %d/%d/%d -> %d/%d/%d", n0, m0, a0, n, m, a)
	}
}

// 圧縮の 2 行は kind が compact。オーナーの行の本文は渡した文、結果の行は進行中から始まる。圧縮より前の行は変わらず、
// 会話の設定・実行モデル・effort・コンテキストの値と取得時刻も変わらない。圧縮の間は ReadChat が返事の進行中を返す。
func TestChatCompact_RowsAndTheEarlierRowsStayTheSame(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	first := startedChat(t, s)
	before, err := s.ReadChat(ctx)
	must(t, err)

	turn, err := s.StartChatCompact(ctx, "  決めたことは必ず残して \n")
	must(t, err)
	if turn.Keep != "決めたことは必ず残して" || turn.EngineSession != first.EngineSession {
		t.Fatalf("turn = %+v", turn)
	}
	during, err := s.ReadChat(ctx)
	must(t, err)
	if !during.Replying || len(during.Messages) != len(before.Messages)+2 {
		t.Fatalf("chat during the compaction = replying %v, %d messages", during.Replying, len(during.Messages))
	}
	if !reflect.DeepEqual(during.Messages[:len(before.Messages)], before.Messages) {
		t.Errorf("earlier messages changed:\n%+v\n%+v", before.Messages, during.Messages[:len(before.Messages)])
	}
	owner, result := during.Messages[len(before.Messages)], during.Messages[len(before.Messages)+1]
	if owner.ID != turn.OwnerMessageID || owner.Role != ChatRoleOwner || owner.Kind != ChatKindCompact || owner.Body != "/compact 決めたことは必ず残して" || owner.State != ChatStateDone || owner.Delivery != ChatDeliveryNone {
		t.Errorf("owner row = %+v", owner)
	}
	if result.ID != turn.ResultMessageID || result.Role != ChatRoleOrchestrator || result.Kind != ChatKindCompact || result.State != ChatStateReplying || result.Body != "" {
		t.Errorf("result row = %+v", result)
	}
	if !reflect.DeepEqual(during.Session.Usage, before.Session.Usage) || during.Session.Settings != before.Session.Settings {
		t.Errorf("session value changed: %+v -> %+v", before.Session, during.Session)
	}
	// 同じ会話の中で、圧縮の最中にもう 1 つ圧縮は始められない。
	if _, err := s.StartChatCompact(ctx, ""); !errors.Is(err, ErrChatReplying) {
		t.Errorf("second compaction: error = %v, want ErrChatReplying", err)
	}
	// 残してほしいことが無ければ、文は /compact だけ。
	must(t, s.FinishChatCompact(ctx, turn.ResultMessageID, ChatStateDone, usd(0.5), ""))
	bare, err := s.StartChatCompact(ctx, " \t")
	must(t, err)
	chat, _ := s.ReadChat(ctx)
	for _, m := range chat.Messages {
		if m.ID == bare.OwnerMessageID && m.Body != "/compact" {
			t.Errorf("bare compaction body = %q, want /compact", m.Body)
		}
	}
}

// 終わり方ごとの記録: 完了・失敗（理由あり・なし）・利用上限・停止・session_lost。結果の行は返事と同じ状態の値で、失敗の理由は
// 本文（1,000 文字まで）。費用は累計の差で、止めた圧縮は 0。実行モデル・effort・コンテキストは変わらない。session_lost は会話を閉じる。
func TestChatCompact_EndingsAreRecordedAndSurviveAReopen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	long := strings.Repeat("あ", 1500)
	cases := []struct {
		name      string
		state     ChatMessageState
		total     *float64
		reason    string
		wantBody  string
		wantCost  float64
		wantClose bool
	}{
		{"done", ChatStateDone, usd(0.75), "", "", 0.25, false},
		{"failed with a reason", ChatStateFailed, usd(0.75), "  理由です \n", "理由です", 0.25, false},
		{"failed without a reason", ChatStateFailed, nil, "", "", 0, false},
		{"rate limited", ChatStateRateLimited, usd(0.5), "上限に達しました", "上限に達しました", 0, false},
		{"stopped costs nothing", ChatStateStopped, nil, "", "", 0, false},
		{"session lost closes the conversation", ChatStateSessionLost, nil, "", "", 0, true},
		{"the reason is cut at 1,000 characters", ChatStateFailed, nil, long, strings.Repeat("あ", 1000), 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, _ := newWorkspaceStore(t)
			startedChat(t, s)
			before, _ := s.ReadChat(ctx)
			turn, err := s.StartChatCompact(ctx, "")
			must(t, err)
			must(t, s.FinishChatCompact(ctx, turn.ResultMessageID, tc.state, tc.total, tc.reason))
			if err := s.FinishChatCompact(ctx, turn.ResultMessageID, tc.state, tc.total, tc.reason); !errors.Is(err, ErrValidation) {
				t.Errorf("finishing twice: error = %v, want ErrValidation", err)
			}
			chat, err := s.ReadChat(ctx)
			must(t, err)
			if tc.wantClose {
				if chat.Session != nil {
					t.Fatalf("session_lost left the conversation open")
				}
				if chatCount(t, s, `SELECT COUNT(*) FROM chat_message m JOIN chat_session s ON s.id = m.session_id
					WHERE m.kind = 'compact' AND m.role = 'orchestrator' AND m.state = 'session_lost' AND s.closed_at IS NOT NULL`) != 1 {
					t.Error("the session_lost row is missing or the conversation is still open")
				}
				return
			}
			if chat.Replying {
				t.Fatal("the compaction is still replying")
			}
			result := chat.Messages[len(chat.Messages)-1]
			if result.State != tc.state || result.Body != tc.wantBody || result.Kind != ChatKindCompact || result.CostUSD != tc.wantCost || result.EndedAt == nil {
				t.Errorf("result row = %+v, want state %s body %q cost %v", result, tc.state, tc.wantBody, tc.wantCost)
			}
			if !reflect.DeepEqual(chat.Session.Usage, before.Session.Usage) {
				t.Errorf("usage changed: %+v -> %+v", before.Session.Usage, chat.Session.Usage)
			}
			wantTotal := before.CostUSD + tc.wantCost
			if d := chat.CostUSD - wantTotal; d > 1e-9 || d < -1e-9 {
				t.Errorf("conversation cost = %v, want %v", chat.CostUSD, wantTotal)
			}
			// 圧縮の行が、普通の返事の終わりの記録で終えられたり、普通の返事の行が圧縮として終えられたりしない。
			if err := s.FinishChatCompact(ctx, before.Messages[len(before.Messages)-1].ID, ChatStateDone, nil, ""); !errors.Is(err, ErrValidation) {
				t.Errorf("FinishChatCompact on an ordinary reply: error = %v, want ErrValidation", err)
			}
		})
	}
}

// 圧縮の間は印の検査が断り（返事として数えない）、承認・回答・課題・紐づけのどれも書かない。圧縮の後の返事の中では通り、
// 記録の発言には /compact が入らない。
func TestChatCompact_TheMarkIsRefusedDuringACompactionAndWorksInTheNextReply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	f := &chatFix{s: s, turn: startedChat(t, s)}
	compact, err := s.StartChatCompact(ctx, "残して")
	must(t, err)

	if err := s.CheckChatMark(ctx, f.turn.EngineSession); !errors.Is(err, ErrChatMarkInvalid) {
		t.Fatalf("CheckChatMark during a compaction: error = %v, want ErrChatMarkInvalid", err)
	}
	if _, err := s.CreateChallenge(ctx, ChannelCLI, CreateInput{Title: "x", Chat: f.sessionMark()}); !errors.Is(err, ErrChatMarkInvalid) {
		t.Fatalf("create during a compaction: error = %v, want ErrChatMarkInvalid", err)
	}
	if n := countChallenges(t, s); n != 0 {
		t.Errorf("challenges = %d, want 0", n)
	}
	if links := chatLinks(t, s); len(links) != 0 {
		t.Errorf("chat_link = %+v, want none", links)
	}
	must(t, s.FinishChatCompact(ctx, compact.ResultMessageID, ChatStateDone, usd(0.5), ""))

	// 圧縮の後の発言への返事の中では通り、記録の発言は普通の発言（/compact ではない）。
	next := mustPost(t, s, "次の発言", nil)
	f.turn = next
	id := f.createByChat(t, "圧縮の後")
	requireOneChatLink(t, f, id, "create")
	var quote string
	must(t, s.db.Read(ctx, func(tx *sql.Tx) error {
		resolved, err := resolveChatMark(ctx, tx, next.EngineSession)
		quote = resolved.evidence.Quote
		return err
	}))
	if quote != "次の発言" || strings.Contains(quote, "/compact") {
		t.Errorf("relay quote = %q, want the owner utterance without /compact", quote)
	}
}

// まだ渡していない flywheel の文は、圧縮の行と送らなかった発言を区切りに数えず、圧縮の後の最初の発言（普通の発言と、
// 送信待ちから送る発言）と一緒に 1 回だけ渡る。
func TestChatCompact_UnsentFlywheelTextsAreCarriedToTheFirstUtteranceAfterwards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		state ChatMessageState
	}{{"done", ChatStateDone}, {"failed", ChatStateFailed}, {"stopped", ChatStateStopped}} {
		for _, queued := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "/ordinary utterance", true: "/queued utterance"}[queued], func(t *testing.T) {
				t.Parallel()
				s, _ := newWorkspaceStore(t)
				startedChat(t, s)
				_, err := s.RecordChatFlywheelMessage(ctx, "flywheel の文 1", "claude")
				must(t, err)
				compact, err := s.StartChatCompact(ctx, "")
				must(t, err)
				if queued {
					if _, err := s.AddChatAddition(ctx, "圧縮の間の発言", nil); err != nil {
						t.Fatal(err)
					}
				}
				must(t, s.FinishChatCompact(ctx, compact.ResultMessageID, tc.state, nil, ""))

				var turn *ChatTurn
				if queued && tc.state == ChatStateDone {
					turn, err = s.StartNextQueuedChatReply(ctx)
					must(t, err)
					if turn == nil || turn.Text != "圧縮の間の発言" {
						t.Fatalf("queued turn = %+v", turn)
					}
				} else {
					turn = mustPost(t, s, "圧縮の後", nil)
				}
				if !reflect.DeepEqual(turn.FlywheelTexts, []string{"flywheel の文 1"}) {
					t.Fatalf("FlywheelTexts = %v, want the unsent text once", turn.FlywheelTexts)
				}
				// 渡し終えたので、次の発言には付かない。
				must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, usd(1), nil))
				if again := mustPost(t, s, "その次", nil); len(again.FlywheelTexts) != 0 {
					t.Errorf("the next utterance carries %v again", again.FlywheelTexts)
				}
			})
		}
	}
}

// 失敗・停止で終わった圧縮の間の発言は、送らなかった発言（dropped）として残り、まだ渡していない flywheel の文は
// 送らなかった発言を区切りに数えないので、次の発言と一緒に渡る。
func TestChatCompact_DroppedAdditionsDoNotHideTheUnsentFlywheelTexts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	startedChat(t, s)
	_, err := s.RecordChatFlywheelMessage(ctx, "文", "claude")
	must(t, err)
	compact, err := s.StartChatCompact(ctx, "")
	must(t, err)
	for _, text := range []string{"一", "二"} {
		if _, err := s.AddChatAddition(ctx, text, nil); err != nil {
			t.Fatal(err)
		}
	}
	must(t, s.FinishChatCompact(ctx, compact.ResultMessageID, ChatStateFailed, nil, "失敗"))
	chat, _ := s.ReadChat(ctx)
	var dropped []string
	for _, m := range chat.Messages {
		if m.Delivery == ChatDeliveryDropped {
			dropped = append(dropped, m.Body)
		}
	}
	if !reflect.DeepEqual(dropped, []string{"一", "二"}) || len(chat.Additions) != 0 {
		t.Fatalf("dropped = %v, additions = %v, want 一・二 dropped and none pending", dropped, chat.Additions)
	}
	if turn := mustPost(t, s, "次", nil); !reflect.DeepEqual(turn.FlywheelTexts, []string{"文"}) {
		t.Errorf("FlywheelTexts = %v, want the unsent text", turn.FlywheelTexts)
	}
}

// 圧縮の間の発言は、圧縮が終われば古い順に 1 件ずつ送れる。
func TestChatCompact_QueuedAdditionsAreStartedOldestFirstAfterwards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	startedChat(t, s)
	compact, err := s.StartChatCompact(ctx, "")
	must(t, err)
	for _, text := range []string{"一", "二"} {
		if _, err := s.AddChatAddition(ctx, text, nil); err != nil {
			t.Fatal(err)
		}
	}
	if turn, err := s.StartNextQueuedChatReply(ctx); err != nil || turn != nil {
		t.Fatalf("started a queued utterance during the compaction: %+v, %v", turn, err)
	}
	must(t, s.FinishChatCompact(ctx, compact.ResultMessageID, ChatStateDone, nil, ""))
	first, err := s.StartNextQueuedChatReply(ctx)
	must(t, err)
	if first == nil || first.Text != "一" {
		t.Fatalf("first = %+v", first)
	}
	if turn, _ := s.StartNextQueuedChatReply(ctx); turn != nil {
		t.Fatalf("started the second while the first is replying: %+v", turn)
	}
	must(t, s.FinishChatReplyWithUsage(ctx, first.ReplyMessageID, ChatStateDone, usd(1), nil))
	second, err := s.StartNextQueuedChatReply(ctx)
	must(t, err)
	if second == nil || second.Text != "二" {
		t.Fatalf("second = %+v", second)
	}
}

// 書き出しと読み込み: 圧縮の行の種類・状態・文・費用が同じ。kind の列が無い版（82）の書き出しも、kind を空として読める。
func TestChatCompact_ExportImportAndAVersion82Export(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src, _ := newWorkspaceStore(t)
	startedChat(t, src)
	compact, err := src.StartChatCompact(ctx, "残して")
	must(t, err)
	must(t, src.FinishChatCompact(ctx, compact.ResultMessageID, ChatStateFailed, usd(0.75), "理由"))

	exported := mustExport(t, src)
	dst, _ := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, exported); err != nil {
		t.Fatalf("Import: %v", err)
	}
	a, _ := src.ReadChat(ctx)
	b, _ := dst.ReadChat(ctx)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("chat differs after the round trip:\n%+v\n%+v", a, b)
	}
	last := b.Messages[len(b.Messages)-1]
	if last.Kind != ChatKindCompact || last.State != ChatStateFailed || last.Body != "理由" || last.CostUSD != 0.25 || b.Messages[len(b.Messages)-2].Body != "/compact 残して" {
		t.Errorf("compaction rows after the import = %+v", b.Messages[len(b.Messages)-2:])
	}

	legacy := replaceJSON(t, exported, func(d map[string]any) {
		d["schema_version"] = json.Number("82")
		for _, row := range d["tables"].(map[string]any)["chat_message"].([]any) {
			delete(row.(map[string]any), "kind")
		}
	})
	old, _ := newWorkspaceStore(t)
	if _, err := old.Import(ctx, legacy); err != nil {
		t.Fatalf("Import of a version 82 export: %v", err)
	}
	c, _ := old.ReadChat(ctx)
	if len(c.Messages) != len(a.Messages) {
		t.Fatalf("messages = %d, want %d", len(c.Messages), len(a.Messages))
	}
	for _, m := range c.Messages {
		if m.Kind != ChatKindNone {
			t.Errorf("message %d kind = %q, want empty for a version 82 export", m.ID, m.Kind)
		}
	}
}

// 圧縮の間は、欄の印を持つ plan の回答と完了の承認が断られ、回答・承認の行が増えない。圧縮の後の返事の中では通り、記録の
// 「発言」は圧縮の後の発言で、/compact が入らない。
func TestChatCompact_AnswerAndApproveAreRefusedDuringACompactionAndWorkAfterwards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("answer", func(t *testing.T) {
		t.Parallel()
		f := newPAFixture(t, 2, true)
		cf := newChatFix(t, f.s)
		must(t, f.s.MarkChatEngineStarted(ctx, cf.turn.SessionID))
		must(t, f.s.FinishChatReplyWithUsage(ctx, cf.turn.ReplyMessageID, ChatStateDone, usd(0.1), nil))
		compact, err := f.s.StartChatCompact(ctx, "残して")
		must(t, err)
		att := func(t *testing.T, id string) Attestation { return cf.mark(t, id) }
		if _, err := f.answer(t, att, choiceItem(1, 1)); !errors.Is(err, ErrChatMarkInvalid) {
			t.Fatalf("answer during the compaction: error = %v, want ErrChatMarkInvalid", err)
		}
		if got := f.answers(t); len(got) != 0 {
			t.Fatalf("plan answers = %+v, want none", got)
		}
		must(t, f.s.FinishChatCompact(ctx, compact.ResultMessageID, ChatStateDone, usd(0.2), ""))
		cf.turn = mustPost(t, f.s, "圧縮の後の発言", nil)
		if _, err := f.answer(t, att, choiceItem(1, 1)); err != nil {
			t.Fatalf("answer after the compaction: %v", err)
		}
		got := f.answers(t)
		if len(got) != 1 || got[0].RelayQuote != "圧縮の後の発言" || strings.Contains(got[0].RelayQuote, "/compact") {
			t.Errorf("plan answers = %+v, want one with the post-compaction utterance as the quote", got)
		}
	})
	t.Run("approve", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		fixedActor(t, "alice")
		c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
		f := newChatFix(t, s)
		must(t, s.MarkChatEngineStarted(ctx, f.turn.SessionID))
		must(t, s.FinishChatReplyWithUsage(ctx, f.turn.ReplyMessageID, ChatStateDone, usd(0.1), nil))
		compact, err := s.StartChatCompact(ctx, "")
		must(t, err)
		v0, st0 := challengeVersion(t, s, c.ID)
		_, _, err = approveCompletion(t, s, c.ID, true, f.mark(t, c.ID))
		rejectedAndUnchanged(t, s, c.ID, err, ErrChatMarkInvalid, v0, st0)
		if n := chatCount(t, s, `SELECT COUNT(*) FROM approval`); n != 0 {
			t.Errorf("approvals = %d, want 0", n)
		}
		must(t, s.FinishChatCompact(ctx, compact.ResultMessageID, ChatStateDone, usd(0.2), ""))
		f.turn = mustPost(t, s, "圧縮の後の発言", nil)
		if _, _, err := approveCompletion(t, s, c.ID, true, f.mark(t, c.ID)); err != nil {
			t.Fatalf("approve after the compaction: %v", err)
		}
		if n := chatCount(t, s, `SELECT COUNT(*) FROM approval WHERE relay_quote = '圧縮の後の発言'`); n != 1 {
			t.Errorf("approvals with the post-compaction quote = %d, want 1", n)
		}
	})
}

// 終わり方ごとの圧縮の行と、圧縮より前の道具・確認（回答済みの問いを含む）・追加の指示の入った messages[] は、ストアを閉じて
// 開き直した後も同じ。
func TestChatCompact_EndingsAndEarlierRowsSurviveReopeningTheStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, state := range []ChatMessageState{ChatStateDone, ChatStateFailed, ChatStateRateLimited, ChatStateStopped} {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()
			s, dir := newWorkspaceStore(t)
			turn := mustPost(t, s, "最初", nil)
			must(t, s.MarkChatEngineStarted(ctx, turn.SessionID))
			must(t, s.AppendChatSpeech(ctx, turn.ReplyMessageID, "返事"))
			must(t, runChatTool(ctx, s, turn.ReplyMessageID, "t1", "flywheel status", true))
			pid, err := s.RecordChatPrompt(ctx, turn.ReplyMessageID, ChatPromptRequest{RequestID: "r1", Kind: ChatPromptPermission, Tool: "Bash", Target: "ls"})
			must(t, err)
			_, err = s.AnswerChatPrompt(ctx, pid, ChatPromptAnswer{Decision: ChatDecisionAllow})
			must(t, err)
			ticket, err := s.AddChatAddition(ctx, "途中の追加", nil)
			must(t, err)
			_, err = s.ConsumeChatAddition(ctx, ticket.Ref, ChatDeliverySteered)
			must(t, err)
			must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, usd(0.5), nil))
			before, err := s.ReadChat(ctx)
			must(t, err)

			compact, err := s.StartChatCompact(ctx, "残して")
			must(t, err)
			total := usd(0.75)
			if state == ChatStateStopped {
				total = nil
			}
			reason := ""
			if state == ChatStateFailed || state == ChatStateRateLimited {
				reason = "理由"
			}
			must(t, s.FinishChatCompact(ctx, compact.ResultMessageID, state, total, reason))
			live, err := s.ReadChat(ctx)
			must(t, err)
			must(t, s.Close())

			re, err := OpenWorkspace(dir)
			must(t, err)
			defer func() { _ = re.Close() }()
			after, err := re.ReadChat(ctx)
			must(t, err)
			if !reflect.DeepEqual(after, live) {
				t.Fatalf("chat differs after reopening:\n%+v\n%+v", live, after)
			}
			n := len(before.Messages)
			if !reflect.DeepEqual(after.Messages[:n], before.Messages) {
				t.Errorf("messages before the compaction changed after reopening")
			}
			result := after.Messages[len(after.Messages)-1]
			if result.Kind != ChatKindCompact || result.State != state || result.Body != reason {
				t.Errorf("result row = %+v", result)
			}
			var tools, prompts, steered int
			for _, m := range after.Messages[:n] {
				tools += len(m.Activity)
				prompts += len(m.Prompts)
				if m.Delivery == ChatDeliverySteered {
					steered++
				}
			}
			if tools != 1 || prompts != 1 || steered != 1 {
				t.Errorf("earlier rows: tools %d, prompts %d, steered %d, want 1 each", tools, prompts, steered)
			}
		})
	}
}

// 圧縮の最中に続けられなくなった（session_lost）会話は閉じる。その会話を続けて開くと、圧縮のオーナーの行と state が
// session_lost の結果の行が読め、圧縮より前の messages[] は変わらない。ストアを閉じて開き直した後も同じ。
func TestChatCompact_SessionLostRowsSurviveResumingAndReopeningTheStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, dir := newWorkspaceStore(t)
	turn := mustPost(t, s, "最初", nil)
	must(t, s.MarkChatEngineStarted(ctx, turn.SessionID))
	must(t, s.AppendChatSpeech(ctx, turn.ReplyMessageID, "返事"))
	must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, usd(0.5), nil))
	before, err := s.ReadChat(ctx)
	must(t, err)

	compact, err := s.StartChatCompact(ctx, "残して")
	must(t, err)
	must(t, s.FinishChatCompact(ctx, compact.ResultMessageID, ChatStateSessionLost, usd(0.75), ""))
	if closed, err := s.ReadChat(ctx); err != nil || closed.Session != nil || len(closed.Messages) != 0 {
		t.Fatalf("the conversation is still open: %+v (%v)", closed, err)
	}
	must(t, s.ResumeChatSession(ctx, turn.EngineSession, true))

	check := func(t *testing.T, s *Store) {
		t.Helper()
		after, err := s.ReadChat(ctx)
		must(t, err)
		n := len(before.Messages)
		if len(after.Messages) != n+2 {
			t.Fatalf("messages = %d, want %d", len(after.Messages), n+2)
		}
		if !reflect.DeepEqual(after.Messages[:n], before.Messages) {
			t.Errorf("messages before the compaction changed")
		}
		owner, result := after.Messages[n], after.Messages[n+1]
		if owner.Kind != ChatKindCompact || owner.Role != ChatRoleOwner || owner.Body != "/compact 残して" {
			t.Errorf("owner row = %+v", owner)
		}
		if result.Kind != ChatKindCompact || result.State != ChatStateSessionLost || result.ID != compact.ResultMessageID {
			t.Errorf("result row = %+v", result)
		}
	}
	check(t, s)
	must(t, s.Close())
	re, err := OpenWorkspace(dir)
	must(t, err)
	defer func() { _ = re.Close() }()
	check(t, re)
}
