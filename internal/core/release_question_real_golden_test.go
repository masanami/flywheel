package core

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// goldenOperationQuestionsFile は、core が実際に立てた操作の問い（上げるフローの実物の待ち・実物の失敗の出力が入力）を、
// 画面の試験が読める形に固定したもの。internal/view の試験が、これを状況の口（needs_human.operation_questions）の形へ通して
// web/src/testdata/operation-questions.json に固定する。更新は FLYWHEEL_UPDATE_GOLDEN=1（internal/core と internal/view の順）。
const goldenOperationQuestionsFile = "testdata/operation_questions_real.json"

// 検査の失敗の待ち 3 つ（回数を使い切った待ちを含む）と、直せずに終わった依頼 5 つ。入力は internal/flow/testdata の実物。
func TestOperationQuestionsRealGolden(t *testing.T) {
	type scenario struct {
		name  string
		setup func(t *testing.T) *questionFixture
	}
	wait := func(gate, key string) func(t *testing.T) *questionFixture {
		return func(t *testing.T) *questionFixture {
			f := newQuestionFixture(t, gate)
			f.client.last = realFailedGateWaitKey(t, key)
			return f
		}
	}
	ended := func(file string) func(t *testing.T) *questionFixture {
		return func(t *testing.T) *questionFixture {
			f := newEndedFixture(t)
			f.client.last = realFailedRun(t, file, true)
			return f
		}
	}
	scenarios := []scenario{
		{"promotion-failed", wait("promotion-failed", "promotion-failed")},
		{"promotion-failed-rerun-exhausted", wait("promotion-failed", "promotion-failed-rerun-exhausted")},
		{"linux-ci-failed", wait("linux-ci-failed", "linux-ci-failed")},
		{"sync_conflict", ended("sync_conflict.json")},
		{"promotion_gate_red", ended("promotion_gate_red_fix-failure.json")},
		{"promotion_gate_rerun_exhausted", ended("promotion_gate_rerun_exhausted.json")},
		{"linux_ci_red", ended("linux_ci_red.json")},
		{"linux_ci_rerun_exhausted", ended("linux_ci_rerun_exhausted.json")},
	}
	var out []OperationQuestion
	for i, sc := range scenarios {
		f := sc.setup(t)
		f.exec(t)
		f.wantApprovedAndDone(t)
		var qs []OperationQuestion
		readForTest(t, f.s, func(tx *sql.Tx) (err error) {
			qs, err = listWaitingOperationQuestions(context.Background(), tx)
			return err
		})
		if len(qs) != 1 {
			t.Fatalf("%s: waiting questions = %d, want 1", sc.name, len(qs))
		}
		q := qs[0]
		n := int64(i + 1)
		q.ID, q.ContractRunID, q.OperationID = n, 0, formatOperationID(n)
		q.ChallengeID, q.ChallengeTitle = formatChallengeID(n), sc.name
		q.RaisedAt = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		out = append(out, q)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		t.Fatal(err)
	}
	path := filepath.FromSlash(goldenOperationQuestionsFile)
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
		t.Errorf("the operation questions core raises differ from %s (update with FLYWHEEL_UPDATE_GOLDEN=1, then internal/view and web):\n%s", goldenOperationQuestionsFile, buf.String())
	}
}
