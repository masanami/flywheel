package core

// このファイルは、品質検査の待ち（quality-failed・quality-stalled。run_record_basis が真）を flywheel が受ける道（S3）を、実ストア・偽の ContractClient・
// 偽の判断の呼び出し（決めた出力を返す SV）で確かめる。契約の応答の写し（ContractRequestedAction）を直接渡す（core は internal/flow を import しない）。
// 印のある待ちの数え方は S1 のものをそのまま使うので、ここで足すのは、この 2 つの待ちの選択肢で同じ道が通ること。

import (
	"strings"
	"testing"
)

// qualityFailedAction・qualityStalledAction は、2 つの待ちの契約の求め（答える者は parent・印は真）。
func qualityFailedAction() ContractRequestedAction {
	return ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "品質ゲートが落ちた [gate quality-failed, unit main]",
		Options: []string{"fix", "rerun", "abort"}, RunRecordBasis: true}
}

func qualityStalledAction() ContractRequestedAction {
	return ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "品質ゲートが止まった [gate quality-stalled, unit main]",
		Options: []string{"rerun", "abort"}, RunRecordBasis: true}
}

// qualityFixture は、品質検査の待ちで待つ契約の実行（外部の run の ID は ext-1）と、その待ちの実行の記録のログ・ほかの実行のログ・作業ツリーのファイルを置いた状態。
func qualityFixture(t *testing.T, ra ContractRequestedAction) *contractFixture {
	t.Helper()
	f := contractSVFixture(t, flowOneRepoConnectorsJSON(""))
	f.writeFile(t, ".flywheel/flow/runs/ext-1/logs/quality.1.stderr", "FAIL: flaky")
	f.writeFile(t, ".flywheel/flow/runs/ext-2/logs/quality.1.stderr", "FAIL: other run")
	f.writeFile(t, ".flywheel/worktrees/main-repo/1/Makefile", "lint:")
	f.waitFor(t, ra)
	return f
}

// AC-b7a92c91: 品質検査の待ちでスーパーバイザーの判断点を呼ぶとき、その待ちを出した実行の記録の場所を、区画「その待ちの実行の記録の場所」で渡す
// （選択肢が fix・rerun・abort の待ちと、rerun・abort の待ちの両方）。
func TestQualityWaits_SupervisorIsCalledWithTheRunRecordLocation(t *testing.T) {
	t.Parallel()
	for name, ra := range map[string]ContractRequestedAction{"quality-failed": qualityFailedAction(), "quality-stalled": qualityStalledAction()} {
		t.Run(name, func(t *testing.T) {
			f := qualityFixture(t, ra)
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
			f.pollSV(t, r)
			if len(r.svSeen) != 1 {
				t.Fatalf("SV calls = %d, want 1", len(r.svSeen))
			}
			loc, ok := sectionByLabel(r.svSeen[0].Sections, "その待ちの実行の記録の場所")
			if !ok || strings.TrimSpace(loc.Content) != ".flywheel/flow/runs/ext-1/" {
				t.Errorf("location section = %+v, want .flywheel/flow/runs/ext-1/", loc)
			}
		})
	}
}

// AC-ed4a8d2f: その待ちを出した実行の記録のログだけを根拠にした、進める答え（quality-failed は fix か rerun、quality-stalled は rerun）は、
// 保留を作らずに委譲先へ返る（宣言の resume が 1 回呼ばれ、選んだ選択肢が渡る。失敗の対処の記録は 0 件）。
func TestQualityWaits_AnswerWithTheRunRecordLogIsReturnedWithoutAHold(t *testing.T) {
	t.Parallel()
	const log = ".flywheel/flow/runs/ext-1/logs/quality.1.stderr"
	for _, c := range []struct {
		name   string
		ra     ContractRequestedAction
		answer string
	}{
		{"quality-failed fix", qualityFailedAction(), "fix"},
		{"quality-failed rerun", qualityFailedAction(), "rerun"},
		{"quality-stalled rerun", qualityStalledAction(), "rerun"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := qualityFixture(t, c.ra)
			f.pollSV(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON(c.answer + "|" + log))}})
			if len(f.client.resumes) != 1 || resumeInput(f.client.resumes[0]) != c.answer {
				t.Fatalf("resumes = %v, want one resume carrying %s", f.client.resumes, c.answer)
			}
			if holds := f.count(t, `SELECT COUNT(*) FROM hold`); holds != 0 {
				t.Errorf("holds = %d, want 0", holds)
			}
			if failed := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE result = 'failed' AND stop_kind = 'child_question'`); failed != 0 {
				t.Errorf("failed actions = %d, want 0", failed)
			}
		})
	}
}

// AC-c0372b95・AC-296f05f6・AC-c2eb7779: 品質検査の待ちで、根拠がほかの実行の記録のログだけ／`.flywheel/` の下のタスクの作業ツリーのファイルだけ／根拠なしの答えは、
// 委譲先へ返らず、オーナーの保留になる（失敗の対処の記録が 1 件）。根拠なしは、標準と任せるモード（推奨と同じ答えで根拠を省ける決まりは、契約の待ちには当たらない）の両方で見る。
func TestQualityWaits_AnswerWithoutACountableBasisBecomesAHold(t *testing.T) {
	t.Parallel()
	type tc struct {
		name      string
		ra        ContractRequestedAction
		answer    string
		basis     string
		delegated bool
	}
	cases := []tc{
		{"other run's log, quality-failed fix", qualityFailedAction(), "fix", ".flywheel/flow/runs/ext-2/logs/quality.1.stderr", false},
		{"other run's log, quality-failed rerun", qualityFailedAction(), "rerun", ".flywheel/flow/runs/ext-2/logs/quality.1.stderr", false},
		{"other run's log, quality-stalled rerun", qualityStalledAction(), "rerun", ".flywheel/flow/runs/ext-2/logs/quality.1.stderr", false},
		{"task worktree file, quality-failed fix", qualityFailedAction(), "fix", ".flywheel/worktrees/main-repo/1/Makefile", false},
		{"task worktree file, quality-stalled rerun", qualityStalledAction(), "rerun", ".flywheel/worktrees/main-repo/1/Makefile", false},
		{"no basis, standard mode, quality-failed", qualityFailedAction(), "fix", "", false},
		{"no basis, standard mode, quality-stalled", qualityStalledAction(), "rerun", "", false},
		{"no basis, delegated mode, quality-failed", qualityFailedAction(), "rerun", "", true},
		{"no basis, delegated mode, quality-stalled", qualityStalledAction(), "rerun", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := qualityFixture(t, c.ra)
			if c.delegated {
				f.agent.Autonomy = AutonomyDelegated
			}
			f.pollSV(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON(c.answer + "|" + c.basis))}})
			if len(f.client.resumes) != 0 {
				t.Fatalf("resumes = %v, want the answer not returned", f.client.resumes)
			}
			if holds := f.count(t, `SELECT COUNT(*) FROM hold`); holds != 1 {
				t.Errorf("holds = %d, want 1", holds)
			}
			if failed := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE result = 'failed' AND stop_kind = 'child_question'`); failed != 1 {
				t.Errorf("failed actions = %d, want 1", failed)
			}
		})
	}
}

// ci-wait-once-before-main（S1）: main に入れる前の Linux の CI が落ちた待ち（linux-ci-failed。上げるフローの待ち。run_record_basis が真・選択肢は fix・rerun・abort）も、
// その待ちを出した実行の記録のログだけを根拠にした fix・rerun は保留なしで返り、ほかの実行のログ・根拠なしの答えは保留になる。
func TestLinuxCIFailedWait_AnswerNeedsTheRunRecordOfThatRun(t *testing.T) {
	t.Parallel()
	ra := ContractRequestedAction{Kind: "answer", Decider: "any", Text: "Linux の CI が落ちた [gate linux-ci-failed, unit main]",
		Options: []string{"fix", "rerun", "abort"}, RunRecordBasis: true}
	const own = ".flywheel/flow/runs/ext-1/logs/linux-ci.1.stdout"
	const other = ".flywheel/flow/runs/ext-2/logs/linux-ci.1.stdout"
	newFixture := func(t *testing.T) *contractFixture {
		f := contractSVFixture(t, flowOneRepoConnectorsJSON(""))
		f.writeFile(t, own, `{"outcome":"failed"}`)
		f.writeFile(t, other, `{"outcome":"failed"}`)
		f.waitFor(t, ra)
		return f
	}
	for _, answer := range []string{"fix", "rerun"} {
		t.Run("own log "+answer, func(t *testing.T) {
			f := newFixture(t)
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON(answer + "|" + own))}}
			f.pollSV(t, r)
			if len(f.client.resumes) != 1 || resumeInput(f.client.resumes[0]) != answer {
				t.Fatalf("resumes = %v, want one resume carrying %s", f.client.resumes, answer)
			}
			if loc, ok := sectionByLabel(r.svSeen[0].Sections, "その待ちの実行の記録の場所"); !ok || strings.TrimSpace(loc.Content) != ".flywheel/flow/runs/ext-1/" {
				t.Errorf("location section = %+v", loc)
			}
			if holds := f.count(t, `SELECT COUNT(*) FROM hold`); holds != 0 {
				t.Errorf("holds = %d, want 0", holds)
			}
		})
		t.Run("other run's log "+answer, func(t *testing.T) {
			f := newFixture(t)
			f.pollSV(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON(answer + "|" + other))}})
			if len(f.client.resumes) != 0 {
				t.Fatalf("resumes = %v, want the answer not returned", f.client.resumes)
			}
			if holds := f.count(t, `SELECT COUNT(*) FROM hold`); holds != 1 {
				t.Errorf("holds = %d, want 1", holds)
			}
		})
	}
}
