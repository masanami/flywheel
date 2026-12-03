package cli

import (
	"strings"
	"testing"
)

// `flywheel init --help` は使い方を出し、共通フラグを置く位置も示す。
func TestCommandHelp_InitShowsWhereCommonFlagsGo(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"init", "--help"}, {"--help"}} {
		code, out, errOut := runHelp(args...)
		if code != 0 || errOut != "" || !strings.Contains(out, "init [--workspace <dir>]") ||
			!strings.Contains(out, "共通フラグはコマンドの後ろに置く（例: flywheel init --workspace <dir>）") {
			t.Errorf("%v: exit %d stderr %q stdout:\n%s", args, code, errOut, out)
		}
	}
}

// 共通フラグをコマンドの前に置くと、何も実行せず、正しい位置を示して使い方の誤りにする。
func TestRun_CommonFlagBeforeTheCommandExplainsThePosition(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, args := range [][]string{{"--workspace", dir, "init"}, {"--workspace=" + dir, "init", "--help"}, {"--json", "status"}} {
		code, out, errOut := runHelp(args...)
		if code != 2 || out != "" || !strings.Contains(errOut, "共通フラグはコマンドの後ろに置いてください") {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out, errOut)
		}
	}
	if code, _, errOut := runHelp("no-such"); code != 2 || strings.Contains(errOut, "共通フラグ") {
		t.Errorf("no-such: exit %d stderr %q", code, errOut)
	}
}
