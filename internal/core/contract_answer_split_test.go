package core

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// このファイルは、選択肢のある待ちの保留への回答（選択肢＋文）を、選択肢の語と添え書きに分けて resume へ渡すことを、
// 実ストア・偽の ContractClient で確かめる（flywheel#1954）。

// splitConnectorsJSON は resume が {choice} と {note} を別の引数にする接続先（組み込みのフローの形）。
var splitConnectorsJSON = strings.Replace(contractConnectorsJSON,
	`["tool", "resume", "{run_id}", "--answer", "{answer}"]`,
	`["tool", "resume", "--input", "{choice}", "--note", "{note}", "{run_id}"]`, 1)

func qualityFailedWait() ContractLaunchOutput {
	return contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
		st.RequestedAction = &ContractRequestedAction{Kind: "answer", Decider: "any", Text: "品質ゲートが落ちた", Options: []string{"fix", "rerun", "abort"}}
	})
}

func newQualityWaitFixture(t *testing.T, connectors string) *contractFixture {
	t.Helper()
	f := newContractFixtureWith(t, connectors)
	f.client.startOut = contractOut(ContractStateRunning, nil, nil)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{qualityFailedWait()}
	f.poll(t)
	return f
}

func (f *contractFixture) answerChosenOption(t *testing.T, option, note string) {
	t.Helper()
	fixedActor(t, "alice")
	prev, err := f.s.PrepareAnswerHold(context.Background(), f.cid, "", note, option, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: f.cid, ExpectedVersion: prev.Version, Answer: note, Option: option},
		verifiedAttestationForTest(t, f.cid)); err != nil {
		t.Fatal(err)
	}
}

func (f *contractFixture) holdCount(t *testing.T) int64 {
	t.Helper()
	return f.count(t, `SELECT COUNT(*) FROM hold`)
}

func TestContractResume_ChosenOptionWithNoteIsSplitIntoChoiceAndNote(t *testing.T) {
	t.Parallel()
	f := newQualityWaitFixture(t, splitConnectorsJSON)
	if n := f.holdCount(t); n != 1 {
		t.Fatalf("holds before the answer = %d, want 1", n)
	}
	f.answerChosenOption(t, "o1", "fix。落ちたのは lint")
	// 待ちは、入力が fix そのものでなければ受け付けず、同じ待ちのまま返す（修正前の「fix＋改行＋文」を渡すと保留がもう 1 回立つ）。
	f.client.resumeFn = func(cmd []string) ContractLaunchOutput {
		if i := slices.Index(cmd, "--input"); i >= 0 && i+1 < len(cmd) && cmd[i+1] == "fix" {
			return contractOut(ContractStateRunning, nil, nil)
		}
		return qualityFailedWait()
	}
	f.client.queue = []ContractLaunchOutput{qualityFailedWait()}
	f.poll(t)
	if got, want := lastResume(t, f), "tool resume --input fix --note fix。落ちたのは lint ext-1"; got != want {
		t.Fatalf("resume = %q, want %q", got, want)
	}
	// 委譲先が進んだ状態を返したので、同じ中身の保留はもう 1 回立たない。
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, nil, nil)}
	f.poll(t)
	if n := f.holdCount(t); n != 1 {
		t.Fatalf("holds after the resume = %d, want 1 (no second hold)", n)
	}
}

func TestContractResume_ChosenOptionWithoutNoteAndFreeTextAnswerKeepTheirArguments(t *testing.T) {
	t.Parallel()
	t.Run("option only", func(t *testing.T) {
		f := newQualityWaitFixture(t, splitConnectorsJSON)
		f.answerChosenOption(t, "o2", "")
		f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
		f.client.queue = []ContractLaunchOutput{qualityFailedWait()}
		f.poll(t)
		if got, want := lastResume(t, f), "tool resume --input rerun --note  ext-1"; got != want {
			t.Fatalf("resume = %q, want %q", got, want)
		}
	})
	t.Run("free text without an option", func(t *testing.T) {
		f := newContractFixture(t)
		f.client.startOut = contractOut(ContractStateRunning, nil, nil)
		if _, err := f.start(t); err != nil {
			t.Fatal(err)
		}
		f.client.queue = []ContractLaunchOutput{contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
			st.RequestedAction = &ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "どうする"}
		})}
		f.poll(t)
		f.answerHold(t, "そのまま進めて\n2 行目")
		f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
		f.client.queue = []ContractLaunchOutput{contractOut(ContractStateWaiting, nil, nil)}
		f.poll(t)
		if got, want := lastResume(t, f), "tool resume ext-1 --answer そのまま進めて\n2 行目"; got != want {
			t.Fatalf("resume = %q, want %q", got, want)
		}
	})
}

func TestContractResume_AnswerPlaceholderKeepsTheJoinedText(t *testing.T) {
	t.Parallel()
	f := newQualityWaitFixture(t, contractConnectorsJSON)
	f.answerChosenOption(t, "o1", "理由")
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.client.queue = []ContractLaunchOutput{qualityFailedWait()}
	f.poll(t)
	if got, want := lastResume(t, f), "tool resume ext-1 --answer fix\n理由"; got != want {
		t.Fatalf("resume = %q, want %q", got, want)
	}
}

// 文を受け取らない選択肢に文を添えても、選択肢は受け付けられて進む。resume の出力が「文は届かなかった」と返したとき、文は作業ログに残り、
// 課題の表示（Detail の保留）に届いていないことが出る。届いたとき・文が無いときは出ない。
func TestContractResume_UndeliveredNoteIsLoggedAndShownOnTheHold(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		note      string
		delivered *bool
		want      bool
	}{
		"not delivered":    {"理由", boolPtr(false), true},
		"delivered":        {"理由", boolPtr(true), false},
		"no delivery info": {"理由", nil, false},
		"no note":          {"", nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newQualityWaitFixture(t, splitConnectorsJSON)
			f.answerChosenOption(t, "o2", c.note)
			f.client.resumeOut = contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.NoteDelivered = c.delivered })
			f.client.queue = []ContractLaunchOutput{qualityFailedWait()}
			f.poll(t)
			if got, want := lastResume(t, f), "tool resume --input rerun --note "+c.note+" ext-1"; strings.TrimSpace(got) != strings.TrimSpace(want) {
				t.Fatalf("resume = %q, want %q", got, want)
			}
			var undelivered bool
			for _, h := range f.detail(t, f.cid).Holds {
				undelivered = undelivered || h.NoteUndelivered
			}
			if undelivered != c.want {
				t.Fatalf("hold NoteUndelivered = %v, want %v", undelivered, c.want)
			}
			logged := f.count(t, `SELECT COUNT(*) FROM activity WHERE entity = 'hold' AND action = 'answer_note_undelivered' AND after LIKE '%理由%'`)
			if (logged == 1) != c.want {
				t.Fatalf("logged undelivered notes = %d, want logged = %v", logged, c.want)
			}
			cid := f.cid
			acts, err := f.s.ListActivities(context.Background(), &cid)
			if err != nil {
				t.Fatal(err)
			}
			inLog := false
			for _, a := range acts {
				if a.Action == activityActionNoteUndelivered {
					inLog = true
					if !strings.HasPrefix(a.EntityID, "H-") {
						t.Fatalf("entity id = %q, want H-<n>", a.EntityID)
					}
				}
			}
			if inLog != c.want {
				t.Fatalf("undelivered note in the challenge log = %v, want %v", inLog, c.want)
			}
		})
	}
}
