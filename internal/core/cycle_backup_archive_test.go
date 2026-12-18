package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// ストアの控え（M5 S5。Git の外・gzip・7 世代）の試験。実ストアと偽の WorkspaceGit を使い、置き場は試験ごとの一時のフォルダにする。
// 時刻・圧縮の途中・削除の口を差し替える試験は、t.Parallel を使わない（差し替えを戻すまで並行の試験が止まる）。

func archiveAgent(dir string) *AgentDeclaration {
	a := defaultAgentDeclaration()
	a.BackupDir, a.BackupDirDeclared = dir, true
	return a
}

func listArchives(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if backupArchiveNameRe.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func readGz(t *testing.T, path string) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// setBackupClock は控えの名前の時刻を、呼ぶたびに 1 秒進む時計にする。
func setBackupClock(t *testing.T, start time.Time) {
	t.Helper()
	old := backupNow
	cur := start
	backupNow = func() time.Time { cur = cur.Add(time.Second); return cur }
	t.Cleanup(func() { backupNow = old })
}

func archiveDirOf(s *Store, base string) string {
	return filepath.Join(base, backupWorkspaceDirName(s.Workspace()))
}

func runBackup(s *Store, g WorkspaceGit, a *AgentDeclaration, n int) BackupResult {
	return s.BackupWorkspace(context.Background(), g, a, fmt.Sprintf("Y-%d", n))
}

// 控え 1 つを作る。展開した中身は同じ周の export.json とバイト単位で一致し、結果の archive がその絶対パス。
// 名前の形・0600・フォルダ 0700・Git の作業ツリーでないワークスペースでも作る・ワークスペースの中には作らない。
func TestBackupArchive_ContentNameModesAndNotGit(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	base := t.TempDir()
	res := runBackup(s, &fakeWorkspaceGit{notTree: true}, archiveAgent(base), 364)
	if res.Outcome != BackupNotGit || res.Archive == "" {
		t.Fatalf("result = %+v, want not_git with an archive", res)
	}
	want, err := os.ReadFile(filepath.Join(s.Workspace(), ".flywheel", "export.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := readGz(t, res.Archive); !bytes.Equal(got, want) {
		t.Errorf("archive content differs from export.json (%d vs %d bytes)", len(got), len(want))
	}
	dir := archiveDirOf(s, base)
	if filepath.Dir(res.Archive) != dir || !filepath.IsAbs(res.Archive) {
		t.Errorf("archive = %s, want an absolute path under %s", res.Archive, dir)
	}
	if !regexp.MustCompile(`^export-\d{8}T\d{6}\.\d{9}Z-Y-364\.json\.gz$`).MatchString(filepath.Base(res.Archive)) {
		t.Errorf("name = %s", filepath.Base(res.Archive))
	}
	if fi, err := os.Stat(res.Archive); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("archive mode = %v (%v), want 0600", fi, err)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode = %v (%v), want 0700", fi, err)
	}
	if rel, err := filepath.Rel(s.Workspace(), res.Archive); err == nil && !strings.HasPrefix(rel, "..") {
		t.Errorf("archive %s is inside the workspace", res.Archive)
	}
	// フォルダの名前は <ワークスペースのフォルダ名>-<解決した絶対パスの SHA-256 の先頭 8 桁>。
	resolved, _ := filepath.EvalSymlinks(s.Workspace())
	sum := sha256.Sum256([]byte(resolved))
	if filepath.Base(dir) != filepath.Base(resolved)+"-"+hex.EncodeToString(sum[:])[:8] {
		t.Errorf("folder = %s", filepath.Base(dir))
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}

// backup_dir を書かないと、既定の置き場（ホームの下）が無ければ作られ、その下のワークスペースごとのフォルダにできる。
func TestBackupArchive_DefaultPlaceUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s := newStoreForTest(t)
	res := runBackup(s, &fakeWorkspaceGit{notTree: true}, defaultAgentDeclaration(), 1)
	base := filepath.Join(home, ".local", "share", "flywheel", "backups")
	if res.Archive == "" || filepath.Dir(res.Archive) != archiveDirOf(s, base) {
		t.Fatalf("result = %+v, want an archive under %s", res, base)
	}
	if fi, err := os.Stat(base); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("default place = %v (%v), want created 0700", fi, err)
	}
}

// 7 世代: 7 つちょうどは消えず、8 つ目でいちばん古い 1 つが消える。名前の形に合わないファイル・フォルダは消えない。
func TestBackupArchive_KeepsSevenGenerationsAndLeavesOtherFiles(t *testing.T) {
	setBackupClock(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	s := newStoreForTest(t)
	base := t.TempDir()
	a := archiveAgent(base)
	g := &fakeWorkspaceGit{notTree: true}
	var first string
	for i := 1; i <= 7; i++ {
		res := runBackup(s, g, a, i)
		if i == 1 {
			first = res.Archive
		}
	}
	dir := archiveDirOf(s, base)
	if n := len(listArchives(t, dir)); n != 7 {
		t.Fatalf("after 7 runs: %d archives, want 7", n)
	}
	other := filepath.Join(dir, "notes.txt")
	lookalikeDir := filepath.Join(dir, "export-20200101T000000.000000000Z-Y-1.json.gz")
	if err := os.WriteFile(other, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lookalikeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	res := runBackup(s, g, a, 8)
	names := listArchives(t, dir)
	if len(names) != 8 { // 名前の形に合うフォルダ 1 つを含む（消さない）
		t.Fatalf("archives = %v", names)
	}
	if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the oldest archive remains: %v", err)
	}
	if _, err := os.Stat(res.Archive); err != nil {
		t.Errorf("new archive: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("non-archive file removed: %v", err)
	}
	if fi, err := os.Stat(lookalikeDir); err != nil || !fi.IsDir() {
		t.Errorf("folder with an archive-like name removed: %v", err)
	}
}

// 手で多く置いてから 1 回回すと 7 つまで減る。
func TestBackupArchive_ManyPlacedByHandShrinkToSeven(t *testing.T) {
	setBackupClock(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	s := newStoreForTest(t)
	base := t.TempDir()
	dir := archiveDirOf(s, base)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("export-2026010%d T000000.000000000Z-Y-%d.json.gz", i%9, i)
		name = strings.ReplaceAll(name, " ", "")
		if i >= 9 {
			name = fmt.Sprintf("export-20260110T0000%02d.000000000Z-Y-%d.json.gz", i, i)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runBackup(s, &fakeWorkspaceGit{notTree: true}, archiveAgent(base), 99)
	if n := len(listArchives(t, dir)); n != 7 {
		t.Errorf("archives = %d, want 7", n)
	}
}

// 時計が戻っても、作ったばかりの控えは消えず、それを含めて 7 つになる（前の控えのうち最も古い 1 つが消える）。
func TestBackupArchive_ClockGoingBackKeepsTheNewArchive(t *testing.T) {
	s := newStoreForTest(t)
	base := t.TempDir()
	dir := archiveDirOf(s, base)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var pre []string
	for i := 1; i <= 7; i++ {
		name := fmt.Sprintf("export-2030010%dT000000.000000000Z-Y-%d.json.gz", i, i)
		pre = append(pre, name)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := backupNow
	backupNow = func() time.Time { return time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { backupNow = old })
	res := runBackup(s, &fakeWorkspaceGit{notTree: true}, archiveAgent(base), 50)
	names := listArchives(t, dir)
	if len(names) != 7 {
		t.Fatalf("archives = %v, want 7", names)
	}
	if _, err := os.Stat(res.Archive); err != nil {
		t.Errorf("new archive was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, pre[0])); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the oldest earlier archive remains")
	}
}

// 同じフォルダの名前で親の違う 2 つのワークスペースが同じ置き場を使っても、片方はもう片方の控えを数えず消さない。
func TestBackupArchive_SharedPlaceDoesNotMixWorkspaces(t *testing.T) {
	setBackupClock(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	root := t.TempDir()
	open := func(parent string) *Store {
		ws := filepath.Join(root, parent, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		copyInitTemplate(t, ws)
		s, err := OpenWorkspace(ws)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	a, b := open("a"), open("b")
	base := t.TempDir()
	ag := archiveAgent(base)
	g := &fakeWorkspaceGit{notTree: true}
	for i := 1; i <= 3; i++ {
		runBackup(b, g, ag, i)
	}
	dirB := archiveDirOf(b, base)
	before := listArchives(t, dirB)
	for i := 1; i <= 10; i++ {
		runBackup(a, g, ag, i)
	}
	dirA := archiveDirOf(a, base)
	if dirA == dirB {
		t.Fatalf("both workspaces share %s", dirA)
	}
	if n := len(listArchives(t, dirA)); n != 7 {
		t.Errorf("a: %d archives, want 7", n)
	}
	if after := listArchives(t, dirB); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Errorf("b changed: %v -> %v", before, after)
	}
}

// 正しくない backup_dir は config_invalid（周を始めない）。外の存在しないフォルダは通る。
func TestLoadAgentDeclaration_BackupDirValidation(t *testing.T) {
	t.Parallel()
	cases := map[string]func(ws string, t *testing.T) string{
		"empty":            func(string, *testing.T) string { return `""` },
		"null":             func(string, *testing.T) string { return `null` },
		"number":           func(string, *testing.T) string { return `5` },
		"relative":         func(string, *testing.T) string { return `"backups"` },
		"workspace itself": func(ws string, _ *testing.T) string { return fmt.Sprintf("%q", ws) },
		"under workspace": func(ws string, _ *testing.T) string {
			return fmt.Sprintf("%q", filepath.Join(ws, "x", "y"))
		},
		"symlink inside": func(ws string, t *testing.T) string {
			l := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(ws, l); err != nil {
				t.Fatal(err)
			}
			return fmt.Sprintf("%q", filepath.Join(l, "z"))
		},
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ws := writeAgentJSON(t, `{"version":1}`)
			v := value(ws, t)
			if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(`{"version":1,"backup_dir":`+v+`}`), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadAgentDeclaration(ws); !errors.Is(err, ErrConfigInvalid) {
				t.Errorf("error = %v, want ErrConfigInvalid", err)
			}
		})
	}
	t.Run("outside and missing is valid", func(t *testing.T) {
		t.Parallel()
		w := writeAgentJSON(t, fmt.Sprintf(`{"version":1,"backup_dir":%q}`, filepath.Join(t.TempDir(), "missing")))
		decl, err := LoadAgentDeclaration(w)
		if err != nil || !decl.BackupDirDeclared {
			t.Fatalf("decl = %+v, err = %v", decl, err)
		}
	})
}

// 置き場の失敗（無い・同じ名前の普通のファイル）: failed・detail に置き場のパスと理由・archive 空・
// 指定したフォルダは作られず既定の置き場にも増えない・記憶の差のコミットは続く。
func TestBackupArchive_PlaceFailureStillCommitsMemoryAndWritesNowhereElse(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, kind := range []string{"missing", "file"} {
		t.Run(kind, func(t *testing.T) {
			s := newStoreForTest(t)
			base := filepath.Join(t.TempDir(), "gone")
			if kind == "file" {
				if err := os.WriteFile(base, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			a := archiveAgent(base)
			a.MemoryDir, a.MemoryDirDeclared = "mem", true
			g := &fakeWorkspaceGit{changed: true, sha: "feed01"}
			res := runBackup(s, g, a, 1)
			if res.Outcome != BackupFailed || res.Archive != "" || !strings.Contains(res.Detail, base) {
				t.Fatalf("result = %+v, want failed with the place path and no archive", res)
			}
			if res.Commit != "feed01" {
				t.Errorf("commit = %q, want the memory commit to continue", res.Commit)
			}
			if kind == "missing" {
				if _, err := os.Stat(base); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the specified folder was created: %v", err)
				}
			}
			if _, err := os.Stat(filepath.Join(home, ".local")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the default place was written: %v", err)
			}
		})
	}
}

// 書き込めない置き場: failed で、前からある控えは 1 つも消えない（root では成り立たないので飛ばす）。
func TestBackupArchive_UnwritablePlaceKeepsEarlierArchives(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not restrict root")
	}
	s := newStoreForTest(t)
	base := t.TempDir()
	dir := archiveDirOf(s, base)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 8; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("export-2026010%dT000000.000000000Z-Y-%d.json.gz", i, i)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	res := runBackup(s, &fakeWorkspaceGit{notTree: true}, archiveAgent(base), 1)
	if res.Outcome != BackupFailed || !strings.Contains(res.Detail, dir) || res.Archive != "" {
		t.Fatalf("result = %+v", res)
	}
	_ = os.Chmod(dir, 0o700)
	if n := len(listArchives(t, dir)); n != 8 {
		t.Errorf("archives = %d, want the 8 earlier ones untouched", n)
	}
}

// 書き出しの失敗: failed・archive と commit が空・新しい控えができず前の控えは変わらない・記憶のコミットを呼ばない。
func TestBackupArchive_ExportFailureMakesNoArchiveAndNoCommit(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	base := t.TempDir()
	a := archiveAgent(base)
	a.MemoryDir, a.MemoryDirDeclared = "mem", true
	g := &fakeWorkspaceGit{changed: true}
	runBackup(s, &fakeWorkspaceGit{notTree: true}, archiveAgent(base), 1)
	dir := archiveDirOf(s, base)
	before := listArchives(t, dir)
	exp := filepath.Join(s.Workspace(), ".flywheel", "export.json")
	if err := os.Remove(exp); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(exp, 0o755); err != nil {
		t.Fatal(err)
	}
	res := runBackup(s, g, a, 2)
	if res.Outcome != BackupFailed || res.Detail == "" || res.Archive != "" || res.Commit != "" {
		t.Fatalf("result = %+v", res)
	}
	if strings.Join(listArchives(t, dir), ",") != strings.Join(before, ",") {
		t.Errorf("archives changed: %v", listArchives(t, dir))
	}
	for _, c := range g.calls {
		if c == "CommitPaths" {
			t.Errorf("commit was attempted after an export failure")
		}
	}
}

// 置き場の失敗とコミットの失敗が重なると、detail に両方の理由が出る。
func TestBackupArchive_PlaceAndCommitFailuresBothReported(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	base := filepath.Join(t.TempDir(), "gone")
	a := archiveAgent(base)
	a.MemoryDir, a.MemoryDirDeclared = "mem", true
	res := runBackup(s, &fakeWorkspaceGit{changed: true, commitErr: errors.New("hook rejected")}, a, 1)
	if res.Outcome != BackupFailed || !strings.Contains(res.Detail, base) || !strings.Contains(res.Detail, "hook rejected") {
		t.Errorf("result = %+v, want both reasons", res)
	}
}

// 控えを書いている途中の失敗: 名前の形に合う書きかけも一時ファイルも残らず、前からある控えの数は変わらない。
func TestBackupArchive_FailureMidWriteLeavesNoPartialFile(t *testing.T) {
	s := newStoreForTest(t)
	base := t.TempDir()
	a := archiveAgent(base)
	g := &fakeWorkspaceGit{notTree: true}
	runBackup(s, g, a, 1)
	dir := archiveDirOf(s, base)
	before := listArchives(t, dir)
	oc, oh := backupChunkSize, backupChunkHook
	backupChunkSize = 64
	backupChunkHook = func(_ context.Context, chunk int) error {
		if chunk == 2 {
			return errors.New("disk full")
		}
		return nil
	}
	t.Cleanup(func() { backupChunkSize, backupChunkHook = oc, oh })
	res := runBackup(s, g, a, 2)
	if res.Outcome != BackupFailed || !strings.Contains(res.Detail, "disk full") || res.Archive != "" {
		t.Fatalf("result = %+v", res)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != len(before) {
		t.Errorf("entries = %d, want only the %d earlier archives", len(entries), len(before))
	}
}

// 古い控えの削除だけの失敗: failed にならず detail に出る。次の周で消せれば 7 世代に戻る。
func TestBackupArchive_PruneFailureIsNotFailed(t *testing.T) {
	setBackupClock(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	s := newStoreForTest(t)
	base := t.TempDir()
	a := archiveAgent(base)
	g := &fakeWorkspaceGit{notTree: true}
	for i := 1; i <= 7; i++ {
		runBackup(s, g, a, i)
	}
	old := backupRemove
	backupRemove = func(string) error { return errors.New("busy") }
	res := runBackup(s, g, a, 8)
	backupRemove = old
	if res.Outcome == BackupFailed || res.Archive == "" || !strings.Contains(res.Detail, "busy") {
		t.Fatalf("result = %+v, want not failed and the removal reason in detail", res)
	}
	dir := archiveDirOf(s, base)
	if n := len(listArchives(t, dir)); n != 8 {
		t.Fatalf("archives = %d, want 8 while removal fails", n)
	}
	runBackup(s, g, a, 9)
	if n := len(listArchives(t, dir)); n != 7 {
		t.Errorf("archives = %d, want 7 after removal works again", n)
	}
}

// 圧縮の途中で期限が切れると failed・detail の先頭が timeout・書きかけは残らず・記憶のコミットへ進まない。
func TestBackupArchive_TimeoutDuringArchiveStopsWithoutPartialFileOrCommit(t *testing.T) {
	s := newStoreForTest(t)
	base := t.TempDir()
	a := archiveAgent(base)
	a.MemoryDir, a.MemoryDirDeclared = "mem", true
	g := &fakeWorkspaceGit{changed: true}
	ot, oc, oh := backupTimeout, backupChunkSize, backupChunkHook
	backupTimeout = 50 * time.Millisecond
	backupChunkSize = 64
	backupChunkHook = func(ctx context.Context, chunk int) error {
		if chunk == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	t.Cleanup(func() { backupTimeout, backupChunkSize, backupChunkHook = ot, oc, oh })
	res := runBackup(s, g, a, 1)
	if res.Outcome != BackupFailed || !strings.HasPrefix(res.Detail, "timeout") {
		t.Fatalf("result = %+v, want failed with detail starting with timeout", res)
	}
	if entries, _ := os.ReadDir(archiveDirOf(s, base)); len(entries) != 0 {
		t.Errorf("leftover files: %v", entries)
	}
	for _, c := range g.calls {
		if c == "CommitPaths" {
			t.Errorf("commit ran after the timeout")
		}
	}
}

// 周の中で控えの作成が期限切れになっても、周は閉じて排他を解放し、結果と作業ログに archive の項目がある。
func TestRunCycle_BackupArchiveTimeoutStillClosesTheCycle(t *testing.T) {
	ot, oc, oh := backupTimeout, backupChunkSize, backupChunkHook
	backupTimeout = 100 * time.Millisecond
	backupChunkSize = 64
	backupChunkHook = func(ctx context.Context, chunk int) error {
		if chunk == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	t.Cleanup(func() { backupTimeout, backupChunkSize, backupChunkHook = ot, oc, oh })
	f := newCycleFixture(t)
	f.agent.BackupDir, f.agent.BackupDirDeclared = t.TempDir(), true
	in := f.input(mineThenPlanInvoker(t))
	in.WorkspaceGit = &fakeWorkspaceGit{notTree: true}
	res := f.run(t, in)
	b := res.Phases[len(res.Phases)-1].Backup
	if b == nil || b.Outcome != BackupFailed || !strings.HasPrefix(b.Detail, "timeout") {
		t.Fatalf("backup = %+v, want failed with timeout", b)
	}
	if res.Cycle.Result != CycleResultCompleted {
		t.Errorf("cycle result = %s", res.Cycle.Result)
	}
	st, err := f.s.ReadCycleStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.LockHeld {
		t.Errorf("status = %+v, want the lock released", st)
	}
	// 名前付きの排他 backup は LockHeld に入らないので、取り直せることで解放を確かめる。
	rel, err := f.s.acquireNamedLock(context.Background(), backupLockName, res.Cycle.ID)
	if err != nil {
		t.Fatalf("backup lock was not released: %v", err)
	}
	rel()
}

// 周を回すと、結果の archive が控えを指し、作業ログ（action=backup）の after にも archive が入る。
func TestRunCycle_BackupResultAndActivityLogCarryArchive(t *testing.T) {
	f := newCycleFixture(t)
	base := t.TempDir()
	f.agent.BackupDir, f.agent.BackupDirDeclared = base, true
	in := f.input(mineThenPlanInvoker(t))
	in.WorkspaceGit = &fakeWorkspaceGit{notTree: true}
	res := f.run(t, in)
	b := res.Phases[len(res.Phases)-1].Backup
	if b == nil || b.Archive == "" {
		t.Fatalf("backup = %+v, want an archive", b)
	}
	if _, err := os.Stat(b.Archive); err != nil {
		t.Fatal(err)
	}
	rows := backupActivities(t, f.s)
	if len(rows) != 1 {
		t.Fatalf("activities = %+v", rows)
	}
	var after map[string]any
	if err := json.Unmarshal(rows[0].After, &after); err != nil {
		t.Fatal(err)
	}
	if _, has := after["export_tracked"]; has || after["archive"] != b.Archive {
		t.Errorf("after = %v, want archive %s and no export_tracked", after, b.Archive)
	}
}

// ワークスペース別フォルダがシンボリックリンクなら、リンク先（ワークスペースの中など）へ書かず、削除もしない。
func TestBackupArchive_SymlinkedWorkspaceFolderIsRefused(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	base := t.TempDir()
	victim := filepath.Join(s.Workspace(), "mem")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(victim, "export-20200101T000000.000000000Z-Y-1.json.gz")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, archiveDirOf(s, base)); err != nil {
		t.Fatal(err)
	}
	res := runBackup(s, &fakeWorkspaceGit{notTree: true}, archiveAgent(base), 1)
	if res.Outcome != BackupFailed || res.Archive != "" {
		t.Fatalf("result = %+v, want failed without an archive", res)
	}
	entries, _ := os.ReadDir(victim)
	if len(entries) != 1 {
		t.Errorf("the link target was changed: %v", entries)
	}
}

// ".." を含む backup_dir は、リンクの解決前に畳むと別の場所を指すので config_invalid。
func TestLoadAgentDeclaration_BackupDirWithDotDotIsInvalid(t *testing.T) {
	t.Parallel()
	ws := writeAgentJSON(t, fmt.Sprintf(`{"version":1,"backup_dir":%q}`, t.TempDir()+"/link/../backups"))
	if _, err := LoadAgentDeclaration(ws); !errors.Is(err, ErrConfigInvalid) {
		t.Errorf("error = %v, want ErrConfigInvalid", err)
	}
}

// 設定の更新も、ワークスペースの中の backup_dir を持つ宣言を検査で断り、書かない。
func TestUpdateSettings_RejectsDeclarationWithBackupDirInsideWorkspace(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	body := fmt.Sprintf(`{"version":1,"backup_dir":%q}`, filepath.Join(s.Workspace(), "inside"))
	path := filepath.Join(s.Workspace(), ".flywheel", "agent.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	m := AutonomyDelegated
	if _, err := s.UpdateSettings(context.Background(), nil, SettingsUpdate{Autonomy: &m}, settingsAtt(t)); err == nil {
		t.Fatal("UpdateSettings succeeded, want an error")
	}
	if got, _ := os.ReadFile(path); string(got) != body {
		t.Errorf("agent.json was rewritten: %s", got)
	}
}

// 周の中で控えの作成が失敗しても周は completed で、控えは増えず、期限切れの後は排他 backup を取り直せる。
func TestRunCycle_PlaceFailureCompletesAndBackupLockIsReacquirable(t *testing.T) {
	f := newCycleFixture(t)
	f.agent.BackupDir, f.agent.BackupDirDeclared = filepath.Join(t.TempDir(), "gone"), true
	in := f.input(mineThenPlanInvoker(t))
	in.WorkspaceGit = &fakeWorkspaceGit{notTree: true}
	res := f.run(t, in)
	b := res.Phases[len(res.Phases)-1].Backup
	if b == nil || b.Outcome != BackupFailed || b.Archive != "" || res.Cycle.Result != CycleResultCompleted {
		t.Fatalf("backup = %+v, cycle = %s", b, res.Cycle.Result)
	}
	if _, err := os.Stat(f.agent.BackupDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the specified folder was created: %v", err)
	}
	rel, err := f.s.acquireNamedLock(context.Background(), backupLockName, res.Cycle.ID)
	if err != nil {
		t.Fatalf("backup lock was not released: %v", err)
	}
	rel()
}
