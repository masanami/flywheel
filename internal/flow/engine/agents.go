package engine

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// サブエージェントの定義を claude の --agents で渡す口。定義は実行のフォルダの定義の写し（e.WF.Dir/agents/<名前>.md。
// システムの定義のフローは、システムの資材の同じ場所）から、起動のたびに読む（新しい会話にも、--resume の続きにも毎回同じ作り方で付ける）。

// agentsDir は定義の写しの置き場（定義のディレクトリからの相対）。
const agentsDir = "agents"

// agentIrregularSuffix は、写しの側に残された「普通のファイルでない定義」の印の末尾（internal/flow/definition.go の同名の定数と同じ値）。
const agentIrregularSuffix = ".irregular"

// warnWriter は知らせの出し先（空なら実行の標準エラー）。
func (e *Engine) warnWriter() io.Writer {
	if e.Warn != nil {
		return e.Warn
	}
	return os.Stderr
}

// agentsArg は step の起動に付ける --agents の値と、定義の無い @名前 を返す。定義のある @名前 が 1 つも無ければ value は nil
// （--agents を付けない）。渡す定義が壊れている・写しを読めない・値が長さの上限以上のときは、起動しない理由を err で返す。
// 壊れた定義を指さないステップは、ここで何も起きない。
func (e *Engine) agentsArg(step *workflow.Step) (value []byte, missing []string, err error) {
	if step.Provider() == "codex" || len(step.Mentions) == 0 {
		return nil, nil, nil
	}
	dir := filepath.Join(e.WF.Dir, agentsDir)
	var defs []workflow.AgentDef
	var names, bad []string
	for _, name := range step.Mentions {
		path := filepath.Join(dir, name+".md")
		fi, lerr := os.Lstat(path)
		if errors.Is(lerr, os.ErrNotExist) {
			marker, rerr := os.ReadFile(path + agentIrregularSuffix)
			if rerr == nil {
				bad = append(bad, strings.TrimSpace(string(marker)))
				continue
			}
			if !errors.Is(rerr, os.ErrNotExist) {
				return nil, nil, fmt.Errorf("cannot read the copy of agent definition %q (%s): %w", name, path+agentIrregularSuffix, rerr)
			}
			missing = append(missing, name)
			continue
		}
		if lerr != nil {
			return nil, nil, fmt.Errorf("cannot read the copy of agent definition %q (%s): %w", name, path, lerr)
		}
		if !fi.Mode().IsRegular() {
			return nil, nil, fmt.Errorf("cannot read the copy of agent definition %q (%s): not a regular file", name, path)
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil, nil, fmt.Errorf("cannot read the copy of agent definition %q (%s): %w", name, path, rerr)
		}
		def, problems := workflow.ParseAgentDef(name, data)
		for _, p := range problems {
			bad = append(bad, p.Msg)
		}
		if len(problems) == 0 {
			defs = append(defs, def)
			names = append(names, name)
		}
	}
	if len(bad) > 0 {
		return nil, nil, fmt.Errorf("an agent definition cannot be passed: %s", strings.Join(bad, "; "))
	}
	if len(defs) == 0 {
		return nil, missing, nil
	}
	value, err = workflow.BuildAgentsJSON(defs)
	if err != nil {
		return nil, nil, err
	}
	if workflow.AgentsArgTooLong(value) {
		return nil, nil, fmt.Errorf("the --agents value for agents %s is %d bytes, which is not below the limit %d; shorten the definitions",
			strings.Join(names, ", "), len(value), workflow.AgentsArgMaxLen)
	}
	return value, missing, nil
}

// warnMissingAgents は、定義の無い @名前 の知らせを 1 行ずつ出す。
func (e *Engine) warnMissingAgents(step *workflow.Step, missing []string) {
	for _, name := range missing {
		_, _ = fmt.Fprintf(e.warnWriter(), "harness: warning: step %s: @%s has no agent definition, so it is not passed to --agents\n", step.ID, name)
	}
}
