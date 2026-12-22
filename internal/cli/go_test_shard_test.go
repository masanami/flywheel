package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const fakeGo = `#!/bin/sh
dir="$FAKE_DIR"
case "$1" in
list) cat "$dir/pkgs"; exit 0 ;;
test)
	for a in "$@"; do
		if [ "$a" = "-list" ]; then
			[ -f "$dir/list-fail" ] && exit 1
			cat "$dir/list"; exit 0
		fi
	done
	n=$(( $(cat "$dir/count" 2>/dev/null || echo 0) + 1 ))
	echo "$n" > "$dir/count"
	printf '%s\n' "$*" >> "$dir/calls"
	[ "$n" = "$FAKE_FAIL_AT" ] && exit 1
	exit 0 ;;
esac
exit 3
`

// shardEnv は偽の go を置いた作業場所を作り、台のスクリプトを回す関数を返す。
func shardEnv(t *testing.T, list string, extra ...string) (run func(args ...string) (string, error), dir string) {
	t.Helper()
	dir = t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(bin, "fakego")
	for path, body := range map[string]string{
		fake:                            fakeGo,
		filepath.Join(dir, "list"):      list,
		filepath.Join(dir, "pkgs"):      "github.com/masanami/flywheel/internal/cli\ngithub.com/masanami/flywheel/internal/core\ngithub.com/masanami/flywheel/internal/core/coretest\ngithub.com/masanami/flywheel/internal/core/internal/store\n",
		filepath.Join(dir, "list-fail"): "",
	} {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if !contains(extra, "LISTFAIL=1") {
		_ = os.Remove(filepath.Join(dir, "list-fail"))
	}
	run = func(args ...string) (string, error) {
		cmd := exec.Command("bash", append([]string{filepath.Join(repoRoot(t), "scripts", "go-test-shard.sh")}, args...)...)
		var base []string
		for _, e := range os.Environ() {
			if !strings.HasPrefix(e, "TEST_RUN_MAX_BYTES=") { // 親の環境の値で既定値の試験が変わらないようにする
				base = append(base, e)
			}
		}
		cmd.Env = append(base, "GO="+fake, "FAKE_DIR="+dir, "TEST_JSON=")
		for _, e := range extra {
			if e != "LISTFAIL=1" {
				cmd.Env = append(cmd.Env, e)
			}
		}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	return run, dir
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// go test -list が実際に出す形（試験・例・fuzz・ベンチマークの名前と、末尾の ok の行）。
func realisticList(n int) (list string, names []string) {
	var b strings.Builder
	for i := 0; i < n; i++ {
		kind := "Test"
		if i%7 == 3 {
			kind = "Example"
		} else if i%11 == 5 {
			kind = "Fuzz"
		}
		name := fmt.Sprintf("%s%s_%03d", kind, "Name", i)
		names = append(names, name)
		b.WriteString(name + "\n")
	}
	b.WriteString("BenchmarkNotRun\n")
	b.WriteString("ok  \tgithub.com/masanami/flywheel/internal/core\t0.123s\n")
	sort.Strings(names)
	return b.String(), names
}

// calledNames は -run '^(a|b)$' の呼び出しから、名前の一覧と 1 本ごとの -run の引数の長さを読む。
func calledNames(t *testing.T, dir string) (names []string, runLens []int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		_, rest, ok := strings.Cut(line, "-run ")
		if !ok {
			t.Fatalf("no -run in %q", line)
		}
		arg, _, _ := strings.Cut(rest, " ")
		runLens = append(runLens, len(arg))
		names = append(names, strings.Split(strings.TrimSuffix(strings.TrimPrefix(arg, "^("), ")$"), "|")...)
		for _, must := range []string{"-race", "-timeout 40m"} {
			if !strings.Contains(line, must) {
				t.Errorf("call %q lacks %s", line, must)
			}
		}
	}
	return names, runLens
}

// 分けるパッケージと、CI の台の数。
var splitShards = []struct {
	name  string
	total int
}{{"core", 3}, {"cli", 2}, {"flow", 2}}

func TestShardSplitsEveryNameExactlyOnceAcrossShards(t *testing.T) {
	t.Parallel()
	for _, s := range splitShards {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			list, want := realisticList(60)
			pkg := "github.com/masanami/flywheel/internal/" + s.name
			list = strings.Replace(list, "github.com/masanami/flywheel/internal/core", pkg, 1)
			var all []string
			for i := 1; i <= s.total; i++ {
				run, dir := shardEnv(t, list)
				if out, err := run(s.name, fmt.Sprint(i), fmt.Sprint(s.total)); err != nil {
					t.Fatalf("shard %d: %v\n%s", i, err, out)
				}
				got, _ := calledNames(t, dir)
				all = append(all, got...)
				calls, err := os.ReadFile(filepath.Join(dir, "calls"))
				if err != nil {
					t.Fatal(err)
				}
				for _, line := range strings.Split(strings.TrimSpace(string(calls)), "\n") {
					if !strings.HasSuffix(line, " "+pkg) {
						t.Errorf("shard %d must run only %s: %.200q", i, pkg, line)
					}
				}
			}
			sort.Strings(all)
			if strings.Join(all, ",") != strings.Join(want, ",") {
				t.Errorf("union of shards != original list (benchmarks and ok lines must be excluded, no overlap)\n got %d names, want %d", len(all), len(want))
			}
		})
	}
}

func TestShardCoreSplitsRunArgumentsAtTheByteLimit(t *testing.T) {
	t.Parallel()
	list, want := realisticList(60)
	run, dir := shardEnv(t, list, "TEST_RUN_MAX_BYTES=200")
	if out, err := run("core", "1", "1"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got, lens := calledNames(t, dir)
	if len(lens) < 2 {
		t.Fatalf("expected the run to be split into several -run calls, got %d", len(lens))
	}
	for _, l := range lens {
		if l > 200 {
			t.Errorf("-run argument is %d bytes, over the limit 200", l)
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("names lost or duplicated by chunking")
	}
}

func TestShardCoreSplitsRunArgumentsAtTheDefaultLimit(t *testing.T) {
	t.Parallel()
	const defaultLimit = 100000
	var b strings.Builder
	var want []string
	for i := 0; i < 3000; i++ {
		name := fmt.Sprintf("Test%s_%05d", strings.Repeat("LongName", 12), i)
		want = append(want, name)
		b.WriteString(name + "\n")
	}
	b.WriteString("ok  \tgithub.com/masanami/flywheel/internal/core\t0.1s\n")
	sort.Strings(want)
	run, dir := shardEnv(t, b.String()) // TEST_RUN_MAX_BYTES は渡さない（既定値を使う）
	if out, err := run("core", "1", "1"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got, lens := calledNames(t, dir)
	total := 0
	for _, n := range want {
		total += len(n) + 1
	}
	if total <= 2*defaultLimit {
		t.Fatalf("test data too small: %d bytes", total)
	}
	if len(lens) < 2 {
		t.Fatalf("expected several -run calls, got %d", len(lens))
	}
	for _, l := range lens {
		if l > defaultLimit {
			t.Errorf("-run argument is %d bytes, over the default limit %d", l, defaultLimit)
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("names lost or duplicated by chunking: got %d, want %d", len(got), len(want))
	}
}

func TestShardContinuesAfterAFailedChunkAndExitsNonZero(t *testing.T) {
	t.Parallel()
	for _, s := range splitShards {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			list, want := realisticList(60)
			run, dir := shardEnv(t, list, "TEST_RUN_MAX_BYTES=200", "FAKE_FAIL_AT=1")
			if _, err := run(s.name, "1", "1"); err == nil {
				t.Fatal("a failed chunk must make the script exit non-zero")
			}
			got, _ := calledNames(t, dir)
			if len(got) != len(want) {
				t.Errorf("remaining chunks must still run: ran %d of %d names", len(got), len(want))
			}
		})
	}
}

func TestShardFailsWhenListingFailsOrIsEmptyOrOutOfRange(t *testing.T) {
	t.Parallel()
	list, _ := realisticList(5)
	type badCase struct {
		list  string
		extra []string
		args  []string
	}
	cases := map[string]badCase{
		"no mode":                  {list, nil, nil},
		"not a split package":      {list, nil, []string{"engine", "1", "2"}},
		"sub package":              {list, nil, []string{"flow/engine", "1", "2"}},
		"two names in one operand": {list, nil, []string{"core cli", "1", "2"}},
	}
	for _, s := range splitShards {
		name, n := s.name, fmt.Sprint(s.total)
		cases[name+" list fails"] = badCase{list, []string{"LISTFAIL=1"}, []string{name, "1", n}}
		cases[name+" empty list"] = badCase{"ok  \tgithub.com/masanami/flywheel/internal/" + name + "\t0.1s\n", nil, []string{name, "1", n}}
		cases[name+" empty share"] = badCase{"TestOnly\n", nil, []string{name, n, n}}
		cases[name+" index too large"] = badCase{list, nil, []string{name, fmt.Sprint(s.total + 1), n}}
		cases[name+" index zero"] = badCase{list, nil, []string{name, "0", n}}
		cases[name+" index not a number"] = badCase{list, nil, []string{name, "x", n}}
		cases[name+" total missing"] = badCase{list, nil, []string{name, "1"}}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run, dir := shardEnv(t, c.list, c.extra...)
			if out, err := run(c.args...); err == nil {
				t.Fatalf("expected non-zero exit\n%s", out)
			}
			if _, err := os.Stat(filepath.Join(dir, "calls")); err == nil {
				t.Error("no test must be run on a failure before running")
			}
		})
	}
}

// restPackages は、go list ./... が pkgs を返すときに rest の台が go test へ渡すパッケージを返す。
func restPackages(t *testing.T, pkgs string) map[string]bool {
	t.Helper()
	run, dir := shardEnv(t, "")
	if err := os.WriteFile(filepath.Join(dir, "pkgs"), []byte(pkgs), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("rest"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range strings.Fields(string(data)) {
		if strings.HasPrefix(f, "github.com/") {
			got[f] = true
		}
	}
	return got
}

func TestShardRestExcludesOnlyTheSplitPackagesThemselves(t *testing.T) {
	t.Parallel()
	const prefix = "github.com/masanami/flywheel/"
	split := []string{"internal/cli", "internal/core", "internal/flow"}
	kept := []string{"cmd/flywheel", "internal/core/coretest", "internal/core/internal/store", "internal/flow/assets", "internal/flow/engine", "internal/flow/runstate", "internal/flow/workflow", "internal/newpackage"}
	var pkgs strings.Builder
	for _, p := range append(append([]string(nil), split...), kept...) {
		pkgs.WriteString(prefix + p + "\n")
	}
	got := restPackages(t, pkgs.String())
	for _, p := range split {
		if got[prefix+p] {
			t.Errorf("rest must not run %s itself", p)
		}
	}
	for _, p := range kept {
		if !got[prefix+p] {
			t.Errorf("rest must run %s", p)
		}
	}
	if len(got) != len(kept) {
		t.Errorf("rest ran %d packages, want %d: %v", len(got), len(kept), got)
	}
}

// 分けた名前の選び方（-run の完全一致）が、実際の go test で働くことを小さなパッケージで確かめる。
func TestShardRunPatternSelectsExactTopLevelTestsWithRealGoTest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":      "module shardprobe\n\ngo 1.21\n",
		"p/p_test.go": "package p\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\nfunc TestAB(t *testing.T) { t.Fatal(\"must not run\") }\nfunc TestC(t *testing.T) {}\n",
	}
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-v", "-run", "^(TestA|TestC)$", "./p")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s := string(out)
	if !strings.Contains(s, "--- PASS: TestA ") || !strings.Contains(s, "--- PASS: TestC ") || strings.Contains(s, "TestAB") {
		t.Errorf("unexpected selection:\n%s", s)
	}
}

// 名前が多バイト文字でも、-run の長さの上限はバイト数で守られる（UTF-8 のロケールでも）。
func TestShardCoreCountsRunLengthInBytesForMultibyteNames(t *testing.T) {
	t.Parallel()
	run, dir := shardEnv(t, "Test日本\nTest中国\nTest韓国\n", "TEST_RUN_MAX_BYTES=30", "LC_ALL=en_US.UTF-8", "LANG=en_US.UTF-8")
	if out, err := run("core", "1", "1"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	_, lens := calledNames(t, dir)
	for _, l := range lens {
		if l > 30 {
			t.Errorf("-run argument is %d bytes, over the limit 30", l)
		}
	}
	if len(lens) < 2 {
		t.Errorf("expected a split, got %d calls", len(lens))
	}
}
