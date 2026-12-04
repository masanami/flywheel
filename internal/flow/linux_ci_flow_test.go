package flow

import (
	"path/filepath"
	"strings"
	"testing"
)

// #1536: フローが、レビュー待ちの前に Linux の CI のステップを通り、記録を契約の linux_ci に出す。偽の gh は本物の GitHub を呼ばない。
// 共通の偽の gh は CI の起動（gh workflow run）を知らない＝起動できない環境なので、当たる変更は Linux 未確認になる。

// 起動できる CI（workflow_dispatch を持つワークフロー）を宛先に足す。
func (f *fixture) addDispatchableCI() {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.repo, ".github", "workflows", "ci.yml"), linuxCIWorkflow, 0o644)
	git(f.t, f.repo, "add", ".")
	git(f.t, f.repo, "commit", "-q", "-m", "add ci")
	git(f.t, f.repo, "push", "-q", "origin", "main")
}

func TestLinuxCIRecordIsInTheContractAndAnUnverifiedRunDoesNotStopTheFlow(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.addDispatchableCI()
	id := f.runToReview()

	// 変更が当たらないので起動せず、not_needed の記録が PR の先頭の版で残る。
	head := f.originHead()
	g := f.status(id).LinuxCI
	if g == nil || g.Outcome != "not_needed" || g.Needed || g.CommitSHA != head {
		t.Fatalf("linux_ci = %+v, want not_needed at %s", g, head)
	}

	// 人が web/ の見た目を変える push をして head が動く。quality → publish → ci の後に linux-ci が当たりと判定する。
	moved := f.pushAsHuman("web/a.css")
	f.setPR("OPEN", moved, "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "根拠を示した", "human_question": ""}, 0.5))
	f.respondByResume(id)
	d := f.reviewWait(id) // 起動できなくても、実行は失敗にならず、レビュー待ちへ進む

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"ci:green→linux-ci", "linux-ci:unverified→review"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	g = d.LinuxCI
	if g == nil || g.Outcome != "unverified" || !g.Needed || g.CommitSHA != moved || !strings.Contains(g.Detail, "Linux 未確認") || g.Attempt != 2 {
		t.Fatalf("linux_ci = %+v, want unverified at %s (attempt 2)", g, moved)
	}
}
