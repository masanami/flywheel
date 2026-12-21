package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// 上げるフロー（merge-to-default）を実際に動かして取った、検査の失敗の待ちの requested_action
// （internal/flow の TestReleaseFailedWaitsGolden が固定する internal/flow/testdata/release-failed-waits.json。invoker の試験が同じファイルを契約の読み取りに通す）
// を、反映の段の実ストアの試験の入力にする。手で組んだ待ちでなく、フローが実際に出す text・options・owner_text・note_options で確かめる。

// realFailedGateWait は、上げるフローが gate（promotion-failed・linux-ci-failed）の待ちに実際に出した契約の出力。
func realFailedGateWait(t *testing.T, gate string) ContractLaunchOutput {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "flow", "testdata", "release-failed-waits.json"))
	if err != nil {
		t.Fatal(err)
	}
	var in map[string]struct {
		Kind           string   `json:"kind"`
		Decider        string   `json:"decider"`
		Text           string   `json:"text"`
		Options        []string `json:"options"`
		RunRecordBasis bool     `json:"run_record_basis"`
		NoteOptions    []string `json:"note_options"`
		OwnerText      *struct {
			Situation string `json:"situation"`
			Options   map[string]struct {
				Label  string `json:"label"`
				Effect string `json:"effect"`
			} `json:"options"`
		} `json:"owner_text"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	a, ok := in[gate]
	if !ok || a.OwnerText == nil {
		t.Fatalf("golden has no usable %q", gate)
	}
	ra := &ContractRequestedAction{Kind: a.Kind, Decider: a.Decider, Text: a.Text, Options: a.Options, RunRecordBasis: a.RunRecordBasis, NoteOptions: a.NoteOptions,
		OwnerText: &ContractOwnerText{Situation: a.OwnerText.Situation, Options: map[string]ContractOwnerOption{}}}
	for k, o := range a.OwnerText.Options {
		ra.OwnerText.Options[k] = ContractOwnerOption{Label: o.Label, Effect: o.Effect}
	}
	return contractOut(ContractStateWaiting, nil, func(st *ContractStatus) { st.RequestedAction = ra })
}

// 完了条件 1（実物の待ち）: 実際のフローの待ちで、承認も課題の完了も保ち、取り消さず、2 回回しても問いは 1 件。理由に落ちた出力の末尾、選択肢に owner_text の文が入る。
func TestOperationQuestion_TheRealFlowWaitsRaiseOneQuestion(t *testing.T) {
	t.Parallel()
	tails := map[string]string{"promotion-failed": "promotion-red-output", "linux-ci-failed": "width 80 != 79"}
	for _, gate := range []string{"promotion-failed", "linux-ci-failed"} {
		t.Run(gate, func(t *testing.T) {
			t.Parallel()
			f := newQuestionFixture(t, gate)
			f.client.last = realFailedGateWait(t, gate)
			for i := 0; i < 2; i++ {
				f.exec(t)
				f.wantApprovedAndDone(t)
			}
			if len(f.client.cancels) != 0 || len(f.client.resumes) != 0 {
				t.Fatalf("cancels = %v, resumes = %v, want none", f.client.cancels, f.client.resumes)
			}
			if c := f.counts(t); c != (questionCounts{total: 1, open: 1}) {
				t.Fatalf("questions = %+v, want 1 open and unanswered", c)
			}
			var qs []OperationQuestion
			readForTest(t, f.s, func(tx *sql.Tx) (err error) {
				qs, err = listWaitingOperationQuestions(context.Background(), tx)
				return err
			})
			if len(qs) != 1 {
				t.Fatalf("waiting questions = %+v", qs)
			}
			q := qs[0]
			for _, want := range []string{"取り込みを止めています", tails[gate], "[gate " + gate + ", unit main; choices: fix|rerun|abort]"} {
				if !strings.Contains(q.Reason, want) {
					t.Errorf("reason = %q, want it to contain %q", q.Reason, want)
				}
			}
			want := []OperationQuestionOption{
				{ID: "fix", Label: "試験を直す", Effect: "直してから検査をやり直す", AcceptsNote: true},
				{ID: "rerun", Label: "もう一度検査する", Effect: "直さずに回し直す"},
				{ID: "abort", Label: "やめる", Effect: "main に入れるのを中止する"},
			}
			if gate == "linux-ci-failed" {
				want[0].Effect, want[1].Label, want[1].Effect = "直してから検査と Linux の CI をやり直す", "もう一度 CI を回す", "直さずに Linux の CI を新しく回し直す"
			}
			if !reflect.DeepEqual(q.Options, want) {
				t.Errorf("options = %+v, want %+v", q.Options, want)
			}
		})
	}
}

// 実物の待ちで「直す」に文を添えると、文は 1 回だけ渡る。
func TestOperationQuestion_TheRealFlowWaitPassesTheNoteOnce(t *testing.T) {
	t.Parallel()
	for _, gate := range []string{"promotion-failed", "linux-ci-failed"} {
		t.Run(gate, func(t *testing.T) {
			t.Parallel()
			f := newQuestionFixture(t, gate)
			f.client.last = realFailedGateWait(t, gate)
			f.exec(t)
			f.mustAnswer(t, "fix", "テスト X を直して")
			if want := []string{"tool", "resume", "ext-1", "--choice", "fix", "--note", "テスト X を直して", "--approved-ref", ""}; len(f.client.resumes) != 1 || !reflect.DeepEqual(f.client.resumes[0], want) {
				t.Fatalf("resumes = %v, want exactly %v", f.client.resumes, want)
			}
		})
	}
}

// 手順 8: 「直す」が添え書きを受けない（受けると確かめられない）待ちには、文つきの「直す」を答えさせない。再開を 1 回も呼ばず、理由を返し、回答も記録しない。
// 文の無い「直す」と、文つきの「やり直す」は、これまでどおり受け付ける。
func TestOperationQuestion_AFixThatDoesNotTakeTheNoteIsRefusedWithoutResuming(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "promotion-failed")
	wait := realFailedGateWait(t, "promotion-failed")
	wait.Status.RequestedAction.NoteOptions = nil // 契約の出力に印が無い（受けると確かめられない）
	f.client.last = wait
	f.exec(t)
	_, err := f.answer(t, "fix", "直して")
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "dropped") {
		t.Fatalf("error = %v, want ErrValidation with the reason", err)
	}
	if len(f.client.resumes) != 0 {
		t.Fatalf("resumes = %v, want none", f.client.resumes)
	}
	if c := f.counts(t); c != (questionCounts{total: 1, open: 1}) {
		t.Fatalf("questions = %+v, want the question still open and unanswered", c)
	}
	f.mustAnswer(t, "fix", "")
	if len(f.client.resumes) != 1 || f.client.resumes[0][6] != "" {
		t.Fatalf("resumes = %v, want the fix without a text sent once", f.client.resumes)
	}
}

// 手順 8: 答えを記録した後に、待ちが「直す」で文を受けない形になっていたとき（待ちの印が消えた）も、再開を呼ばず、理由を返す。回答は未回答へ戻し、答え直せる。
func TestOperationQuestion_AnAnswerWhoseFixNoLongerTakesTheNoteIsNotSent(t *testing.T) {
	t.Parallel()
	f := newQuestionFixture(t, "linux-ci-failed")
	f.client.last = realFailedGateWait(t, "linux-ci-failed")
	f.exec(t)
	wait := realFailedGateWait(t, "linux-ci-failed")
	wait.Status.RequestedAction.NoteOptions = nil
	f.client.last = wait
	res := f.mustAnswer(t, "fix", "直して")
	if len(f.client.resumes) != 0 {
		t.Fatalf("resumes = %v, want none", f.client.resumes)
	}
	if res.Question.Answer != nil || !res.Question.Open() {
		t.Fatalf("question = %+v, want reset to unanswered and open", res.Question)
	}
	if d := f.lastDetail(t); !strings.Contains(d, "would be dropped") {
		t.Fatalf("detail = %q, want the reason", d)
	}
	f.wantApprovedAndDone(t)
	f.mustAnswer(t, "rerun", "")
	if len(f.client.resumes) != 1 || f.client.resumes[0][4] != "rerun" {
		t.Fatalf("resumes = %v, want the rerun sent once", f.client.resumes)
	}
}

// 完了条件 5: 回答の文を land・承認にしても、land は返らない。選択は fix・rerun のまま、--approved-ref は付かず、操作の承認の記録は変わらない。
func TestOperationQuestion_AnAnswerTextOfLandOrApprovalNeverReturnsLand(t *testing.T) {
	t.Parallel()
	for _, option := range []string{"fix", "rerun"} {
		for _, text := range []string{"land", "承認"} {
			t.Run(option+"/"+text, func(t *testing.T) {
				t.Parallel()
				f := newQuestionFixture(t, "promotion-failed")
				f.client.last = realFailedGateWait(t, "promotion-failed")
				f.exec(t)
				before := f.state(t)
				approvals := func() (n int) {
					readForTest(t, f.s, func(tx *sql.Tx) error {
						return tx.QueryRow(`SELECT COUNT(*) FROM approval`).Scan(&n)
					})
					return n
				}
				nBefore := approvals()
				f.mustAnswer(t, option, text)
				if len(f.client.resumes) != 1 {
					t.Fatalf("resumes = %v, want exactly 1", f.client.resumes)
				}
				got := f.client.resumes[0]
				if got[3] != "--choice" || got[4] != option || got[5] != "--note" || got[6] != text {
					t.Fatalf("resume = %v, want choice %s with the text as the note", got, option)
				}
				for i, a := range got {
					if a == "land" && i != 6 || a == "--input" || a == "--approved-ref" && got[i+1] != "" {
						t.Fatalf("resume = %v, must not return land or an approved ref", got)
					}
				}
				after := f.state(t)
				if after.opState != "approved" || after.opVersion != before.opVersion || after.chStatus != "done" || approvals() != nBefore {
					t.Fatalf("operation = %+v (was %+v), approvals %d (was %d), want the approval record unchanged", after, before, approvals(), nBefore)
				}
			})
		}
	}
}
