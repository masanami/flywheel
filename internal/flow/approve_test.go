package flow

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deviationRun は、実装が逸脱を返して design-deviation の関門で待つ実行を作る。
func deviationRun(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t, "5.3.0")
	f.respond(2, claudeStructured(map[string]any{"outcome": "deviation", "pr_title": "feat: add the widget", "summary": "stopped",
		"behaviors": []map[string]string{}, "unverified": []string{}, "cross_repo_attestation": "", "deviation_report": "範囲を超える"}, 1.0))
	d, errOut, code := f.start()
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d\n%s", code, errOut)
	}
	id := *d.RunID
	w := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	ra := w.RequestedAction
	if ra == nil || ra.Kind != "approve" || ra.ResolvableBy != "terminal" {
		t.Fatalf("requested_action = %+v (%s)", ra, w.Summary)
	}
	if !strings.Contains(ra.Text, "flywheel flow approve --workspace <workspace> --unit main --input <follow-decision|abort> [--note <text>] "+id) {
		t.Fatalf("the text does not say how to resolve the gate: %s", ra.Text)
	}
	return f, id
}

func (f *fixture) eventsSize(id string) int64 {
	f.t.Helper()
	fi, err := os.Stat(filepath.Join(runsDir(f.ws), id, "events.jsonl"))
	if err != nil {
		f.t.Fatal(err)
	}
	return fi.Size()
}

func confirmAs(user string) func(string, string) (string, error) {
	return func(string, string) (string, error) { return user, nil }
}

// 本人確認に通らなければ、何も記録しない。
func TestApproveWithoutConfirmationRecordsNothing(t *testing.T) {
	t.Parallel()
	f, id := deviationRun(t)
	before := f.eventsSize(id)
	env, out, _ := f.env()
	denied := errors.New("no terminal")
	var summary, expected string
	code, err := Approve(env, ApproveOptions{ID: id, Unit: "main", Input: "abort", HasInput: true,
		Confirm: func(s, e string) (string, error) { summary, expected = s, e; return "", denied }})
	if !errors.Is(err, denied) || code == ExitOK || out.String() != "" {
		t.Fatalf("code = %d err = %v out = %s", code, err, out)
	}
	if expected != id || !strings.Contains(summary, "design-deviation") || !strings.Contains(summary, "abort") {
		t.Errorf("confirm got summary %q expected %q", summary, expected)
	}
	if f.eventsSize(id) != before {
		t.Error("a refused approval changed the record")
	}
}

// 端末で本人確認した承認は関門を解き、委譲を始めたときの権限モードと目印で先へ進める。
func TestApproveFromATerminalResolvesTheDeviationGate(t *testing.T) {
	t.Parallel()
	f, id := deviationRun(t)
	f.respond(3, claudeStructured(map[string]any{"outcome": "deviation", "summary": "again", "deviation_report": "again"}, 0.1))
	env, out, errb := f.env()
	code, err := Approve(env, ApproveOptions{ID: id, Unit: "main", Input: "follow-decision", HasInput: true, Note: "決定に従う", HasNote: true, Confirm: confirmAs("owner")})
	if err != nil || code != ExitOK {
		t.Fatalf("code = %d err = %v\n%s", code, err, errb)
	}
	if d := decodeDoc(t, out.String()); d.RunID == nil || *d.RunID != id {
		t.Fatalf("doc = %+v", d)
	}
	f.waitRunnerExit(id)
	// fix が新しい逸脱を返して開き直した保留は、最初の実装の報告を引きずらない。
	current := f.status(id).RequestedAction
	if current == nil || !strings.Contains(current.Text, "again") || strings.Contains(current.Text, "範囲を超える") {
		t.Fatalf("reopened decision request = %+v", current)
	}
	g := f.load(id).Unit(mainUnit).Gates[0]
	if g.Gate != "design-deviation" || g.Resolution == nil || g.Resolution.Actor != "approve" || g.Resolution.Channel != "tty" || g.Resolution.User != "owner" || g.Resolution.Note != "決定に従う" {
		t.Fatalf("gate = %+v resolution = %+v", g, g.Resolution)
	}
	argv, err := os.ReadFile(filepath.Join(f.fdir, "calls", "3.argv"))
	if err != nil {
		t.Fatalf("the fix step did not start: %v", err)
	}
	if !strings.Contains(strings.ReplaceAll(string(argv), "\n", " "), "--permission-mode auto") {
		t.Errorf("the continued run lost the permission mode: %s", argv)
	}
}

// 起動の設定の記録が無い実行（この版より前に始めた実行）は、権限モードを指定しなければ断る。
func TestApproveWithoutRecordedPermissionModeAsksForIt(t *testing.T) {
	t.Parallel()
	f, id := deviationRun(t)
	if err := os.Remove(filepath.Join(runsDir(f.ws), id, launchFile)); err != nil {
		t.Fatal(err)
	}
	before := f.eventsSize(id)
	env, _, errb := f.env()
	code, err := Approve(env, ApproveOptions{ID: id, Input: "abort", HasInput: true, Confirm: confirmAs("owner")})
	if err != nil || code == ExitOK || !strings.Contains(errb.String(), "--permission-mode") || f.eventsSize(id) != before {
		t.Fatalf("code = %d err = %v stderr = %s", code, err, errb)
	}
	env, _, errb = f.env()
	code, err = Approve(env, ApproveOptions{ID: id, Input: "abort", HasInput: true, PermissionMode: "auto", Confirm: confirmAs("owner")})
	if err != nil || code != ExitOK {
		t.Fatalf("code = %d err = %v stderr = %s", code, err, errb)
	}
}

// オーナーの保留への回答は、添え書きが要る選択肢でも、添え書きが無ければ回答の出どころを添え書きにして解く。
func TestOwnerAnswerResolvesTheDeviationGateWithoutANote(t *testing.T) {
	t.Parallel()
	f, id := deviationRun(t)
	f.respond(3, claudeStructured(map[string]any{"outcome": "deviation", "summary": "again", "deviation_report": "again"}, 0.1))
	env, out, errb := f.env()
	code := ApproveByOwnerAnswer(env, ApproveOptions{ID: id, PermissionMode: "auto", DelegatedRun: "R-9"},
		OwnerAnswer{HoldID: "H-3", Input: "follow-decision", By: "owner", RaisedAt: time.Now()})
	if code != ExitOK {
		t.Fatalf("code = %d\n%s", code, errb)
	}
	decodeDoc(t, out.String())
	f.waitRunnerExit(id)
	r := f.load(id).Unit(mainUnit).Gates[0].Resolution
	if r == nil || r.Actor != "approve" || r.Channel != "owner-hold" || r.Outcome != "follow-decision" || !strings.Contains(r.Note, "H-3") {
		t.Fatalf("resolution = %+v", r)
	}
}

// 保留を立てた後に開いた関門は、オーナーが見ていないので解かない。契約の JSON を出して 0 で終わる。
func TestOwnerAnswerDoesNotResolveAGateOpenedAfterTheHold(t *testing.T) {
	t.Parallel()
	f, id := deviationRun(t)
	before := f.eventsSize(id)
	env, out, _ := f.env()
	code := ApproveByOwnerAnswer(env, ApproveOptions{ID: id, PermissionMode: "auto", DelegatedRun: "R-9"},
		OwnerAnswer{HoldID: "H-3", Input: "abort", By: "owner", RaisedAt: time.Now().Add(-time.Hour)})
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.State != "waiting" || !strings.Contains(d.Summary, "H-3") || f.eventsSize(id) != before {
		t.Fatalf("code = %d doc = %+v", code, d)
	}
}

// オーナーの保留への回答は、人が決める関門（ターミナルで答える関門）だけを解く。
func TestOwnerAnswerDoesNotResolveAReviewGate(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	before := f.eventsSize(id)
	env, out, _ := f.env()
	code := ApproveByOwnerAnswer(env, ApproveOptions{ID: id, PermissionMode: "auto", DelegatedRun: "R-9"},
		OwnerAnswer{HoldID: "H-3", Input: "respond", By: "owner", RaisedAt: time.Now()})
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.State != "waiting" || f.eventsSize(id) != before {
		t.Fatalf("code = %d doc = %+v", code, d)
	}
}
