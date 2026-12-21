package core

import (
	"context"
	"reflect"
	"testing"
)

// 保留への回答の記録から、resume の `--answered-by` を決める（promotion-failed・linux-ci-failed の「直す」の添え書きの出どころ）。
// AnsweredBy は手で入れず、保留の回答の列だけから core が決める。実ストアで、組み立てた resume の引数まで見る。
func TestLoadContractAnswer_AnsweredByFromHoldRecord(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		columns string // 回答の列を書き換える UPDATE の SET 句（空は ExecuteAnswer が書いたまま = オーナーの CLI の回答）
		want    []string
	}{
		{"オーナーの CLI の回答", ``, []string{"--input", "fix", "--note", "ここを直す", "--answered-by", "owner-hold"}},
		{"オーナーの UI の回答", `answered_channel = 'ui'`, []string{"--input", "fix", "--note", "ここを直す", "--answered-by", "owner-hold"}},
		{"スーパーバイザーの回答の記録", `answered_by = 'supervisor', answered_channel = 'invoker', answered_verification = 'none'`, []string{"--input", "fix", "--note", "ここを直す", "--answered-by", "supervisor"}},
		{"経路が NULL", `answered_channel = NULL`, []string{"--input", "fix", "--note", "ここを直す"}},
		{"supervisor が cli で答えた記録", `answered_by = 'supervisor', answered_channel = 'cli'`, []string{"--input", "fix", "--note", "ここを直す"}},
		{"supervisor 以外が invoker で答えた記録", `answered_by = 'alice', answered_channel = 'invoker', answered_verification = 'none'`, []string{"--input", "fix", "--note", "ここを直す"}},
		{"答えた者が NULL", `answered_by = NULL`, []string{"--input", "fix", "--note", "ここを直す"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newTwoHoldsFixture(t, HoldOptionsInput{})
			f.s.SetFlowExecutable(flowTestExe)
			f.mustExec(t, `UPDATE contract_run SET state = 'waiting', wait_hold_id = 1 WHERE task_id = ?`, f.taskA)
			if _, err := f.answerHold(t, "H-1", "直す\nここを直す", ""); err != nil {
				t.Fatal(err)
			}
			// 選択肢「fix」（見出し「直す」）を選んで文を添えた回答の記録にする。
			f.mustExec(t, `UPDATE hold SET answer_option = 'fix', options = '[{"id":"fix","label":"直す","description":""}]' WHERE id = 1`)
			if tc.columns != "" {
				f.mustExec(t, `UPDATE hold SET `+tc.columns+` WHERE id = 1`)
			}
			row := f.contractRunRowOf(t, f.taskA)
			var args []string
			got, ok, err := f.s.loadContractAnswer(context.Background(), row, func(a contractAnswer) error {
				var e error
				args, e = f.s.contractCommandArgs(flowConnector(t, ""), contractCmdResume, contractFill{RunID: "run-77", Answer: a})
				return e
			})
			if err != nil || !ok {
				t.Fatalf("loadContractAnswer = %v, %v", ok, err)
			}
			if got.Choice != "直す" || got.Note != "ここを直す" {
				t.Fatalf("answer = %+v", got)
			}
			// 引数の確かめ（check）が見た値と、実際に返す値は同じ。
			wantArgs := append(append([]string{flowTestExe, "flow", "resume", "--workspace", f.s.Workspace(), "--permission-mode", "auto", "--delegated-run", delegatedRunPlaceholder}, tc.want...), "run-77")
			// 選択肢の値は宣言の id ではなく見出しが Choice になる（既存の分け方）。--input は Choice。
			wantArgs = replaceFirst(wantArgs, "fix", "直す")
			if !reflect.DeepEqual(args, wantArgs) {
				t.Fatalf("resume = %q\nwant     %q", args, wantArgs)
			}
		})
	}
}

func replaceFirst(a []string, from, to string) []string {
	out := append([]string(nil), a...)
	for i, v := range out {
		if v == from {
			out[i] = to
			break
		}
	}
	return out
}

// 答えた者の記録が無い・別の待ちの保留（回答の記録の無い通常の確認）では、これまでどおり --answered-by を付けない。
func TestLoadContractAnswer_NoAnsweredByWithoutAnswer(t *testing.T) {
	t.Parallel()
	f := newTwoHoldsFixture(t, HoldOptionsInput{})
	f.mustExec(t, `UPDATE contract_run SET state = 'waiting', wait_hold_id = 1 WHERE task_id = ?`, f.taskA)
	if _, ok, err := f.s.loadContractAnswer(context.Background(), f.contractRunRowOf(t, f.taskA), nil); err != nil || ok {
		t.Fatalf("no answer: resume = %v err = %v", ok, err)
	}
}
