package core

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// このファイルは、要求の文書の試作の記録（request_document.prototype_name）と、課題の詳細の request_document.prototype
// （docs/features/request-document.md の「試作の記録」。flywheel#2125）を、実ストアと実ファイルで確かめる。

// putPrototype は試作の置き場 .flywheel/request-inbox/prototypes/<name>/ に files（名前 → 本文）を置く。
func putPrototype(t *testing.T, ws, name string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(ws, ".flywheel", "request-inbox", "prototypes", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, body := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// createWithDocument は要求の文書 name.md（要求の文書の置き場の直下）から、課題か要求の記録を作り、課題の詳細を返す。
// via は "challenge"（flywheel create --request-file）か "requirement"（要求の記録を作り、それを指す課題を作る）。abs が偽ならワークスペースからの相対のパスで渡す。
func createWithDocument(t *testing.T, s *Store, ws, via, name string, abs bool) *ChallengeDetail {
	t.Helper()
	p := writeRequestFile(t, ws, name+".md", "# "+name+"\n要求の本文\n")
	if !abs {
		p = filepath.Join(".flywheel", "request-inbox", name+".md")
	}
	if via == "challenge" {
		return createWithRequestFile(t, s, "課題 "+name, p)
	}
	req, err := s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "要求 " + name, RequestFile: &p})
	if err != nil {
		t.Fatal(err)
	}
	return createAndShow(t, s, CreateInput{Title: "課題 " + name, Requirement: &req.ID})
}

func wantPrototype(t *testing.T, d *ChallengeDetail, name string, files ...string) {
	t.Helper()
	if files == nil {
		files = []string{}
	}
	p := d.RequestDocument.Prototype
	if p == nil || p.Name != name || !reflect.DeepEqual(p.Files, files) {
		t.Fatalf("Prototype = %+v, want name %q files %v", p, name, files)
	}
}

// 完了条件 1・2: 作成の 2 つの口 × 相対・絶対のパスで、置き場があれば名前が記録され、課題の詳細で開ける先が読める。
func TestRequestDocumentPrototype_RecordedFromBothEntrancesWithRelativeAndAbsolutePaths(t *testing.T) {
	t.Parallel()
	for _, via := range []string{"challenge", "requirement"} {
		for _, abs := range []bool{false, true} {
			name := "通知 まとめ-" + via
			if abs {
				name += "-abs"
			}
			t.Run(name, func(t *testing.T) {
				s, ws := newWorkspaceStore(t)
				putPrototype(t, ws, name, map[string]string{"index.html": "<p>x</p>", "other.html": "y"})
				d := createWithDocument(t, s, ws, via, name, abs)
				wantPrototype(t, d, name, "index.html")
			})
		}
	}
}

// 完了条件 5: 作った時点で置き場が無い・条件に合わない文書からは記録せず、作成は成功する。
func TestRequestDocumentPrototype_NotRecordedWhenTheConditionsDoNotHold(t *testing.T) {
	t.Parallel()
	inbox := func(ws string) string { return filepath.Join(ws, ".flywheel", "request-inbox") }
	cases := map[string]func(t *testing.T, ws string) string{
		"no prototype": func(t *testing.T, ws string) string {
			return writeRequestFile(t, ws, "n.md", "本文")
		},
		"prototype is a file": func(t *testing.T, ws string) string {
			putPrototype(t, ws, "", map[string]string{"n": "file"})
			return writeRequestFile(t, ws, "n.md", "本文")
		},
		"prototype is a symlink": func(t *testing.T, ws string) string {
			other := t.TempDir()
			putPrototype(t, ws, "keep", nil)
			if err := os.Symlink(other, filepath.Join(inbox(ws), "prototypes", "n")); err != nil {
				t.Fatal(err)
			}
			return writeRequestFile(t, ws, "n.md", "本文")
		},
		"request-inbox is a symlink": func(t *testing.T, ws string) string {
			target := filepath.Join(t.TempDir(), "inbox")
			if err := os.MkdirAll(filepath.Join(target, "prototypes", "n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "n.md"), []byte("本文"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, inbox(ws)); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(inbox(ws), "n.md")
		},
		"document in a sub directory": func(t *testing.T, ws string) string {
			putPrototype(t, ws, "n", nil)
			return writeRequestFile(t, ws, filepath.Join("sub", "n.md"), "本文")
		},
		"document outside request-inbox": func(t *testing.T, ws string) string {
			putPrototype(t, ws, "n", nil)
			p := filepath.Join(ws, "docs", "n.md")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("本文"), 0o644); err != nil {
				t.Fatal(err)
			}
			return p
		},
		"not a .md file": func(t *testing.T, ws string) string {
			putPrototype(t, ws, "n", nil)
			return writeRequestFile(t, ws, "n.txt", "本文")
		},
		"empty name": func(t *testing.T, ws string) string {
			putPrototype(t, ws, "", map[string]string{"x": "y"})
			return writeRequestFile(t, ws, ".md", "本文")
		},
		"name is a dot": func(t *testing.T, ws string) string {
			putPrototype(t, ws, ".", nil)
			return writeRequestFile(t, ws, "..md", "本文")
		},
		"name is two dots": func(t *testing.T, ws string) string {
			return writeRequestFile(t, ws, "...md", "本文")
		},
		"name has a backslash": func(t *testing.T, ws string) string {
			putPrototype(t, ws, `a\b`, nil)
			return writeRequestFile(t, ws, `a\b.md`, "本文")
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			s, ws := newWorkspaceStore(t)
			p := setup(t, ws)
			for _, via := range []string{"challenge", "requirement"} {
				var d *ChallengeDetail
				if via == "challenge" {
					d = createWithRequestFile(t, s, "c", p)
				} else {
					req, err := s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "r", RequestFile: &p})
					if err != nil {
						t.Fatalf("CreateRequirement must succeed: %v", err)
					}
					d = createAndShow(t, s, CreateInput{Title: "s", Requirement: &req.ID})
				}
				if d.RequestDocument == nil || d.RequestDocument.Prototype != nil {
					t.Errorf("%s: RequestDocument = %+v, want a document without a prototype", via, d.RequestDocument)
				}
			}
			if n := countRows(t, s, `SELECT COUNT(*) FROM request_document WHERE prototype_name IS NOT NULL`); n != 0 {
				t.Errorf("recorded names = %d, want 0", n)
			}
		})
	}
}

// 名前は試作を開く口の検査に通り、UTF-8 として正しいものだけを記録する（不正な UTF-8 は Export を壊す）。
func TestRequestDocumentPrototype_NameValidity(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"notify": true, "通知 まとめ": true, "a.b": true, "100%": true, "a#b": true,
		"": false, ".": false, "..": false, `a\b`: false, "a/b": false, "a\x00b": false, "bad\xff": false,
	} {
		if got := validPrototypeName(name); got != want {
			t.Errorf("validPrototypeName(%q) = %v, want %v", name, got, want)
		}
	}
}

// ワークスペースのパスがリンクを通っていても、実体のパスで渡しても記録される（macOS の /var と /private/var の違いを Linux でも作る）。
func TestRequestDocumentPrototype_RecordedWhenThePathGoesThroughASymlinkedWorkspace(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	putPrototype(t, ws, "notify", map[string]string{"index.html": "x"})
	writeRequestFile(t, ws, "notify.md", "本文")
	link := filepath.Join(t.TempDir(), "ws-link")
	if err := os.Symlink(ws, link); err != nil {
		t.Fatal(err)
	}
	via := filepath.Join(link, ".flywheel", "request-inbox", "notify.md")
	wantPrototype(t, createWithRequestFile(t, s, "リンク経由", via), "notify", "index.html")
	resolved, err := filepath.EvalSymlinks(filepath.Join(ws, ".flywheel", "request-inbox", "notify.md"))
	if err != nil {
		t.Fatal(err)
	}
	wantPrototype(t, createWithRequestFile(t, s, "実体のパス", resolved), "notify", "index.html")
}

// 境界: 置き場が空のディレクトリでも記録される（開けるものは無い）。index.html が読めなくても記録される。
func TestRequestDocumentPrototype_RecordedForAnEmptyDirectoryAndAnUnreadableIndex(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	putPrototype(t, ws, "empty", nil)
	wantPrototype(t, createWithDocument(t, s, ws, "challenge", "empty", true), "empty")

	dir := putPrototype(t, ws, "locked", map[string]string{"index.html": "x"})
	if err := os.Chmod(filepath.Join(dir, "index.html"), 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(filepath.Join(dir, "index.html")); err == nil {
		_ = f.Close()
		t.Skip("running as a user that can read a 0000 file (root); an unreadable index.html cannot be made")
	}
	wantPrototype(t, createWithDocument(t, s, ws, "challenge", "locked", true), "locked")
}

// 絶対のパスはどこにも保存しない（書き出しにワークスペースのパスが出ない）。
func TestRequestDocumentPrototype_NoAbsolutePathIsStored(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	putPrototype(t, ws, "notify", map[string]string{"index.html": "x"})
	createWithDocument(t, s, ws, "challenge", "notify", true)
	if data := mustExport(t, s); strings.Contains(string(data), ws) || strings.Contains(string(data), strings.TrimPrefix(ws, "/private")) {
		t.Errorf("the export contains the workspace path %q", ws)
	}
}

// 開く先: index.html があればそれ 1 件だけ（ほかにファイルがあっても）。
func TestRequestDocumentPrototype_IndexHTMLIsTheOnlyTargetWhenPresent(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	putPrototype(t, ws, "notify", map[string]string{"index.html": "x", "a.html": "y", "b.css": "z"})
	wantPrototype(t, createWithDocument(t, s, ws, "challenge", "notify", true), "notify", "index.html")
}

// 開く先: index.html が無ければ、直下の開けるファイルを名前順に。下の階層・`.` で始まる名前・リンク・読めないものは並べない。
func TestRequestDocumentPrototype_WithoutIndexListsTheOpenableFilesByName(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	dir := putPrototype(t, ws, "notify", map[string]string{"b.html": "b", "a.html": "a", "c 日本語.png": "c", ".DS_Store": "x"})
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "deep.html"), []byte("d"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "a.html"), filepath.Join(dir, "link.html")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "locked.html"), []byte("l"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "locked.html"), 0); err != nil {
		t.Fatal(err)
	}
	locked := true
	if f, err := os.Open(filepath.Join(dir, "locked.html")); err == nil {
		_ = f.Close()
		locked = false
	}
	d := createWithDocument(t, s, ws, "challenge", "notify", true)
	want := []string{"a.html", "b.html", "c 日本語.png"}
	if !locked {
		want = []string{"a.html", "b.html", "c 日本語.png", "locked.html"}
	}
	wantPrototype(t, d, "notify", want...)
}

// index.html がリンクかディレクトリなら無いものとして、直下のほかのファイルを並べる。
func TestRequestDocumentPrototype_IndexThatIsALinkOrADirectoryIsSkipped(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	dir := putPrototype(t, ws, "linked", map[string]string{"real.html": "x"})
	if err := os.Symlink(filepath.Join(dir, "real.html"), filepath.Join(dir, "index.html")); err != nil {
		t.Fatal(err)
	}
	wantPrototype(t, createWithDocument(t, s, ws, "challenge", "linked", true), "linked", "real.html")

	dir = putPrototype(t, ws, "dirindex", map[string]string{"page.html": "x"})
	if err := os.MkdirAll(filepath.Join(dir, "index.html"), 0o755); err != nil {
		t.Fatal(err)
	}
	wantPrototype(t, createWithDocument(t, s, ws, "challenge", "dirindex", true), "dirindex", "page.html")
}

// 完了条件 4: ファイルが無くなると Files が空になり、詳細のほかの項目は読める。有無はストアに書かず、置き直せばまた開ける。後から直せば直した後のものが開く。
func TestRequestDocumentPrototype_ChecksTheFilesOnEveryRead(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	dir := putPrototype(t, ws, "notify", map[string]string{"index.html": "x"})
	d := createWithDocument(t, s, ws, "challenge", "notify", true)
	wantPrototype(t, d, "notify", "index.html")
	before := showDetail(t, s, d.ID)

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	gone := showDetail(t, s, d.ID)
	wantPrototype(t, gone, "notify")
	if gone.Title != before.Title || gone.RequestDocument.Body != before.RequestDocument.Body || gone.RequestDocument.SHA256 != before.RequestDocument.SHA256 || gone.Status != before.Status {
		t.Errorf("the rest of the detail changed: %+v", gone)
	}

	// 中のファイルだけ消した・.DS_Store だけ残した場合も「もう無い」。
	putPrototype(t, ws, "notify", map[string]string{".DS_Store": "x"})
	wantPrototype(t, showDetail(t, s, d.ID), "notify")
	// 置き場がファイルに置き換わった場合も同じ。
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantPrototype(t, showDetail(t, s, d.ID), "notify")
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}

	// 置き直せばまた開ける。直した後の構成が読める（写しを持たない）。
	putPrototype(t, ws, "notify", map[string]string{"index.html": "new"})
	wantPrototype(t, showDetail(t, s, d.ID), "notify", "index.html")
	if err := os.Remove(filepath.Join(dir, "index.html")); err != nil {
		t.Fatal(err)
	}
	putPrototype(t, ws, "notify", map[string]string{"z.html": "z", "a.html": "a"})
	wantPrototype(t, showDetail(t, s, d.ID), "notify", "a.html", "z.html")
}

// 完了条件 5: 作った時点で試作が無かった課題は、後から同じ名前の試作を置いても何も出ない。
func TestRequestDocumentPrototype_NotPickedUpWhenThePrototypeIsPlacedAfterCreation(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	d := createWithDocument(t, s, ws, "challenge", "late", true)
	putPrototype(t, ws, "late", map[string]string{"index.html": "x"})
	if got := showDetail(t, s, d.ID).RequestDocument; got == nil || got.Prototype != nil {
		t.Errorf("RequestDocument = %+v, want a document without a prototype", got)
	}
}

// 読む順: 課題自身の文書に試作の記録が無ければ、要求の記録の文書に試作があっても出さない（当たった文書の記録だけを使う）。
func TestRequestDocumentPrototype_OnlyTheDocumentThatIsReadCounts(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	putPrototype(t, ws, "req", map[string]string{"index.html": "x"})
	rp := writeRequestFile(t, ws, "req.md", "要求の本文")
	req, err := s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "r", RequestFile: &rp})
	if err != nil {
		t.Fatal(err)
	}
	own := createWithRequestFile(t, s, "own", writeRequestFile(t, ws, "own.md", "課題の本文"))
	rid := strings.TrimPrefix(req.ID, "RQ-")
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET requirement_id = ? WHERE id = ?`, rid, mustParseChallengeID(t, own.ID))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got := showDetail(t, s, own.ID).RequestDocument
	if got == nil || got.Kind != RequestDocumentKindChallenge || got.Prototype != nil {
		t.Errorf("RequestDocument = %+v, want the challenge's own document without a prototype", got)
	}
}

// 取り込んだ Issue の本文（種類 issue）には出さない。
func TestRequestDocumentPrototype_NotShownForAnIssueBody(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {issueFixture("o/r#1", "https://github.com/o/r/issues/1", "t1", "Issue の本文", "carol", nil, nil)},
	}}
	_, id := ingestOne(t, s, up)
	putPrototype(t, s.Workspace(), "t1", map[string]string{"index.html": "x"})
	if got := showDetail(t, s, id).RequestDocument; got == nil || got.Kind != RequestDocumentKindIssue || got.Prototype != nil {
		t.Errorf("RequestDocument = %+v, want kind issue without a prototype", got)
	}
}

// 完了条件 6: 課題と要求の記録の両方で、書き出し・読み戻しの後も記録が同じで、2 回目の書き出しがバイト単位で同じ。
func TestRequestDocumentPrototype_ExportImportRoundTrip(t *testing.T) {
	t.Parallel()
	src, ws := newWorkspaceStore(t)
	putPrototype(t, ws, "own", map[string]string{"index.html": "x"})
	putPrototype(t, ws, "viareq", map[string]string{"b.html": "x", "a.html": "y"})
	own := createWithDocument(t, src, ws, "challenge", "own", true)
	via := createWithDocument(t, src, ws, "requirement", "viareq", true)
	plain := createWithRequestFile(t, src, "plain", writeRequestFile(t, ws, "plain.md", "試作なし"))
	data := mustExport(t, src)

	dst, dir := newWorkspaceStore(t)
	// 別のワークスペースへ読み戻すので、読む側にも同じ置き場を用意する。
	putPrototype(t, dir, "own", map[string]string{"index.html": "x"})
	putPrototype(t, dir, "viareq", map[string]string{"b.html": "x", "a.html": "y"})
	if _, err := dst.Import(context.Background(), data); err != nil {
		t.Fatalf("Import: %v", err)
	}
	wantPrototype(t, showDetail(t, dst, own.ID), "own", "index.html")
	wantPrototype(t, showDetail(t, dst, via.ID), "viareq", "a.html", "b.html")
	if got := showDetail(t, dst, plain.ID).RequestDocument; got == nil || got.Prototype != nil {
		t.Errorf("plain: %+v", got)
	}
	if again := mustExport(t, dst); string(again) != string(data) {
		t.Error("the second export differs from the first")
	}
}

// 版 76 の書き出し（列が無い）は、要求の文書の本文を保ったまま、試作の記録が空として読める。版 77 の書き出しで列が欠ければ断る。
func TestRequestDocumentPrototype_ImportOfAVersion76ExportHasNoPrototypeNames(t *testing.T) {
	t.Parallel()
	src, ws := newWorkspaceStore(t)
	putPrototype(t, ws, "notify", map[string]string{"index.html": "x"})
	d := createWithDocument(t, src, ws, "challenge", "notify", true)
	data := mustExport(t, src)

	dropColumn := func(doc map[string]any) {
		for _, row := range doc["tables"].(map[string]any)["request_document"].([]any) {
			delete(row.(map[string]any), "prototype_name")
		}
	}
	legacy := replaceJSON(t, data, func(doc map[string]any) {
		doc["schema_version"] = 76
		dropColumn(doc)
	})
	dst, dir := newWorkspaceStore(t)
	putPrototype(t, dir, "notify", map[string]string{"index.html": "x"})
	if v, err := dst.Import(context.Background(), legacy); err != nil || v != 76 {
		t.Fatalf("Import = %d, %v", v, err)
	}
	got := showDetail(t, dst, d.ID).RequestDocument
	if got == nil || got.Body != d.RequestDocument.Body || got.SHA256 != d.RequestDocument.SHA256 || got.Prototype != nil {
		t.Errorf("RequestDocument = %+v, want the body kept and no prototype", got)
	}

	current := replaceJSON(t, data, dropColumn)
	other, otherDir := newWorkspaceStore(t)
	assertImportRejected(t, other, otherDir, current)
}

// 完了条件 6: 版 76 のストアを移行しても要求の文書は失われず、同じ名前の試作を後から置いても結び付かない。
func TestRequestDocumentPrototype_MigratingAVersion76StoreKeepsDocumentsWithoutPrototypes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, flywheelDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	all, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	var upTo76 []store.Migration
	for _, m := range all {
		if m.Version <= 76 {
			upTo76 = append(upTo76, m)
		}
	}
	legacy, err := store.Open(storeDBPath(dir), upTo76)
	if err != nil {
		t.Fatal(err)
	}
	const ts = "2026-12-01T00:00:00.000Z"
	if err := legacy.Write(context.Background(), func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO challenge (id, title, description, status, reporter, created_at, updated_at) VALUES (1, '旧', '', 'unclassified', 'a', '` + ts + `', '` + ts + `')`,
			`INSERT INTO request_document (challenge_id, body, fingerprint, created_at) VALUES (1, '旧の本文', '` + strings.Repeat("a", 64) + `', '` + ts + `')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	putPrototype(t, dir, "旧", map[string]string{"index.html": "x"})
	if _, err := MigrateWorkspace(context.Background(), dir); err != nil {
		t.Fatalf("MigrateWorkspace: %v", err)
	}
	s, err := OpenWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	got := showDetail(t, s, "C-1").RequestDocument
	if got == nil || got.Body != "旧の本文" || got.SHA256 != strings.Repeat("a", 64) || got.Prototype != nil {
		t.Errorf("C-1 RequestDocument = %+v, want the body kept and no prototype", got)
	}
}
