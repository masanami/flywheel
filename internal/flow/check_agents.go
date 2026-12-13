package flow

// 検査（flywheel flow check）の、@名前 が指すサブエージェントの定義の確かめ。
// 定義の探し方は実行の写し（stageAgents）と同じ locateAgent、中身の確かめと --agents の値づくりは実行の起動と同じ
// workflow の関数を使う。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// agentCheck は、定義 1 つの @名前 を確かめた結果。Problems は誤り（定義の中身・長さ）、Notices は知らせ。
type agentCheck struct {
	Problems []checkProblem
	Notices  []checkProblem
}

// checkAgents は、検査を通った定義 def の Claude のステップの @名前 を確かめる。Codex を主体にするステップは見ない。
func checkAgents(def *definition, workspace, builtinDir string) agentCheck {
	var res agentCheck
	wf := def.WF
	agentsBase := FlowsDir(workspace)
	if def.Layout == layoutFolder {
		agentsBase = filepath.Dir(def.Path)
	}
	locate := func(name string) locatedAgent {
		if def.Layout == layoutBuiltin {
			data, found, problem := readWorkspaceFile(builtinDir, filepath.Join(workspaceAgentsDir, name+".md"))
			if found {
				return locatedAgent{file: filepath.Join(builtinDir, workspaceAgentsDir, name+".md"), data: data}
			}
			return locatedAgent{problem: problem}
		}
		return locateAgent(def.Layout, agentsBase, builtinDir, name)
	}
	searched := func(name string) string {
		rel := filepath.Join(workspaceAgentsDir, name+".md")
		switch def.Layout {
		case layoutBuiltin:
			return filepath.Join(builtinDir, rel)
		case layoutFolder:
			return filepath.Join(agentsBase, rel)
		}
		return filepath.Join(agentsBase, rel) + " とシステムの " + filepath.Join(workspaceAgentsDir, name+".md")
	}

	type parsedDef struct {
		def workflow.AgentDef
		ok  bool
	}
	parsed := map[string]*parsedDef{} // 名前 → 読んだ結果（定義ごとに 1 回だけ確かめる）
	noticed := map[string]bool{}
	for _, s := range wf.Steps {
		if s.Kind != "llm" || s.Prompt == "" || s.Provider() == "codex" {
			continue
		}
		body, err := os.ReadFile(filepath.Join(wf.Dir, s.Prompt))
		if err != nil {
			continue
		}
		promptFile := filepath.Join(wf.Dir, s.Prompt)
		if def.Layout != layoutBuiltin {
			if lp := locatePrompt(def.Layout, agentsBase, builtinDir, s.Prompt); lp.file != "" {
				promptFile = lp.file
			}
		} else {
			promptFile = filepath.Join(builtinDir, s.Prompt)
		}
		var stepDefs []workflow.AgentDef
		var stepNames []string
		for _, m := range workflow.AgentMentions(string(body)) {
			p, done := parsed[m.Name]
			if !done {
				p = &parsedDef{}
				parsed[m.Name] = p
				found := locate(m.Name)
				switch {
				case found.problem != nil:
					res.Problems = append(res.Problems, checkProblem{File: found.problem.File, Message: fmt.Sprintf("agent definition %q: %s", m.Name, found.problem.Msg)})
				case found.file != "":
					d, ps := workflow.ParseAgentDef(m.Name, found.data)
					for _, pr := range ps {
						res.Problems = append(res.Problems, checkProblem{File: found.file, Message: pr.Msg})
					}
					p.def, p.ok = d, len(ps) == 0
					for _, k := range d.UnusedKeys {
						res.Notices = append(res.Notices, checkProblem{File: found.file,
							Message: fmt.Sprintf("サブエージェント %q の frontmatter の鍵 %q は claude へ渡さない（渡すのは name・description・tools・disallowedTools・model・effort と本文だけ）", m.Name, k)})
					}
				}
			}
			if p.ok {
				stepDefs = append(stepDefs, p.def)
				stepNames = append(stepNames, m.Name)
			}
			if !p.ok && !agentFound(locate, m.Name) {
				key := promptFile + "\x00" + m.Name
				if !noticed[key] {
					noticed[key] = true
					res.Notices = append(res.Notices, checkProblem{File: promptFile, Line: m.Line,
						Message: fmt.Sprintf("@%s に当たるサブエージェントの定義が無い（探した置き場: %s）。--agents には渡さない", m.Name, searched(m.Name))})
				}
			}
		}
		if len(stepDefs) == 0 {
			continue
		}
		value, err := workflow.BuildAgentsJSON(stepDefs)
		if err != nil {
			res.Problems = append(res.Problems, checkProblem{File: promptFile, Message: fmt.Sprintf("steps.%s: --agents の値を作れない: %v", s.ID, err)})
		} else if workflow.AgentsArgTooLong(value) {
			sort.Strings(stepNames)
			res.Problems = append(res.Problems, checkProblem{File: promptFile,
				Message: fmt.Sprintf("steps.%s: サブエージェント %v から作る --agents の値が %d バイトで、上限 %d バイト未満にならない。定義を短くする", s.ID, stepNames, len(value), workflow.AgentsArgMaxLen)})
		}
	}
	return res
}

// agentFound は名前の定義の置き場に何かがあるか（読めなかった・置けないものを含む。定義が「無い」知らせは、何も無いときだけ出す）。
func agentFound(locate func(string) locatedAgent, name string) bool {
	l := locate(name)
	return l.file != "" || l.problem != nil
}
