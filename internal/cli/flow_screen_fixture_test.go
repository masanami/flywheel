package cli

// フローの画面（web）の試験が材料にする、組み込みの重いフロー（impl-heavy。flywheel#1867 の前は ticket の定義を材料にしていた）の詳細の JSON が、いまの実物の定義から作ったものと一致すること。
// 実物は flow list・flow show の出力を、core が詳細の形（view.FlowDetailResponse）にしたもの。フローの名前は書き換えず、材料から取る。
// 一致しなければ、FLYWHEEL_UPDATE_FIXTURES=1 で書き直す（go test ./internal/cli -run TestFlowScreenFixture）。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

var absPath = regexp.MustCompile(`"/[^"]*"`)

const flowScreenFixtureName = "impl-heavy"

// 試験用の画面は、画面が読み取るのに要る全文を要らない（長い）ので、プロンプトの全文は先頭の数行へ縮める。
const fixturePromptLines = 3

type childFlowReader struct {
	t   *testing.T
	env []string
	ws  string
}

func (c childFlowReader) ListFlows(_ context.Context, _ core.ContractLaunchInput) (core.FlowListOutput, error) {
	out, errOut, code := runFlowChild(c.t, c.env, c.ws, "list", "--json", "--workspace", c.ws)
	var doc struct {
		Flows []core.FlowListEntry `json:"flows"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 {
		c.t.Fatalf("flow list: exit %d %v\n%s\n%s", code, err, out, errOut)
	}
	return core.FlowListOutput{Result: core.RunResultSucceeded, Flows: doc.Flows}, nil
}

func (c childFlowReader) ShowFlow(_ context.Context, in core.ContractLaunchInput) (core.FlowShowOutput, error) {
	name := in.Command[len(in.Command)-1]
	out, errOut, code := runFlowChild(c.t, c.env, c.ws, "show", "--json", name, "--workspace", c.ws)
	var doc core.FlowShowDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 {
		c.t.Fatalf("flow show %s: exit %d %v\n%s\n%s", name, code, err, out, errOut)
	}
	return core.FlowShowOutput{Result: core.RunResultSucceeded, Doc: &doc}, nil
}

func TestFlowScreenFixtureMatchesTheRealDefinition(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	home := t.TempDir()
	env := flowChildEnv(fakeFlowPlugin(t, "5.3.0"), "HOME="+home, "XDG_CACHE_HOME="+filepath.Join(home, "cache"))
	if _, err := core.Init(ws); err != nil {
		t.Fatal(err)
	}
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.SetFlowExecutable("/bin/flywheel-under-test") // 偽の読み取りの口は起動しない。コマンドを組み立てるのに要る
	detail, err := st.ShowFlow(context.Background(), childFlowReader{t: t, env: env, ws: ws}, flowScreenFixtureName)
	if err != nil {
		t.Fatal(err)
	}
	resp := view.FromFlowDetail(detail)
	if !resp.Readable || len(resp.Steps) <= 30 {
		t.Fatalf("the fixture must be a readable definition with more than 30 steps: readable=%v steps=%d", resp.Readable, len(resp.Steps))
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	// 機械ごとに変わる絶対パス（利用者のキャッシュの置き場・プラグインの場所）は、ファイル名だけ残して印に置き換え、プロンプトの全文は先頭の数行へ縮める。
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	steps, _ := doc["steps"].([]any)
	for _, s := range steps {
		p, _ := s.(map[string]any)["prompt"].(map[string]any)
		if p == nil {
			continue
		}
		if text, ok := p["text"].(string); ok {
			lines := strings.SplitAfter(text, "\n")
			if len(lines) > fixturePromptLines {
				lines = lines[:fixturePromptLines]
			}
			p["text"] = strings.Join(lines, "")
		}
	}
	text, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	text = []byte(absPath.ReplaceAllStringFunc(string(text), func(m string) string {
		return `"<path>/` + filepath.Base(strings.Trim(m, `"`)) + `"`
	}))
	got := string(text) + "\n"
	want := filepath.Join("..", "..", "web", "src", "mock", "fixtures", "flow-detail-"+flowScreenFixtureName+".json")
	if os.Getenv("FLYWHEEL_UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(want, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	old, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("%v（FLYWHEEL_UPDATE_FIXTURES=1 で作る）", err)
	}
	if string(old) != got {
		t.Errorf("%s が、いまの実物の定義と食い違う。FLYWHEEL_UPDATE_FIXTURES=1 go test ./internal/cli -run TestFlowScreenFixture で書き直す", want)
	}
}
