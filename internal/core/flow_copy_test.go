package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// フローの複製（実ストア・偽の複製の口・偽の WorkspaceGit）。複製そのものは `flow copy`（internal/flow）、Git の実物のコミットと HTTP は
// internal/cli の試験が持つ。ここは core の規則: 本人確認・作業ログ（元と先の名前）・コミットの対象と失敗の扱い・誤りの分類。

// fakeCopier は、複製の口の偽。呼ばれた入力を覚え、置き場にフォルダーを作って結果を返す（fail があれば何も作らずにそれを返す）。
type fakeCopier struct {
	calls      []ContractLaunchInput
	name       string
	display    string
	sourceName string
	prompts    int
	fail       *FlowCopyOutput
	err        error
	// onCopy があれば、複製の前に呼ぶ（呼び出し元の打ち切りを複製の途中に起こすため）。ctxErr は、その後の ctx の誤り。
	onCopy func()
	ctxErr error
}

func (f *fakeCopier) CopyFlow(ctx context.Context, in ContractLaunchInput) (FlowCopyOutput, error) {
	f.calls = append(f.calls, in)
	if f.onCopy != nil {
		f.onCopy()
	}
	f.ctxErr = ctx.Err()
	if f.err != nil {
		return FlowCopyOutput{}, f.err
	}
	if f.fail != nil {
		return *f.fail, nil
	}
	dir := filepath.Join(in.Workspace, ".flywheel", "flows", f.name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return FlowCopyOutput{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "flow.yaml"), []byte("id: "+f.name+"\n"), 0o644); err != nil {
		return FlowCopyOutput{}, err
	}
	return FlowCopyOutput{Result: RunResultSucceeded, Name: f.name, DisplayName: f.display, SourceName: f.sourceName, PromptsCopied: f.prompts}, nil
}

func flowCopyAtt(t *testing.T) Attestation {
	t.Helper()
	att, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "", FlowCopyAttestationTarget)
	if err != nil {
		t.Fatal(err)
	}
	return att
}

func newFlowCopyStore(t *testing.T) *Store {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	s.SetFlowExecutable("/opt/flywheel/bin/flywheel")
	return s
}

func flowCopyActivities(t *testing.T, s *Store) []Activity {
	t.Helper()
	all, err := s.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []Activity
	for _, a := range all {
		if a.Entity == "flow" {
			out = append(out, a)
		}
	}
	return out
}

// AC-efc9f9cb: 複製の後、作業ログに元と先のフローの内部の名前（と表示名・プロンプトの本数）が残る。経路は ui。
// AC-0eb8d426・AC-b8cb0cc3: コミットの対象は複製で書いたフォルダーだけ（パス指定）で、コミットの口以外は何もしない（push の口は IF に無い）。
func TestCopyFlow_RecordsSourceAndTargetAndCommitsOnlyTheFolder(t *testing.T) {
	t.Parallel()
	s := newFlowCopyStore(t)
	c := &fakeCopier{name: "base-copy", display: "基本 のコピー", prompts: 3}
	g := &fakeWorkspaceGit{changed: true, sha: "deadbeef"}
	res, err := s.CopyFlow(context.Background(), c, g, "base", flowCopyAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != "base" || res.Name != "base-copy" || res.DisplayName != "基本 のコピー" || res.PromptsCopied != 3 {
		t.Errorf("result = %+v", res)
	}
	if res.Commit.Outcome != BackupCommitted || res.Commit.Commit != "deadbeef" {
		t.Errorf("commit = %+v", res.Commit)
	}
	folder := filepath.Join(s.Workspace(), ".flywheel", "flows", "base-copy")
	if len(g.commitPath) != 1 || g.commitPath[0] != folder {
		t.Errorf("committed paths = %v, want only %s", g.commitPath, folder)
	}
	if !strings.Contains(g.commitMsg, "base") || !strings.Contains(g.commitMsg, "base-copy") {
		t.Errorf("commit message = %q", g.commitMsg)
	}
	wantCmd := []string{"/opt/flywheel/bin/flywheel", "flow", "copy", "--workspace", s.Workspace(), "--json", "base"}
	if len(c.calls) != 1 || !slices.Equal(c.calls[0].Command, wantCmd) || c.calls[0].Workspace != s.Workspace() || c.calls[0].TimeoutSec <= 0 {
		t.Errorf("copier calls = %+v, want the command %v", c.calls, wantCmd)
	}

	acts := flowCopyActivities(t, s)
	if len(acts) != 1 {
		t.Fatalf("flow activities = %+v", acts)
	}
	a := acts[0]
	if a.Action != ActivityActionFlowCopy || a.Channel != "ui" || a.Verification != "none" || a.Actor != "alice" {
		t.Errorf("activity = %+v", a)
	}
	var after map[string]any
	if err := json.Unmarshal(a.After, &after); err != nil {
		t.Fatal(err)
	}
	if after["from"] != "base" || after["to"] != "base-copy" || after["display_name"] != "基本 のコピー" || after["prompts_copied"] != float64(3) || after["requested"] != nil {
		t.Errorf("after = %v", after)
	}
}

// 本人確認が複製のものでない（対象が違う）・経路が許されない要求は、複製の口を呼ばず、何も書かない。
func TestCopyFlow_RejectsAnAttestationThatIsNotForCopying(t *testing.T) {
	t.Parallel()
	s := newFlowCopyStore(t)
	c := &fakeCopier{name: "base-copy", display: "x"}
	other, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "", SettingsAttestationTarget)
	if err != nil {
		t.Fatal(err)
	}
	for name, att := range map[string]Attestation{"別の対象": other, "本人確認なし": {}} {
		if _, err := s.CopyFlow(context.Background(), c, &fakeWorkspaceGit{}, "base", att); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("%s: err = %v, want ErrVerificationRejected", name, err)
		}
	}
	if len(c.calls) != 0 || len(flowCopyActivities(t, s)) != 0 {
		t.Errorf("something was done: calls %v activities %v", c.calls, flowCopyActivities(t, s))
	}
}

// AC-67a10413: コミットできなかったとき（フックの拒否・途中の状態）、複製したファイルは残り、結果の Commit が failed で理由を持つ。作業ログは残る。
func TestCopyFlow_KeepsTheCopyWhenTheCommitFails(t *testing.T) {
	t.Parallel()
	for name, g := range map[string]*fakeWorkspaceGit{
		"フックが拒む":     {changed: true, commitErr: errors.New("hook rejected")},
		"rebase の途中": {changed: true, interrupted: "rebase in progress"},
		"git が無い":    nil,
	} {
		s := newFlowCopyStore(t)
		c := &fakeCopier{name: "base-copy", display: "基本 のコピー"}
		var git WorkspaceGit
		if g != nil {
			git = g
		}
		res, err := s.CopyFlow(context.Background(), c, git, "base", flowCopyAtt(t))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.Commit.Outcome != BackupFailed || res.Commit.Detail == "" {
			t.Errorf("%s: commit = %+v, want failed with a reason", name, res.Commit)
		}
		if _, err := os.Stat(filepath.Join(s.Workspace(), ".flywheel", "flows", "base-copy", "flow.yaml")); err != nil {
			t.Errorf("%s: the copied file was removed: %v", name, err)
		}
		if len(flowCopyActivities(t, s)) != 1 {
			t.Errorf("%s: activities = %v", name, flowCopyActivities(t, s))
		}
	}
}

// 作業ログを書けなかったとき（ストアが閉じている等）は、書いたフォルダーを消して誤りを返す（記録の無い複製を残さない）。
func TestCopyFlow_RemovesTheFolderWhenTheActivityCannotBeRecorded(t *testing.T) {
	t.Parallel()
	s := newFlowCopyStore(t)
	c := &fakeCopier{name: "base-copy", display: "x"}
	// 作業ログの書き込みの失敗は、閉じたストアで起こす。
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CopyFlow(context.Background(), c, &fakeWorkspaceGit{changed: true}, "base", flowCopyAtt(t)); err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(filepath.Join(s.Workspace(), ".flywheel", "flows", "base-copy")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder was left behind: %v", err)
	}
}

// 複製の口の失敗は、元が無ければ ErrNotFound・複製できない元なら ErrValidation・それ以外は ErrFlowCopyFailed にして、口が返した理由を残す。
// どれも作業ログを書かず、コミットしない。
func TestCopyFlow_ClassifiesTheCopiersFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		c    *fakeCopier
		want error
	}{
		"元が無い":      {&fakeCopier{fail: &FlowCopyOutput{Result: RunResultErrored, FailureKind: FlowCopyFailureSourceMissing, ErrorSummary: "reason-a"}}, ErrNotFound},
		"複製できない元":   {&fakeCopier{fail: &FlowCopyOutput{Result: RunResultErrored, FailureKind: FlowCopyFailureRefused, ErrorSummary: "reason-a"}}, ErrValidation},
		"そのほかの失敗":   {&fakeCopier{fail: &FlowCopyOutput{Result: RunResultErrored, ErrorSummary: "reason-a"}}, ErrFlowCopyFailed},
		"起動できない":    {&fakeCopier{fail: &FlowCopyOutput{Result: RunResultLaunchFailed, ErrorSummary: "reason-a"}}, ErrFlowCopyFailed},
		"結果を読めない":   {&fakeCopier{fail: &FlowCopyOutput{Result: RunResultMalformed, ErrorSummary: "reason-a"}}, ErrFlowCopyFailed},
		"口がエラーを返した": {&fakeCopier{err: errors.New("reason-a")}, ErrFlowCopyFailed},
	} {
		s := newFlowCopyStore(t)
		g := &fakeWorkspaceGit{changed: true}
		_, err := s.CopyFlow(context.Background(), tc.c, g, "base", flowCopyAtt(t))
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
		if err != nil && !strings.Contains(err.Error(), "reason-a") {
			t.Errorf("%s: the reason was dropped: %v", name, err)
		}
		if len(g.calls) != 0 || len(flowCopyActivities(t, s)) != 0 {
			t.Errorf("%s: git %v activities %v", name, g.calls, flowCopyActivities(t, s))
		}
	}
	s := newFlowCopyStore(t)
	if _, err := s.CopyFlow(context.Background(), nil, nil, "base", flowCopyAtt(t)); !errors.Is(err, ErrFlowCopyFailed) {
		t.Errorf("no copier: %v", err)
	}
	c := &fakeCopier{name: "x"}
	if _, err := s.CopyFlow(context.Background(), c, nil, "../evil", flowCopyAtt(t)); !errors.Is(err, ErrValidation) || len(c.calls) != 0 {
		t.Errorf("bad name: %v calls %v", err, c.calls)
	}
	// 実行ファイルのパスが無ければ起動しない。
	s2 := newStoreForTest(t)
	fixedActor(t, "alice")
	c2 := &fakeCopier{name: "x", display: "x"}
	if _, err := s2.CopyFlow(context.Background(), c2, nil, "base", flowCopyAtt(t)); !errors.Is(err, ErrFlowCopyFailed) || len(c2.calls) != 0 {
		t.Errorf("no executable: %v calls %v", err, c2.calls)
	}
}

// 実際に複製した元（主の AI が codex のとき、組み込みの ticket は ticket-codex）が頼まれた名前と違うとき、作業ログの from と結果の Source は
// 実際の元で、頼まれた名前は requested に残る。コミットのメッセージも実際の元。
func TestCopyFlow_RecordsTheDefinitionActuallyCopied(t *testing.T) {
	t.Parallel()
	s := newFlowCopyStore(t)
	c := &fakeCopier{name: "ticket-codex-copy", display: "標準 のコピー", sourceName: "ticket-codex", prompts: 2}
	g := &fakeWorkspaceGit{changed: true, sha: "cafe"}
	res, err := s.CopyFlow(context.Background(), c, g, "ticket", flowCopyAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != "ticket-codex" || res.Requested != "ticket" {
		t.Errorf("result = %+v", res)
	}
	acts := flowCopyActivities(t, s)
	if len(acts) != 1 {
		t.Fatalf("activities = %+v", acts)
	}
	var after map[string]any
	if err := json.Unmarshal(acts[0].After, &after); err != nil {
		t.Fatal(err)
	}
	if after["from"] != "ticket-codex" || after["requested"] != "ticket" || after["to"] != "ticket-codex-copy" {
		t.Errorf("after = %v", after)
	}
	if !strings.Contains(g.commitMsg, "ticket-codex") {
		t.Errorf("commit message = %q", g.commitMsg)
	}
}

// 複製の途中で呼び出し元が打ち切っても（画面を閉じて要求が切れた等）、複製の口へ渡す ctx は打ち切られず、
// 作業ログとコミットまで済ませる（複製したフォルダーが作業ログもコミットも無いまま残らない）。
func TestCopyFlow_FinishesTheLogAndTheCommitWhenTheCallerGoesAway(t *testing.T) {
	t.Parallel()
	s := newFlowCopyStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &fakeCopier{name: "base-copy", display: "基本 のコピー", onCopy: cancel}
	g := &fakeWorkspaceGit{changed: true, sha: "deadbeef"}
	res, err := s.CopyFlow(ctx, c, g, "base", flowCopyAtt(t))
	if err != nil {
		t.Fatal(err)
	}
	if c.ctxErr != nil {
		t.Errorf("the copier's ctx was cancelled: %v", c.ctxErr)
	}
	if res.Commit.Outcome != BackupCommitted {
		t.Errorf("commit = %+v", res.Commit)
	}
	if acts := flowCopyActivities(t, s); len(acts) != 1 {
		t.Errorf("flow activities = %+v, want 1", acts)
	}
	if _, err := os.Stat(filepath.Join(s.Workspace(), ".flywheel", "flows", "base-copy")); err != nil {
		t.Errorf("the copied folder is gone: %v", err)
	}
}
