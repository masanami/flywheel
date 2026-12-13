package core

// このファイルは、フローの複製（画面の複製の API）の規則を持つ。
//
// core は YAML を読まず、複製そのものも行わない。複製（置き場・内部の名前・表示名・派生元の記録の決め方を含む）は同じ実行ファイルの
// `flow copy --json`（internal/flow の側）で、起動は IF（FlowCopier。internal/invoker が実装し、internal/cli が組み立てて渡す）を通す。
// ここでは、複製した後の作業ログ（元と先の名前）と、複製で書いたフォルダーだけのコミット（push しない）を持つ。
// 委譲先の宣言（connectors.json）は変えない。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// FlowCopyAttestationTarget はフローの複製の本人確認の対象。
const FlowCopyAttestationTarget = "flow_copy"

// ActivityActionFlowCopy は作業ログ（entity=flow）の action。
const ActivityActionFlowCopy = "flow_copy"

// flowActivityEntityID は作業ログの entity=flow の entity_id（置き場 .flywheel/flows 全体。表示形は ".flywheel/flows"）。
const flowActivityEntityID = 1

// flowCopyCommitTimeout は複製したフォルダーのコミットの期限（フックや署名で git が止まっても返すため）。
const flowCopyCommitTimeout = 60 * time.Second

// ErrFlowCopyFailed は、フローを複製できなかったこと（複製の口の失敗。元が無い・複製できない元の誤りは ErrNotFound・ErrValidation）。
var ErrFlowCopyFailed = errors.New("core: the flow could not be copied")

// flowCopyLocks は、同じワークスペースの複製（複製・作業ログ・コミット）を 1 つずつにする鍵（ワークスペースの絶対パスごと）。
// 画面からの複製は 1 回ずつ別のプロセス（flow copy --json）で動くので、同時に押された複製の番号の重なりを防ぐのはこの鍵で、
// あわせて、複製のコミットどうしが Git の index の鍵で失敗しないようにする。
var flowCopyLocks sync.Map

// flowCopyTimeoutSec は複製のコマンド 1 回の上限（秒）。
const flowCopyTimeoutSec = 300

// flow copy --json が失敗したときの、失敗の種類（標準出力の error.kind）。
const (
	FlowCopyFailureSourceMissing = "source_missing"
	FlowCopyFailureRefused       = "refused"
)

// FlowCopyOutput は複製のコマンド 1 回の結果。Result が succeeded のときだけ Name 以下が入る。失敗のとき ErrorSummary は
// 複製の口が返した理由で、FailureKind は元が無い（source_missing）・元が複製できない（refused）・そのほか（空）の別。
// SourceName は実際に複製した元の定義の内部の名前（主の AI が codex のワークスペースでは、頼まれた名前と違うことがある）。
// PromptsCopied は写したプロンプトの本数（サブエージェントの控えは数えない）。
type FlowCopyOutput struct {
	Result        RunResult
	ErrorSummary  string
	FailureKind   string
	Name          string
	DisplayName   string
	SourceName    string
	PromptsCopied int
}

// FlowCopier は core が定義する、フローを複製する口の起動の IF（internal/invoker.Launcher が実装する）。
// in.Command は `<自分の実行ファイル> flow copy --workspace <ws> --json <名前>`。終了コードが 0 で標準出力が複製の結果の JSON として
// 読めれば succeeded。複製できなければコマンドは何も書かずに終わり、失敗の種類と理由を返す。
type FlowCopier interface {
	CopyFlow(ctx context.Context, in ContractLaunchInput) (FlowCopyOutput, error)
}

// FlowCopyResult は CopyFlow の結果。Commit はワークスペースの Git へのコミットの結果（失敗しても複製したファイルは残る）。
type FlowCopyResult struct {
	// Source は実際に複製した元の定義の内部の名前（Requested は頼まれた名前。同じなら空）。
	Source        string
	Requested     string
	Name          string
	DisplayName   string
	PromptsCopied int
	Commit        BackupResult
}

// CopyFlow はフロー source をこのワークスペースのカスタムへ複製し（元がシステムでもカスタムでも同じ）、作業ログに元と先の
// 内部の名前を残し、複製で書いたフォルダーだけをワークスペースの Git にコミットする（push しない）。本人確認の対象は
// FlowCopyAttestationTarget。複製できなければ何も書かない。作業ログを書けなければ、書いたフォルダーを消して誤りを返す。
// コミットできなくても複製したファイルは残し、Commit に出る。git が nil のときは、コミットできなかった結果を返す。
func (s *Store) CopyFlow(ctx context.Context, copier FlowCopier, git WorkspaceGit, source string, att Attestation) (*FlowCopyResult, error) {
	if !attestationPermits(att, FlowCopyAttestationTarget, actionFlowCopy) {
		return nil, ErrVerificationRejected
	}
	if copier == nil {
		return nil, fmt.Errorf("%w: no copier", ErrFlowCopyFailed)
	}
	if !flowOperationNamePattern.MatchString(source) {
		return nil, fmt.Errorf("%w: フローの名前 %q は使えません", ErrValidation, source)
	}
	if s.flowExecutable == "" {
		return nil, fmt.Errorf("%w: the executable path for copying flows is not set", ErrFlowCopyFailed)
	}

	v, _ := flowCopyLocks.LoadOrStore(filepath.Clean(s.workspace), &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	// 複製を始めたら、呼び出し元の打ち切り（画面を閉じて要求が切れた等）で止めない。止めると、複製したフォルダーが
	// 作業ログもコミットも無いまま残りうる。複製のコマンドには TimeoutSec の上限がある。
	ctx = context.WithoutCancel(ctx)
	command := []string{s.flowExecutable, "flow", "copy", "--workspace", s.workspace, "--json", source}
	out, err := copier.CopyFlow(ctx, ContractLaunchInput{Workspace: s.workspace, WorkDir: s.workspace, Command: command, TimeoutSec: flowCopyTimeoutSec})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFlowCopyFailed, err)
	}
	if out.Result != RunResultSucceeded {
		switch out.FailureKind {
		case FlowCopyFailureSourceMissing:
			return nil, fmt.Errorf("%w: %s", ErrNotFound, out.ErrorSummary)
		case FlowCopyFailureRefused:
			return nil, fmt.Errorf("%w: %s", ErrValidation, out.ErrorSummary)
		}
		return nil, fmt.Errorf("%w: flow copy %s: %s", ErrFlowCopyFailed, out.Result, out.ErrorSummary)
	}
	if !flowOperationNamePattern.MatchString(out.Name) {
		return nil, fmt.Errorf("%w: the copier returned an invalid name %q", ErrFlowCopyFailed, out.Name)
	}
	// 実際に複製した元（頼まれた名前と違いうる）。返らなければ頼まれた名前。
	from, requested := out.SourceName, ""
	if from == "" || !flowOperationNamePattern.MatchString(from) {
		from = source
	}
	if from != source {
		requested = source
	}

	// 複製したフォルダーは、記録を書けなかったときだけ消す（置き場の下の、いま作った名前のフォルダーに限る）。
	folder := filepath.Join(s.workspace, ".flywheel", "flows", out.Name)
	err = s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionFlowCopy, ""); err != nil {
			return err
		}
		after := map[string]any{"from": from, "to": out.Name, "display_name": out.DisplayName, "prompts_copied": out.PromptsCopied}
		if requested != "" {
			after["requested"] = requested
		}
		att.addRelayTo(after)
		return rec.record("flow", flowActivityEntityID, ActivityActionFlowCopy, nil, after)
	})
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(folder))
	}

	// ctx は上で呼び出し元の打ち切りから切り離してある。コミットには別に期限を付ける。
	cctx, cancel := context.WithTimeout(ctx, flowCopyCommitTimeout)
	defer cancel()
	commit := commitSettingsFile(cctx, git, s.workspace, folder, "chore(flywheel): flow copy "+from+" "+out.Name)
	return &FlowCopyResult{Source: from, Requested: requested, Name: out.Name, DisplayName: out.DisplayName, PromptsCopied: out.PromptsCopied, Commit: commit}, nil
}
