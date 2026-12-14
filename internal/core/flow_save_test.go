package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// フローの保存（実ストア・偽の保存の口・偽の WorkspaceGit）。YAML の書き換えと検査は `flow save`（internal/flow）、実物の Git・HTTP は internal/cli の試験が持つ。
// ここは core の規則: 失敗の写像（拒む＝ErrValidation・検査＝ErrValidation を包む型・競合＝ErrConflict）・作業ログ 1 件・コミットの対象とメッセージ・
// 作業ログの失敗でファイルを戻してコミットしないこと。

type fakeSaver struct {
	calls []ContractLaunchInput
	out   FlowSaveOutput
}

func (f *fakeSaver) SaveFlow(_ context.Context, in ContractLaunchInput) (FlowSaveOutput, error) {
	f.calls = append(f.calls, in)
	return f.out, nil
}

func saveAtt(t *testing.T) Attestation {
	t.Helper()
	att, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "", FlowSaveAttestationTarget)
	if err != nil {
		t.Fatal(err)
	}
	return att
}

func TestSaveFlow_MapsFailures(t *testing.T) {
	s := newFlowCopyStore(t)
	in := FlowSaveInput{Version: "v"}
	for _, c := range []struct {
		kind string
		is   error
	}{{FlowSaveFailureRefused, ErrValidation}, {FlowSaveFailureConflict, ErrConflict}, {FlowSaveFailureProblems, ErrValidation}, {"", ErrFlowSaveFailed}} {
		sv := &fakeSaver{out: FlowSaveOutput{Result: RunResultErrored, FailureKind: c.kind, ErrorSummary: "x", Problems: []FlowProblem{{File: "a.yaml", Message: "m"}}}}
		g := &fakeWorkspaceGit{changed: true, sha: "abc"}
		_, err := s.SaveFlow(context.Background(), sv, g, "mine", in, saveAtt(t))
		if !errors.Is(err, c.is) {
			t.Errorf("%q: err = %v, want %v", c.kind, err, c.is)
		}
		if c.kind == FlowSaveFailureProblems {
			var fve *FlowValidationError
			if !errors.As(err, &fve) || len(fve.Problems) != 1 || fve.Problems[0].File != "a.yaml" {
				t.Errorf("problems = %v", err)
			}
		}
		if len(flowCopyActivities(t, s)) != 0 || len(g.commitPath) != 0 {
			t.Errorf("%q: a failed save logged or committed", c.kind)
		}
	}
}

func TestSaveFlow_SendsTheInputLogsOnceAndCommitsOnlyTheWrittenFiles(t *testing.T) {
	s := newFlowCopyStore(t)
	file := filepath.Join(s.Workspace(), ".flywheel", "flows", "mine", "prompts", "a.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	h1, h2 := "h1", "h2"
	b, a := "1", "2"
	sv := &fakeSaver{out: FlowSaveOutput{Result: RunResultSucceeded, Version: "v2", Files: []string{file}, Previous: []FlowSavedFile{{Path: file, Content: []byte("old")}},
		Changes: []FlowSaveChange{{Item: "x.prompt", Path: strPtrT(".flywheel/flows/mine/prompts/a.md"), Before: &h1, After: &h2}, {Item: "limits.rework", Before: &b, After: &a}}}}
	g := &fakeWorkspaceGit{changed: true, sha: "deadbeef"}
	steps := map[string]FlowSaveStepEdit{"x": {Prompt: strPtrT("SECRET-TEXT")}}
	res, err := s.SaveFlow(context.Background(), sv, g, "mine", FlowSaveInput{Version: "v1", Steps: steps}, saveAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sv.calls[0].Stdin), `"version":"v1"`) || sv.calls[0].Command[len(sv.calls[0].Command)-1] != "mine" {
		t.Errorf("call = %+v", sv.calls[0])
	}
	if res.Commit.Outcome != BackupCommitted || res.Version != "v2" || len(g.commitPath) != 1 || g.commitPath[0] != file ||
		g.commitMsg != "chore(flywheel): flow mine x.prompt limits.rework" {
		t.Errorf("res = %+v, paths = %v, msg = %q", res, g.commitPath, g.commitMsg)
	}
	acts := flowCopyActivities(t, s)
	if len(acts) != 1 || acts[0].Action != ActivityActionFlowEdit || acts[0].EntityID != "1" && acts[0].EntityID != ".flywheel/flows" {
		t.Fatalf("activities = %+v", acts)
	}
	raw, _ := json.Marshal(acts[0])
	if strings.Contains(string(raw), "SECRET-TEXT") || !strings.Contains(string(raw), `"limits.rework"`) || !strings.Contains(string(raw), "h2") {
		t.Errorf("entry = %s", raw)
	}
}

func TestSaveFlow_ALogFailureRestoresTheFilesAndDoesNotCommit(t *testing.T) {
	s := newFlowCopyStore(t)
	file := filepath.Join(t.TempDir(), "a.md")
	if err := os.WriteFile(file, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	sv := &fakeSaver{out: FlowSaveOutput{Result: RunResultSucceeded, Version: "v2", Files: []string{file}, Previous: []FlowSavedFile{{Path: file, Content: []byte("old")}},
		Changes: []FlowSaveChange{{Item: "limits.rework"}}}}
	g := &fakeWorkspaceGit{changed: true, sha: "deadbeef"}
	// ストアを閉じておくと、作業ログの書き込みが失敗する（保存の口は偽なので、閉じた後でも呼べる）。
	att := saveAtt(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// 作業ログの失敗は内部の誤り（API では 500）。本文・対象の誤り（ErrValidation）や競合に写らない。
	if _, err := s.SaveFlow(context.Background(), sv, g, "mine", FlowSaveInput{Version: "v1"}, att); !errors.Is(err, ErrFlowSaveFailed) || errors.Is(err, ErrValidation) || errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrFlowSaveFailed", err)
	}
	if got, _ := os.ReadFile(file); string(got) != "old" || len(g.commitPath) != 0 {
		t.Errorf("file = %q, commits = %v", got, g.commitPath)
	}
}

func strPtrT(s string) *string { return &s }
