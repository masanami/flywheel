package flow

// スキルの取り込み（flow skill-import）・コピー元の記録（flow.json の skills）・flow copy と flow show のスキル対応の試験。
// 各試験のコメントの AC-… は、docs/features/flow-skills.md の受入基準の識別子。実物の claude は呼ばない。
// skillImportWaiting と writeSkillMeta（パッケージの差し替え口）を使う試験は、t.Parallel() を付けない（ほかの試験へ漏らさない）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

// writeSkillTree は dir にスキルのファイルを置く（rel → 中身。末尾が "*" の rel は実行権限つき）。dir を返す。
func writeSkillTree(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for rel, body := range files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(rel, "*") {
			rel, mode = strings.TrimSuffix(rel, "*"), 0o755
		}
		writeFile(t, filepath.Join(dir, filepath.FromSlash(rel)), body, mode)
	}
	return dir
}

// importWith は HOME を home にして flow skill-import を呼ぶ。
func (f *fixture) importWith(home string, o SkillImportOptions) (stdout, stderr string, code int) {
	f.t.Helper()
	env, out, errb := f.env()
	base := env.Getenv
	env.Getenv = func(k string) string {
		if k == "HOME" {
			return home
		}
		return base(k)
	}
	code = SkillImport(env, o)
	return out.String(), errb.String(), code
}

// homeShort は、HOME を f.root にした取り込みが記録するコピー元の書き方（f.root の下は ~/ で始める）。
func (f *fixture) homeShort(abs string) string {
	rel, err := filepath.Rel(f.root, abs)
	if err != nil {
		f.t.Fatal(err)
	}
	return "~/" + filepath.ToSlash(rel)
}

// mustImport は取り込みが成功することを確かめ、--json の結果を返す。
func (f *fixture) mustImport(home, flow, src string, name string) skillImportDoc {
	f.t.Helper()
	o := SkillImportOptions{Flow: flow, Dir: src, JSON: true}
	if name != "" {
		o.Name = &name
	}
	out, errOut, code := f.importWith(home, o)
	if code != ExitOK {
		f.t.Fatalf("flow skill-import %s: exit %d\n%s", src, code, errOut)
	}
	var doc skillImportDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		f.t.Fatalf("not JSON: %v\n%s", err, out)
	}
	return doc
}

// treeSnapshot は dir の下の全部（ディレクトリ・シンボリックリンクを含む）の、相対パス → 種類と中身と権限。
func treeSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		fi, _ := os.Lstat(p)
		switch {
		case e.IsDir():
			out[rel] = "dir"
		case fi.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			out[rel] = "link:" + target
		default:
			b, _ := os.ReadFile(p)
			out[rel] = fmt.Sprintf("file:%o:%s", fi.Mode().Perm(), b)
		}
		return nil
	})
	return out
}

// flowJSONDoc は flow.json の読み取り（skills の記録まで）。
func flowJSONDoc(t *testing.T, dir string) (doc struct {
	DisplayName string                 `json:"display_name"`
	DerivedFrom map[string]any         `json:"derived_from"`
	Skills      map[string]skillRecord `json:"skills"`
}, raw map[string]json.RawMessage) {
	t.Helper()
	b := []byte(readText(t, filepath.Join(dir, "flow.json")))
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	return doc, raw
}

// assertNoSkillStaging は、取り込みの作りかけが置き場の外にも残っていないことを確かめる。
func assertNoSkillStaging(t *testing.T, f *fixture) {
	t.Helper()
	if m, _ := filepath.Glob(filepath.Join(f.ws, ".flywheel", "flow", ".skill-import-*")); len(m) != 0 {
		t.Errorf("staging left behind: %v", m)
	}
}

func bigSkill(t *testing.T, dir string, total int) {
	t.Helper()
	const md = "# big\n"
	writeFile(t, filepath.Join(dir, "SKILL.md"), md, 0o644)
	writeFile(t, filepath.Join(dir, "data.bin"), strings.Repeat("a", total-len(md)), 0o644)
}

// 取り込み: SKILL.md・入れ子の参照ファイル・実行権限のあるスクリプト・隠しファイル・.git・.DS_Store を持つスキルを取り込むと、.git と .DS_Store を除く
// 全ファイルが相対パス・中身・実行権限を保って skills/<名前>/ に入り、flow.json にコピー元（ホームの下は ~/）・ハッシュ・時刻・版が残る。
// 結果（テキストと --json）にファイルの一覧・ステップに書く 1 行が出て、flow.yaml と prompts/ は変わらない。
func TestSkillImportCopiesFilesAndRecordsTheSource(t *testing.T) { // AC-0de870e4 AC-7e1b76fd AC-a34f1d5c AC-56ffd2e8 AC-2a929711 AC-76e50671
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("mine")
	home := filepath.Join(f.root, "home")
	src := writeSkillTree(t, filepath.Join(home, "skills", "api-review"), goodSkill())
	writeFile(t, filepath.Join(src, ".git", "config"), "x\n", 0o644)
	writeFile(t, filepath.Join(src, "references", ".DS_Store"), "x\n", 0o644)
	yamlBefore, promptsBefore := readText(t, filepath.Join(dir, "flow.yaml")), treeSnapshot(t, filepath.Join(dir, "prompts"))

	before := time.Now().UTC().Add(-time.Second)
	doc := f.mustImport(home, "mine", src, "")

	dst := filepath.Join(dir, "skills", "api-review")
	want := map[string]string{
		"SKILL.md": "file:644:", "references/steps.md": "file:644:", "scripts/run.sh": "file:755:", ".hidden": "file:644:",
	}
	got := treeSnapshot(t, dst)
	for rel, prefix := range want {
		v, ok := got[filepath.FromSlash(rel)]
		if !ok || !strings.HasPrefix(v, prefix) {
			t.Errorf("%s = %q, want prefix %q", rel, v, prefix)
		}
		if body := strings.SplitN(v, ":", 3)[2]; body != goodSkill()[rel] && body != goodSkill()[rel+"*"] {
			t.Errorf("%s content %q", rel, body)
		}
	}
	for rel := range got {
		if strings.Contains(rel, ".git") || strings.Contains(rel, ".DS_Store") {
			t.Errorf("%s was copied", rel)
		}
	}
	if len(got) != len(want)+3 { // + 根（.）と references/・scripts/ のディレクトリ
		t.Errorf("copied entries = %v", got)
	}

	// 結果（--json）: 場所・一覧・1 行。
	if doc.Path != dst || doc.Name != "api-review" || doc.StepLine != "skills: [api-review]" {
		t.Errorf("doc = %+v", doc)
	}
	var listed []string
	for _, x := range doc.Files {
		listed = append(listed, x.Path)
		if x.Executable != (x.Path == "scripts/run.sh") {
			t.Errorf("executable of %s = %v", x.Path, x.Executable)
		}
	}
	wantList := []string{".hidden", "SKILL.md", "references/steps.md", "scripts/run.sh"}
	if !reflect.DeepEqual(listed, wantList) {
		t.Errorf("files = %v, want %v", listed, wantList)
	}
	if len(doc.Cautions) != 2 || doc.Notices == nil {
		t.Errorf("cautions/notices = %v / %v", doc.Cautions, doc.Notices)
	}

	// 結果（テキスト）: 同じ内容。
	dir2 := f.folderFlow("mine2")
	text, _, code := f.importWith(home, SkillImportOptions{Flow: "mine2", Dir: src})
	if code != ExitOK {
		t.Fatalf("text import exit %d", code)
	}
	for _, s := range append([]string{filepath.Join(dir2, "skills", "api-review"), "skills: [api-review]", "~/skills/api-review"}, wantList...) {
		if !strings.Contains(text, s) {
			t.Errorf("text lacks %q:\n%s", s, text)
		}
	}
	for _, c := range doc.Cautions {
		if !strings.Contains(text, c) {
			t.Errorf("text lacks caution %q", c)
		}
	}

	// 記録。
	rec, _ := flowJSONDoc(t, dir)
	r, ok := rec.Skills["api-review"]
	if !ok || r.Source != "~/skills/api-review" || r.FlywheelVersion != "test-version" {
		t.Fatalf("record = %+v", rec.Skills)
	}
	files, ps := collectSkillFiles(src)
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	var material []contentFile
	for _, x := range files {
		material = append(material, contentFile{Path: x.Rel, Data: x.Data})
	}
	if r.ContentSHA256 != contentHash(material) || doc.ContentSHA256 != r.ContentSHA256 {
		t.Errorf("content_sha256 = %s (doc %s), want %s", r.ContentSHA256, doc.ContentSHA256, contentHash(material))
	}
	if at, err := time.Parse(time.RFC3339, r.ImportedAt); err != nil || at.Before(before) {
		t.Errorf("imported_at = %q (%v)", r.ImportedAt, err)
	}

	// flow.yaml と prompts/ は変わらない。
	if readText(t, filepath.Join(dir, "flow.yaml")) != yamlBefore || !reflect.DeepEqual(treeSnapshot(t, filepath.Join(dir, "prompts")), promptsBefore) {
		t.Error("flow.yaml or prompts/ changed")
	}
}

// ワークスペースの Git へコミットしない（HEAD は変わらず、取り込んだファイルは追跡も索引もされない）。
func TestSkillImportDoesNotCommit(t *testing.T) { // AC-555c9173
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("mine")
	git(t, f.ws, "init", "-q", "-b", "main")
	git(t, f.ws, "add", "-A")
	git(t, f.ws, "commit", "-q", "-m", "init")
	head := git(t, f.ws, "rev-parse", "HEAD")
	src := writeSkillTree(t, filepath.Join(f.root, "src", "api-review"), goodSkill())

	f.mustImport(f.root, "mine", src, "")

	if got := git(t, f.ws, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD %s -> %s", head, got)
	}
	if staged := git(t, f.ws, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("staged: %s", staged)
	}
	if tracked := git(t, f.ws, "ls-files", ".flywheel/flows/mine/skills"); tracked != "" {
		t.Errorf("tracked: %s", tracked)
	}
}

// --name を付けると、規則に合わないフォルダーの名前（API_Review）のスキルが、その名前で skills/ と flow.json の記録と 1 行に入る。
// 付けなければ、名前の規則に合わないので断る。
func TestSkillImportNameFlag(t *testing.T) { // AC-bbbbd0f7
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("mine")
	src := writeSkillTree(t, filepath.Join(f.root, "src", "API_Review"), goodSkill())

	_, errOut, code := f.importWith(f.root, SkillImportOptions{Flow: "mine", Dir: src})
	if code == ExitOK || !strings.Contains(errOut, "--name") {
		t.Fatalf("without --name: exit %d, %s", code, errOut)
	}
	if _, err := os.Lstat(filepath.Join(dir, "skills")); err == nil {
		t.Error("skills/ was created by a refused import")
	}

	doc := f.mustImport(f.root, "mine", src, "api-review")
	assertDir(t, filepath.Join(dir, "skills", "api-review"))
	rec, _ := flowJSONDoc(t, dir)
	if _, ok := rec.Skills["api-review"]; !ok || doc.StepLine != "skills: [api-review]" || doc.Name != "api-review" {
		t.Errorf("record %v / doc %+v", rec.Skills, doc)
	}
}

// flow.json が無いフローへの取り込みは成功し、skills の記録だけを持つ flow.json ができる（表示名は内部の名前のまま）。
// 既にある flow.json の表示名・複製元・ほかのスキルの記録は、取り込みの後も残る。
func TestSkillImportFlowJSONCreatedOrPreserved(t *testing.T) { // AC-7e1b76fd
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("plain")
	src := writeSkillTree(t, filepath.Join(f.root, "src", "api-review"), goodSkill())
	f.mustImport(f.root, "plain", src, "")
	_, raw := flowJSONDoc(t, dir)
	if len(raw) != 1 || raw["skills"] == nil {
		t.Errorf("flow.json keys = %v, want only skills", raw)
	}
	if got := f.showFlow("plain")["display_name"]; got != "plain" {
		t.Errorf("display_name = %v, want the internal name", got)
	}
	if d := f.checkName("plain"); !d.OK {
		t.Errorf("check: %s", usProblemsText(d))
	}

	// 既にある flow.json。
	dir2 := f.folderFlow("kept")
	writeFile(t, filepath.Join(dir2, "flow.json"), `{"display_name":"保つ名前","derived_from":{"name":"impl","source":"builtin","layout":"builtin"},`+
		`"skills":{"older":{"source":"/x/older","content_sha256":"abc","imported_at":"2026-01-02T03:04:05Z","flywheel_version":"v0"}}}`+"\n", 0o644)
	f.mustImport(f.root, "kept", src, "")
	doc, _ := flowJSONDoc(t, dir2)
	if doc.DisplayName != "保つ名前" || doc.DerivedFrom["name"] != "impl" || doc.DerivedFrom["layout"] != "builtin" {
		t.Errorf("display_name/derived_from lost: %+v", doc)
	}
	if doc.Skills["older"].Source != "/x/older" || doc.Skills["older"].ContentSHA256 != "abc" || doc.Skills["api-review"].Source == "" {
		t.Errorf("skills = %+v", doc.Skills)
	}
	if got := f.showFlow("kept")["display_name"]; got != "保つ名前" {
		t.Errorf("display_name = %v", got)
	}
}

// 記録だけが残りフォルダーが無い名前は、取り込みを認め、その記録を新しい記録で置き換える。
// 取り込む先の flow.yaml がほかの理由で検査に落ちていても、flow.json が読めれば取り込みは断らない。
func TestSkillImportRecordOnlyNameAndFailingFlowYAML(t *testing.T) { // AC-7e1b76fd
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("mine", "    skills: [no-such-skill]\n") // flow.yaml は検査に落ちる
	if d := f.checkName("mine"); d.OK {
		t.Fatal("setup: flow.yaml should fail the check")
	}
	writeFile(t, filepath.Join(dir, "flow.json"), `{"skills":{"api-review":{"source":"/old","content_sha256":"old","imported_at":"2026-01-02T03:04:05Z","flywheel_version":"v0"}}}`+"\n", 0o644)
	src := writeSkillTree(t, filepath.Join(f.root, "src", "api-review"), goodSkill())

	f.mustImport(f.root, "mine", src, "")

	doc, _ := flowJSONDoc(t, dir)
	if r := doc.Skills["api-review"]; r.Source != f.homeShort(src) || r.ContentSHA256 == "old" || r.FlywheelVersion != "test-version" {
		t.Errorf("record = %+v", r)
	}
}

// 取り込めない条件（表の全部の行）に当たると、理由を出して 0 でない終了コードで終わり、フローのフォルダーは前と同じまま（作りかけも残さない）。
func TestSkillImportRefusals(t *testing.T) { // AC-727b6d76
	f := newFixture(t, "5.3.0")
	ok := func() map[string]string { return goodSkill() }
	cases := []struct {
		name  string
		setup func(t *testing.T, f *fixture) SkillImportOptions
		want  string
	}{
		{"no such flow", func(t *testing.T, f *fixture) SkillImportOptions {
			return SkillImportOptions{Flow: "absent", Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())}
		}, "absent"},
		{"system flow", func(t *testing.T, f *fixture) SkillImportOptions {
			return SkillImportOptions{Flow: embeddedNames()[0], Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())}
		}, "flow copy"},
		{"one-file flow", func(t *testing.T, f *fixture) SkillImportOptions {
			writeFile(t, filepath.Join(FlowsDir(f.ws), "single.yaml"), "schema: harness.workflow/v1\nid: single\n", 0o644)
			return SkillImportOptions{Flow: "single", Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())}
		}, "flow copy"},
		{"source missing", func(_ *testing.T, f *fixture) SkillImportOptions {
			f.folderFlow("mine")
			return SkillImportOptions{Flow: "mine", Dir: filepath.Join(f.root, "nowhere")}
		}, "無い"},
		{"source is a file", func(t *testing.T, f *fixture) SkillImportOptions {
			f.folderFlow("mine")
			writeFile(t, filepath.Join(f.root, "afile"), "x", 0o644)
			return SkillImportOptions{Flow: "mine", Dir: filepath.Join(f.root, "afile")}
		}, "フォルダーでない"},
		{"no SKILL.md", func(t *testing.T, f *fixture) SkillImportOptions {
			f.folderFlow("mine")
			return SkillImportOptions{Flow: "mine", Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "a"), map[string]string{"README.md": "x"})}
		}, "SKILL.md"},
		{"symlink inside", func(t *testing.T, f *fixture) SkillImportOptions {
			f.folderFlow("mine")
			src := writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())
			if err := os.Symlink("/etc/hosts", filepath.Join(src, "references", "link")); err != nil {
				t.Fatal(err)
			}
			return SkillImportOptions{Flow: "mine", Dir: src}
		}, filepath.Join("references", "link")},
		{"named pipe inside", func(t *testing.T, f *fixture) SkillImportOptions {
			f.folderFlow("mine")
			src := writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())
			if err := syscall.Mkfifo(filepath.Join(src, "pipe"), 0o644); err != nil {
				t.Fatal(err)
			}
			return SkillImportOptions{Flow: "mine", Dir: src}
		}, "pipe"},
		{"one byte over 10 MiB", func(t *testing.T, f *fixture) SkillImportOptions {
			f.folderFlow("mine")
			src := filepath.Join(f.root, "s1", "a")
			bigSkill(t, src, maxSkillBytes+1)
			return SkillImportOptions{Flow: "mine", Dir: src}
		}, "10 MiB"},
		{"bad skill name", func(t *testing.T, f *fixture) SkillImportOptions {
			f.folderFlow("mine")
			return SkillImportOptions{Flow: "mine", Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "API_Review"), ok())}
		}, "API_Review"},
		{"name already exists", func(t *testing.T, f *fixture) SkillImportOptions {
			dir := f.folderFlow("mine")
			putSkill(t, dir, "a", map[string]string{"SKILL.md": "既にある\n"})
			return SkillImportOptions{Flow: "mine", Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())}
		}, "既にある"},
		{"broken flow.json", func(t *testing.T, f *fixture) SkillImportOptions {
			dir := f.folderFlow("mine")
			writeFile(t, filepath.Join(dir, "flow.json"), "{not json", 0o644)
			return SkillImportOptions{Flow: "mine", Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())}
		}, "flow.json"},
		{"flow.json skills null", func(t *testing.T, f *fixture) SkillImportOptions {
			dir := f.folderFlow("mine")
			writeFile(t, filepath.Join(dir, "flow.json"), `{"skills":null}`, 0o644)
			return SkillImportOptions{Flow: "mine", Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())}
		}, "skills"},
		{"flow.json unknown key", func(t *testing.T, f *fixture) SkillImportOptions {
			dir := f.folderFlow("mine")
			writeFile(t, filepath.Join(dir, "flow.json"), `{"nope":1}`, 0o644)
			return SkillImportOptions{Flow: "mine", Dir: writeSkillTree(t, filepath.Join(f.root, "s1", "a"), ok())}
		}, "nope"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ff := newFixture(t, "5.3.0")
			_ = f
			o := tc.setup(t, ff)
			before := treeSnapshot(t, FlowsDir(ff.ws))
			_, errOut, code := ff.importWith(ff.root, o)
			if code == ExitOK || !strings.Contains(errOut, tc.want) {
				t.Fatalf("case %d: exit %d, stderr %q (want %q)", i, code, errOut, tc.want)
			}
			if after := treeSnapshot(t, FlowsDir(ff.ws)); !reflect.DeepEqual(before, after) {
				t.Errorf("flows changed:\nbefore %v\nafter  %v", before, after)
			}
			assertNoSkillStaging(t, ff)
		})
	}

	t.Run("flow.json cannot be written", func(t *testing.T) {
		ff := newFixture(t, "5.3.0")
		dir := ff.folderFlow("mine")
		src := writeSkillTree(t, filepath.Join(ff.root, "s1", "a"), ok())
		saved := writeSkillMeta
		writeSkillMeta = func(string, []byte, os.FileMode) error { return syscall.EACCES }
		defer func() { writeSkillMeta = saved }()
		before := treeSnapshot(t, FlowsDir(ff.ws))
		_, errOut, code := ff.importWith(ff.root, SkillImportOptions{Flow: "mine", Dir: src})
		if code == ExitOK || !strings.Contains(errOut, "flow.json") {
			t.Fatalf("exit %d, %s", code, errOut)
		}
		if after := treeSnapshot(t, FlowsDir(ff.ws)); !reflect.DeepEqual(before, after) {
			t.Errorf("flows changed: %v", after)
		}
		assertNoSkillStaging(t, ff)
		if _, err := os.Lstat(filepath.Join(dir, "skills")); err == nil {
			t.Error("skills/ left behind")
		}
	})
}

// 合計がちょうど 10 MiB のスキルは取り込める（1 バイト超えるのは上の試験で断る）。
func TestSkillImportExactlyTenMiBPasses(t *testing.T) { // AC-727b6d76
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("mine")
	src := filepath.Join(f.root, "s1", "big")
	bigSkill(t, src, maxSkillBytes)
	f.mustImport(f.root, "mine", src, "")
	assertFile(t, filepath.Join(dir, "skills", "big", "data.bin"))
}

// 画面の保存と同じ鍵がほかの処理に取られている間は、フローのフォルダーに書き込まない。鍵が空くと取り込みを続けて成功する。
// 待っている所までは待ち合わせ（チャネル）で確かめ、時計の時間は使わない。
func TestSkillImportWaitsForTheSaveLock(t *testing.T) { // AC-f4fa0bbd AC-7c83ae4f
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("mine")
	src := writeSkillTree(t, filepath.Join(f.root, "s1", "api-review"), goodSkill())
	unlock, err := lockSave(dir)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			unlock()
		}
	}()
	reached := make(chan struct{})
	skillImportWaiting = func() { close(reached) }
	defer func() { skillImportWaiting = nil }()

	before := treeSnapshot(t, FlowsDir(f.ws))
	done := make(chan int, 1)
	var stderr string
	go func() {
		_, stderr, code := f.importWith(f.root, SkillImportOptions{Flow: "mine", Dir: src})
		_ = stderr
		done <- code
	}()
	<-reached // 書く前の確かめを終え、鍵を取りに行く所まで来た
	// 鍵を持っている間は、フォルダーの全部が前と同じ（書くのは鍵を取った後だけ。作りかけは置き場の外）。
	if after := treeSnapshot(t, FlowsDir(f.ws)); !reflect.DeepEqual(after, before) {
		t.Errorf("flows changed while the lock was held: %v", after)
	}
	select {
	case code := <-done:
		t.Fatalf("finished (exit %d) while the lock was held: %s", code, stderr)
	default:
	}
	unlock()
	released = true
	if code := <-done; code != ExitOK {
		t.Fatalf("exit %d after the lock was released", code)
	}
	assertFile(t, filepath.Join(dir, "skills", "api-review", "SKILL.md"))
	if doc, _ := flowJSONDoc(t, dir); doc.Skills["api-review"].ContentSHA256 == "" {
		t.Errorf("record = %+v", doc.Skills)
	}
}

// コピー元の場所にバージョンらしい要素（5.6.0・v1.2・tool-5.6.0）があると「更新を知らせられない場所」の知らせと案内が出る。
// v2・skills-2 だけなら出ない。どちらも終了コードは 0 で、記録が残る。
func TestSkillImportUpdateUnreachableNotice(t *testing.T) { // AC-75a3ac37 AC-189e6367 AC-61864603
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("mine")
	n := 0
	for _, tc := range []struct {
		elem   string
		notice bool
	}{
		{"5.6.0", true}, {"v1.2", true}, {"tool-5.6.0", true}, {"pkg_1.2.3-rc.1", true}, {"pkg@2.0", true},
		{"v2", false}, {"skills-2", false}, {"plain", false}, {"5", false},
	} {
		n++
		src := writeSkillTree(t, filepath.Join(f.root, "cache", tc.elem, fmt.Sprintf("s%d", n)), goodSkill())
		doc := f.mustImport(f.root, "mine", src, "")
		if got := len(doc.Notices) == 1 && doc.Notices[0].Kind == noticeUpdateUnreachable; got != tc.notice || (!tc.notice && len(doc.Notices) != 0) {
			t.Errorf("%s: notices = %+v, want notice %v", tc.elem, doc.Notices, tc.notice)
		}
		if tc.notice {
			nt := doc.Notices[0]
			if !strings.Contains(nt.Message, tc.elem) || !strings.Contains(nt.Guide, "バージョンを含まない置き場") || !strings.Contains(nt.Guide, "クローン") {
				t.Errorf("%s: notice = %+v", tc.elem, nt)
			}
		}
		rec, _ := flowJSONDoc(t, dir)
		if rec.Skills[fmt.Sprintf("s%d", n)].Source != f.homeShort(src) {
			t.Errorf("%s: record missing: %+v", tc.elem, rec.Skills)
		}
	}
}

// 知らせがある取り込みでは、テキストと --json の知らせ（種類・message・guide）が同じ内容になる。
func TestSkillImportNoticesMatchBetweenTextAndJSON(t *testing.T) { // AC-75a3ac37
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("mine-json")
	f.folderFlow("mine-text")
	srcJSON := writeSkillTree(t, filepath.Join(f.root, "cache", "5.6.0", "api-review"), goodSkill())
	srcText := writeSkillTree(t, filepath.Join(f.root, "cache2", "5.6.0", "api-review"), goodSkill())

	doc := f.mustImport(f.root, "mine-json", srcJSON, "")
	if len(doc.Notices) != 1 || doc.Notices[0].Kind != noticeUpdateUnreachable {
		t.Fatalf("json notices = %+v", doc.Notices)
	}
	text, _, code := f.importWith(f.root, SkillImportOptions{Flow: "mine-text", Dir: srcText})
	if code != ExitOK {
		t.Fatalf("text import exit %d", code)
	}
	nt := doc.Notices[0]
	if !strings.Contains(nt.Message, "5.6.0") || nt.Guide == "" {
		t.Fatalf("notice = %+v", nt)
	}
	// message と guide はコピー元のパスを含みうるので、テキスト側のパスに置き換えて比べる。
	norm := func(s, src string) string {
		return strings.ReplaceAll(strings.ReplaceAll(s, src, "<src>"), f.homeShort(src), "<src>")
	}
	for _, part := range []string{nt.Message, nt.Guide} {
		for _, line := range strings.Split(strings.TrimSpace(norm(part, srcJSON)), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if !strings.Contains(norm(text, srcText), line) {
				t.Errorf("text lacks notice line %q:\n%s", line, text)
			}
		}
	}
}

// コピー元を書き換えても、取り込んだスキルの中身とフローの 2 つのハッシュは変わらない。
// flow.json の skills の記録だけを変えても、2 つのハッシュは変わらない。
func TestSkillImportFreezesContentAndRecordIsOutsideTheHashes(t *testing.T) { // AC-baef2b07 AC-86d5261e
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("mine", "    skills: [api-review]\n")
	src := writeSkillTree(t, filepath.Join(f.root, "s1", "api-review"), goodSkill())
	f.mustImport(f.root, "mine", src, "")
	sha, content := f.hashes("mine")
	if sha == "" || content == "" {
		t.Fatal("empty hashes")
	}
	copied := treeSnapshot(t, filepath.Join(dir, "skills"))

	writeFile(t, filepath.Join(src, "SKILL.md"), "書き換えた\n", 0o644)
	writeFile(t, filepath.Join(src, "references", "steps.md"), "書き換えた\n", 0o644)
	if s, c := f.hashes("mine"); s != sha || c != content {
		t.Errorf("hashes changed by editing the source: %s/%s -> %s/%s", sha, content, s, c)
	}
	if !reflect.DeepEqual(copied, treeSnapshot(t, filepath.Join(dir, "skills"))) {
		t.Error("the imported copy changed")
	}

	writeFile(t, filepath.Join(dir, "flow.json"), `{"skills":{"api-review":{"source":"/elsewhere","content_sha256":"zzz","imported_at":"2030-01-01T00:00:00Z","flywheel_version":"x"}}}`+"\n", 0o644)
	if s, c := f.hashes("mine"); s != sha || c != content {
		t.Errorf("hashes changed by editing only the record: %s/%s -> %s/%s", sha, content, s, c)
	}
}

// flow.json の skills の知らないキー・型の違いは検査の誤り。フォルダーの無い記録は誤りにしない。
func TestFlowMetaSkillsRecordValidation(t *testing.T) { // AC-7e1b76fd
	t.Parallel()
	f := newFixture(t, "5.3.0")
	for _, tc := range []struct {
		name, json string
		ok         bool
	}{
		{"record only", `{"skills":{"gone":{"source":"/x","content_sha256":"a","imported_at":"t","flywheel_version":"v"}}}`, true},
		{"empty", `{"skills":{}}`, true},
		{"unknown key in record", `{"skills":{"a":{"source":"/x","extra":"y"}}}`, false},
		{"wrong type", `{"skills":{"a":{"source":1}}}`, false},
		{"record not object", `{"skills":{"a":"x"}}`, false},
		{"skills not object", `{"skills":["a"]}`, false},
		{"bad skill name", `{"skills":{"A_B":{"source":"/x"}}}`, false},
	} {
		dir := f.folderFlow("m-" + strings.ReplaceAll(tc.name, " ", "-"))
		writeFile(t, filepath.Join(dir, "flow.json"), tc.json+"\n", 0o644)
		if d := f.checkName(filepath.Base(dir)); d.OK != tc.ok {
			t.Errorf("%s: ok = %v, want %v (%s)", tc.name, d.OK, tc.ok, usProblemsText(d))
		}
	}
}

// flow copy は、元の skills/ の全部（どのステップも使わないものを含む）を実行権限ごと写し、flow.json の記録も写す。複製は flow check を通る。
// 複製の後に元のスキルを変えても、複製のスキルは変わらない。origin/ にスキルは入らず、派生元との差は壊れず「差なし」になる。
func TestFlowCopyCopiesSkillsAndRecords(t *testing.T) { // AC-c2f7a7a7 AC-9539ae16 AC-8138df78
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("mine", "    skills: [api-review]\n")
	putSkill(t, dir, "unused", map[string]string{"SKILL.md": "使わない\n", "bin/tool*": "#!/bin/sh\n"})
	src := writeSkillTree(t, filepath.Join(f.root, "s1", "api-review"), goodSkill())
	f.mustImport(f.root, "mine", src, "")
	orig, _ := flowJSONDoc(t, dir)

	out := f.copyFlow("mine", "mine-2")
	if out != filepath.Join(FlowsDir(f.ws), "mine-2") {
		t.Fatalf("copy at %s", out)
	}
	want := treeSnapshot(t, filepath.Join(dir, "skills"))
	if got := treeSnapshot(t, filepath.Join(out, "skills")); !reflect.DeepEqual(got, want) {
		t.Errorf("copied skills differ:\nwant %v\ngot  %v", want, got)
	}
	if fi, err := os.Stat(filepath.Join(out, "skills", "unused", "bin", "tool")); err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("exec bit lost: %v %v", fi, err)
	}
	doc, _ := flowJSONDoc(t, out)
	if !reflect.DeepEqual(doc.Skills, orig.Skills) || doc.DerivedFrom["name"] != "mine" {
		t.Errorf("copy flow.json = %+v, want skills %v", doc, orig.Skills)
	}
	if d := f.checkName("mine-2"); !d.OK {
		t.Errorf("copy fails the check: %s", usProblemsText(d))
	}
	if got := filesUnder(t, filepath.Join(out, "origin")); func() bool {
		for rel := range got {
			if strings.HasPrefix(rel, "skills/") {
				return true
			}
		}
		return false
	}() {
		t.Errorf("origin/ has skills: %v", got)
	}
	assertDiff(t, diffOf(t, f.listFlows(), "mine-2"), "same", nil, nil, nil)

	writeFile(t, filepath.Join(dir, "skills", "api-review", "SKILL.md"), "元を変えた\n", 0o644)
	if !reflect.DeepEqual(treeSnapshot(t, filepath.Join(out, "skills")), want) {
		t.Error("the copy changed after the original changed")
	}
}

// 置けないもの（シンボリックリンク）がスキルにあると、複製を断り、何も残さない。
func TestFlowCopyRefusesUncopyableSkillsAndLeavesNothing(t *testing.T) { // AC-c2f7a7a7
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("mine", "")
	putSkill(t, dir, "odd", map[string]string{"SKILL.md": "x\n"})
	if err := os.Symlink("/etc/hosts", filepath.Join(dir, "skills", "odd", "link")); err != nil {
		t.Fatal(err)
	}
	before := f.flowsSnapshot()
	_, errOut, code := f.copyWith(CopyOptions{Source: "mine"})
	if code == ExitOK || !strings.Contains(errOut, "link") {
		t.Fatalf("exit %d, %s", code, errOut)
	}
	f.assertNothingCopied(before)
}

// flow show --json は、ステップごとの skills と最上位の skills（名前の昇順。手で置いたものは「記録なし」・imported_at は null・使うかの真偽値）を出す。
// フォルダーの無い記録は出さない。スキルの無いフローとシステムのフローは空の配列。
func TestFlowShowSkills(t *testing.T) { // AC-12548cbd AC-2340e531 AC-84606fa3
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("mine", "    skills: [api-review, by-hand]\n")
	putSkill(t, dir, "by-hand", map[string]string{"SKILL.md": "手で置いた\n"})
	putSkill(t, dir, "idle", map[string]string{"SKILL.md": "どのステップも使わない\n"})
	src := writeSkillTree(t, filepath.Join(f.root, "s1", "api-review"), goodSkill())
	f.mustImport(f.root, "mine", src, "")
	doc, _ := flowJSONDoc(t, dir)
	rec := doc.Skills
	rec["ghost"] = skillRecord{Source: "/gone"} // フォルダーの無い記録
	b, _ := json.Marshal(map[string]any{"skills": rec})
	writeFile(t, filepath.Join(dir, "flow.json"), string(b)+"\n", 0o644)

	shown := f.showFlow("mine")
	var stepSkills []any
	for _, s := range shown["steps"].([]any) {
		st := s.(obj)
		sk, ok := st["skills"].([]any)
		if !ok {
			t.Fatalf("step %v has no skills array: %v", st["id"], st["skills"])
		}
		if len(sk) > 0 {
			stepSkills = sk
		}
	}
	if !reflect.DeepEqual(stepSkills, []any{"api-review", "by-hand"}) {
		t.Errorf("step skills = %v", stepSkills)
	}
	top := shown["skills"].([]any)
	var names []string
	byName := map[string]obj{}
	for _, s := range top {
		o := s.(obj)
		names = append(names, o["name"].(string))
		byName[o["name"].(string)] = o
	}
	if !sort.StringsAreSorted(names) || !reflect.DeepEqual(names, []string{"api-review", "by-hand", "idle"}) {
		t.Errorf("skills = %v", names)
	}
	if o := byName["api-review"]; o["source"] != f.homeShort(src) || o["imported_at"] == nil || o["used"] != true {
		t.Errorf("api-review = %v", o)
	}
	if o := byName["by-hand"]; o["source"] != "記録なし" || o["imported_at"] != nil || o["used"] != true {
		t.Errorf("by-hand = %v", o)
	}
	if o := byName["idle"]; o["source"] != "記録なし" || o["used"] != false {
		t.Errorf("idle = %v", o)
	}

	// スキルの無いフローとシステムのフロー。
	for _, name := range []string{"hello-plain", embeddedNames()[0]} {
		if name == "hello-plain" {
			f.folderFlow(name)
		}
		s := f.showFlow(name)
		if top, ok := s["skills"].([]any); !ok || len(top) != 0 {
			t.Errorf("%s: skills = %v", name, s["skills"])
		}
		for _, st := range s["steps"].([]any) {
			if sk, ok := st.(obj)["skills"].([]any); !ok || len(sk) != 0 {
				t.Errorf("%s: step skills = %v", name, st.(obj)["skills"])
			}
		}
	}
}

// スキルを使うフローの指示文を flow save で保存でき、skills/ と flow.json は変わらない。
func TestSaveWithSkillsLeavesSkillsAndFlowJSONUnchanged(t *testing.T) { // 画面の保存との両立
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.skillFlow("mine", "    skills: [api-review]\n")
	src := writeSkillTree(t, filepath.Join(f.root, "s1", "api-review"), goodSkill())
	f.mustImport(f.root, "mine", src, "")
	skills, meta := treeSnapshot(t, filepath.Join(dir, "skills")), readText(t, filepath.Join(dir, "flow.json"))

	res, code, errOut := f.save("mine", map[string]any{"version": f.version("mine"),
		"steps": map[string]any{"greet": map[string]any{"prompt": "直した文\n"}}})
	if code != ExitOK || res.Unchanged {
		t.Fatalf("save: exit %d %s %+v", code, errOut, res)
	}
	if readText(t, filepath.Join(dir, "prompts", "sync-resolve.md")) != "直した文\n" {
		t.Error("prompt not saved")
	}
	if !reflect.DeepEqual(treeSnapshot(t, filepath.Join(dir, "skills")), skills) || readText(t, filepath.Join(dir, "flow.json")) != meta {
		t.Error("skills/ or flow.json changed by save")
	}
}

// 真偽値・null に読まれうる名前は、ステップに書く 1 行で引用符に囲む。
func TestSkillImportStepLineQuotesAmbiguousNames(t *testing.T) {
	t.Parallel()
	if got := yamlSkillName("true"); got != `"true"` {
		t.Errorf("true = %s", got)
	}
	if got := yamlSkillName("api-review"); got != "api-review" {
		t.Errorf("plain = %s", got)
	}
}
