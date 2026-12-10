package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `flywheel metrics flows` を足しても、既存の `flywheel metrics` の出力は 1 バイトも変わらないことを固定する
// （docs/features/flow-metrics.md の S1）。testdata/metrics_unchanged/ は、足す前のコードが出した出力の写し。

func requireSameOutput(t *testing.T, golden string, replace map[string]string, args ...string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "metrics_unchanged", golden))
	if err != nil {
		t.Fatal(err)
	}
	want := string(b)
	for from, to := range replace {
		want = strings.ReplaceAll(want, from, to)
	}
	code, stdout, stderr := runPiped(t, args)
	if code != 0 || stderr != "" {
		t.Fatalf("args=%v exit=%d stderr=%q", args, code, stderr)
	}
	if stdout != want {
		t.Errorf("args=%v output changed:\n--- got\n%s\n--- want\n%s", args, stdout, want)
	}
}

// AC-b3a87bab
func TestMetrics_OutputWithoutArgumentsIsUnchanged(t *testing.T) {
	t.Parallel()
	ws := metricsWorkspace(t)
	requireSameOutput(t, "metrics.txt", nil, "metrics", "--workspace", ws)
	requireSameOutput(t, "metrics.json", nil, "metrics", "--workspace", ws, "--json")
}

// AC-659f6d53
func TestMetricsCompare_OutputIsUnchanged(t *testing.T) {
	t.Parallel()
	ws := compareWorkspace(t)
	// 適用の時点はローカルの時刻で置くので、実行する場所の時差で保存の値が変わる。
	replace := map[string]string{"{{applied_at}}": localStamp(t, "2026-03-03", 12)}
	requireSameOutput(t, "metrics_compare.txt", replace, "metrics", "--compare", "C-3", "--workspace", ws)
	requireSameOutput(t, "metrics_compare.json", replace, "metrics", "--compare", "C-3", "--workspace", ws, "--json")
}
