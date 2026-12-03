package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fenceTestCommand = `'/x y/flywheel' flow __codex-fence; [ $? -eq 0 ] || exit 2`

// fenceServer は hooks/list に答える偽の codex。引数の hooks.PreToolUse からフックの command を取り出し、hooks.state が
// 付いていれば（本番の起動）FAKE_FENCE_REAL の状態を、無ければ（確認用の起動）untrusted を返す。受けた引数を $FAKE_FENCE_DIR/args.N に残す。
func fenceServer(t *testing.T, afterList string) (bin, dir string) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv("FAKE_FENCE_DIR", dir)
	bin = fakeServer(t, `
n=$(( $(cat "$FAKE_FENCE_DIR/count" 2>/dev/null || echo 0) + 1 ))
echo "$n" > "$FAKE_FENCE_DIR/count"
printf '%s\n' "$@" > "$FAKE_FENCE_DIR/args.$n"
cmd=""; state=0
for a in "$@"; do
  case "$a" in
    hooks.PreToolUse=*) cmd=$(printf '%s' "$a" | sed 's/.*command="\(.*\)"}\]}\]$/\1/') ;;
    hooks.state=*) state=1 ;;
  esac
done
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r list
case "$list" in *'"method":"hooks/list"'*) ;; *) exit 8;; esac
trust=untrusted; enabled=true; hash=sha256:H
if [ "$state" = 1 ]; then trust="${FAKE_FENCE_REAL:-trusted}"; fi
if [ "${FAKE_FENCE_REAL:-}" = disabled ] && [ "$state" = 1 ]; then trust=trusted; enabled=false; fi
if [ "${FAKE_FENCE_REAL:-}" = changed ] && [ "$state" = 1 ]; then trust=trusted; hash=sha256:OTHER; fi
if [ "${FAKE_FENCE_REAL:-}" = missing ] && [ "$state" = 1 ]; then printf '%s\n' '{"id":2,"result":{"data":[{"cwd":"x","hooks":[],"warnings":[],"errors":[]}]}}'; else
printf '{"id":2,"result":{"data":[{"cwd":"x","hooks":[{"key":"K:0","eventName":"preToolUse","handlerType":"command","command":"%s","enabled":%s,"currentHash":"%s","trustStatus":"%s"}],"warnings":[],"errors":[]}]}}\n' "$cmd" "$enabled" "$hash" "$trust"
fi
`+afterList)
	return bin, dir
}

const fenceRealRun = `
if [ "$state" = 0 ]; then read -r finish; exit 0; fi
read -r start
printf '%s\n' '{"id":3,"result":{"thread":{"id":"thread-1"},"model":"m"}}'
read -r turn
printf '%s\n' '{"id":4,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"ok","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}'
read -r finish
`

func runFenced(t *testing.T, bin string) (RunResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := StartFenced(ctx, bin, t.TempDir(), nil, os.Stderr, HookFence{Command: fenceTestCommand})
	if err != nil {
		return RunResult{}, err
	}
	defer c.Close()
	return c.Run(ctx, RunOptions{Prompt: "go"})
}

func TestStartFencedTrustsTheProbedHookAndRunVerifiesIt(t *testing.T) {
	bin, dir := fenceServer(t, fenceRealRun)
	r, err := runFenced(t, bin)
	if err != nil || r.Text != "ok" {
		t.Fatalf("run: %q %v", r.Text, err)
	}
	probe, _ := os.ReadFile(filepath.Join(dir, "args.1"))
	launch, _ := os.ReadFile(filepath.Join(dir, "args.2"))
	if strings.Contains(string(probe), "hooks.state") {
		t.Errorf("probe must not carry hooks.state: %s", probe)
	}
	for _, want := range []string{
		"app-server", "features.hooks=true",
		`hooks.PreToolUse=[{hooks=[{type="command",command="` + fenceTestCommand + `"}]}]`,
		`hooks.state={"K:0"={trusted_hash="sha256:H"}}`,
	} {
		if !strings.Contains(string(launch), want) {
			t.Errorf("real launch lacks %q: %s", want, launch)
		}
	}
}

// 載せたフックが信頼済み・有効・載せたときの hash のままでなければ、スレッドも開始せずに失敗にする。
func TestRunFailsWhenTheFenceHookIsNotActive(t *testing.T) {
	for _, mode := range []string{"untrusted", "disabled", "changed", "missing"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("FAKE_FENCE_REAL", mode)
			// 失敗するなら thread/start は届かない（届けば偽の codex が thread を読んで 1 つ目の応答を返してしまうので、検出できるよう応答を置かない）。
			bin, _ := fenceServer(t, `
if [ "$state" = 0 ]; then read -r finish; exit 0; fi
read -r start
exit 42
`)
			_, err := runFenced(t, bin)
			if err == nil || !strings.Contains(err.Error(), "fence hook") {
				t.Fatalf("want fence failure, got %v", err)
			}
		})
	}
}

func TestStartFencedFailsWhenTheProbeSeesNoHook(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r list
printf '%s\n' '{"id":2,"result":{"data":[{"cwd":"x","hooks":[],"warnings":[],"errors":[]}]}}'
read -r finish
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := StartFenced(ctx, bin, t.TempDir(), nil, os.Stderr, HookFence{Command: fenceTestCommand}); err == nil || !strings.Contains(err.Error(), "not loaded") {
		t.Fatalf("want not-loaded failure, got %v", err)
	}
	if _, err := StartFenced(ctx, bin, t.TempDir(), nil, os.Stderr, HookFence{}); err == nil {
		t.Fatal("empty command must fail")
	}
}

func TestTomlStringEscapes(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:            `"plain"`,
		`a"b`:              `"a\"b"`,
		`a\b`:              `"a\\b"`,
		"a\nb\tc":          `"a\u000ab\u0009c"`,
		`'/x y/it'\''s' z`: `"'/x y/it'\\''s' z"`,
		"日本語":              `"日本語"`,
	} {
		if got := tomlString(in); got != want {
			t.Errorf("tomlString(%q) = %s, want %s", in, got, want)
		}
	}
}
