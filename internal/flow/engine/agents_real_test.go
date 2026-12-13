package engine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// サブエージェントの定義を claude --agents で渡す前提を、実物の claude で確かめる。偽の claude の試験では確かめられない、
// claude の外部の振る舞いだけを見る。費用と認証が要るので既定では動かさない。make agents-real で回す（1 回だけ回す）。
//
// 確かめる 4 点:
//
//	(1) claude -p --agents <JSON> で渡したサブエージェントを、subagent_type の名前で呼べる。
//	(2) --resume <会話> --agents <JSON> の続きでも呼べる（続きで渡した定義の中身が効く）。
//	(3) 指示文の @名前 が、claude の側でファイルの参照などに置き換わらず、文字のまま届く。
//	(4) tools・model・effort の欄（と、渡さない鍵 skills を含む定義）で、起動が拒まれない。
//
// JSON は workflow.ParseAgentDef と workflow.BuildAgentsJSON で作る（エンジンが使う関数）。
func TestRealAgentsArg(t *testing.T) {
	if os.Getenv("FLYWHEEL_AGENTS_REAL_TEST") != "1" {
		t.Skip("opt-in authenticated claude test (make agents-real)")
	}
	t.Setenv("PATH", os.Getenv("FLYWHEEL_AGENTS_REAL_PATH"))
	model := os.Getenv("FLYWHEEL_AGENTS_REAL_CLAUDE_MODEL")
	if model == "" {
		model = "sonnet"
	}
	claudeBin, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(claudeBin, "--version").Output(); err == nil {
		t.Logf("claude version: %s", strings.TrimSpace(string(out)))
	}

	dir := t.TempDir() // 2 回の起動で同じ作業ディレクトリを使う（会話は作業ディレクトリごとに保存される）
	session := newUUID()
	// (3) のための準備: 作業ディレクトリに、@echo-agent がファイルの参照として展開されたら中身が届く名前のファイルを置く。
	// 展開されたなら、その中身（fileMarker）が届き、引用の行は文字のままでなくなる。
	fileMarker := "FILE-MARKER-" + randomDigits(t)
	if err := os.WriteFile(filepath.Join(dir, "echo-agent"), []byte(fileMarker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 引用の行は、@echo-agent を書いた指示の行そのもの（確認番号は、その行を受け取らずには書けない値）。
	quote := "呼ぶ役は @echo-agent です（確認番号 " + randomDigits(t) + "）。"

	// 起動 1: 新しい会話。(1)・(3)・(4)。
	nonce1 := randomDigits(t)
	run1 := runClaudeStream(t, claudeBin, dir, model, []string{"--session-id", session},
		realAgentsJSON(t, nonce1), probePrompt(quote, "最初の依頼"))
	t.Run("launch", func(t *testing.T) {
		checkProbe(t, run1, nonce1)
		// (3) 指示文の @名前 が文字のまま届いた: @ を書いた行を 1 文字も変えずに返せ、ファイルの中身は届いていない。
		lines := strings.Split(strings.TrimSpace(run1.result), "\n")
		if got := strings.TrimSpace(lines[len(lines)-1]); got != quote {
			t.Errorf("(3) the @name did not reach the model as written: the last line of the final answer is %q, want %q\nanswer: %s", got, quote, run1.result)
		} else if strings.Contains(run1.result, fileMarker) || strings.Contains(run1.userText, fileMarker) {
			t.Errorf("(3) @echo-agent was expanded as a file reference: the content of the file echo-agent (%s) reached the model", fileMarker)
		} else {
			t.Logf("(3) ok: the instruction line reached the model with @echo-agent as written (a file named echo-agent exists in the working directory and was not expanded)")
		}
	})

	// 起動 2: 同じ会話の続き。(2)。前の起動と別の中身の定義を渡し、その中身が効くことで、続きでも定義が渡ることを示す。
	nonce2 := randomDigits(t)
	run2 := runClaudeStream(t, claudeBin, dir, model, []string{"--resume", session},
		realAgentsJSON(t, nonce2), probePrompt(quote, "続きの依頼"))
	t.Run("resume", func(t *testing.T) {
		checkProbe(t, run2, nonce2)
		if strings.Contains(run2.userText, probeToken(nonce1)) {
			t.Logf("note: the resumed call's stream mentions the first launch's token %s (history replay?)", probeToken(nonce1))
		}
	})
}

// realAgentsJSON は、実物の確認に使う 1 つの定義（tools・model・effort と、渡さない鍵 skills を持つ）から --agents の値を作る。
func realAgentsJSON(t *testing.T, nonce string) string {
	t.Helper()
	src := "---\nname: echo-agent\n" +
		"description: 実物確認用。呼ばれたら決まった語を 1 つ返す。\n" +
		"tools: Read\nmodel: haiku\neffort: low\nskills:\n  - not-passed\n---\n" +
		"あなたは確認用の役です。道具は使わず、返事は、英大文字の PROBE という語と、数字の " + nonce + " を、ハイフン 1 つでつないだ 1 語だけにしてください。\n"
	def, ps := workflow.ParseAgentDef("echo-agent", []byte(src))
	if len(ps) != 0 {
		t.Fatalf("the probe definition is invalid: %v", ps)
	}
	if len(def.UnusedKeys) != 1 || def.UnusedKeys[0] != "skills" {
		t.Fatalf("UnusedKeys = %v, want [skills]", def.UnusedKeys)
	}
	v, err := workflow.BuildAgentsJSON([]workflow.AgentDef{def})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(v, []byte("skills")) {
		t.Fatalf("the --agents value passes skills: %s", v)
	}
	return string(v)
}

func probeToken(nonce string) string { return "PROBE-" + nonce }

func probePrompt(quote, label string) string {
	return "これは flywheel の実物確認の呼び出しです（" + label + "）。次の手順を、この順に行ってください。\n" +
		quote + "\n" +
		"手順 1: 上の行の役を、Agent（Task）の道具で、subagent_type にその名前を渡して 1 回だけ呼びます。依頼文は「応答せよ」です。\n" +
		"手順 2: 最終回答は 2 行だけにします。1 行目は、呼んだ役の返事をそのまま書く。2 行目は、「呼ぶ役は」で始まる上の行を、1 文字も変えずに書き写す。\n"
}

// streamRun は claude の stream-json の出力から読み取った結果。
type streamRun struct {
	argv      []string
	calls     []string // Agent（Task）の道具の呼び出しの subagent_type
	userText  string   // 道具の結果（user の発言）の本文を並べたもの
	result    string   // 最終回答
	isError   bool
	subtype   string
	stderr    string
	rawStream string
}

func runClaudeStream(t *testing.T, bin, dir, model string, session []string, agents, prompt string) *streamRun {
	t.Helper()
	args := append([]string{"-p", "--output-format", "stream-json", "--verbose"}, session...)
	args = append(args, "--agents", agents, "--model", model, "--max-budget-usd", "1", "--setting-sources", "project")
	t.Logf("command: claude %s", strings.Join(redactAgents(args), " "))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stderr = strings.NewReader(prompt), &stderr
	out, runErr := cmd.Output()
	r := &streamRun{argv: args, stderr: stderr.String(), rawStream: string(out)}
	var user strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var line struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			IsError bool   `json:"is_error"`
			Result  string `json:"result"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		switch line.Type {
		case "assistant":
			var blocks []struct {
				Type  string          `json:"type"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			}
			if json.Unmarshal(line.Message.Content, &blocks) != nil {
				continue
			}
			for _, b := range blocks {
				if b.Type == "tool_use" && (b.Name == "Agent" || b.Name == "Task") {
					var in struct {
						SubagentType string `json:"subagent_type"`
					}
					_ = json.Unmarshal(b.Input, &in)
					r.calls = append(r.calls, in.SubagentType)
				}
			}
		case "user":
			user.Write(line.Message.Content)
			user.WriteByte('\n')
		case "result":
			r.result, r.isError, r.subtype = line.Result, line.IsError, line.Subtype
		}
	}
	r.userText = user.String()
	if runErr != nil {
		t.Fatalf("claude failed: %v\nstderr: %s\nstdout: %s", runErr, r.stderr, truncate(r.rawStream, 4000))
	}
	return r
}

// redactAgents は記録に残す引数から、長い --agents の値を省く。
func redactAgents(args []string) []string {
	out := append([]string(nil), args...)
	for i := 0; i+1 < len(out); i++ {
		if out[i] == "--agents" {
			out[i+1] = fmt.Sprintf("<%d bytes of JSON>", len(out[i+1]))
		}
	}
	return out
}

// checkProbe は、起動が拒まれず（4）、定義の名前で呼べ（1・2）、その定義の中身が効いたことを確かめる。
func checkProbe(t *testing.T, r *streamRun, nonce string) {
	t.Helper()
	if r.isError || r.subtype != "success" {
		t.Fatalf("(4) claude rejected or failed the call (subtype=%q is_error=%v)\nstderr: %s\nanswer: %s", r.subtype, r.isError, r.stderr, r.result)
	}
	t.Logf("(4) ok: claude accepted an --agents value with tools, model and effort (subtype=%s)", r.subtype)
	called := false
	for _, c := range r.calls {
		if c == "echo-agent" {
			called = true
		}
	}
	if !called {
		t.Fatalf("the model did not call the sub-agent by subagent_type echo-agent (calls: %v)\nanswer: %s", r.calls, r.result)
	}
	if !strings.Contains(r.userText, probeToken(nonce)) {
		t.Fatalf("the sub-agent ran without the passed definition: its reply does not contain %s\ntool results: %s", probeToken(nonce), truncate(r.userText, 3000))
	}
	t.Logf("ok: the sub-agent was called by name and answered %s (calls: %v)", probeToken(nonce), r.calls)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func randomDigits(t *testing.T) string {
	t.Helper()
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%d", 100000+n.Int64())
}
