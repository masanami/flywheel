package cli

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 反映の操作に付く問い（上げる依頼が検査の失敗の待ちに居る）の、status・show・answer の CLI の表示と断り方。
// 問いの行は、反映の段が立てる行（internal/core の試験が確かめる）と同じ列で用意する。

func operationQuestionWorkspace(t *testing.T) string {
	t.Helper()
	ws := initializedWorkspace(t)
	coretest.InsertChallenge(t, ws, "上げる途中で止まった課題")
	coretest.SetChallengeStatus(t, ws, 1, "done")
	op := coretest.InsertApprovedRelease(t, ws, 1, "https://github.com/o/r/pull/1", "a1b2c3", "2026-10-22T00:00:00.000Z")
	coretest.InsertReflectContractRun(t, ws, 1, op, "tool", "ext-1", "waiting")
	coretest.Exec(t, ws, `INSERT INTO operation_question (operation_id, contract_run_id, reason, options, raised_at) VALUES (?, 1, ?, ?, '2026-10-22T00:01:00.000Z')`,
		op, "main に入れる前の検査が落ちたため、取り込みを止めています。\n\n--- FAIL: TestSomething",
		`[{"id":"fix","label":"試験を直す","effect":"直してから検査をやり直す"},{"id":"rerun","label":"もう一度検査する","effect":"直さずに回し直す"},{"id":"abort","label":"やめる","effect":"main に入れるのを中止する"}]`)
	return ws
}

func TestOperationQuestion_StatusAndShowListItWithTheReasonAndOptions(t *testing.T) {
	t.Parallel()
	ws := operationQuestionWorkspace(t)
	code, out, errOut := runCLIRaw(t, "status", "--workspace", ws)
	if code != 0 {
		t.Fatalf("status exit = %d (%s)", code, errOut)
	}
	for _, want := range []string{"あなたの回答を待っている、上げる途中の問い", "上げる途中で止まった課題", "OP-1", "--- FAIL: TestSomething", "fix: 試験を直す", "rerun: もう一度検査する", "abort: やめる", "flywheel answer OP-1 --option"} {
		if !strings.Contains(out, want) {
			t.Errorf("status text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "land") || strings.Contains(out, "あなたの承認を待っているもの:\n  C-1") {
		t.Errorf("status text lists land or an approval row for the question:\n%s", out)
	}
	doc := runJSON(t, ws, "status")
	nh := doc["needs_human"].(map[string]any)
	qs, _ := nh["operation_questions"].([]any)
	if len(qs) != 1 {
		t.Fatalf("needs_human.operation_questions = %v, want 1", nh["operation_questions"])
	}
	q := qs[0].(map[string]any)
	if q["operation_id"] != "OP-1" || q["challenge_title"] != "上げる途中で止まった課題" || !strings.Contains(q["reason"].(string), "FAIL") || len(q["options"].([]any)) != 3 {
		t.Errorf("question = %v", q)
	}
	if ops, _ := nh["operations"].([]any); len(ops) != 0 {
		t.Errorf("needs_human.operations = %v, want no approval row for the approved operation", ops)
	}
	for _, id := range []string{"C-1", "OP-1"} {
		code, out, errOut := runCLIRaw(t, "show", id, "--workspace", ws)
		if code != 0 || !strings.Contains(out, "操作の問い") || !strings.Contains(out, "回答待ち") {
			t.Errorf("show %s: exit = %d (%s), want the question:\n%s", id, code, errOut, out)
		}
	}
	for _, id := range []string{"C-1", "OP-1"} {
		doc := runJSON(t, ws, "show", id)
		key := "operation_questions"
		if id == "OP-1" {
			key = "questions"
		}
		if qs, _ := doc[key].([]any); len(qs) != 1 {
			t.Errorf("show %s --json %s = %v, want 1", id, key, doc[key])
		}
	}
}

// 回答を記録した後は、あなた待ちから消え、show に回答が残る。
func TestOperationQuestion_AnAnsweredQuestionLeavesStatus(t *testing.T) {
	t.Parallel()
	ws := operationQuestionWorkspace(t)
	coretest.Exec(t, ws, `UPDATE operation_question SET answer_option = 'fix', answered_at = '2026-10-22T00:02:00.000Z', answered_by = 'alice', answered_channel = 'cli', answered_verification = 'tty_confirm'`)
	_, out, _ := runCLIRaw(t, "status", "--workspace", ws)
	if strings.Contains(out, "上げる途中の問い") {
		t.Errorf("status still lists the answered question:\n%s", out)
	}
	_, out, _ = runCLIRaw(t, "show", "OP-1", "--workspace", ws)
	if !strings.Contains(out, "回答: fix") {
		t.Errorf("show lacks the answer:\n%s", out)
	}
}

// answer の断り方: 知らない選択肢（land を含む）・問いの無い操作・本人確認のない端末外の回答。何も記録しない。
func TestOperationQuestion_AnswerRefusals(t *testing.T) {
	t.Parallel()
	ws := operationQuestionWorkspace(t)
	rel := func(args ...string) []string { return relayedArgs(ws, args...) }
	for _, option := range []string{"land", "approve", "nonsense"} {
		code, out, _ := runCLIRaw(t, rel("answer", "OP-1", "--option", option)...)
		if code == 0 {
			t.Errorf("answer --option %s was accepted: %s", option, out)
		}
	}
	if code, _, _ := runCLIRaw(t, rel("answer", "OP-999", "--option", "fix")...); code != 1 {
		t.Errorf("answer OP-999: exit = %d, want 1 (not found)", code)
	}
	// 端末でも --relayed でもない回答（非対話）は本人確認が成立せず断る。
	if code, _, _ := runCLIRaw(t, "answer", "OP-1", "--option", "fix", "--workspace", ws, "--json"); code == 0 {
		t.Error("answer without a terminal or --relayed was accepted")
	}
	// 根拠の無い --relayed（--session・--quote が無い）
	if code, _, _ := runCLIRaw(t, "answer", "OP-1", "--option", "fix", "--workspace", ws, "--json", "--relayed"); code == 0 {
		t.Error("answer with --relayed but no evidence was accepted")
	}
	out := coretest.QueryRows(t, ws, `SELECT COUNT(*) FROM operation_question WHERE answer_option IS NOT NULL`)
	if len(out) != 1 || out[0][0].(int64) != 0 {
		t.Errorf("answered questions = %v, want none recorded", out)
	}
}

// 終わった上げる依頼の問い（回答を付けて上げ直す・やめる）は status に理由と選択肢つきで出る。「回答を付けて上げ直す」は回答の文が必須で、空なら何も記録せず断る。
func TestOperationQuestion_ARetryQuestionListsItsOptionsAndNeedsTheAnswerText(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	coretest.InsertChallenge(t, ws, "衝突を直せなかった課題")
	coretest.SetChallengeStatus(t, ws, 1, "done")
	op := coretest.InsertApprovedRelease(t, ws, 1, "https://github.com/o/r/pull/1", "a1b2c3", "2026-10-22T00:00:00.000Z")
	coretest.InsertReflectContractRun(t, ws, 1, op, "tool", "ext-1", "failed")
	coretest.Exec(t, ws, `INSERT INTO operation_question (operation_id, contract_run_id, reason, options, raised_at, wait_key) VALUES (?, 1, ?, ?, '2026-10-22T00:01:00.000Z', 'ended:sync_conflict')`,
		op, "上げる依頼が、main との衝突を直せずに終わりました（失敗の識別: sync_conflict）。",
		`[{"id":"retry","label":"回答を付けて上げ直す","effect":"回答の文を必須にして、新しい上げる依頼を始める"},{"id":"abort","label":"やめる","effect":"承認待ちへ戻す"}]`)
	_, out, _ := runCLIRaw(t, "status", "--workspace", ws)
	for _, want := range []string{"衝突を直せなかった課題", "sync_conflict", "retry: 回答を付けて上げ直す", "abort: やめる", "flywheel answer OP-1 --option"} {
		if !strings.Contains(out, want) {
			t.Errorf("status text lacks %q:\n%s", want, out)
		}
	}
	for _, args := range [][]string{
		{"answer", "OP-1", "--option", "retry"},
		{"answer", "OP-1", "--option", "retry", "--answer", "  "},
	} {
		code, _, _ := runCLIRaw(t, relayedArgs(ws, args...)...)
		if code == 0 {
			t.Errorf("%v was accepted without the answer text", args)
		}
	}
	rows := coretest.QueryRows(t, ws, `SELECT COUNT(*) FROM operation_question WHERE answer_option IS NOT NULL`)
	if len(rows) != 1 || rows[0][0].(int64) != 0 {
		t.Errorf("answered questions = %v, want none recorded", rows)
	}
}
