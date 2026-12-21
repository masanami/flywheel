package view

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// core が実際に立てた操作の問い（internal/core/testdata/operation_questions_real.json。core の TestOperationQuestionsRealGolden が固定する）を、
// 状況の口（needs_human.operation_questions）が返す JSON の形へ通し、画面の試験と偽のデータの入力（web/src/testdata/operation-questions.json）に固定する。
// 更新は FLYWHEEL_UPDATE_GOLDEN=1（先に core の golden を更新する）。
func TestOperationQuestionsRealWebGolden(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "core", "testdata", "operation_questions_real.json"))
	if err != nil {
		t.Fatal(err)
	}
	var qs []core.OperationQuestion
	if err := json.Unmarshal(raw, &qs); err != nil {
		t.Fatal(err)
	}
	if len(qs) == 0 {
		t.Fatal("no questions")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(FromOperationQuestions(qs)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "web", "src", "testdata", "operation-questions.json")
	if os.Getenv("FLYWHEEL_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, buf.Bytes()) {
		t.Errorf("the status mouth's operation questions differ from web/src/testdata/operation-questions.json (update with FLYWHEEL_UPDATE_GOLDEN=1):\n%s", buf.String())
	}
}
