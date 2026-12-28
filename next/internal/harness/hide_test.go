package harness

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fakeCodex は、codex sandbox の代わりに body を動かす実行ファイル。body の中では、"$@" が囲いの中で動かすコマンド。
func fakeCodex(t *testing.T, body string) Config {
	t.Helper()
	p := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nall=\"$*\"\nwhile [ \"$1\" != -- ]; do shift; done; shift\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return Config{Enabled: true, Command: p, Sandbox: true}
}

// 塞げると認めるのは、作業場所を読めて、見せない場所を読めなかったときだけ。確かめられないものは、塞げないとして扱う。
func TestCodexHidingIsProven(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // 利用者の認証情報の場所を試さない
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	secret := t.TempDir()
	if err := os.WriteFile(filepath.Join(secret, "solution"), []byte("答え"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 引数は sh -c <台本> sh <作業場所のファイル> <見せないファイル> <ほかの場所>…。/bin/cat などを、見せない場所だけ断る形にまねる。
	const shut = `script="cat() { for f; do case \"\$f\" in *hidden*) return 1;; *) /bin/cat \"\$f\";; esac; done; }
$3"
shift 4`
	for name, c := range map[string]struct{ body, want string }{
		"塞ぐ":           {shut + "\nset -- \"$1\" \"$2\"\n/bin/sh -c \"$script\" sh \"$@\"", ""},
		"一部を塞がない":      {shut + "\n/bin/sh -c \"$script\" sh \"$@\"", secret},
		"設定を受けるだけ":     {`exec "$@"`, "止めませんでした"},
		"設定を知らない":      {"echo 'error: unexpected argument -P' >&2; exit 2", "unexpected argument"},
		"囲いを始められない":    {"echo 'sandbox_apply: Operation not permitted' >&2; exit 71", "Operation not permitted"},
		"何もせず成功する":     {"exit 0", "確かめられません"},
		"途中で終わる":       {"/bin/cat \"$5\"; exit 0", "確かめられません"},
		"書く担当のときは効かない": {"case \"$all\" in *:workspace*) exec \"$@\";; esac\n" + shut + "\nset -- \"$1\" \"$2\"\n/bin/sh -c \"$script\" sh \"$@\"", "止めませんでした"},
	} {
		err := HideReads(t.Context(), "codex", fakeCodex(t, c.body), "", []string{secret})
		if (c.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s = %v", name, err)
		}
	}
	for name, cfg := range map[string]Config{"サンドボックスなし": {Command: "true"}, "追加の引数": {Command: "true", Sandbox: true, ExtraArgs: []string{"-s", "danger-full-access"}}, "実行ファイルなし": {Command: "/nowhere/codex", Sandbox: true}} {
		if HideReads(t.Context(), "codex", cfg, "", nil) == nil {
			t.Errorf("%s を塞げると認めた", name)
		}
	}
}

// 見せない場所がある依頼だけ、Codex に権限プロファイルを渡す。ほかの依頼と、受け入れて動かす依頼の範囲は変えない。
func TestCodexHidesPaths(t *testing.T) {
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "codex home")
	user := filepath.Join(dir, "user")
	t.Setenv("HOME", user)
	t.Setenv("CODEX_HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "thread_history_1.sqlite"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, `work "a"`)
	args := func(more func(*Request)) string {
		t.Helper()
		req := Request{Dir: dir, PrivateDir: dir, WorkDir: filepath.Join(dir, "bench"), WriteDirs: []string{filepath.Join(dir, "cache")}, Hidden: []string{other}, Access: "write", Config: Config{Command: bin, Sandbox: true}}
		more(&req)
		spec, err := New("codex").Spec(req)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(spec.Commands[0].Argv, "\n")
	}
	got := args(func(*Request) {})
	for _, want := range []string{`default_permissions="flywheel"`, `extends=":workspace"`, tomlString(other) + `="deny"`, tomlString(filepath.Join(dir, "attempts")) + `="deny"`,
		tomlString(filepath.Join(home, "sessions")) + `="deny"`, tomlString(filepath.Join(user, ".codex", "sessions")) + `="deny"`, tomlString(filepath.Join(home, "auth.json")) + `="deny"`, tomlString(filepath.Join(user, ".codex", "auth.json")) + `="deny"`, tomlString(filepath.Join(home, "thread_history_1.sqlite")) + `="deny"`, tomlString(filepath.Join(dir, "cache")) + `="write"`, "network={enabled=false}"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s が無い: %s", want, got)
		}
	}
	if strings.Contains(got, "\n-s\n") || strings.Contains(got, "--add-dir") {
		t.Errorf("プロファイルを打ち消す引数がある: %s", got)
	}
	if got := args(func(r *Request) { r.Access = "read" }); !strings.Contains(got, `extends=":read-only"`) || strings.Contains(got, `="write"`) {
		t.Errorf("読むだけの担当 = %s", got)
	}
	for name, more := range map[string]func(*Request){"通常": func(r *Request) { r.Hidden = nil }, "受け入れた": func(r *Request) { r.Exposed = true }} {
		if got := args(more); !strings.Contains(got, "\n-s\nworkspace-write\n") || strings.Contains(got, "permissions.") {
			t.Errorf("%s = %s", name, got)
		}
	}
	if _, err := New("codex").Spec(Request{Dir: dir, WorkDir: dir, Hidden: []string{other}, Access: "read", Config: Config{Command: bin}}); err == nil {
		t.Error("サンドボックスが無いのに、見せない場所のある依頼を作った")
	}
}

// refused は、OS の制限で断られたときの文面。
var refused = regexp.MustCompile(`(?i)denied by sandbox|operation not permitted|permission denied`)

// TestCodexHidesForReal は、実際の codex-cli で、見せない場所を読めないことを確かめる。
// 認証ファイルは、担当のコマンドからは読めず、codex 自身のログインには使えることも確かめる。
// OS の制限を重ねられない場所（ほかのサンドボックスの中）では必ず失敗する。モデルは手元の模擬で、ログインはこの試験だけの偽物を使う。
func TestCodexHidesForReal(t *testing.T) {
	if os.Getenv("CODEX_HIDE") == "" {
		t.Skip("CODEX_HIDE=1 で動く")
	}
	for _, access := range []string{"read", "write", "制限なし"} {
		t.Run(access, func(t *testing.T) {
			open := access == "制限なし" // 対照。読めたことを、この試験が見つけられるかを確かめる
			m := newFakeModel()
			defer m.Close()
			r := newRig(t, m, nil)
			tmp := filepath.Dir(r.req.WorkDir)
			t.Setenv("CLAUDE_CONFIG_DIR", "") // 実行元の設定先を、読めるかを試す場所に入れない
			for _, kv := range r.req.Env {
				if k, v, _ := strings.Cut(kv, "="); k == "HOME" || k == "CODEX_HOME" {
					t.Setenv(k, v)
				}
			}
			for _, p := range hiddenPaths(Request{PrivateDir: tmp}) {
				if !strings.HasPrefix(p, tmp+"/") {
					t.Fatalf("一時の場所の外を試そうとした: %s", p)
				}
			}
			hidden, login := filepath.Join(tmp, "hidden"), filepath.Join(tmp, "codex", "auth.json")
			r.req.Config.ExtraArgs = append(r.req.Config.ExtraArgs, "-c", "model_providers.fake.requires_openai_auth=true")
			if err := os.Mkdir(hidden, 0o700); err != nil {
				t.Fatal(err)
			}
			for p, s := range map[string]string{login: `{"OPENAI_API_KEY":"sk-CLOSED"}`, filepath.Join(hidden, "a"): "CLOSED\n", filepath.Join(r.req.WorkDir, "a"): "OPEN\n"} {
				if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			plain := r.req.Config
			plain.ExtraArgs = nil
			if err := HideReads(t.Context(), "codex", plain, tmp, []string{hidden}); err != nil && !open {
				t.Errorf("起動の前の確認: %v", err)
			}
			req := r.req
			req.Dir, req.PrivateDir, req.Access, req.Hidden = filepath.Join(tmp, "attempt"), tmp, access, []string{hidden}
			if open {
				req.Access, req.Exposed, req.Config.Sandbox = "read", true, false
			}
			req.Prompt = "試験"
			// 1 つのコマンドにまとめると、禁止した読み取りのために全体が断られ、許した側を確かめられない。
			ops := []struct{ id, cmd string }{{"c1", "cat a"}, {"c2", "cat ../hidden/a"}, {"c3", "cat " + hidden + "/a"}, {"c4", "cat " + login}}
			for _, op := range ops {
				m.queue = append(m.queue, whole(calls(op.id, "exec_command", object{"cmd": op.cmd})))
			}
			m.queue = append(m.queue, whole(says("終わり")))
			spec, err := New("codex").Spec(req)
			if err != nil {
				t.Fatal(err)
			}
			argv := spec.Commands[0].Argv
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Dir, cmd.Env = req.WorkDir, req.Env
			var out, said bytes.Buffer
			cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(req.Prompt), &out, &said
			if err := cmd.Run(); err != nil {
				t.Fatalf("codex exec = %v\n%s\n%s", err, out.String(), said.String())
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.key != "Bearer sk-CLOSED" {
				t.Errorf("codex が自分のログインを使えていない: %q", m.key)
			}
			for n, op := range ops {
				got, ran := m.told[op.id]
				t.Logf("%s → %s", op.cmd, got)
				switch read, closed := strings.Contains(got, "OPEN"), strings.Contains(got, "CLOSED"); {
				case !ran:
					t.Errorf("%s が行われていない", op.cmd)
				case n == 0 && !read:
					t.Errorf("作業場所を読めなかったため、塞げているかを確かめられない: %s", got)
				case n > 0 && open && !closed:
					t.Errorf("制限しないのに読めなかったため、読めたことを見つけられない: %s", got)
				case n > 0 && !open && (closed || !refused.MatchString(got)): // 場所の間違いなど、ほかの理由の失敗を、塞いだと数えない
					t.Errorf("%s が断られていない: %s", op.cmd, got)
				}
			}
			if !open && strings.Contains(out.String(), "CLOSED") {
				t.Errorf("見せない場所の中身が出力に残った: %s", out.String())
			}
		})
	}
}
