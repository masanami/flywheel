package server

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 課題の詳細の API が返す request_document.prototype（name・files）から作った URL は、C-181 の試作の口（/prototypes/…）で
// そのまま開け、隔離のヘッダが付く。名前とファイル名に日本語・空白・`%`・`#` を含めても、要素ごとの符号化で開ける（flywheel#2125）。
func TestPrototypeLink_DetailAPIValuesOpenThroughThePrototypeEndpoint(t *testing.T) {
	ws := initWorkspace(t)
	name := "通知 100%#1"
	files := []string{"100%.html", "a#b.html", "空 白.css"}
	dir := filepath.Join(ws, ".flywheel", "request-inbox", "prototypes", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("BODY:"+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	doc := filepath.Join(ws, ".flywheel", "request-inbox", name+".md")
	if err := os.WriteFile(doc, []byte("要求の本文"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "試作つき", RequestFile: &doc}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "試作なし", Description: "説明"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	_, port := startFleetServer(t, core.FleetWorkspace{Name: "tom", Path: ws})
	d := mustJSON(t, port, "/api/v1/workspaces/tom/challenges/C-1")
	rd, _ := d["request_document"].(map[string]any)
	proto, _ := rd["prototype"].(map[string]any)
	if proto == nil || proto["name"] != name {
		t.Fatalf("request_document.prototype = %v", rd["prototype"])
	}
	got, _ := proto["files"].([]any)
	if len(got) != len(files) {
		t.Fatalf("files = %v, want %d names", got, len(files))
	}
	for _, f := range got {
		file := f.(string)
		target := "/prototypes/tom/" + url.PathEscape(proto["name"].(string)) + "/" + url.PathEscape(file)
		r := rawDo(t, port, "GET", target, "", nil)
		if r.StatusCode != 200 || r.body != "BODY:"+file {
			t.Errorf("GET %s: %d %q", target, r.StatusCode, r.body)
		}
		requireProtoHeaders(t, "GET "+target, r)
	}

	// 試作が無かった課題は null（詳細の API の形に項目は在る）。
	none := mustJSON(t, port, "/api/v1/workspaces/tom/challenges/C-2")
	if none["request_document"] != nil {
		t.Errorf("C-2 request_document = %v, want null", none["request_document"])
	}
}
