package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// HomeDeclarationsEnv は利用者の home の宣言（<根>/<owner>/<repo>/quality-gate.json など）の根を絶対パスで指す環境変数の名前。
// 無ければ $HOME/.claude-harness/repos。読み方はシステムの lib/declarations.sh が決める（Go では読まない）。
const HomeDeclarationsEnv = "HARNESS_HOME_DECLARATIONS_DIR"

// declarationsLib はシステムの lib/declarations.sh の、ワークフローの置き場からの相対パス。
// プラグイン側（HARNESS_SCRIPTS_DIR）の同名の lib は使わない（プラグインの版に左右されず、控えとステップが同じ読み方をするため）。
var declarationsLib = filepath.Join("scripts", "lib", "declarations.sh")

// snapshotTimeout は控えを作る子（bash）の待ちの上限。home の宣言を読むだけなので、掛かるはずがない長さにしてある。
const snapshotTimeout = 2 * time.Minute

// HomeDeclarationsError は run の始めに home の宣言を控えられなかったことを表す。run は始まらない（run ディレクトリは消す）。
type HomeDeclarationsError struct {
	// Detail は lib の標準エラー（home の宣言の絶対パス、または HARNESS_HOME_DECLARATIONS_DIR が絶対パスでない旨）を含む理由。
	Detail string
}

func (e *HomeDeclarationsError) Error() string {
	return "cannot pin the home declarations: " + e.Detail
}

// RunsQualityGateScript は、command のステップの run が、リポジトリの宣言（.claude-harness/quality-gate.json）かワークスペースの
// 品質検査（HARNESS_WORKSPACE_QUALITY_GATE）で品質を検査するシステムのスクリプトかを返す。
// quality-gate・promotion-gate（過去の標準と reflect）と、プラグインに頼らない repo-quality-gate（ticket-v2）。
// promotion-gate.sh は promotion-gate.json が無いとき quality-gate.sh を呼ぶので、品質検査の宣言を読みうる。
func RunsQualityGateScript(run string) bool {
	return run == "quality-gate" || run == "promotion-gate" || run == "repo-quality-gate"
}

// readsHomeDeclarations は、定義に home の宣言を読みうるステップ（run が quality-gate・promotion-gate・repo-quality-gate の command）があるかを返す。
func readsHomeDeclarations(wf *workflow.Workflow) bool {
	for _, s := range wf.Steps {
		if s.Kind == "command" && RunsQualityGateScript(s.Run) {
			return true
		}
	}
	return false
}

// pinsHomeDeclarations は、この run が始めに home の宣言を控えるかを返す。
// 控えるのは、home の宣言を読みうるステップがあり、ワークスペースの品質検査の対象でない（StartParams.QualityGates が無い）run だけ。
// 対象の run では quality-gate・promotion-gate・repo-quality-gate のステップがワークスペースの品質検査で回り、home を読む道が無いので、
// home の宣言が読めなくても止めない。
func pinsHomeDeclarations(p StartParams) bool {
	return p.QualityGates == nil && readsHomeDeclarations(p.WF)
}

// snapshotHomeDeclarations はシステムの lib/declarations.sh の snapshot を、run を始めたディレクトリ cwd で、
// HARNESS_RUN_DIR を run ディレクトリにして呼び、<run ディレクトリ>/declarations/home.json を作る。
// 既に在れば lib が書き換えない。lib が非 0 で終われば、その標準エラーを理由にした *HomeDeclarationsError を返す。
func snapshotHomeDeclarations(workflowDir, runDir, cwd string) error {
	lib := filepath.Join(workflowDir, declarationsLib)
	abs, err := filepath.Abs(runDir)
	if err != nil {
		return &HomeDeclarationsError{Detail: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), snapshotTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", lib, "snapshot")
	cmd.Dir = cwd
	cmd.Env = append(envWithout(os.Environ(), RunDirEnv), RunDirEnv+"="+abs)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		reason := strings.TrimSpace(stderr.String())
		switch {
		case ctx.Err() != nil:
			reason = fmt.Sprintf("%s did not finish in %s", lib, snapshotTimeout)
		case !errors.As(err, &exitErr):
			reason = fmt.Sprintf("cannot run %s: %v", lib, err)
		case reason == "":
			reason = fmt.Sprintf("%s snapshot exited with %d", lib, exitErr.ExitCode())
		}
		return &HomeDeclarationsError{Detail: reason}
	}
	return nil
}
