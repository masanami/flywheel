package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは、区切り S2b の全体の確かめ（flywheel#770）で足した確かめを持つ。受入基準の言い回しまで届いていなかった
// 所（CLI のコマンドを通した確かめ）と、全体のレビューで見つかった点の直しを固定する。

// 進められるものが 0 件のワークスペースでは、gh・claude が見つからなくても、cycle は「始めなかった」で終わる
// （終了コード 0。数えは道具を使わない。道具が要るのは、サイクルを始めるときだけ）。
func TestCycle_NothingToAdvance_DoesNotNeedTheTools(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	// 取り込み元の宣言があると、始めるときは gh が要る。0 件なら、gh を探す前に終わる。
	writeSourcesDeclaration(t, ws, `{"version":1,"sources":[{"id":"s","type":"github-issue","repos":["o/r"],"self_assignees":["someone"]}]}`)
	restrictToolDirs(t, 0) // gh も claude も見つからない

	doc := cycleDocAllowNotStarted(t, ws)
	if doc["started"] != false || doc["not_started_reason"] != "nothing_to_advance" || doc["cycle"] != nil {
		t.Fatalf("doc = %v, want started=false, not_started_reason=nothing_to_advance, cycle=null", doc)
	}
	// 進められるものがあれば、道具が無いことは、前と同じくエラーになる。
	createForCase(t, ws)
	code, _, stderr := runCLIRaw(t, "cycle", "--workspace", ws, "--json")
	if code == 0 || !strings.Contains(stderr, "_unavailable") {
		t.Errorf("cycle with work but without the tools: exit=%d stderr=%s, want an *_unavailable error", code, stderr)
	}
}

// AC-10: source_child に行があるストアを `flywheel export` で書き出し、その書き出しから `flywheel import` で再構築すると、
// その行が再構築したストアにある（AC-9 のフォローアップの行は flywheel#1669 で表ごと外した）。
func TestExportImport_AC10_SourceChildRowsSurviveTheCLIRoundTrip(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	copyInitTemplate(t, src) // Init 済みの雛形の複製（flywheel#1534）
	coretest.FillAllTables(t, src)
	rows := func(ws, table string) string {
		return fmt.Sprint(coretest.QueryRows(t, ws, "SELECT * FROM "+table+" ORDER BY id"))
	}
	wantChildren := rows(src, "source_child")
	if n := len(coretest.QueryRows(t, src, "SELECT id FROM source_child")); n < 1 {
		t.Fatalf("setup: source_child rows = %d, want >= 1", n)
	}

	path := filepath.Join(t.TempDir(), "export.json")
	runJSON(t, src, "export", "--out", path)
	dst := t.TempDir()
	copyInitTemplate(t, dst) // Init 済みの雛形の複製（flywheel#1534）
	runJSON(t, dst, "import", "--in", path)

	if got := rows(dst, "source_child"); got != wantChildren { // AC-10
		t.Errorf("AC-10: source_child rows differ after the round trip:\n%s\n---\n%s", wantChildren, got)
	}
}
