package core

import (
	"bytes"
	"context"
	"database/sql"
	"reflect"
	"strconv"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

func exportedChatPrompts(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	p, err := parseExport(data)
	if err != nil {
		t.Fatal(err)
	}
	return p.tables["chat_prompt"]
}

// 問い（位置あり）・許可の確認・返事の合間に断った問い（位置なし）・位置が 0 と 0 の問いのある会話を、API で作る。
func buildPositionedChat(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	reply := mustPost(t, s, "q", nil).ReplyMessageID
	mustPrompt(t, s, reply, questionRequest("r0")) // 0 と 0
	speak(t, s, reply, "🎉前の文")
	startTool(t, s, reply, "t1", "Bash", "ls")
	id := mustPrompt(t, s, reply, questionRequest("r1"))
	_, err := s.AnswerChatPrompt(ctx, id, ChatPromptAnswer{Answers: map[string]string{"色は？": "赤", "形は？": "丸"}})
	must(t, err)
	speak(t, s, reply, "続きの文")
	must(t, s.FinishChatTool(ctx, reply, "t1", true))
	mustPrompt(t, s, reply, permissionRequest("r2"))
	must(t, s.RecordDeniedChatPrompt(ctx, reply, questionRequest("r3"), "後で"))
	must(t, s.FinishChatReplyWithUsage(ctx, reply, ChatStateDone, nil, nil))
}

// AC-f48582d0: 書き出して空のストアへ読み込んでも、文・問い・回答・位置の順と値が変わらない。書き出し直しもバイト単位で同じ。
func TestChatPromptPosition_ExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	src, _ := newWorkspaceStore(t)
	buildPositionedChat(t, src)
	want, err := src.ReadChat(ctx)
	must(t, err)
	data := mustExport(t, src)

	dst, dir := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatalf("import: %v", err)
	}
	got, err := dst.ReadChat(ctx)
	must(t, err)
	if !reflect.DeepEqual(want, got) {
		t.Errorf("chat after import differs:\nwant %+v\ngot  %+v", want, got)
	}
	positions := 0
	for _, p := range got.Messages[1].Prompts {
		if p.Position != nil {
			positions++
		}
	}
	if positions != 2 {
		t.Errorf("prompts with a position = %d, want 2 (the two answered/pending questions)", positions)
	}
	must(t, dst.Close())
	reopened, err := OpenWorkspace(dir)
	must(t, err)
	defer func() { _ = reopened.Close() }()
	if again := mustExport(t, reopened); !bytes.Equal(again, data) {
		t.Error("export of the imported store differs from the imported file")
	}
}

// seedLegacyChat は版 v（65〜77）のストアに、答えた問いと許可の確認のある開いた会話を置く。位置の列は無い。
func seedLegacyChat(t *testing.T, db *store.DB) {
	t.Helper()
	const at = "2026-11-22T00:00:00.000Z"
	err := db.Write(context.Background(), func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO chat_session (id, engine_session, engine_started, started_at) VALUES (1, '11111111-1111-4111-8111-111111111111', 1, '` + at + `')`,
			`INSERT INTO chat_message (id, session_id, role, body, state, activity, created_at, ended_at) VALUES (1, 1, 'owner', 'q', 'done', '[]', '` + at + `', '` + at + `')`,
			`INSERT INTO chat_message (id, session_id, role, body, state, activity, created_at, ended_at) VALUES (2, 1, 'orchestrator', '前の文', 'done', '[{"id":"t1","tool":"Bash","target":"ls","state":"ok"}]', '` + at + `', '` + at + `')`,
			`INSERT INTO chat_prompt (id, message_id, request_id, kind, tool, target, questions, state, answer, created_at, answered_at)
				VALUES (1, 2, 'r1', 'question', 'AskUserQuestion', '', '[{"question":"色は？","options":[{"label":"赤","description":""}],"multi_select":false}]', 'answered', '{"answers":{"色は？":"赤"}}', '` + at + `', '` + at + `')`,
			`INSERT INTO chat_prompt (id, message_id, request_id, kind, tool, target, state, answer, created_at, answered_at)
				VALUES (2, 2, 'r2', 'permission', 'Bash', 'ls', 'allowed', '{"decision":"allow","message":null}', '` + at + `', '` + at + `')`,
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

// AC-aed9196b: いま読み込める前の版（65〜77）の書き出しは、この変更の後も読み込める。位置は空（null）で読み、
// 版を上げる移行でも同じ値になる。
func TestChatPromptPosition_LegacyExportsStillImport(t *testing.T) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for v := 65; v < chatPromptPositionSchemaVersion; v++ {
		t.Run(strconv.Itoa(v), func(t *testing.T) {
			t.Parallel()
			ws := t.TempDir()
			coretest.CreateStoreAtSchema(t, ws, v)
			db, err := store.OpenExisting(storeDBPath(ws), ms[:v])
			if err != nil {
				t.Fatal(err)
			}
			seedLegacyChat(t, db)
			data := mustExport(t, &Store{db: db, workspace: ws})
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			for _, row := range exportedChatPrompts(t, data) {
				if _, has := row["position_body_chars"]; has {
					t.Fatalf("the version %d export already has a position column: %v", v, row)
				}
			}

			check := func(t *testing.T, s *Store) {
				t.Helper()
				chat, err := s.ReadChat(ctx)
				must(t, err)
				if chat.Session == nil || len(chat.Messages) != 2 {
					t.Fatalf("chat = %+v", chat)
				}
				prompts := chat.Messages[1].Prompts
				if len(prompts) != 2 || prompts[0].Kind != ChatPromptQuestion || prompts[0].State != ChatPromptAnswered ||
					prompts[0].Answer == nil || prompts[0].Answer.Answers["色は？"] != "赤" || prompts[1].State != ChatPromptAllowed {
					t.Fatalf("prompts = %+v", prompts)
				}
				if chat.Messages[1].Body != "前の文" || len(chat.Messages[1].Activity) != 1 {
					t.Errorf("reply = %+v", chat.Messages[1])
				}
				for _, p := range prompts {
					if p.Position != nil {
						t.Errorf("prompt %d: Position = %+v, want nil for a row from before the position columns", p.ID, *p.Position)
					}
				}
				for _, row := range exportedChatPrompts(t, mustExport(t, s)) {
					if row["position_body_chars"] != nil || row["position_activity_count"] != nil {
						t.Errorf("exported row = %v, want null positions", row)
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
				if err != nil || r.FromVersion != v || r.ToVersion < chatPromptPositionSchemaVersion {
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

// 読み込めない書き出しは、何も書かずに ErrValidation（panic しない）。
func TestChatPromptPosition_ImportRejectsMalformedRows(t *testing.T) {
	src, _ := newWorkspaceStore(t)
	buildPositionedChat(t, src)
	data := mustExport(t, src)
	dst, dir := newWorkspaceStore(t)
	firstQuestion := func(d map[string]any) map[string]any {
		for _, r := range d["tables"].(map[string]any)["chat_prompt"].([]any) {
			if row := r.(map[string]any); row["position_body_chars"] != nil {
				return row
			}
		}
		t.Fatal("no prompt with a position")
		return nil
	}
	for name, mutate := range map[string]func(d map[string]any){
		"current version without the position columns": func(d map[string]any) {
			for _, r := range d["tables"].(map[string]any)["chat_prompt"].([]any) {
				delete(r.(map[string]any), "position_body_chars")
				delete(r.(map[string]any), "position_activity_count")
			}
		},
		"current version with only the body chars": func(d map[string]any) {
			delete(firstQuestion(d), "position_activity_count")
		},
		"only one of the two values is null": func(d map[string]any) {
			firstQuestion(d)["position_activity_count"] = nil
		},
		"negative body chars": func(d map[string]any) {
			firstQuestion(d)["position_body_chars"] = -1
		},
		"version 77 with a null prompt row": func(d map[string]any) {
			d["schema_version"] = chatPromptPositionSchemaVersion - 1
			rows := d["tables"].(map[string]any)["chat_prompt"].([]any)
			for _, r := range rows {
				delete(r.(map[string]any), "position_body_chars")
				delete(r.(map[string]any), "position_activity_count")
			}
			rows[0] = nil
		},
		"version 64": func(d map[string]any) { d["schema_version"] = 64 },
	} {
		t.Run(name, func(t *testing.T) {
			assertImportRejected(t, dst, dir, replaceJSON(t, data, mutate))
		})
	}
}
