package core

import (
	"bytes"
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

func exportedHolds(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	p, err := parseExport(data)
	if err != nil {
		t.Fatal(err)
	}
	return p.tables["hold"]
}

// AC-38a7f4e1、AC-bf15394f、AC-af96c507、AC-b047cc24、AC-4295ea96、AC-1d95c5e5
func TestQuestionTitleLegacyCompatibility(t *testing.T) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for v := 65; v < holdExplanationSchemaVersion; v++ {
		t.Run(strconv.Itoa(v), func(t *testing.T) {
			t.Parallel()
			ws := coretest.LegacyQuestionWorkspace(t, v)
			db, err := store.OpenExisting(storeDBPath(ws), ms[:v])
			if err != nil {
				t.Fatal(err)
			}
			data := mustExport(t, &Store{db: db, workspace: ws})
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			want := exportedHolds(t, data)
			if len(want) != 3 {
				t.Fatal(want)
			}
			for _, h := range want {
				h["question_title"] = nil
				h["explanation"] = nil // 前の版の問いは説明を持たない（移行・読み込みで NULL。既存の行の他の欄は変わらない）
			}
			t.Run("migrate", func(t *testing.T) {
				r, err := MigrateWorkspace(ctx, ws)
				if err != nil || r.FromVersion != v || r.ToVersion < holdQuestionTitleSchemaVersion {
					t.Fatalf("migration %+v: %v", r, err)
				}
				checkLegacyQuestions(t, ws, want)
			})
			t.Run("import", func(t *testing.T) {
				dst, dir := newWorkspaceStore(t)
				if got, err := dst.Import(ctx, data); err != nil || got != v {
					t.Fatalf("import %d: %v", got, err)
				}
				if err := dst.Close(); err != nil {
					t.Fatal(err)
				}
				checkLegacyQuestions(t, dir, want)
			})
		})
	}
}

func checkLegacyQuestions(t *testing.T, ws string, want []map[string]any) {
	t.Helper()
	ctx := context.Background()
	s, err := OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if got := exportedHolds(t, mustExport(t, s)); !reflect.DeepEqual(got, want) {
		t.Fatalf("hold rows changed: got %v want %v", got, want)
	}
	qs, err := s.ListUnansweredHolds(ctx)
	if err != nil || len(qs) != 1 || qs[0].HoldID != "H-1" || qs[0].Check == "" {
		t.Fatalf("questions %+v: %v", qs, err)
	}
	att, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "", "C-1")
	if err != nil {
		t.Fatal(err)
	}
	_, h, err := s.ExecuteAnswer(ctx, AnswerRequest{ChallengeID: "C-1", HoldID: qs[0].HoldID, HoldCheck: qs[0].Check, Option: "o1"}, att)
	if err != nil || h.Answer == nil || *h.Answer != "はい" {
		t.Fatalf("answer %+v: %v", h, err)
	}
}

// AC-c8031459
func TestQuestionTitleExportRoundTrip(t *testing.T) {
	ctx := context.Background()
	s, ws := newWorkspaceStore(t)
	coretest.InsertChallenge(t, ws, "新課題")
	in := HoldInput{Question: "本文", QuestionTitle: " 表示するか "}
	if _, err := s.HoldChallenge(ctx, ChannelCLI, "C-1", in); err != nil {
		t.Fatal(err)
	}
	coretest.InsertChallenge(t, ws, "旧課題")
	coretest.InsertHold(t, ws, 2, "旧質問", "unclassified", "2026-11-22T00:00:00.000Z", nil)
	data := mustExport(t, s)
	dst, dir := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	got := mustExport(t, reopened)
	rows := exportedHolds(t, got)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	if _, ok := rows[1]["question_title"]; !ok || rows[1]["question_title"] != nil || rows[0]["question_title"] != "表示するか" || !bytes.Equal(got, data) {
		t.Fatalf("restored holds: %v", rows)
	}
}

func TestQuestionTitleNormalization(t *testing.T) {
	limit := strings.Repeat("あ", 59) + "𠮷"
	for _, tc := range []struct {
		value any
		want  string
	}{
		{"　案 ", "案"}, {" " + limit + "　", limit}, {limit + "字", ""},
		{nil, ""}, {123, ""}, {[]string{"案"}, ""}, {"", ""}, {"　 ", ""},
		{"\n案", ""}, {"案\r", ""}, {"案\r\n次", ""}, {" 本文　", ""}, {"案内付き本文", ""},
	} {
		got, ok := NormalizeQuestionTitle(tc.value, "　本文 ", "案内付き本文")
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%v: got %q,%t want %q", tc.value, got, ok, tc.want)
		}
	}
}

func TestHoldQuestionTitlePersistence(t *testing.T) {
	s, _ := newWorkspaceStore(t)
	const fallback = "どの方針で計画を立てるか"
	for _, val := range []any{nil, 123, []string{"案"}, " 元の問い ", "どうする？"} {
		if _, err := holdWithOptions(t, s, HoldOptionsInput{QuestionTitle: val, OriginalQuestion: "元の問い", FallbackTitle: fallback}); err != nil {
			t.Fatal(err)
		}
		rows := exportedHolds(t, mustExport(t, s))
		if got := rows[len(rows)-1]["question_title"]; got != fallback {
			t.Errorf("%v: title = %v", val, got)
		}
	}
	if _, err := holdViaEntrance(t, s, StatusAwaitingPlanApproval, HoldKindParentDirect, HoldOptionsInput{QuestionTitle: "親"}); err != nil {
		t.Fatal(err)
	}
	rows := exportedHolds(t, mustExport(t, s))
	if rows[len(rows)-1]["question_title"] != nil {
		t.Fatal("parent_direct has a title")
	}
	f := newHoldScopeFixtureStarted(t, false)
	if err := f.overlay(f.taskA, HoldOptionsInput{Scope: HoldScopeTask}); err != nil {
		t.Fatal(err)
	}
	if got := f.q(t, "SELECT coalesce(question_title,'') FROM hold WHERE task_id=?", f.taskA); got != "このタスクをどう進めるか" {
		t.Errorf("task title = %q", got)
	}
}

func TestQuestionTitleReportCount(t *testing.T) {
	limit := strings.Repeat("案", 54)
	for _, tc := range []struct {
		value any
		want  string
	}{
		{limit, limit + "（ほか1問）"},
		{limit + "字", "委譲先の問いにどう答えるか（ほか1問）"},
		{" 元の問い ", "委譲先の問いにどう答えるか（ほか1問）"},
		{123, "委譲先の問いにどう答えるか（ほか1問）"},
	} {
		opts := HoldOptionsInput{QuestionTitle: tc.value, OriginalQuestion: "元の問い", ReportQuestionCount: 2}
		if got := opts.savedQuestionTitle(false, "まとめ", "まとめ"); got != tc.want {
			t.Errorf("got %q want %q", got, tc.want)
		}
	}
}

func TestQuestionTitleFallbackDiffersFromBody(t *testing.T) {
	opts := HoldOptionsInput{FallbackTitle: "タスクを追加するか"}
	if got := opts.savedQuestionTitle(false, "タスクを追加するか", "タスクを追加するか"); got != "課題の進め方を決める" {
		t.Errorf("fallback = %q", got)
	}
}

// 互換のために補えるのは旧版のタイトル列だけ。失敗時は部分的な復元も残さない。
func TestQuestionTitleImportRejectsMalformedRows(t *testing.T) {
	src, ws := newWorkspaceStore(t)
	coretest.InsertChallenge(t, ws, "課題")
	coretest.InsertHold(t, ws, 1, "問い", "unclassified", "2026-11-22T00:00:00.000Z", nil)
	data := mustExport(t, src)
	dst, dir := newWorkspaceStore(t)
	for _, tc := range []struct {
		name    string
		version int
	}{
		{"current missing title", 0}, {"too old", 64}, {"future", 9999}, {"null row", 73}, {"missing body", 73},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := replaceJSON(t, data, func(d map[string]any) {
				if tc.version != 0 {
					d["schema_version"] = tc.version
				}
				rows := d["tables"].(map[string]any)["hold"].([]any)
				row := rows[0].(map[string]any)
				delete(row, "question_title")
				switch tc.name {
				case "null row":
					rows[0] = nil
				case "missing body":
					delete(row, "question")
				}
			})
			assertImportRejected(t, dst, dir, bad)
		})
	}
}
