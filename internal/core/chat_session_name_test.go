package core

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

// docs/features/chat-session.md S6「名前」「書き出し・読み込み・移行」。実ストアで確かめる。

func sessionName(t *testing.T, s *Store, id string) string {
	t.Helper()
	list, err := s.ListChatSessions(context.Background(), nil)
	must(t, err)
	for _, x := range list {
		if x.EngineSession == id {
			return x.Name
		}
	}
	t.Fatalf("session %s is not listed", id)
	return ""
}

// 60 文字ちょうど・絵文字 60 個・前後の空白（全角を含む）を除いて 60 文字は受け、空白を除いた名前が残る。
func TestSetChatSessionName_AcceptsUpToSixtyCodePointsAfterTrimming(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	turn := mustPost(t, s, "最初", nil)
	for name, tc := range map[string]struct{ in, want string }{
		"60 chars":          {strings.Repeat("あ", 60), strings.Repeat("あ", 60)},
		"60 emoji":          {strings.Repeat("😀", 60), strings.Repeat("😀", 60)},
		"trimmed to 60":     {"  \u3000" + strings.Repeat("a", 60) + "\u3000 ", strings.Repeat("a", 60)},
		"inner space kept":  {" 通知 メール ", "通知 メール"},
		"markup is literal": {"<b>x</b> **y**", "<b>x</b> **y**"},
	} {
		if err := s.SetChatSessionName(ctx, turn.EngineSession, tc.in); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := sessionName(t, s, turn.EngineSession); got != tc.want {
			t.Errorf("%s: name = %q, want %q", name, got, tc.want)
		}
	}
}

// 61 文字・途中の改行は ErrValidation で、前の名前のまま。空と空白だけ（全角を含む）は名前を無くす。無い識別は ErrNotFound。
func TestSetChatSessionName_RejectsAndClears(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	turn := mustPost(t, s, "最初", nil)
	must(t, s.SetChatSessionName(ctx, turn.EngineSession, "元の名前"))
	for name, in := range map[string]string{
		"61 chars":  strings.Repeat("あ", 61),
		"61 emoji":  strings.Repeat("😀", 61),
		"LF":        "上\n下",
		"CRLF":      "上\r\n下",
		"U+2028":    "上\u2028下",
		"bad UTF-8": "a\xffb",
	} {
		if err := s.SetChatSessionName(ctx, turn.EngineSession, in); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
		if got := sessionName(t, s, turn.EngineSession); got != "元の名前" {
			t.Errorf("%s: name = %q, want the previous name", name, got)
		}
	}
	if err := s.SetChatSessionName(ctx, "no-such-session", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: err = %v, want ErrNotFound", err)
	}
	for _, in := range []string{"", "   ", "\u3000\u3000", " \t\u3000 "} {
		must(t, s.SetChatSessionName(ctx, turn.EngineSession, "元の名前"))
		must(t, s.SetChatSessionName(ctx, turn.EngineSession, in))
		if got := sessionName(t, s, turn.EngineSession); got != "" {
			t.Errorf("%q: name = %q, want cleared", in, got)
		}
	}
}

// 閉じた会話にも付けられ、返事が進行中でも受け、返事の行と並びを変えない。first_message は名前があっても変わらない。
// 名前だけ付いたオーナーの発言の無い閉じた会話は一覧に出ない。
func TestSetChatSessionName_ClosedAndReplyingSessionsKeepOrderAndReply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, dir := newWorkspaceStore(t)
	a := mustPost(t, s, "A の発言", nil)
	must(t, s.FinishChatReplyWithUsage(ctx, a.ReplyMessageID, ChatStateDone, usd(0.1), nil))
	must(t, s.CloseChat(ctx))
	b := mustPost(t, s, "B の発言", nil)
	setMessageTime(t, dir, a.OwnerMessageID, "2026-12-10T00:00:00.000Z")
	setMessageTime(t, dir, b.OwnerMessageID, "2026-12-01T00:00:00.000Z")
	before, err := s.ListChatSessions(ctx, nil)
	must(t, err)

	must(t, s.SetChatSessionName(ctx, a.EngineSession, "閉じた会話の名前")) // 閉じた会話
	must(t, s.SetChatSessionName(ctx, b.EngineSession, "返事中の名前"))   // 返事が進行中
	after, err := s.ListChatSessions(ctx, nil)
	must(t, err)
	if got, want := sessionIDs(after), sessionIDs(before); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("order changed: %v -> %v", want, got)
	}
	for _, x := range after {
		wantName, wantFirst := "閉じた会話の名前", "A の発言"
		if x.EngineSession == b.EngineSession {
			wantName, wantFirst = "返事中の名前", "B の発言"
		}
		if x.Name != wantName || x.FirstMessage != wantFirst {
			t.Errorf("%s: name %q first %q, want %q / %q", x.EngineSession, x.Name, x.FirstMessage, wantName, wantFirst)
		}
	}
	if rows := coretest.QueryRows(t, dir, `SELECT state FROM chat_message WHERE id = ?`, b.ReplyMessageID); len(rows) != 1 || rows[0][0] != string(ChatStateReplying) {
		t.Errorf("reply state = %v, want still replying", rows)
	}

	// 発言の無い閉じた会話は、名前が付いていても一覧に出ない（記録は残る）。
	coretest.Exec(t, dir, `INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at, name) VALUES ('empty-1', 0, '2026-12-02T00:00:00.000Z', '2026-12-02T00:00:00.000Z', '名前だけ')`)
	list, err := s.ListChatSessions(ctx, nil)
	must(t, err)
	for _, x := range list {
		if x.EngineSession == "empty-1" {
			t.Errorf("a closed session without owner messages is listed: %+v", x)
		}
	}
	if ok, err := s.ChatSessionExists(ctx, "empty-1"); err != nil || !ok {
		t.Errorf("ChatSessionExists = %v, %v, want true", ok, err)
	}
}

// 名前のある会話を書き出して空のストアへ読み込んでも名前が変わらない。書き出し直しもバイト単位で同じ。
func TestChatSessionName_ExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	src, _ := newWorkspaceStore(t)
	a := mustPost(t, src, "最初", nil)
	must(t, src.FinishChatReplyWithUsage(ctx, a.ReplyMessageID, ChatStateDone, usd(0.1), nil))
	must(t, src.CloseChat(ctx))
	b := mustPost(t, src, "次", nil)
	must(t, src.SetChatSessionName(ctx, a.EngineSession, `閉じた "名前" 😀`))
	must(t, src.SetChatSessionName(ctx, b.EngineSession, "いまの名前"))
	data := mustExport(t, src)

	dst, dir := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := sessionName(t, dst, a.EngineSession); got != `閉じた "名前" 😀` {
		t.Errorf("closed name = %q", got)
	}
	if got := sessionName(t, dst, b.EngineSession); got != "いまの名前" {
		t.Errorf("open name = %q", got)
	}
	must(t, dst.Close())
	reopened, err := OpenWorkspace(dir)
	must(t, err)
	defer func() { _ = reopened.Close() }()
	if again := mustExport(t, reopened); string(again) != string(data) {
		t.Error("export of the imported store differs from the imported file")
	}
}

// 直前の版（83）・その前の版（82）と、いま読み込める最古の版（65）の書き出しは、この変更の後も読め、名前は空になる。
// 名前の列が無い版の書き出しは行に name を持たず、版を上げる移行でも同じ（名前は空）。
func TestChatSessionName_LegacyExportsStillImportWithEmptyName(t *testing.T) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []int{requestDocumentSchemaVersion - 1, provisionalReviewClassSchemaVersion, chatMessageKindSchemaVersion} {
		t.Run(strconv.Itoa(v), func(t *testing.T) {
			ws := t.TempDir()
			coretest.CreateStoreAtSchema(t, ws, v)
			db, err := store.OpenExisting(storeDBPath(ws), ms[:v])
			if err != nil {
				t.Fatal(err)
			}
			const at = "2026-12-01T00:00:00.000Z"
			if err := db.Write(ctx, func(tx *sql.Tx) error {
				for _, q := range []string{
					`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at) VALUES ('closed-1', 1, '` + at + `', '` + at + `')`,
					`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at) VALUES ('open-1', 0, '` + at + `', NULL)`,
					`INSERT INTO chat_message (session_id, role, body, state, created_at) VALUES (1, 'owner', '発言', 'done', '` + at + `')`,
				} {
					if _, err := tx.Exec(q); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			data := mustExport(t, &Store{db: db, workspace: ws})
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			parsed, err := parseExport(data)
			if err != nil {
				t.Fatal(err)
			}
			if parsed.version != v || len(parsed.tables["chat_session"]) != 2 {
				t.Fatalf("export version %d with %d sessions, want %d with 2", parsed.version, len(parsed.tables["chat_session"]), v)
			}
			for _, row := range parsed.tables["chat_session"] {
				if _, has := row["name"]; has {
					t.Fatalf("the version %d export already has name: %v", v, row)
				}
			}
			check := func(t *testing.T, s *Store) {
				t.Helper()
				list, err := s.ListChatSessions(ctx, nil)
				must(t, err)
				if len(list) != 2 {
					t.Fatalf("sessions = %d, want 2 (open + closed with an owner message)", len(list))
				}
				for _, x := range list {
					if x.Name != "" {
						t.Errorf("%s: name = %q, want empty", x.EngineSession, x.Name)
					}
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
				if err != nil || r.FromVersion != v || r.ToVersion < chatSessionNameSchemaVersion {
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

// 名前の列の欠けは、版 84 の書き出しでは補わず断る（補うのは古い版の書き出しだけ）。
func TestChatSessionName_ImportRejectsAMissingNameInCurrentVersion(t *testing.T) {
	src, _ := newWorkspaceStore(t)
	mustPost(t, src, "最初", nil)
	data := mustExport(t, src)
	dst, dir := newWorkspaceStore(t)
	assertImportRejected(t, dst, dir, replaceJSON(t, data, func(d map[string]any) {
		for _, r := range d["tables"].(map[string]any)["chat_session"].([]any) {
			delete(r.(map[string]any), "name")
		}
	}))
}
