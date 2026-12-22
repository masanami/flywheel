package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 上げるフロー 2 本で、オーナーの回答（owner_note）と、待ちの「直す」に添えた文（note・出どころ note_source）が、直すステップへ渡る。
// 改行・引用符・長い文もシェルを通さずに渡るので壊れない。省略したときは、入力のキー自体が無く、いまと同じ道を通る。

// ownerNoteSample は、改行・引用符・バッククォート・$ ・長い文を含む文（JSON のエスケープで < > & を使わない）。
func ownerNoteSample(tag string) string {
	return "問い: 版の衝突はどちらを採るか\n回答: " + tag + " \"main の版\" を採る。'branch' は捨てる `$(echo x)` $HOME\n" + strings.Repeat("長い文。", 300)
}

// jsonBody は文を JSON の文字列として書いたときの中身（外側の引用符を除く）。指示文のデータに入る形。
func jsonBody(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b[1 : len(b)-1])
}

// carriesText は、指示（claude は標準入力、Codex は JSON の中の JSON）が、文を壊さずに運んでいるか。
func carriesText(t *testing.T, got, want string) bool {
	t.Helper()
	once := jsonBody(t, want)
	return strings.Contains(got, once) || strings.Contains(got, jsonBody(t, once)) || strings.Contains(got, want)
}

func (p *promotionRun) startWith(inputs ...string) {
	p.t.Helper()
	env, out, errb := p.f.env()
	if p.codex {
		env.PrimaryEngine = "codex"
	}
	code := Start(env, StartOptions{Name: p.flow, PermissionMode: "auto", DelegatedRun: "R-1", Inputs: append([]string{"artifact_ref=" + p.f.branch}, inputs...)})
	d := decodeDoc(p.t, out.String())
	if code != ExitOK || d.RunID == nil {
		p.t.Fatalf("start %d: %s\n%s", code, out, errb)
	}
	p.id = *d.RunID
}

func (p *promotionRun) answerWithNote(input, note string) {
	p.t.Helper()
	if _, errOut, code := p.f.resume(ResumeOptions{ID: p.id, Unit: mainUnit, Input: input, HasInput: true, Note: note, HasNote: true, PermissionMode: "auto", DelegatedRun: "R-resume"}); code != ExitOK {
		p.t.Fatalf("resume %s exit %d: %s", input, code, errOut)
	}
}

func TestReflectOwnerNoteAndGateNoteReachPromotionFix(t *testing.T) {
	ownerNote := ownerNoteSample("1")
	gateNote := "検査の直し方: \"試験\" の期待値は触らない\n2 行目 'quote'"
	for _, fl := range promotionFlows() {
		t.Run(fl.name+"/promotion-failed", func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.fixer(1, true)
			p.startWith("owner_note=" + ownerNote)
			p.failedWait()
			p.answerWithNote("fix", gateNote)
			p.f.waitGate(p.id, "review")
			got := p.fixPrompt(1)
			for _, want := range []string{ownerNote, gateNote} {
				if !carriesText(t, got, want) {
					t.Errorf("the fix step was not given %q:\n%s", want[:20], got)
				}
			}
			// この資料の端末のない resume は、出どころを non-tty と記録する（オーナーの指示の経路ではない）。指示文はそれを出どころ不明として読む。
			if !strings.Contains(got, `note_source`) || !strings.Contains(got, `non-tty`) {
				t.Errorf("the fix step cannot tell who wrote the note:\n%s", got)
			}
		})
		t.Run(fl.name+"/linux-ci-failed", func(t *testing.T) {
			p := newLinuxCIPromotionRun(t, fl.codex)
			f := p.f
			p.passGate()
			p.fixer(1, false)
			p.armLinuxCI("failure")
			p.startWith("owner_note=" + ownerNote)
			f.waitGate(p.id, "linux-ci-failed")
			p.armLinuxCI("success", "failure")
			p.answerWithNote("fix", gateNote)
			f.waitGate(p.id, "review")
			got := p.fixPrompt(1)
			for _, want := range []string{ownerNote, gateNote} {
				if !carriesText(t, got, want) {
					t.Errorf("the fix step was not given %q:\n%s", want[:20], got)
				}
			}
		})
	}
}

// owner_note も note も省略したとき、直すステップの入力に owner_note は無く、note は空で、いまと同じ道を通る。
func TestReflectWithoutOwnerNoteKeepsThePathAndLeavesTheNoteEmpty(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.fixer(1, true)
			p.start()
			p.failedWait()
			p.answer("fix")
			p.f.waitGate(p.id, "review")
			got := p.fixPrompt(1)
			if strings.Contains(got, `"owner_note"`) || strings.Contains(got, `\"owner_note\"`) {
				t.Errorf("owner_note appears although it was omitted:\n%s", got)
			}
			if !strings.Contains(got, "promotion-red-output") {
				t.Errorf("the fix step lost the failing output:\n%s", got)
			}
		})
	}
}

// failedReflectAIReason は、直す AI が failure を返した試験の理由（契約の出力の failure.step_summary に届く）。
const failedReflectAIReason = "版の衝突はどちらを採るか仕様で決める必要がある"

// failedReflectCase は、失敗で終わる実行 1 件の作り方と、その契約の出力に期待する failure。
type failedReflectCase struct {
	name, reason string
	run          func(t *testing.T) (*fixture, string)
	wantSummary  bool
	wantTail     string
}

// failedReflectCases は、失敗で終わる 5 つの識別（promotion_gate_red は 2 通り）の実行の作り方の表。
func failedReflectCases() []failedReflectCase {
	const aiReason = failedReflectAIReason
	return []failedReflectCase{
		{"promotion_gate_red/abort", "promotion_gate_red", func(t *testing.T) (*fixture, string) {
			p := newPromotionRun(t, false)
			p.start()
			p.failedWait()
			p.answer("abort")
			return p.f, p.id
		}, false, "promotion-red-output"},
		{"promotion_gate_red/fix-failure", "promotion_gate_red", func(t *testing.T) (*fixture, string) {
			p := newPromotionRun(t, false)
			p.f.respond(1, claudeStructured(map[string]any{"outcome": "failure", "summary": aiReason}, 0.2))
			p.start()
			p.failedWait()
			p.answer("fix")
			return p.f, p.id
		}, true, "promotion-red-output"},
		{"promotion_gate_rerun_exhausted", "promotion_gate_rerun_exhausted", func(t *testing.T) (*fixture, string) {
			p := newPromotionRun(t, false)
			p.start()
			for i := 1; i <= 2; i++ {
				p.failedWait()
				p.answer("rerun")
				p.f.waitState(p.id, "waiting")
				p.f.waitRunnerExit(p.id)
			}
			p.failedWait()
			p.answer("rerun")
			return p.f, p.id
		}, false, "promotion-red-output"},
		{"linux_ci_red", "linux_ci_red", func(t *testing.T) (*fixture, string) {
			p := newLinuxCIPromotionRun(t, false)
			p.passGate()
			p.armLinuxCI("failure")
			p.start()
			p.f.waitGate(p.id, "linux-ci-failed")
			p.answer("abort")
			return p.f, p.id
		}, false, "width 80 != 79"},
		{"linux_ci_rerun_exhausted", "linux_ci_rerun_exhausted", func(t *testing.T) (*fixture, string) {
			p := newLinuxCIPromotionRun(t, false)
			p.passGate()
			p.armLinuxCI("failure")
			p.start()
			prev := []string{}
			for i := 1; i <= 2; i++ {
				p.f.waitGate(p.id, "linux-ci-failed")
				prev = append([]string{"failure"}, prev...)
				p.armLinuxCI("failure", prev...)
				p.answer("rerun")
				p.f.waitState(p.id, "waiting")
				p.f.waitRunnerExit(p.id)
			}
			p.f.waitGate(p.id, "linux-ci-failed")
			p.answer("rerun")
			return p.f, p.id
		}, false, "width 80 != 79"},
		{"sync_conflict", "sync_conflict", func(t *testing.T) (*fixture, string) {
			p := newConflictLinuxCIRun(t, false)
			f := p.f
			p.armLinuxCI("success")
			p.start()
			f.waitGate(p.id, "review")
			writeFile(t, filepath.Join(f.repo, "version.txt"), "main=73\n", 0644)
			git(t, f.repo, "add", "version.txt")
			git(t, f.repo, "commit", "-qm", "main version")
			git(t, f.repo, "push", "-q", "origin", "main")
			f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
			f.respond(1, claudeStructured(map[string]any{"outcome": "failure", "summary": aiReason}, 0.2))
			f.landByResume(p.id, p.head)
			return f, p.id
		}, true, ""},
	}
}

// 失敗で終わる 5 つの理由の実行を実際のフローの処理で作ると、その契約の出力（JSON）に、失敗の識別（failure.reason）が出る。直す AI が
// failure を返した理由（failure.step_summary）と、落ちた検査の出力の末尾（failure.output_tail）も出る。この JSON の欄の名前は、読む側と合っているかをこの試験で固定する。
// 実出力そのものを invoker の読み取りと core の記録まで通す試験は、flow が core・invoker を import できないので internal/cli に置く
// （internal/cli/reflect_failure_chain_test.go。この試験と同じ表 failedReflectCases の実出力を internal/flow/testdata/failed_contract/ に固定した
// ものを入力にする。固定は reflect_failure_golden_test.go）。
func TestFailedReflectRunsCarryTheFailureInTheContractOutput(t *testing.T) {
	cases := failedReflectCases()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, id := c.run(t)
			d := waitEnd(f, id)
			if d.State != "failed" {
				t.Fatalf("state = %s, want failed", d.State)
			}
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			// 読む側（invoker の decodeFailure。internal/invoker/contract_failure_test.go）が読む欄の名前と一致する。出力の欄の名前がずれたら、ここで落ちる。
			var generic struct {
				Failure map[string]json.RawMessage `json:"failure"`
			}
			if err := json.Unmarshal(raw, &generic); err != nil {
				t.Fatal(err)
			}
			for k := range generic.Failure {
				if k != "reason" && k != "step_summary" && k != "output_tail" {
					t.Errorf("failure has the field %q, which the invoker's reader does not know", k)
				}
			}
			var doc struct {
				Failure *struct {
					Reason      string `json:"reason"`
					StepSummary string `json:"step_summary"`
					OutputTail  string `json:"output_tail"`
				} `json:"failure"`
				ContractVersion int `json:"contract_version"`
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			if doc.ContractVersion != ContractVersion || doc.Failure == nil || doc.Failure.Reason != c.reason {
				t.Fatalf("failure = %+v (contract_version %d), want reason %s with the contract version unchanged", doc.Failure, doc.ContractVersion, c.reason)
			}
			if c.wantSummary != (doc.Failure.StepSummary == failedReflectAIReason) {
				t.Errorf("step_summary = %q, want the AI's reason: %v", doc.Failure.StepSummary, c.wantSummary)
			}
			if !strings.Contains(doc.Failure.OutputTail, c.wantTail) {
				t.Errorf("output_tail = %q, want it to contain %q", doc.Failure.OutputTail, c.wantTail)
			}
		})
	}
}

// core が組み立てる owner_note の見本（internal/core/owner_note_test.go が固定する）を、そのまま入力にして、上げるフロー 2 本で、衝突を直すステップ
// （land-sync-resolve）と検査の失敗を直すステップ（promotion-fix）の入力に届くことを確かめる。区画の見出し・印の行・改行・引用符も壊れない。
func TestComposedOwnerNoteReachesTheFixSteps(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "owner-note-composed.txt"))
	if err != nil {
		t.Fatal(err)
	}
	note := string(raw)
	for _, fl := range promotionFlows() {
		t.Run(fl.name+"/sync-resolve", func(t *testing.T) {
			p := newConflictLinuxCIRun(t, fl.codex)
			f := p.f
			p.armLinuxCI("success")
			p.startWith("owner_note=" + note)
			f.waitGate(p.id, "review")
			writeFile(t, filepath.Join(f.repo, "version.txt"), "main=73\n", 0644)
			git(t, f.repo, "add", "version.txt")
			git(t, f.repo, "commit", "-qm", "main version")
			git(t, f.repo, "push", "-q", "origin", "main")
			f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
			out := map[string]any{"outcome": "failure", "summary": failedReflectAIReason}
			if fl.codex {
				p.cx.respond(1, out)
			} else {
				f.respond(1, claudeStructured(out, 0.2))
			}
			f.landByResume(p.id, p.head)
			waitEnd(f, p.id) // 衝突を直せずに失敗で終わる
			got := p.fixPrompt(1)
			if !carriesText(t, got, note) {
				t.Errorf("the conflict step was not given the composed owner_note:\n%s", got)
			}
		})
		t.Run(fl.name+"/promotion-fix", func(t *testing.T) {
			p := newPromotionRun(t, fl.codex)
			p.fixer(1, true)
			p.startWith("owner_note=" + note)
			p.failedWait()
			p.answerWithNote("fix", "")
			p.f.waitGate(p.id, "review")
			got := p.fixPrompt(1)
			if !carriesText(t, got, note) {
				t.Errorf("the fix step was not given the composed owner_note:\n%s", got)
			}
		})
	}
}
