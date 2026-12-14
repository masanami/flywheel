package core

// このファイルは、フローの保存（画面の保存の API）の規則を持つ。
//
// core は YAML を読まず、書き換えも検査も行わない。それは同じ実行ファイルの `flow save <名前>`（internal/flow の側）が、標準入力の
// JSON を読んで行う。起動は IF（FlowSaver。internal/invoker が実装し、internal/cli が組み立てて渡す）を通す。
// ここでは、保存の可否の写像（拒む・検査を通らない・競合）、作業ログ 1 件、書いたファイルだけのコミット（push しない）を持つ。
//
// バージョンの照合は flow save が、フォルダーの鍵（flock）の中で行う（読んだバージョンを入力に載せて渡す）。照合と書き込みの間に
// 別の保存が入らないようにするため。core は、その結果の競合を ErrConflict へ写す。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FlowSaveAttestationTarget はフローの保存の本人確認の対象。
const FlowSaveAttestationTarget = "flow_save"

// ActivityActionFlowEdit は作業ログ（entity=flow）の action（フローの保存）。
const ActivityActionFlowEdit = "flow_edit"

// flowSaveTimeoutSec は保存のコマンド 1 回の上限（秒。検査は一時の場所への展開を含む）。
const flowSaveTimeoutSec = 300

// flowSaveCommitTimeout は保存したファイルのコミットの期限。
const flowSaveCommitTimeout = 60 * time.Second

// flow save が失敗したときの、失敗の種類（終了コード 4・5・6 を invoker が写す）。
const (
	FlowSaveFailureRefused  = "refused"  // 本文・対象が保存の規則に合わない（並びの変更・システム・1 ファイルの定義・シンボリックリンクなど）
	FlowSaveFailureProblems = "problems" // 保存後の定義が検査を通らない
	FlowSaveFailureConflict = "conflict" // 送られたバージョンがいまの定義と違う
)

// ErrFlowSaveFailed は、フローを保存できなかったこと（保存の口の失敗・作業ログの失敗。本文・対象の誤りは ErrValidation、競合は ErrConflict）。
var ErrFlowSaveFailed = errors.New("core: the flow could not be saved")

// FlowValidationError は、保存した後の定義が検査を通らないこと。ErrValidation を包み（errors.Is が成り立つ）、誤りの一覧を持つ
// （errors.As で取り出す）。
type FlowValidationError struct {
	Problems []FlowProblem
	Message  string
}

func (e *FlowValidationError) Error() string { return ErrValidation.Error() + ": " + e.Message }
func (e *FlowValidationError) Unwrap() error { return ErrValidation }

// FlowSaveStepEdit はステップ 1 つの直し。nil の欄は直さない。
type FlowSaveStepEdit struct {
	Prompt    *string  `json:"prompt,omitempty"`
	BudgetUSD *float64 `json:"budget_usd,omitempty"`
	Timeout   *string  `json:"timeout,omitempty"`
}

// FlowSaveInput は保存の入力。Version は読んだときの定義のバージョン（flow show の definition_version）。
type FlowSaveInput struct {
	Version string                      `json:"version"`
	Steps   map[string]FlowSaveStepEdit `json:"steps"`
	Limits  map[string]float64          `json:"limits"`
}

// FlowSaveChange は変えた項目 1 つ。Item は <ステップ>.prompt・<ステップ>.budget_usd・<ステップ>.timeout・limits.<名前>。
// プロンプトは Path（ワークスペースからの相対パス）と、Before・After に中身の sha256（全文は持たない）。
type FlowSaveChange struct {
	Item   string  `json:"item"`
	Path   *string `json:"path"`
	Before *string `json:"before"`
	After  *string `json:"after"`
}

// FlowSavedFile は保存で書き換えたファイル 1 つの、書き換え前の中身。
type FlowSavedFile struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	// Written は書いた中身の sha256。戻すとき、いまの中身がこれと違えば（別の保存が後から入った）戻さない。空なら照合しない。
	Written string `json:"written_sha256"`
}

// FlowSaveOutput は保存のコマンド 1 回の結果。Result が succeeded のときだけ Unchanged 以下が入る。
// 失敗のとき ErrorSummary は理由、FailureKind は refused・problems・conflict・空（そのほか）の別で、problems のときだけ Problems が入る。
type FlowSaveOutput struct {
	Result       RunResult
	ErrorSummary string
	FailureKind  string
	Problems     []FlowProblem
	Unchanged    bool
	Version      string
	Changes      []FlowSaveChange
	Files        []string
	Previous     []FlowSavedFile
}

// FlowSaver は core が定義する、フローを保存する口の起動の IF（internal/invoker.Launcher が実装する）。
// in.Command は `<自分の実行ファイル> flow save --workspace <ws> <名前>`、in.Stdin は入力の JSON。
type FlowSaver interface {
	SaveFlow(ctx context.Context, in ContractLaunchInput) (FlowSaveOutput, error)
}

// FlowSaveResult は SaveFlow の結果。Commit はワークスペースの Git へのコミットの結果（失敗しても保存したファイルは残る）。
// Unchanged のとき、何も書かず、作業ログも残さず、Commit は unchanged。
type FlowSaveResult struct {
	Unchanged bool
	Version   string
	Changes   []FlowSaveChange
	Commit    BackupResult
}

// SaveFlow はワークスペースのフォルダーの形のフロー name の、プロンプトと上限だけを直して保存する。送られたバージョンがいまの定義と
// 違えば何も書かずに ErrConflict、本文・対象が規則に合わない・保存した後の定義が検査を通らないときは何も書かずに ErrValidation
// （検査のときは *FlowValidationError）。書けたら作業ログに 1 件残し（書けなければ書いたファイルを前の中身へ戻して誤りを返す）、
// 書いたファイルだけをワークスペースの Git にコミットする（push しない。コミットできなくてもファイルは残り、Commit に出る）。
func (s *Store) SaveFlow(ctx context.Context, saver FlowSaver, git WorkspaceGit, name string, in FlowSaveInput, att Attestation) (*FlowSaveResult, error) {
	if !attestationPermits(att, FlowSaveAttestationTarget, actionFlowSave) {
		return nil, ErrVerificationRejected
	}
	if saver == nil {
		return nil, fmt.Errorf("%w: no saver", ErrFlowSaveFailed)
	}
	if !flowOperationNamePattern.MatchString(name) {
		return nil, fmt.Errorf("%w: フローの名前 %q は使えません", ErrValidation, name)
	}
	if s.flowExecutable == "" {
		return nil, fmt.Errorf("%w: the executable path for saving flows is not set", ErrFlowSaveFailed)
	}
	if in.Steps == nil {
		in.Steps = map[string]FlowSaveStepEdit{}
	}
	if in.Limits == nil {
		in.Limits = map[string]float64{}
	}
	stdin, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrValidation, err)
	}

	v, _ := flowCopyLocks.LoadOrStore(filepath.Clean(s.workspace), &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	// 保存を始めたら、呼び出し元の打ち切りで止めない（書いたファイルが作業ログもコミットも無いまま残るのを避ける）。
	ctx = context.WithoutCancel(ctx)
	command := []string{s.flowExecutable, "flow", "save", "--workspace", s.workspace, name}
	out, err := saver.SaveFlow(ctx, ContractLaunchInput{Workspace: s.workspace, WorkDir: s.workspace, Command: command, TimeoutSec: flowSaveTimeoutSec, Stdin: stdin})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFlowSaveFailed, err)
	}
	if out.Result != RunResultSucceeded {
		switch out.FailureKind {
		case FlowSaveFailureRefused:
			return nil, fmt.Errorf("%w: %s", ErrValidation, out.ErrorSummary)
		case FlowSaveFailureProblems:
			problems := out.Problems
			if problems == nil {
				problems = []FlowProblem{}
			}
			return nil, &FlowValidationError{Problems: problems, Message: out.ErrorSummary}
		case FlowSaveFailureConflict:
			return nil, fmt.Errorf("%w: %s", ErrConflict, out.ErrorSummary)
		}
		return nil, fmt.Errorf("%w: flow save %s: %s", ErrFlowSaveFailed, out.Result, out.ErrorSummary)
	}
	changes := out.Changes
	if changes == nil {
		changes = []FlowSaveChange{}
	}
	if out.Unchanged || len(out.Files) == 0 {
		return &FlowSaveResult{Unchanged: true, Version: out.Version, Changes: changes, Commit: BackupResult{Outcome: BackupUnchanged}}, nil
	}

	// 作業ログを書けなかったときだけ、書いたファイルを前の中身へ戻す（コミットはまだしない）。
	before := map[string]any{"flow": name}
	after := map[string]any{"flow": name}
	items := make([]string, 0, len(changes))
	for _, c := range changes {
		items = append(items, c.Item)
		if c.Path != nil {
			before[c.Item] = map[string]any{"path": *c.Path, "sha256": optionalStr(c.Before)}
			after[c.Item] = map[string]any{"path": *c.Path, "sha256": optionalStr(c.After)}
			continue
		}
		before[c.Item], after[c.Item] = optionalStr(c.Before), optionalStr(c.After)
	}
	err = s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionFlowSave, ""); err != nil {
			return err
		}
		att.addRelayTo(after)
		return rec.record("flow", flowActivityEntityID, ActivityActionFlowEdit, before, after)
	})
	if err != nil {
		restoreErr := restoreSavedFiles(out.Previous)
		// 作業ログの失敗は内部の誤り（500）。ストアの種類の誤りに寄らないよう、元の誤りは文字にして包む。
		return nil, errors.Join(fmt.Errorf("%w: activity: %s", ErrFlowSaveFailed, err.Error()), restoreErr)
	}

	cctx, cancel := context.WithTimeout(ctx, flowSaveCommitTimeout)
	defer cancel()
	commit := commitWorkspacePaths(cctx, git, s.workspace, out.Files, "chore(flywheel): flow "+name+" "+strings.Join(items, " "))
	return &FlowSaveResult{Version: out.Version, Changes: changes, Commit: commit}, nil
}

func optionalStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// restoreSavedFiles は保存で書き換えたファイルを、書き換え前の中身へ戻す。
func restoreSavedFiles(prev []FlowSavedFile) error {
	var errs []error
	for _, f := range prev {
		if cur, err := os.ReadFile(f.Path); f.Written != "" && err == nil {
			sum := sha256.Sum256(cur)
			if hex.EncodeToString(sum[:]) != f.Written {
				continue
			}
		}
		mode := fs.FileMode(0o644)
		if info, err := os.Stat(f.Path); err == nil {
			mode = info.Mode().Perm()
		}
		if err := replaceFile(f.Path, f.Content, mode); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
