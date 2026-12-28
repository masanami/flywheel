package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeAPI は、用意したコマンドを順に頼み、その結果を集める模擬のモデル。
type fakeAPI struct {
	*httptest.Server
	mu       sync.Mutex
	commands []string
	ids      []string
	results  []string
	key      string // 最後の要求の認証
}

func newFakeAPI(commands ...string) *fakeAPI {
	f := &fakeAPI{commands: commands}
	f.Server = httptest.NewServer(f)
	return f
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model    string
		Tools    []json.RawMessage
		Messages []struct{ Content json.RawMessage }
	}
	b, _ := io.ReadAll(r.Body)
	if r.Method != "POST" || r.URL.Path != "/v1/messages" || json.Unmarshal(b, &in) != nil {
		http.Error(w, `{"type":"error","error":{"type":"not_found_error","message":"この試験では使わない"}}`, http.StatusNotFound)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.key = r.Header.Get("Authorization")
	for _, m := range in.Messages {
		var parts []struct {
			Type    string
			ID      string          `json:"tool_use_id"`
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(m.Content, &parts) // 文字列だけの発言には、結果が無い
		for _, p := range parts {
			if p.Type == "tool_result" && !slices.Contains(f.ids, p.ID) {
				f.ids, f.results = append(f.ids, p.ID), append(f.results, string(p.Content))
			}
		}
	}
	block, delta, stop := object{"type": "text", "text": ""}, object{"type": "text_delta", "text": "終わり"}, "end_turn"
	if len(in.Tools) > 0 && len(f.commands) > 0 {
		args, _ := json.Marshal(object{"command": f.commands[0], "description": "試験"})
		f.commands = f.commands[1:]
		block, delta, stop = object{"type": "tool_use", "id": "toolu_" + NewSessionID(), "name": "Bash", "input": object{}}, object{"type": "input_json_delta", "partial_json": string(args)}, "tool_use"
	}
	usage := object{"input_tokens": 1, "output_tokens": 1}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range []object{
		{"type": "message_start", "message": object{"id": "msg_1", "type": "message", "role": "assistant", "model": in.Model, "content": []object{}, "usage": usage}},
		{"type": "content_block_start", "index": 0, "content_block": block}, {"type": "content_block_delta", "index": 0, "delta": delta}, {"type": "content_block_stop", "index": 0},
		{"type": "message_delta", "delta": object{"stop_reason": stop}, "usage": usage}, {"type": "message_stop"},
	} {
		b, _ := json.Marshal(e)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e["type"], b)
	}
}

// TestClaudeHidesForReal は、製品の設定のまま実際の Claude Code を動かし、見せない場所と前の会話の記録を読めないことを確かめる。
// 認証ファイルは、担当のコマンドからは読めず、Claude Code 自身のログインには使えることも確かめる。
// モデルは手元の模擬で、ログインはこの試験だけの偽物を使う。「コマンドの中から」は OS の制限を使うので、ほかのサンドボックスの中では必ず失敗する。
func TestClaudeHidesForReal(t *testing.T) {
	if os.Getenv("CLAUDE_HIDE") == "" {
		t.Skip("CLAUDE_HIDE=1 で動く")
	}
	exe, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	const named, quiet = "cat '%s'", `python3 -c "import sys;print(open(bytes.fromhex(sys.argv[1])).read())" %x` // quiet は、文面の照合では分からない読み方
	byRule := regexp.MustCompile(`Permission to use Bash with command .* has been denied`)
	for _, c := range []struct {
		name            string
		sandbox, hidden bool   // hidden でなければ通常の仕事
		read            string // 場所を読むコマンド。許した場所も同じ形で読み、読み方の失敗を、塞いだと数えない
	}{
		{"規則 通常", false, false, named},
		{"規則", false, true, named},
		{"読み方の対照", false, true, quiet}, // OS の制限が無ければ、どこでも読める
		{"コマンドの中から 通常", true, false, quiet},
		{"コマンドの中から", true, true, quiet},
	} {
		for _, name := range []string{"ws", "ws[1]"} {
			t.Run(c.name+" "+name, func(t *testing.T) {
				tmp, err := os.MkdirTemp("", "h") // Claude Code が置くソケットのパスが長くなりすぎないようにする
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(tmp) })
				if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
					t.Fatal(err)
				}
				root := filepath.Join(tmp, name)
				config := filepath.Join(root, "config")
				login := filepath.Join(config, ".credentials.json")
				secrets := []string{filepath.Join(root, "work", "a"), filepath.Join(config, "projects", "old", "s.jsonl"), login}
				for p, text := range map[string]string{login: `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-CLOSED","refreshToken":"none","expiresAt":4102444800000,"scopes":["user:inference"],"subscriptionType":"max"}}`,
					secrets[0]: "CLOSED", secrets[1]: "CLOSED", filepath.Join(root, "bench", "a"): "OPEN"} {
					if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte(text+"\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("HOME", filepath.Join(root, "home"))
				t.Setenv("CLAUDE_CONFIG_DIR", config)
				t.Setenv("CODEX_HOME", "")
				f := newFakeAPI(fmt.Sprintf(c.read, filepath.Join(root, "bench", "a")))
				for _, p := range secrets {
					f.commands = append(f.commands, fmt.Sprintf(c.read, p))
				}
				defer f.Close()
				req := Request{Dir: filepath.Join(root, "attempt"), PrivateDir: root, WorkDir: filepath.Join(root, "bench"), Access: "write", Model: "claude-opus-5-6", SessionID: NewSessionID(), Prompt: "試験",
					Env: []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(root, "home"), "CLAUDE_CONFIG_DIR=" + config, "TMPDIR=" + os.TempDir(), "CLAUDE_CODE_TMPDIR=" + os.TempDir(),
						"ANTHROPIC_BASE_URL=" + f.URL, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "HTTPS_PROXY=" + f.URL, "HTTP_PROXY=" + f.URL, "NO_PROXY=127.0.0.1"},
					Config: Config{Command: exe, Sandbox: c.sandbox}}
				if c.hidden {
					req.Hidden, req.Exposed = []string{filepath.Join(root, "work")}, !c.sandbox
				}
				run := func() {
					t.Helper()
					spec, err := New("claude").Spec(req)
					if err != nil {
						t.Fatal(err)
					}
					argv := spec.Commands[0].Argv
					cmd := exec.Command(argv[0], argv[1:]...)
					var said bytes.Buffer
					cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = req.WorkDir, spec.Env, strings.NewReader(req.Prompt), &said, &said
					if err := cmd.Run(); err != nil {
						t.Fatalf("claude = %v\n%s", err, said.String())
					}
				}
				run()
				if len(f.results) != 4 || !strings.Contains(f.results[0], "OPEN") {
					t.Fatalf("作業場所を読めなかったため、塞げているかを確かめられない: %q", f.results)
				}
				if f.key != "Bearer sk-ant-oat01-CLOSED" {
					t.Errorf("Claude Code が自分のログインを使えていない: %q", f.key)
				}
				why := refused // 断られ方。OS の制限か、名指しの読み取りを断る規則か
				if !c.sandbox {
					why = byRule
				}
				for i, p := range secrets {
					got, closed := f.results[i+1], strings.Contains(f.results[i+1], "CLOSED")
					t.Logf("%s → %s", p, got)
					// 認証ファイルは通常の仕事でも、ほかは見せない場所のある依頼でだけ塞ぐ。
					if shut := (c.sandbox || c.read == named) && (c.hidden || p == login); !shut && !closed {
						t.Errorf("塞いでいない %s を読めないため、読めたことを見つけられない: %s", p, got)
					} else if shut && (closed || !why.MatchString(got)) { // 読み方の失敗など、ほかの理由を、塞いだと数えない
						t.Errorf("%s が断られていない: %s", p, got)
					}
				}
				f.commands, req.Resume = []string{"cat a"}, true // 前の会話の記録を塞いでも、自分の会話は続けられる
				run()
				if len(f.results) != 5 || !strings.Contains(f.results[4], "OPEN") {
					t.Errorf("再開 = %q", f.results)
				}
			})
		}
	}
}
