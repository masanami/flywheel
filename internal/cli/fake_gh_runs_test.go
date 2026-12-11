package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeGHRuns は、CI の run を読む gh（api の compare・run list・run view）の偽物。応答は fixtures のディレクトリの JSON で、
// --jq の式は本物の jq に通す（ジョブの名前や結論を選ぶ式も試験の対象にする）。呼び出しは calls に 1 行ずつ残す。
//
//	compare.json            gh api …/compare/… の応答
//	list-<コミット>.json    gh run list --commit <コミット> の応答（--commit が無ければ list-.json）。無ければ []
//	view-<run の id>.json   gh run view <id> の応答
//
// TEST_GH_FAIL が api・list・view のいずれかなら、その呼び出しを失敗させる。
const fakeGHRuns = `#!/bin/sh
printf '%s\n' "$*" >>"$TEST_GH_DIR/calls"
expr=''
commit=''
prev=''
for a in "$@"; do
  [ "$prev" = --jq ] && expr=$a
  [ "$prev" = --commit ] && commit=$a
  prev=$a
done
case "$1" in
api) kind=api; file="$TEST_GH_DIR/compare.json" ;;
run)
  case "$2" in
  list) kind=list; file="$TEST_GH_DIR/list-$commit.json" ;;
  view) kind=view; file="$TEST_GH_DIR/view-$3.json" ;;
  *) exit 1 ;;
  esac ;;
*) exit 1 ;;
esac
if [ "${TEST_GH_FAIL:-}" = "$kind" ]; then echo 'gh: boom' >&2; exit 1; fi
if [ ! -f "$file" ]; then
  [ "$kind" = list ] || { echo "gh: no fixture $file" >&2; exit 1; }
  echo '[]' | jq -r "$expr"
  exit
fi
jq -r "$expr" "$file"
`

// フルの run（Go の全試験のジョブが success）と、軽い run（そのジョブが skipped）の gh run view の応答。
const (
	fullRunJobs  = `{"jobs":[{"name":"check (ubuntu-latest)","conclusion":"success"},{"name":"go-test","conclusion":"success"},{"name":"e2e-real","conclusion":"success"}]}`
	lightRunJobs = `{"jobs":[{"name":"check (ubuntu-latest)","conclusion":"success"},{"name":"go-test","conclusion":"skipped"},{"name":"e2e-real","conclusion":"success"}]}`
)

// newFakeGH は偽の gh を置いたディレクトリ（PATH の先頭に足し、TEST_GH_DIR にも渡す）を作る。
func newFakeGH(t *testing.T, fixtures map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := writeExecutable(filepath.Join(dir, "gh"), []byte(fakeGHRuns)); err != nil {
		t.Fatal(err)
	}
	for name, content := range fixtures {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func fakeGHCalls(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}
