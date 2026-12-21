package flow

import (
	"regexp"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 上げるフローの待ち（promotion-failed・linux-ci-failed）への答えは flow resume だけを通る。呼び出し元（core）が答えた者の記録に基づいて
// 出どころ（--answered-by）を渡したときだけ、promotion-fix の note_source がその値になる。渡らなければ non-tty のまま（不明）。
// 経路の記録（gate_resolved.channel）は non-tty のまま変えず、渡した出どころは answered_by に残る。

func (p *promotionRun) answerWithNoteBy(input, note, by string) {
	p.t.Helper()
	if _, errOut, code := p.f.resume(ResumeOptions{ID: p.id, Unit: mainUnit, Input: input, HasInput: true, Note: note, HasNote: true, AnsweredBy: by, PermissionMode: "auto", DelegatedRun: "R-resume"}); code != ExitOK {
		p.t.Fatalf("resume %s exit %d: %s", input, code, errOut)
	}
}

func TestResumeAnsweredByReachesPromotionFixAsNoteSource(t *testing.T) {
	cases := []struct{ name, by, want string }{
		{"owner", runstate.ChannelOwnerHold, `owner-hold`},
		{"supervisor", runstate.ChannelSupervisor, `supervisor`},
		{"unknown", "", `non-tty`},
	}
	for _, fl := range promotionFlows() {
		for _, wait := range []string{"promotion-failed", "linux-ci-failed"} {
			got := map[string]string{}
			for _, c := range cases {
				t.Run(fl.name+"/"+wait+"/"+c.name, func(t *testing.T) {
					note := "直し方の指示 " + c.name
					var p *promotionRun
					if wait == "promotion-failed" {
						p = newPromotionRun(t, fl.codex)
						p.fixer(1, true)
						p.start()
						p.failedWait()
					} else {
						p = newLinuxCIPromotionRun(t, fl.codex)
						p.passGate()
						p.fixer(1, false)
						p.armLinuxCI("failure")
						p.start()
						p.f.waitGate(p.id, "linux-ci-failed")
						p.armLinuxCI("success", "failure")
					}
					p.answerWithNoteBy("fix", note, c.by)
					p.f.waitGate(p.id, "review")
					prompt := p.fixPrompt(1)
					if !carriesText(t, prompt, note) {
						t.Fatalf("the note did not reach the fix step:\n%s", prompt)
					}
					value := noteSourceOf(t, prompt)
					got[c.name] = value
					if value != c.want {
						t.Errorf("note_source = %q, want %q", value, c.want)
					}
					// 経路の記録は変わらない（端末の本人確認ではない）。出どころは answered_by に残る。
					st := p.f.load(p.id)
					var res *runstate.GateResolution
					for _, g := range st.Unit(mainUnit).Gates {
						if g.Gate == wait && g.Resolution != nil {
							res = g.Resolution
						}
					}
					if res == nil || res.Channel != "non-tty" || res.AnsweredBy != c.by {
						t.Errorf("resolution = %+v, want channel non-tty and answered_by %q", res, c.by)
					}
				})
			}
			if len(got) == 3 && (got["owner"] == got["supervisor"] || got["owner"] == got["unknown"] || got["supervisor"] == got["unknown"]) {
				t.Errorf("%s/%s: the three answerers give %v, want three different values", fl.name, wait, got)
			}
		}
	}
}

var noteSourcePattern = regexp.MustCompile(`note_source[\\"]*:\s*[\\"]*([a-z-]+)`)

// noteSourceOf は直すステップの指示に入った note_source の値を返す（claude は標準入力の JSON、Codex は JSON の中の JSON）。
func noteSourceOf(t *testing.T, prompt string) string {
	t.Helper()
	m := noteSourcePattern.FindStringSubmatch(prompt)
	if m == nil {
		t.Fatalf("no note_source in the fix prompt:\n%s", prompt)
	}
	return m[1]
}

// 答えた者として tty は名乗れない（端末の本人確認は approve だけ）。出どころの値は owner-hold・supervisor だけ。
func TestResumeRefusesAnAnsweredByItCannotTrust(t *testing.T) {
	for _, by := range []string{"tty", "non-tty", "owner", "OWNER-HOLD"} {
		t.Run(by, func(t *testing.T) {
			p := newPromotionRun(t, false)
			p.start()
			p.failedWait()
			doc, _, code := p.f.resume(ResumeOptions{ID: p.id, Unit: mainUnit, Input: "abort", HasInput: true, AnsweredBy: by, PermissionMode: "auto", DelegatedRun: "R-resume"})
			if code != ExitOK {
				t.Fatalf("resume with answered_by %q: exit %d, doc %+v", by, code, doc)
			}
			st := p.f.load(p.id)
			if u := st.Unit(mainUnit); u.Gate == nil || u.Gate.Gate != "promotion-failed" {
				t.Errorf("the gate was resolved by an untrusted answered_by %q", by)
			}
		})
	}
}
