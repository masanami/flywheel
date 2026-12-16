package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// このファイルは docs/features/request-document.md の S1 の CLI の口（--request-file・flywheel show の「要求の文書」・
// flywheel init の .gitignore）を確かめる。

func cliSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func writeInbox(t *testing.T, ws, name, body string) string {
	t.Helper()
	p := filepath.Join(ws, ".flywheel", "request-inbox", name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func requestDocumentOf(t *testing.T, ws, id string) map[string]any {
	t.Helper()
	doc, _ := runJSON(t, ws, "show", id)["request_document"].(map[string]any)
	return doc
}

// AC-d7f7d67f・AC-c788bfd9・AC-c73708e8: --request-file で作った課題の show --json の request_document は、本文がファイルの中身と一致し、
// kind が challenge、sha256 が本文の SHA-256 で、渡したファイルを消しても変わらない。キーは辞書順。
func TestCreate_RequestFile_ShowJSONRequestDocument(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	body := "# 要求\n\n本文 🎉\n"
	p := writeInbox(t, ws, "a.md", body)
	id := runJSON(t, ws, "create", "--title", "t", "--request-file", p)["challenge"].(map[string]any)["id"].(string)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	doc := requestDocumentOf(t, ws, id)
	if doc == nil {
		t.Fatal("request_document is null")
	}
	if doc["body"] != body || doc["kind"] != "challenge" || doc["sha256"] != cliSHA256(body) {
		t.Errorf("request_document = %v", doc)
	}
	for _, k := range []string{"external_key", "requirement_id", "url"} {
		if v, ok := doc[k]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want null", k, v, ok)
		}
	}
	if s, _ := doc["created_at"].(string); s == "" {
		t.Errorf("created_at = %v", doc["created_at"])
	}
	// 相対のパスも渡せる。
	rel := filepath.Join(".flywheel", "request-inbox", "b.md")
	writeInbox(t, ws, "b.md", "相対")
	id2 := runJSON(t, ws, "create", "--title", "t2", "--request-file", rel)["challenge"].(map[string]any)["id"].(string)
	if got := requestDocumentOf(t, ws, id2); got == nil || got["body"] != "相対" {
		t.Errorf("relative path: %v", got)
	}
}

func runExpectFailure(t *testing.T, ws string, args ...string) string {
	t.Helper()
	full := append(append([]string{}, args...), "--workspace", ws, "--json")
	var out, errb bytes.Buffer
	code := runWithLookPath(full, strings.NewReader(""), &out, &errb, defaultCommands(), lookPathFor(t))
	if code != 1 || !strings.Contains(errb.String(), string(CodeValidationFailed)) {
		t.Fatalf("args=%v exit=%d stderr=%s, want 1 and validation_failed", args, code, errb.String())
	}
	return errb.String()
}

// AC-c5d1430c・AC-21e0310e・AC-970600e0: 不正なファイル・60,001 文字・--requirement との同時指定は validation_failed で、課題は作られない。60,000 文字は作られる。
func TestCreate_RequestFile_ValidationFailures(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	inbox := filepath.Join(ws, ".flywheel", "request-inbox")
	for name, path := range map[string]string{
		"missing":   filepath.Join(inbox, "none.md"),
		"directory": func() string { writeInbox(t, ws, "x.md", "x"); return inbox }(),
		"empty":     writeInbox(t, ws, "empty.md", ""),
		"blank":     writeInbox(t, ws, "blank.md", "  \n\t"),
		"bad-utf8":  writeInbox(t, ws, "bad.md", "a\xffb"),
		"nul":       writeInbox(t, ws, "nul.md", "a\x00b"),
		"too-long":  writeInbox(t, ws, "long.md", strings.Repeat("あ", 60001)),
	} {
		runExpectFailure(t, ws, "create", "--title", name, "--request-file", path)
	}
	runJSON(t, ws, "requirement", "create", "--title", "r")
	runExpectFailure(t, ws, "create", "--title", "both", "--request-file", writeInbox(t, ws, "ok.md", "ok"), "--requirement", "RQ-1")
	runExpectFailure(t, ws, "requirement", "create", "--title", "bad", "--request-file", filepath.Join(inbox, "none.md"))

	list := runText(t, ws, "list")
	if strings.Contains(list, "C-") {
		t.Errorf("a challenge was created:\n%s", list)
	}
	runJSON(t, ws, "create", "--title", "limit", "--request-file", writeInbox(t, ws, "limit.md", strings.Repeat("あ", 60000)))
}

// AC-e9bdf5a3: requirement create --request-file で作った要求の記録を --requirement で指す課題の request_document は、そのファイルの本文・kind requirement・要求の記録の ID を持つ。
func TestRequirementCreate_RequestFile_IsReadByItsChallenge(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	runJSON(t, ws, "requirement", "create", "--title", "r", "--request-file", writeInbox(t, ws, "r.md", "要求の文書"))
	id := runJSON(t, ws, "create", "--title", "slice", "--requirement", "RQ-1")["challenge"].(map[string]any)["id"].(string)
	doc := requestDocumentOf(t, ws, id)
	if doc == nil || doc["body"] != "要求の文書" || doc["kind"] != "requirement" || doc["requirement_id"] != "RQ-1" {
		t.Fatalf("request_document = %v", doc)
	}
	req := runJSON(t, ws, "show", id)["requirement"].(map[string]any)
	if req["has_request_document"] != true {
		t.Errorf("has_request_document = %v, want true", req["has_request_document"])
	}
}

// AC-53df679d: show の文の出力に、要求の文書を持つ課題では節「要求の文書」があり、本文の全文が出る。無い課題では節が無い。
func TestShowText_RequestDocumentSection(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	body := "# 見出し\n\n- 1 行目\n- 2 行目\n\n最後の行"
	runJSON(t, ws, "create", "--title", "あり", "--request-file", writeInbox(t, ws, "a.md", body))
	runJSON(t, ws, "create", "--title", "なし", "--description", "短い説明")

	with := runText(t, ws, "show", "C-1")
	assertContains(t, with, "要求の文書:\n")
	assertContains(t, with, "(challenge)")
	assertContains(t, with, "ハッシュ: "+cliSHA256(body))
	if strings.Contains(with, "指紋") {
		t.Errorf("要求の文書の節に古い語「指紋」が残っている: %s", with)
	}
	assertContains(t, with, body+"\n")

	if without := runText(t, ws, "show", "C-2"); strings.Contains(without, "要求の文書") {
		t.Errorf("a challenge without a request document shows the section:\n%s", without)
	}
}

// 要求の文書の本文の ESC など端末を書き換える制御文字は、見える形にして出す（改行は残す）。
func TestShowText_RequestDocumentEscapesTerminalControls(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	runJSON(t, ws, "create", "--title", "t", "--request-file", writeInbox(t, ws, "a.md", "行1\n\x1b[31m赤\n行3"))
	text := runText(t, ws, "show", "C-1")
	if strings.ContainsRune(text, '\x1b') {
		t.Errorf("a control character reaches the terminal:\n%q", text)
	}
	assertContains(t, text, "行1\n")
}

// flywheel#2125: --request-file の文書が .flywheel/request-inbox/<名前>.md で、試作の置き場 prototypes/<名前>/ があれば、
// show --json の request_document.prototype に name と files（いま開けるファイル）が出る。置き場が無かった課題は null、
// 置き場を消した後は files が空の配列（null にしない）。create と requirement create のどちらの口でも同じ。
func TestRequestFile_ShowJSONPrototype(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	proto := filepath.Join(ws, ".flywheel", "request-inbox", "prototypes", "notify")
	if err := os.MkdirAll(proto, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proto, "index.html"), []byte("<p>x</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	prototypeOf := func(id string) map[string]any {
		t.Helper()
		doc := requestDocumentOf(t, ws, id)
		if doc == nil {
			t.Fatalf("%s: request_document is null", id)
		}
		v, present := doc["prototype"]
		if !present {
			t.Fatalf("%s: request_document has no prototype key: %v", id, doc)
		}
		p, _ := v.(map[string]any)
		return p
	}

	own := runJSON(t, ws, "create", "--title", "試作つき", "--request-file", writeInbox(t, ws, "notify.md", "本文"))["challenge"].(map[string]any)["id"].(string)
	plain := runJSON(t, ws, "create", "--title", "試作なし", "--request-file", writeInbox(t, ws, "plain.md", "本文"))["challenge"].(map[string]any)["id"].(string)
	runJSON(t, ws, "requirement", "create", "--title", "r", "--request-file", filepath.Join(".flywheel", "request-inbox", "notify.md"))
	via := runJSON(t, ws, "create", "--title", "要求の記録経由", "--requirement", "RQ-1")["challenge"].(map[string]any)["id"].(string)

	for _, id := range []string{own, via} {
		p := prototypeOf(id)
		if p == nil || p["name"] != "notify" || !reflect.DeepEqual(p["files"], []any{"index.html"}) {
			t.Errorf("%s: prototype = %v, want notify / [index.html]", id, p)
		}
	}
	if p := prototypeOf(plain); p != nil {
		t.Errorf("plain: prototype = %v, want null", p)
	}

	if err := os.RemoveAll(proto); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{own, via} {
		p := prototypeOf(id)
		if p == nil || p["name"] != "notify" || !reflect.DeepEqual(p["files"], []any{}) {
			t.Errorf("%s after removal: prototype = %v, want notify / []", id, p)
		}
	}
}
