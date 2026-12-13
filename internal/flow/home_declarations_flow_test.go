package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// home の宣言を、`flywheel flow start`（切り離した runner）から通す試験。控えは flow.Start の中で作り、品質検査のステップは runner の中で読む。
// 仕様は docs/features/home-declarations.md の S1「共通: run の始めの控えと照合」。

// homeDeclFixture は、リポジトリに .claude-harness/ が無く（origin の URL は https://github.com/o/r.git）、home の根を
// 一時ディレクトリにした fixture を返す。
func homeDeclFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t, "5.3.0")
	git(t, f.repo, "rm", ".claude-harness/quality-gate.json")
	git(t, f.repo, "commit", "-qm", "remove the repository declaration")
	git(t, f.repo, "push", "-q", "origin", "main")
	git(t, f.repo, "config", "url."+f.origin+".insteadOf", "https://github.com/o/r.git")
	git(t, f.repo, "remote", "set-url", "origin", "https://github.com/o/r.git")
	home := filepath.Join(f.root, "home-decl")
	t.Setenv("HARNESS_HOME_DECLARATIONS_DIR", home) // 試験を始める側（このプロセス）の環境も読むので、このヘルパーを使う試験は順番のまま
	return f, home
}

// AC-2f8b6a82: 切り離した runner で動く run でも、HARNESS_HOME_DECLARATIONS_DIR を設定した flywheel から始めると、控えと品質検査のステップが
// 同じ根の home の宣言を読む（控えの root・品質検査の記録の declaration.path が、設定した根の下になる）。
func TestDetachedRunnerReadsTheSameHomeRootAsThePin(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: home の宣言の根（HARNESS_HOME_DECLARATIONS_DIR）を、試験を始める側のこのプロセスの環境から読む製品のコード（internal/flow/engine/home_declarations.go が os.Environ() を読む）の試験なので、t.Setenv で渡す。
	f, home := homeDeclFixture(t)
	writeFile(t, filepath.Join(home, "o", "r", "quality-gate.json"), `{"test":"true"}`+"\n", 0o644)
	id := f.runToReview()

	b, err := os.ReadFile(filepath.Join(runsDir(f.ws), id, "declarations", "home.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pin struct {
		Schema string `json:"schema"`
		Root   string `json:"root"`
	}
	if err := json.Unmarshal(b, &pin); err != nil || pin.Schema != "harness.home-declarations/v1" || pin.Root != home {
		t.Fatalf("pin = %s (%v), want root %s", b, err, home)
	}
	var out struct {
		Result      string `json:"result"`
		Declaration struct {
			Source string `json:"source"`
			Path   string `json:"path"`
		} `json:"declaration"`
	}
	if err := json.Unmarshal(f.load(id).Units[0].Outputs["quality"], &out); err != nil {
		t.Fatal(err)
	}
	if out.Result != "pass" || out.Declaration.Source != "home" || out.Declaration.Path != filepath.Join(home, "o", "r", "quality-gate.json") {
		t.Fatalf("quality output = %+v", out)
	}
}

// AC-2f8b6a82（runner へ渡す環境）: 切り離す側の環境変数（env.Getenv）の HARNESS_HOME_DECLARATIONS_DIR が、runner の環境に入る。
// 順番のまま（t.Parallel() を付けない）: home の宣言の根（HARNESS_HOME_DECLARATIONS_DIR）を、試験を始める側のこのプロセスの環境から読む製品のコード（internal/flow/engine/home_declarations.go が os.Environ() を読む）の試験なので、t.Setenv で渡す。
func TestRunnerEnvPassesTheHomeDeclarationsRoot(t *testing.T) {
	t.Setenv("HARNESS_HOME_DECLARATIONS_DIR", "")
	env := Env{Getenv: func(k string) string {
		if k == "HARNESS_HOME_DECLARATIONS_DIR" {
			return "/from/the/starter"
		}
		return os.Getenv(k)
	}}
	var got []string
	for _, kv := range runnerEnv(env, nil) {
		if strings.HasPrefix(kv, "HARNESS_HOME_DECLARATIONS_DIR=") {
			got = append(got, kv)
		}
	}
	if len(got) != 1 || got[0] != "HARNESS_HOME_DECLARATIONS_DIR=/from/the/starter" {
		t.Fatalf("runner env = %v", got)
	}
}

// AC-3bd9c9ec・AC-6ec94667（契約）: home に読めない宣言があると、run は始まらずに（run id が無い failed で）終わり、理由に宣言の絶対パスが載る。
func TestStartDoesNotStartWhenAHomeDeclarationIsUnreadable(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: home の宣言の根（HARNESS_HOME_DECLARATIONS_DIR）を、試験を始める側のこのプロセスの環境から読む製品のコード（internal/flow/engine/home_declarations.go が os.Environ() を読む）の試験なので、t.Setenv で渡す。
	f, home := homeDeclFixture(t)
	writeFile(t, filepath.Join(home, "o", "r", "quality-gate.json", "x"), "", 0o644)
	d, _, code := f.start()
	want := filepath.Join(home, "o", "r", "quality-gate.json")
	if code != ExitOK || d.State != "failed" || d.RunID != nil || !strings.Contains(d.Summary, want) {
		t.Fatalf("start = %+v (exit %d), want a failed document with no run id that names %s", d, code, want)
	}
	if entries, _ := os.ReadDir(runsDir(f.ws)); len(entries) != 0 {
		t.Fatalf("a run directory was left behind: %v", entries)
	}
}

// AC-08ae05e8・AC-a6baac29（契約）: HARNESS_HOME_DECLARATIONS_DIR が絶対パスでないと、run は始まらずに終わり、理由にそのことが載る。
func TestStartDoesNotStartWhenTheHomeRootIsNotAbsolute(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: home の宣言の根（HARNESS_HOME_DECLARATIONS_DIR）を、試験を始める側のこのプロセスの環境から読む製品のコード（internal/flow/engine/home_declarations.go が os.Environ() を読む）の試験なので、t.Setenv で渡す。
	f, _ := homeDeclFixture(t)
	t.Setenv("HARNESS_HOME_DECLARATIONS_DIR", "relative/home")
	d, _, code := f.start()
	if code != ExitOK || d.State != "failed" || d.RunID != nil || !strings.Contains(d.Summary, "HARNESS_HOME_DECLARATIONS_DIR") || !strings.Contains(d.Summary, "absolute path") {
		t.Fatalf("start = %+v (exit %d)", d, code)
	}
}
