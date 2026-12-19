package core

// このファイルは、レビュー対応の続ける待ち（review-continue）を flywheel が受ける道を、実ストア・偽の ContractClient・
// 偽の判断の呼び出し（決めた出力を返す SV）で確かめる。internal/core は internal/flow を import しない。つながるのは契約の
// JSON の欄名 requested_action.run_record_basis だけで、ここでは、契約の応答の写し（ContractRequestedAction.RunRecordBasis）を直接渡す。
//
// 受入基準の識別と試験の名前の対応は、PR の説明の表に書く（各試験のコメントの先頭にも識別を書く）。

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// continueWaitAction は、続ける待ち（review-continue）の契約の求め: kind が answer・resolvable_by なし・選択肢が respond・abort・run_record_basis が真。
func continueWaitAction() ContractRequestedAction {
	return ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "REPORT-TEXT [gate review-continue, unit main]",
		Options: []string{"respond", "abort"}, RunRecordBasis: true}
}

// humanReviewAction は、人あてのゲート（review-human）の契約の求め: kind が approve・resolvable_by が terminal・選択肢が respond・abort。
func humanReviewAction() ContractRequestedAction {
	return ContractRequestedAction{Kind: "approve", Decider: "human", ResolvableBy: "terminal",
		Text: "REPORT-TEXT [gate review-human, unit main]", Options: []string{"respond", "abort"}}
}

// ciPendingAction は、ci-pending の契約の求め（答える者を問わない待ち。run_record_basis は出ない）。
func ciPendingAction() ContractRequestedAction {
	return ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "CI-PENDING [gate ci-pending, unit main]", Options: []string{"recheck", "abort"}}
}

func (f *contractFixture) writeFile(t *testing.T, rel, body string) string {
	t.Helper()
	p := filepath.Join(f.s.Workspace(), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *contractFixture) symlink(t *testing.T, rel, target string) {
	t.Helper()
	p := filepath.Join(f.s.Workspace(), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
}

// waitForRun は、外部の run の ID が id の契約の実行を始め、求め ra で待たせる。
func (f *contractFixture) waitForRun(t *testing.T, id string, ra ContractRequestedAction) {
	t.Helper()
	f.client.startOut = contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.RunID = id })
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateWaiting, nil, func(st *ContractStatus) { st.RunID = id; st.RequestedAction = &ra })}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.RunID = id })
}

// continueFixture は、続ける待ちで待つ契約の実行（外部の run の ID は ext-1）と、その待ちの実行の記録のファイルを置いた状態。
func continueFixture(t *testing.T, ra ContractRequestedAction) *contractFixture {
	t.Helper()
	f := contractSVFixture(t, flowOneRepoConnectorsJSON(""))
	f.writeFile(t, ".flywheel/flow/runs/ext-1/events.jsonl", `{"type":"step"}`)
	f.writeFile(t, ".flywheel/flow/runs/ext-1/logs/check.txt", "exit 0")
	f.writeFile(t, ".flywheel/flow/runs/ext-2/state.json", "{}")
	f.writeFile(t, ".flywheel/flow/other.json", "{}")
	f.writeFile(t, ".flywheel/notes.md", "n")
	f.waitFor(t, ra)
	return f
}

// AC-710f13fb: 続ける待ちで、オーナーの保留を作らない。
// AC-f27b815a: スーパーバイザーの判断点を呼ぶ。
// AC-ec745b3a: 判断点に渡す止まり方は child_question。
// AC-053e48e8: 判断点に渡す選べる手は answer・escalate。
// AC-d15e7ea2: 区画「その待ちの実行の記録の場所」に、その待ちの実行の記録の場所が載る（既存の区画「実行の記録」には足さない）。
func TestReviewContinue_SupervisorIsCalledWithTheRunRecordLocation(t *testing.T) {
	t.Parallel()
	f := continueFixture(t, continueWaitAction())
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
	// 判断点が呼ばれた時点で、オーナーの保留はまだ無い（呼び出しの中で確かめる）。
	var holdsAtCall int64 = -1
	probe := &callbackJudgment{inner: r, onSV: func() { holdsAtCall = f.count(t, `SELECT COUNT(*) FROM hold`) }}
	reps, err := f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client,
		CycleID: f.cycle(t, 300), Reconcile: f.branches, Judgment: probe})
	if err != nil {
		t.Fatal(err)
	}
	_ = reps
	if len(r.svSeen) != 1 {
		t.Fatalf("SV calls = %d, want 1", len(r.svSeen)) // AC-f27b815a
	}
	if holdsAtCall != 0 {
		t.Errorf("holds when the supervisor was called = %d, want 0", holdsAtCall) // AC-710f13fb
	}
	secs := r.svSeen[0].Sections
	stop, ok := sectionByLabel(secs, "止まり方と保留の問い")
	if !ok || !strings.Contains(stop.Content, "止まり方: child_question") { // AC-ec745b3a
		t.Errorf("stop section = %+v, want the child_question stop kind", stop)
	}
	hands, ok := sectionByLabel(secs, "選べる手の一覧")
	if !ok {
		t.Fatal("no hands section")
	}
	lines := strings.Split(strings.TrimSpace(hands.Content), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "- answer:") || !strings.HasPrefix(lines[1], "- escalate:") { // AC-053e48e8
		t.Errorf("hands = %q, want exactly answer and escalate", hands.Content)
	}
	loc, ok := sectionByLabel(secs, "その待ちの実行の記録の場所")
	if !ok || strings.TrimSpace(loc.Content) != ".flywheel/flow/runs/ext-1/" { // AC-d15e7ea2
		t.Errorf("location section = %+v, want .flywheel/flow/runs/ext-1/", loc)
	}
	if rec, ok := sectionByLabel(secs, "実行の記録"); ok && strings.Contains(rec.Content, ".flywheel/flow/runs/") {
		t.Errorf("the existing 実行の記録 section carries the location: %q", rec.Content)
	}
}

// callbackJudgment は、判断点 SV の呼び出しの直前に onSV を呼ぶ、JudgmentInvoker の包み。
type callbackJudgment struct {
	inner *svRouter
	onSV  func()
}

func (c *callbackJudgment) Available(ctx context.Context) error { return c.inner.Available(ctx) }

func (c *callbackJudgment) InvokeJudgment(ctx context.Context, in JudgmentLaunchInput) (JudgmentLaunchOutput, error) {
	if in.Judgment == JudgmentSV {
		c.onSV()
	}
	return c.inner.InvokeJudgment(ctx, in)
}

// run_record_basis の無い待ち（ci-pending など）は、その待ちの実行の記録の場所の区画を渡さない。
func TestReviewContinue_NoLocationSectionWithoutRunRecordBasis(t *testing.T) {
	t.Parallel()
	f := continueFixture(t, ciPendingAction())
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
	f.pollSV(t, r)
	if len(r.svSeen) != 1 {
		t.Fatalf("SV calls = %d, want 1", len(r.svSeen))
	}
	if _, ok := sectionByLabel(r.svSeen[0].Sections, "その待ちの実行の記録の場所"); ok {
		t.Errorf("the location section is passed to a wait without run_record_basis")
	}
}

// 根拠の検査: 答え respond に付ける根拠の場所ごとに、検査を通るか（resume で respond が返るか）を確かめる。
// AC-b144b36e: その待ちの実行の記録の場所の下の通常のファイルだけの根拠は通る。
// AC-e6ce3bd0: ほかの run の ID の場所の下のファイルだけの根拠は通らない。
// AC-f42bae58: .flywheel/ の下の、その待ちの実行の記録の場所の外のファイルだけの根拠は通らない。
// AC-734e5fe9: その場所の下にあり、リンクの先がその場所の外を指すファイルだけの根拠は通らない。
// AC-8d498346: run_record_basis を持たない待ちでは、その場所の下のファイルだけの根拠は通らない。
func TestReviewContinue_RunRecordBasisCheck(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	type tc struct {
		name   string
		ra     func() ContractRequestedAction
		basis  string
		setup  func(t *testing.T, f *contractFixture)
		wantOK bool
	}
	cases := []tc{
		{name: "AC-b144b36e file directly under the run record", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1/events.jsonl", wantOK: true},
		{name: "AC-b144b36e file in a subdirectory of the run record", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1/logs/check.txt", wantOK: true},
		{name: "AC-b144b36e absolute path of the run record file", ra: continueWaitAction, wantOK: true, basis: "@abs:.flywheel/flow/runs/ext-1/events.jsonl"},
		{name: "AC-e6ce3bd0 another run's file", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-2/state.json"},
		{name: "AC-f42bae58 .flywheel/flow outside the run record", ra: continueWaitAction, basis: ".flywheel/flow/other.json"},
		{name: "AC-f42bae58 .flywheel/ top", ra: continueWaitAction, basis: ".flywheel/notes.md"},
		{name: "AC-f42bae58 .. path that leaves the run record", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1/../ext-2/state.json"},
		{name: "AC-f42bae58 the run record directory itself", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1"},
		{name: "a missing file in the run record", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1/missing.txt"},
		{name: "AC-734e5fe9 link to a file outside the workspace", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1/link-out.txt",
			setup: func(t *testing.T, f *contractFixture) {
				f.symlink(t, ".flywheel/flow/runs/ext-1/link-out.txt", outside)
			}},
		{name: "AC-734e5fe9 link to a countable workspace file", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1/link-docs.txt",
			setup: func(t *testing.T, f *contractFixture) {
				f.symlink(t, ".flywheel/flow/runs/ext-1/link-docs.txt", "../../../../docs/a.md")
			}},
		{name: "AC-734e5fe9 link to another run's file", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1/link-run2.txt",
			setup: func(t *testing.T, f *contractFixture) {
				f.symlink(t, ".flywheel/flow/runs/ext-1/link-run2.txt", "../ext-2/state.json")
			}},
		{name: "AC-734e5fe9 a directory link inside the run record that points outside", ra: continueWaitAction, basis: ".flywheel/flow/runs/ext-1/dir-link/outside.txt",
			setup: func(t *testing.T, f *contractFixture) {
				f.symlink(t, ".flywheel/flow/runs/ext-1/dir-link", filepath.Dir(outside))
			}},
		{name: "AC-8d498346 ci-pending with a file of the run record", ra: ciPendingAction, basis: ".flywheel/flow/runs/ext-1/events.jsonl"},
		{name: "ci-pending still counts a file in the workspace", ra: ciPendingAction, basis: "docs/a.md", wantOK: true},
		{name: "a continue wait still counts a file in the workspace outside .flywheel/", ra: continueWaitAction, basis: "docs/a.md", wantOK: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := continueFixture(t, c.ra())
			if c.setup != nil {
				c.setup(t, f)
			}
			basis := c.basis
			if strings.HasPrefix(basis, "@abs:") {
				basis = filepath.Join(f.s.Workspace(), strings.TrimPrefix(basis, "@abs:"))
			}
			answer := "respond"
			if c.ra().Options[0] == "recheck" { // ci-pending の選択肢
				answer = "recheck"
			}
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON(answer + "|" + basis))}}
			f.pollSV(t, r)
			resumed := len(f.client.resumes) == 1
			holds := f.count(t, `SELECT COUNT(*) FROM hold`)
			failed := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE result = 'failed' AND stop_kind = 'child_question'`)
			if c.wantOK {
				if !resumed || holds != 0 {
					t.Fatalf("resumes = %v holds = %d, want the answer passed the check", f.client.resumes, holds)
				}
				return
			}
			if resumed || holds != 1 || failed != 1 {
				t.Fatalf("resumes = %v holds = %d failed actions = %d, want a rejected answer (one hold, one failed record, no resume)", f.client.resumes, holds, failed)
			}
		})
	}
}

// AC-c792742c: 外部の run の ID が 1 つのパスの要素として正しくない（`.`・`..`・区切りを含む）契約の実行の待ちでは、実行の記録の場所を根拠として数えない
// （区画も渡さない）。空の ID は契約の検査（validateContractStatus）が受けないので、場所を作る関数で確かめる（下の TestRunRecordLocation）。
func TestReviewContinue_InvalidExternalRunIDIsNotCounted(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ id, basis string }{
		"dot":       {".", ".flywheel/flow/runs/events.jsonl"},
		"dot dot":   {"..", ".flywheel/flow/events.jsonl"},
		"slash":     {"ext/1", ".flywheel/flow/runs/ext/1/events.jsonl"},
		"backslash": {`ext\1`, ".flywheel/flow/runs/ext\\1/events.jsonl"},
	} {
		t.Run(name, func(t *testing.T) {
			f := contractSVFixture(t, flowOneRepoConnectorsJSON(""))
			f.writeFile(t, c.basis, "x")
			ra := continueWaitAction()
			f.waitForRun(t, c.id, ra)
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("respond|" + c.basis))}}
			f.pollSV(t, r)
			if len(r.svSeen) != 1 {
				t.Fatalf("SV calls = %d, want 1", len(r.svSeen))
			}
			if _, ok := sectionByLabel(r.svSeen[0].Sections, "その待ちの実行の記録の場所"); ok {
				t.Errorf("the location section is passed for the run ID %q", c.id)
			}
			if len(f.client.resumes) != 0 || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
				t.Errorf("resumes = %v holds = %d, want the answer rejected with one hold", f.client.resumes, f.count(t, `SELECT COUNT(*) FROM hold`))
			}
		})
	}
}

func TestRunRecordLocation(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"", " ", ".", "..", "a/b", `a\b`, "../x", "a\x00b", "/abs"} {
		if dir, ok := runRecordLocation(id); ok || dir != "" {
			t.Errorf("runRecordLocation(%q) = %q, %v, want none", id, dir, ok)
		}
	}
	if dir, ok := runRecordLocation("20261212-161415-0c7f2c"); !ok || dir != ".flywheel/flow/runs/20261212-161415-0c7f2c/" {
		t.Errorf("runRecordLocation = %q, %v", dir, ok)
	}
}

// 予算の関門・run_record_basis が偽の待ちには、場所を組み立てない。
func TestContractWaitRunRecordDir(t *testing.T) {
	t.Parallel()
	on := continueWaitAction()
	flow := &Connector{Form: ConnectorFormFlow}
	cli := &Connector{Form: ConnectorFormCLI}
	if got := contractWaitRunRecordDir(flow, &on, "ext-1"); got != ".flywheel/flow/runs/ext-1/" {
		t.Errorf("got %q", got)
	}
	off := on
	off.RunRecordBasis = false
	budget := on
	budget.Budget = &ContractBudgetStop{Step: "s"}
	for name, ra := range map[string]*ContractRequestedAction{"nil": nil, "off": &off, "budget": &budget} {
		if got := contractWaitRunRecordDir(flow, ra, "ext-1"); got != "" {
			t.Errorf("%s: got %q, want none", name, got)
		}
	}
	if got := contractWaitRunRecordDir(flow, &on, ".."); got != "" {
		t.Errorf("invalid ID: got %q, want none", got)
	}
	// 組み込みのフロー（form: flow）の接続ツールでなければ、外部の run の ID が同じでも、フローの実行の記録の場所は作らない。
	for name, c := range map[string]*Connector{"cli": cli, "nil": nil} {
		if got := contractWaitRunRecordDir(c, &on, "ext-1"); got != "" {
			t.Errorf("%s connector: got %q, want none", name, got)
		}
	}
}

// run の記録のディレクトリ自身が置き場の外へのリンクのとき（中のファイルは外にある）は、数えない。
func TestRunRecordBasisCounts_RunDirLinkedOutsideIsNotCounted(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outDir, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	runs := filepath.Join(root, ".flywheel", "flow", "runs")
	if err := os.MkdirAll(runs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outDir, filepath.Join(runs, "ext-1")); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	if runRecordBasisCounts(root, ".flywheel/flow/runs/ext-1/", ".flywheel/flow/runs/ext-1/a.txt") {
		t.Errorf("a file behind a run directory that is a link out of the runs directory was counted")
	}
	if runRecordBasisCounts(root, ".flywheel/flow/runs/ext-1/", filepath.Join(outDir, "a.txt")) {
		t.Errorf("a file outside the workspace was counted")
	}
}

// AC-a039e6cf: 下書きの問いの答えの根拠の検査（specBasisCounts）は、.flywheel/flow/runs/ の下のファイルを今までどおり数えない。
func TestSpecBasisCounts_StillDoesNotCountTheFlowRunRecords(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for rel, body := range map[string]string{".flywheel/flow/runs/ext-1/events.jsonl": "x", "docs/a.md": "a"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if specBasisCounts(root, specBasisScope{}, ".flywheel/flow/runs/ext-1/events.jsonl") {
		t.Errorf("specBasisCounts counted a file under .flywheel/flow/runs/")
	}
	if !specBasisCounts(root, specBasisScope{}, "docs/a.md") {
		t.Errorf("specBasisCounts did not count a workspace file (the control)")
	}
}

// 待ちの写し先の分岐（contractWaitDestination）は変えない: 続ける待ち（run_record_basis が真でも）はスーパーバイザーが先に受け、
// 人あてのゲートの待ちはオーナーの保留、予算の関門は run_record_basis に関わらず予算の関門。
func TestContractWaitDestination_UnchangedByRunRecordBasis(t *testing.T) {
	t.Parallel()
	cont, human, ci := continueWaitAction(), humanReviewAction(), ciPendingAction()
	if got := contractWaitDestination(&cont, nil); got != contractWaitSupervisor {
		t.Errorf("review-continue = %v, want supervisor", got)
	}
	if got := contractWaitDestination(&human, nil); got != contractWaitOwnerHold {
		t.Errorf("review-human = %v, want owner hold", got)
	}
	if got := contractWaitDestination(&ci, nil); got != contractWaitSupervisor {
		t.Errorf("ci-pending = %v, want supervisor", got)
	}
	humanWithBasis := human
	humanWithBasis.RunRecordBasis = true // 人あてのゲートに印が付いても（定義の検査が断るので出ないが）写し先は変わらない。
	if got := contractWaitDestination(&humanWithBasis, nil); got != contractWaitOwnerHold {
		t.Errorf("a human gate with run_record_basis = %v, want owner hold", got)
	}
	budget := cont
	budget.Budget = &ContractBudgetStop{Step: "s"}
	if got := contractWaitDestination(&budget, nil); got != contractWaitBudget {
		t.Errorf("budget = %v, want budget", got)
	}
}

// AC-59ded577: スーパーバイザーが answer で respond を選ぶと、宣言の resume で respond を返す。
// AC-266f5381: そのとき保留を作らない。
func TestReviewContinue_RespondAnswerResumesWithoutAHold(t *testing.T) {
	t.Parallel()
	f := continueFixture(t, continueWaitAction())
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("respond|.flywheel/flow/runs/ext-1/logs/check.txt"))}}
	reps := f.pollSV(t, r)
	if len(f.client.resumes) != 1 || resumeInput(f.client.resumes[0]) != "respond" {
		t.Fatalf("resumes = %v, want one resume carrying respond", f.client.resumes) // AC-59ded577
	}
	if n := f.count(t, `SELECT COUNT(*) FROM hold`); n != 0 || len(reps) != 1 || reps[0].Held || f.status(t, f.cid) != StatusInProgress {
		t.Errorf("holds = %d reports = %+v status = %s, want no hold", n, reps, f.status(t, f.cid)) // AC-266f5381
	}
}

// AC-55ffecd9: escalate を選ぶと、止まり方 child_question の保留ができる。
// AC-4dfd4e6e: できる保留の supervisor_state は escalated。
// AC-c0940bf8: その保留の選択肢は respond・abort。
// （escalate の保留へのオーナーの回答の再開も確かめる。AC-80e5884d は supervisor が偽の保留の側 TestReviewContinue_SupervisorOffHoldsAsChildQuestion で確かめる。）
func TestReviewContinue_EscalateHoldsAndOwnerRespondResumes(t *testing.T) {
	t.Parallel()
	f := continueFixture(t, continueWaitAction())
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
	reps := f.pollSV(t, r)
	if len(reps) != 1 || !reps[0].Held || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Fatalf("reports = %+v, want one hold", reps)
	}
	if got := f.hold(t, "stop_kind"); got != "child_question" { // AC-55ffecd9
		t.Errorf("stop_kind = %q, want child_question", got)
	}
	if got := f.hold(t, "supervisor_state"); got != "escalated" { // AC-4dfd4e6e
		t.Errorf("supervisor_state = %q, want escalated", got)
	}
	opts := f.hold(t, "options") // AC-c0940bf8
	if !strings.Contains(opts, "respond") || !strings.Contains(opts, "abort") || strings.Count(opts, `"label"`) != 2 {
		t.Errorf("options = %s, want respond and abort only", opts)
	}
	f.answerLatestHold(t, f.cid, "respond")
	f.pollSV(t, r)
	if len(f.client.resumes) != 1 || resumeInput(f.client.resumes[0]) != "respond" { // AC-80e5884d
		t.Errorf("resumes = %v, want the owner's respond to resume the run", f.client.resumes)
	}
}

// AC-79d09c7c: 宣言の supervisor が偽のとき、続ける待ちは判断点を呼ばない。
// AC-80e5884d: その保留へオーナーが respond と答えると、実行が再開する。
// AC-d5e23d63: 止まり方 child_question の保留になる。
// AC-97e9c19a: できる保留の supervisor_state は NULL。
func TestReviewContinue_SupervisorOffHoldsAsChildQuestion(t *testing.T) {
	t.Parallel()
	f := continueFixture(t, continueWaitAction()) // 先に作った後で宣言を偽にし、次の読みで確かめる
	f.agent.Supervisor = false
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("respond|.flywheel/flow/runs/ext-1/events.jsonl"))}}
	reps := f.pollSV(t, r)
	if len(r.svSeen) != 0 || len(f.client.resumes) != 0 { // AC-79d09c7c
		t.Fatalf("SV calls = %d resumes = %v, want none", len(r.svSeen), f.client.resumes)
	}
	if len(reps) != 1 || !reps[0].Held || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Fatalf("reports = %+v, want one hold", reps)
	}
	if got := f.hold(t, "stop_kind"); got != "child_question" { // AC-d5e23d63
		t.Errorf("stop_kind = %q, want child_question", got)
	}
	if f.queryString(t, `SELECT supervisor_state FROM hold`).Valid { // AC-97e9c19a
		t.Errorf("supervisor_state is set, want NULL")
	}
	// AC-80e5884d: その保留へオーナーが respond と答えると、実行が再開する。
	f.answerLatestHold(t, f.cid, "respond")
	f.pollSV(t, r)
	if len(f.client.resumes) != 1 || resumeInput(f.client.resumes[0]) != "respond" {
		t.Errorf("resumes = %v, want the owner's respond to resume the run", f.client.resumes)
	}
	if len(r.svSeen) != 0 {
		t.Errorf("SV calls = %d, want none while the declaration's supervisor is false", len(r.svSeen))
	}
}

// AC-30b49d7c: 最後のオーナーの回答より後に、手が answer で結果が executed の対処の記録が 3 件ある課題では、続ける待ちはオーナーへ上がる。
// 上限の後は、選べる手が「上げる」だけの説明だけの呼び出しを 1 回する（委譲先への再開は 3 回のまま・答えた回数も 3 のまま・「上げる」の記録が 1 件）。
func TestReviewContinue_ThirdAnswerThenTheOwnerWithoutCalling(t *testing.T) {
	t.Parallel()
	f := continueFixture(t, continueWaitAction())
	next := continueWaitAction()
	next.Text = "REPORT-NEXT [gate review-continue, unit main]"
	f.client.resumeOut = waitingOut(&next, nil)
	answers := svJSON(answerJSON("respond|.flywheel/flow/runs/ext-1/events.jsonl"))
	r := &seqRouter{seq: []JudgmentLaunchOutput{answers, answers, answers, svJSON(svEscalateWithExplanation(nil))}}
	for i := 0; i < 4; i++ {
		f.pollSeq(t, r)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'answer' AND result = 'executed'`); n != 3 {
		t.Fatalf("executed answers = %d, want 3", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'escalate' AND result = 'executed'`); n != 1 {
		t.Errorf("escalate records = %d, want 1", n)
	}
	if len(r.svSeen) != 4 || len(f.client.resumes) != 3 {
		t.Fatalf("SV calls = %d resumes = %d, want 4 (3 answers + one explain-only call) and 3", len(r.svSeen), len(f.client.resumes))
	}
	if text := sectionsText(r.svSeen[3].Sections); !strings.Contains(text, "説明だけを書く呼び出し") || strings.Contains(text, "- answer:") {
		t.Errorf("the 4th call is explain-only:\n%s", text)
	}
	if f.status(t, f.cid) != StatusAwaitingHuman || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Errorf("status = %s holds = %d, want the owner's hold", f.status(t, f.cid), f.count(t, `SELECT COUNT(*) FROM hold`))
	}
	if first := strings.SplitN(f.hold(t, "question"), "\n", 2)[0]; first != "スーパーバイザーが答えて再開できる回数の上限（3 回）に達した。" {
		t.Errorf("first line = %q", first)
	}
}

// humanReviewFixture は、人あてのゲート（review-human）で待つ flow 形式の契約の実行。
func humanReviewFixture(t *testing.T) *contractFixture {
	t.Helper()
	fixedActor(t, "alice")
	f := newFlowContractFixture(t, "")
	f.agent.Supervisor = true
	f.waitFor(t, humanReviewAction())
	return f
}

// AC-a57351c6: 人あてのゲート（review-human）の待ちでは、スーパーバイザーの判断点を呼ばない。
// AC-698185be: 止まり方を持たないオーナーの保留を作る。
func TestReviewHuman_StaysWithTheOwnerWithoutTheSupervisor(t *testing.T) {
	t.Parallel()
	f := humanReviewFixture(t)
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("respond|docs/a.md"))}}
	reps := f.pollSV(t, r)
	if len(r.svSeen) != 0 || len(f.client.resumes) != 0 { // AC-a57351c6
		t.Fatalf("SV calls = %d resumes = %v, want none", len(r.svSeen), f.client.resumes)
	}
	if len(reps) != 1 || !reps[0].Held || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Fatalf("reports = %+v, want one owner hold", reps)
	}
	for _, col := range []string{"stop_kind", "supervisor_state"} { // AC-698185be
		if got := f.queryString(t, `SELECT `+col+` FROM hold`); got.Valid {
			t.Errorf("%s = %q, want NULL", col, got.String)
		}
	}
}

// AC-54ecb896: review-human の待ちを写した保留に、回答した者が supervisor の回答があっても、flow approve --owner-hold の読み（LoadOwnerGateAnswer）は
// ゲートを解かずに断る。対照として、オーナーの回答は読める。
func TestReviewHuman_SupervisorAnswerDoesNotResolveTheGate(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]string{
		"supervisor via invoker": `answered_by = 'supervisor', answered_channel = 'invoker', answered_verification = 'none'`,
		"supervisor via cli":     `answered_by = 'supervisor', answered_channel = 'cli'`,
	} {
		t.Run(name, func(t *testing.T) {
			f := humanReviewFixture(t)
			f.pollSV(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}})
			hold := f.openHoldID(t)
			f.answerHoldRaw(t, `answer = 'respond', answer_option = 'o1', answered_at = raised_at, `+set)
			if _, err := f.s.LoadOwnerGateAnswer(context.Background(), hold, "ext-1"); !errors.Is(err, ErrVerificationRejected) {
				t.Errorf("err = %v, want verification rejected", err)
			}
		})
	}
	t.Run("control: the owner's answer is read", func(t *testing.T) {
		f := humanReviewFixture(t)
		f.pollSV(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}})
		hold := f.openHoldID(t)
		f.answerHoldRaw(t, `answer = 'respond', answer_option = 'o1', answered_at = raised_at, answered_by = 'alice', answered_channel = 'cli', answered_verification = 'none'`)
		ans, err := f.s.LoadOwnerGateAnswer(context.Background(), hold, "ext-1")
		if err != nil || ans == nil {
			t.Errorf("LoadOwnerGateAnswer = %+v, %v, want the owner's answer", ans, err)
		}
	})
}

// answerHoldRaw は最後の保留の回答の列を直接書き（set は UPDATE hold の SET 句）、課題を進行中へ戻す。
func (f *contractFixture) answerHoldRaw(t *testing.T, set string) {
	t.Helper()
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE hold SET ` + set); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE challenge SET status = 'in_progress'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// 実行の記録のディレクトリ自身が、置き場の中のほかの run のディレクトリへのリンクのときは、数えない（ほかの run の記録を根拠にさせない）。
func TestRunRecordBasisCounts_RunDirLinkedToASiblingRunIsNotCounted(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	runs := filepath.Join(root, ".flywheel", "flow", "runs")
	if err := os.MkdirAll(filepath.Join(runs, "ext-2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runs, "ext-2", "state.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ext-2", filepath.Join(runs, "ext-1")); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	if runRecordBasisCounts(root, ".flywheel/flow/runs/ext-1/", ".flywheel/flow/runs/ext-1/state.json") {
		t.Errorf("another run's file behind a run directory linked to the sibling run was counted")
	}
	if !runRecordBasisCounts(root, ".flywheel/flow/runs/ext-2/", ".flywheel/flow/runs/ext-2/state.json") {
		t.Errorf("the control (the run's own file) was not counted")
	}
}

// リンクの置き場の祖先（.flywheel・.flywheel/flow・.flywheel/flow/runs）が、ワークスペースの外を指すときは、外のファイルを数えない。
func TestRunRecordBasisCounts_LinkedAncestorOutsideTheWorkspaceIsNotCounted(t *testing.T) {
	t.Parallel()
	for name, remaining := range map[string]string{".flywheel": "flow/runs/ext-1", ".flywheel/flow": "runs/ext-1", ".flywheel/flow/runs": "ext-1"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			dir := filepath.Join(outside, filepath.FromSlash(remaining))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(name))), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(root, filepath.FromSlash(name))); err != nil {
				t.Skipf("symlink not available: %v", err)
			}
			if runRecordBasisCounts(root, ".flywheel/flow/runs/ext-1/", ".flywheel/flow/runs/ext-1/a.txt") {
				t.Errorf("a file outside the workspace behind a linked %s was counted", name)
			}
		})
	}
}

// 大文字と小文字を区別するファイルシステムで、実行の記録のディレクトリ自身が、名前の大文字と小文字だけが違う別の run へのリンクのときは、数えない。
// （区別しないファイルシステムでは、同じ名前のディレクトリとリンクを作れないので、この試験は飛ばす。）
func TestRunRecordBasisCounts_RunDirLinkedToACaseVariantRunIsNotCounted(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	runs := filepath.Join(root, ".flywheel", "flow", "runs")
	if err := os.MkdirAll(filepath.Join(runs, "EXT-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runs, "EXT-1", "state.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("EXT-1", filepath.Join(runs, "ext-1")); err != nil {
		t.Skipf("case-sensitive file system with symlinks is required: %v", err)
	}
	if runRecordBasisCounts(root, ".flywheel/flow/runs/ext-1/", ".flywheel/flow/runs/ext-1/state.json") {
		t.Errorf("another run's file behind a run directory linked to a case variant was counted")
	}
}

// resumeInput は、flow の resume の引数（--input <選択肢> <外部の run の ID>）から、返した選択肢を取り出す。
func resumeInput(cmd []string) string {
	for i, a := range cmd {
		if a == "--input" && i+1 < len(cmd) {
			return cmd[i+1]
		}
	}
	return ""
}
