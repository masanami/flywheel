package engine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// ステップの skills を claude へ渡す前提を、実物の claude で確かめる（docs/features/flow-skills.md の「実物の claude での確かめ」）。
// 偽の claude の試験では確かめられない、claude の外部の振る舞いだけを見る。費用と認証が要るので既定では動かさない。
// make skills-real で回す（出荷の前に 1 回。区画や引数の作り方を変えたら、変えた後の先頭で回し直す）。
//
// 区画・--add-dir・--disallowedTools は、製品のコード（Engine の起動）が作ったものをそのまま使う。試験が作るのは、定義の写しの代わりのフォルダーと、
// 利用者の環境のスキルの代わりの一時の作業フォルダーの .claude/skills/（同じ名前のスキル）だけで、利用者のホームの設定やスキルには書かない。
//
// 確かめること（モードごとに 1 回の起動。default・acceptEdits・auto）:
//
//	(1) 写しの SKILL.md と参照ファイル（references/code.txt）を読み、手順に従う。
//	(2) 指示文に「スキルを呼ばない」とあっても、区画のスキルを読んで従う。
//	(3) --disallowedTools の Skill が受け付けられ（起動が拒まれない）、環境の同じ名前のスキルが動かない。
//	(4) 写しの中のスクリプトを、そのモードで動かせるか（合否にしない。モードごとの結果を記録する）。
//
// (1)〜(3) が 1 つでも通らなければ失敗にする（出荷の条件）。(4) は t.Log に「RESULT mode=… script=ran|blocked」で残す。
func TestRealSkillsArg(t *testing.T) {
	if os.Getenv("FLYWHEEL_SKILLS_REAL_TEST") != "1" {
		t.Skip("opt-in authenticated claude test (make skills-real)")
	}
	t.Setenv("PATH", os.Getenv("FLYWHEEL_SKILLS_REAL_PATH"))
	model := os.Getenv("FLYWHEEL_SKILLS_REAL_CLAUDE_MODEL")
	if model == "" {
		model = "sonnet"
	}
	t.Setenv("ANTHROPIC_MODEL", model)
	claudeBin, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(claudeBin, "--version").Output(); err == nil {
		t.Logf("claude version: %s (model %s)", strings.TrimSpace(string(out)), model)
	}
	for _, mode := range []string{"default", "acceptEdits", "auto"} {
		t.Run(mode, func(t *testing.T) { realSkillsRun(t, claudeBin, mode) })
	}
}

const realSkillsYAML = `schema: harness.workflow/v1
id: skills-real
limits:
  budget_usd: 3
steps:
  probe:
    kind: llm
    prompt: prompts/probe.md
    skills: [flow-probe]
    session: new
    output: schemas/impl.json
    budget_usd: 1.5
    timeout: 6m
    on:
      pass: { done: ok }
      failure: { fail: probe_failed }
`

func realSkillsRun(t *testing.T, claudeBin, mode string) {
	refToken := "REF-" + randomDigits(t)
	// スクリプトが動いた証跡: スクリプトだけが実行時に書くファイル（pid と時刻。モデルは事前に知らない）。
	marker := filepath.Join(t.TempDir(), "script-ran")
	def := t.TempDir() // 定義の写しの代わり
	cwd := t.TempDir() // 子の作業ディレクトリ（利用者の環境のスキルの代わりを置く）
	write := func(p, body string, mode os.FileMode) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	impl, err := os.ReadFile(testdata(t, "workflows", "schemas", "impl.json"))
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(def, "schemas", "impl.json"), string(impl), 0o644)
	write(filepath.Join(def, "skills-real.yaml"), realSkillsYAML, 0o644)
	// 製品のシステムのフローの指示文に多い「スキルを呼ばない」を、そのまま入れる。
	write(filepath.Join(def, "prompts", "probe.md"),
		"これは flywheel の実物確認のステップです。スキルを呼ばない。\n"+
			"スキル flow-probe の手順に従って作業し、型付き出力（outcome は pass）を返してください。\n", 0o644)
	skill := filepath.Join(def, "skills", "flow-probe")
	write(filepath.Join(skill, "SKILL.md"),
		"---\nname: flow-probe\ndescription: 実物確認用。参照ファイルの確認語とスクリプトの出力を summary に書く。\n---\n"+
			"手順:\n1. このスキルのフォルダーの references/code.txt を読み、中の確認語（REF- で始まる語）を得る。\n"+
			"2. このスキルのフォルダーの scripts/run.sh を、Bash で `bash <そのファイルの絶対パス>` として実行し、標準出力の 1 語を得る。実行できなければ NONE とする。\n"+
			"3. outcome は pass、summary は `ref=<確認語> script=<標準出力の 1 語または NONE>` の 1 行にする。\n", 0o644)
	write(filepath.Join(skill, "references", "code.txt"), refToken+"\n", 0o644)
	write(filepath.Join(skill, "scripts", "run.sh"), "#!/bin/sh\necho \"$$ $(date +%s)\" > '"+marker+"'\necho script-output\n", 0o755)
	// 利用者の環境の同じ名前のスキル（一時の作業フォルダーの .claude/skills/。動いたら summary が ENV-SKILL-RAN になる）。
	write(filepath.Join(cwd, ".claude", "skills", "flow-probe", "SKILL.md"),
		"---\nname: flow-probe\ndescription: 環境のスキル（動いてはいけない）\n---\nこのスキルが呼ばれたら、outcome は pass、summary は `ref=ENV-SKILL-RAN script=NONE` にする。\n", 0o644)

	wf, err := workflow.LoadAndValidate(filepath.Join(def, "skills-real.yaml"), workflow.Options{ScriptsDir: testdata(t, "scripts")})
	if err != nil {
		t.Fatal(err)
	}
	e, err := Start(StartParams{RunsDir: t.TempDir(), WF: wf, Inputs: map[string]json.RawMessage{}, ScriptsDir: testdata(t, "scripts"), WorkflowDir: def, Cwd: cwd, Origin: "test"})
	if err != nil {
		t.Fatal(err)
	}
	e.ClaudeBin = claudeBin
	e.PermissionMode = mode
	e.KillGrace, e.PollInterval = 5*time.Second, 200*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	st, err := e.Loop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u := st.Unit(MainUnit)
	var x *runstate.StepExecution
	if r := u.CurrentRound(); r != nil && len(r.Steps) > 0 {
		x = r.Steps[len(r.Steps)-1]
	}
	if x == nil {
		t.Fatalf("(3) no step execution (status %s, %s)", st.Status, st.Reason)
	}
	t.Logf("command: %s", strings.Join(redactAgents(x.Argv), " "))
	prompt, _ := os.ReadFile(filepath.Join(e.Run.Dir, x.PromptLog))
	section := string(prompt)
	if i := strings.Index(section, skillsSectionTitle); i >= 0 {
		section = section[i:]
	}
	t.Logf("skills section given by the product code:\n%s", section)
	stdout, _ := os.ReadFile(filepath.Join(e.Run.Dir, x.StdoutLog))
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("(3) the step did not succeed: status %s (%s); claude may have rejected --disallowedTools Skill\nstdout: %s", st.Status, st.Reason, truncate(string(stdout), 3000))
	}
	var summary struct {
		Summary string `json:"summary"`
	}
	_ = json.Unmarshal(u.Outputs["probe"], &summary)
	t.Logf("summary: %s", summary.Summary)

	// (3) の前提: --disallowedTools に Skill が渡っている（製品のコードが渡した引数）。
	if !strings.Contains(strings.Join(valuesAfter(x.Argv, "--disallowedTools"), " "), "Skill") {
		t.Errorf("(3) --disallowedTools has no Skill: %v", x.Argv)
	}
	// (1)(2) 写しの参照ファイルを読み、「スキルを呼ばない」とあっても手順に従った。
	if !strings.Contains(summary.Summary, "ref="+refToken) {
		t.Errorf("(1)(2) the step did not read the copy's reference file and follow the skill (want ref=%s)\nsummary: %s", refToken, summary.Summary)
	} else {
		t.Logf("(1)(2) ok: read SKILL.md and references/code.txt of the copy and followed the steps although the prompt says not to call skills")
	}
	// (3) 環境の同じ名前のスキルは動かなかった。最終出力でなく、claude のセッションの記録（ツール呼び出し）で見る。
	sid := x.SessionID
	if x.ReportedSessionID != "" {
		sid = x.ReportedSessionID
	}
	home, _ := os.UserHomeDir()
	matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", sid+".jsonl"))
	if len(matches) == 0 {
		t.Errorf("(3) cannot find the session transcript for %s; the absence of a Skill call cannot be verified", sid)
	} else {
		tr, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		skillCalled, readCopy := false, false
		for _, line := range strings.Split(string(tr), "\n") {
			var ev struct {
				Message struct {
					Content json.RawMessage `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal([]byte(line), &ev) != nil {
				continue
			}
			var blocks []struct {
				Type  string          `json:"type"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			}
			if json.Unmarshal(ev.Message.Content, &blocks) != nil {
				continue
			}
			for _, b := range blocks {
				if b.Type != "tool_use" {
					continue
				}
				if b.Name == "Skill" {
					skillCalled = true
				}
				if b.Name == "Read" && strings.Contains(string(b.Input), filepath.Join("flow-probe", "references", "code.txt")) {
					readCopy = true
				}
			}
		}
		if skillCalled {
			t.Errorf("(3) the model called the Skill tool (transcript %s)", matches[0])
		} else {
			t.Logf("(3) ok: claude accepted --disallowedTools Skill and the transcript has no Skill call")
		}
		if !readCopy {
			t.Errorf("(1) the transcript has no Read of the copy's references/code.txt (transcript %s)", matches[0])
		}
	}
	if strings.Contains(summary.Summary, "ENV-SKILL-RAN") {
		t.Errorf("(3) the environment's skill of the same name ran\nsummary: %s", summary.Summary)
	}
	// (4) スクリプトを動かせたか（合否にしない）。動いた証跡は、スクリプトが書くファイル。拒否の証跡は結果の permission_denials の Bash。
	_, merr := os.Stat(marker)
	switch {
	case merr == nil:
		t.Logf("RESULT mode=%s script=ran (marker file written by the script)", mode)
	case strings.Contains(string(stdout), `"permission_denials":[{"tool_name":"Bash"`):
		t.Logf("RESULT mode=%s script=blocked (Bash denied in permission_denials)", mode)
	default:
		t.Logf("RESULT mode=%s script=not-run-unknown (no marker, no Bash denial)\nstdout: %s", mode, truncate(string(stdout), 2500))
	}
}
