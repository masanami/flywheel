package flow

// 派生元より新しい標準が出た知らせ（S6）の試験。複製は実物の flow copy で作り、「システムが変わった」状態は、
// 複製の flow.json の derived_from.content_sha256 を別の値に書き換えて作る（複製した後でシステムの中身が変わったのと同じ見え方）。
// 結果は公開の口（flow check のテキスト・flow list --json・flow show --json・終了コード）で確かめる。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const staleHash = "0000000000000000000000000000000000000000000000000000000000000000"

// editDerivedFrom は複製 dir の flow.json の derived_from を edit で書き換える（flow copy が書いた形を読んで戻す）。
func editDerivedFrom(t *testing.T, dir string, edit func(from map[string]any)) {
	t.Helper()
	path := filepath.Join(dir, "flow.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	from, ok := doc["derived_from"].(map[string]any)
	if !ok {
		t.Fatalf("no derived_from in %s", b)
	}
	edit(from)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(out), 0o644)
}

// checkText は flow check（名前を渡さない）のテキストの出力と終了コード。
func (f *fixture) checkText() (string, int) {
	f.t.Helper()
	env, out, errb := f.env()
	code := Check(env, CheckOptions{})
	if errb.Len() > 0 {
		f.t.Logf("flow check stderr: %s", errb.String())
	}
	return out.String(), code
}

// checkLine は flow check のテキストの、name の定義の行（行頭が name＋タブ）。
func checkLine(t *testing.T, text, name string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, name+"\t") {
			return line
		}
	}
	t.Fatalf("no line for %q in\n%s", name, text)
	return ""
}

const upstreamNotice = "派生元より新しい標準が出た"

// upstreamNewerOf は flow list --json の name の件と flow show --json の upstream_newer（どちらも欄があることを確かめる）。
func (f *fixture) upstreamNewerOf(name string) (list, show bool) {
	f.t.Helper()
	get := func(o obj, where string) bool {
		v, ok := o["upstream_newer"].(bool)
		if !ok {
			f.t.Fatalf("%s: upstream_newer = %#v, want a boolean", where, o["upstream_newer"])
		}
		return v
	}
	return get(listed(f.t, f.listFlows(), name), "flow list "+name), get(f.showFlow(name), "flow show "+name)
}

// AC-e7bbd71a AC-fdfceed7 AC-042db865
func TestUpstreamNewerWhenTheSourceHashDiffers(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("ticket-light", "mine")
	editDerivedFrom(t, dir, func(from map[string]any) { from["content_sha256"] = staleHash })

	text, _ := f.checkText()
	line := checkLine(t, text, "mine")
	if !strings.Contains(line, upstreamNotice+"（ticket-light）") {
		t.Errorf("the line of mine has no notice naming the source: %q", line)
	}
	if list, show := f.upstreamNewerOf("mine"); !list || !show {
		t.Errorf("upstream_newer: list %v, show %v; want true, true", list, show)
	}
}

// AC-06681ad9
func TestUpstreamNewerIsFalseWhenTheSourceHashMatches(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.copyFlow("ticket-light", "mine")

	text, _ := f.checkText()
	if line := checkLine(t, text, "mine"); strings.Contains(line, upstreamNotice) {
		t.Errorf("notice for an up-to-date copy: %q", line)
	}
	if list, show := f.upstreamNewerOf("mine"); list || show {
		t.Errorf("upstream_newer: list %v, show %v; want false, false", list, show)
	}
}

// AC-6b6bf63c AC-02b1a4c7 AC-ac704f40 AC-e934d843 AC-d4b2b5ed
func TestUpstreamNewerIsFalseWhereThereIsNothingToCompare(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		make func(f *fixture)
	}{
		{"no flow.json", func(f *fixture) {
			if err := os.Remove(filepath.Join(FlowsDir(f.ws), "mine", "flow.json")); err != nil {
				t.Fatal(err)
			}
		}},
		{"flow.json without derived_from", func(f *fixture) {
			writeFile(t, filepath.Join(FlowsDir(f.ws), "mine", "flow.json"), `{"display_name": "mine"}`, 0o644)
		}},
		{"derived_from is null", func(f *fixture) {
			writeFile(t, filepath.Join(FlowsDir(f.ws), "mine", "flow.json"), `{"derived_from": null}`, 0o644)
		}},
		{"source is workspace", func(f *fixture) {
			editDerivedFrom(t, filepath.Join(FlowsDir(f.ws), "mine"), func(from map[string]any) {
				from["source"], from["layout"], from["content_sha256"] = "workspace", "folder", staleHash
			})
		}},
		{"the named system flow does not exist", func(f *fixture) {
			editDerivedFrom(t, filepath.Join(FlowsDir(f.ws), "mine"), func(from map[string]any) {
				from["name"], from["content_sha256"] = "no-such-flow", staleHash
			})
		}},
		{"the name is not a flow name", func(f *fixture) {
			editDerivedFrom(t, filepath.Join(FlowsDir(f.ws), "mine"), func(from map[string]any) {
				from["name"], from["content_sha256"] = "../ticket-light", staleHash
			})
		}},
		{"content_sha256 is empty", func(f *fixture) {
			editDerivedFrom(t, filepath.Join(FlowsDir(f.ws), "mine"), func(from map[string]any) { from["content_sha256"] = "" })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			f.copyFlow("ticket-light", "mine")
			tc.make(f)

			text, code := f.checkText()
			if code != ExitOK {
				t.Errorf("flow check exit %d, want a pass\n%s", code, text)
			}
			if strings.Contains(text, upstreamNotice) {
				t.Errorf("notice where there is nothing to compare:\n%s", text)
			}
			if d := f.checkName("mine"); !d.OK {
				t.Errorf("check: %+v", d)
			}
			if list, show := f.upstreamNewerOf("mine"); list || show {
				t.Errorf("upstream_newer: list %v, show %v; want false, false", list, show)
			}
		})
	}
}

// AC-6b6bf63c: ファイルの形の定義とシステムのフロー自身には派生元が無い。
func TestUpstreamNewerIsFalseForFileFormAndBuiltinFlows(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	for _, name := range []string{"hello", "ticket-light", "ticket"} {
		if list, show := f.upstreamNewerOf(name); list || show {
			t.Errorf("%s: upstream_newer: list %v, show %v; want false, false", name, list, show)
		}
	}
	text, _ := f.checkText()
	if strings.Contains(text, upstreamNotice) {
		t.Errorf("notice:\n%s", text)
	}
}

// 複製が何件あっても、件ごとに判定する。
func TestUpstreamNewerIsJudgedPerCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	stale := f.copyFlow("ticket-light", "stale")
	f.copyFlow("ticket-light", "fresh")
	staleToo := f.copyFlow("ticket", "stale-ticket")
	editDerivedFrom(t, stale, func(from map[string]any) { from["content_sha256"] = staleHash })
	editDerivedFrom(t, staleToo, func(from map[string]any) { from["content_sha256"] = staleHash })

	text, _ := f.checkText()
	for name, want := range map[string]string{"stale": "ticket-light", "stale-ticket": "ticket", "fresh": ""} {
		line := checkLine(t, text, name)
		if want == "" {
			if strings.Contains(line, upstreamNotice) {
				t.Errorf("%s: notice on an up-to-date copy: %q", name, line)
			}
		} else if !strings.Contains(line, upstreamNotice+"（"+want+"）") {
			t.Errorf("%s: no notice naming %s: %q", name, want, line)
		}
	}
	flows := f.listFlows()
	for name, want := range map[string]bool{"stale": true, "stale-ticket": true, "fresh": false} {
		if got := listed(t, flows, name)["upstream_newer"]; got != want {
			t.Errorf("%s: list upstream_newer = %v, want %v", name, got, want)
		}
	}
}

// AC-43074c70 AC-e7e6ffc0: 知らせは検査の結果（ok・problems・ハッシュ）と終了コードを変えず、
// flow check・flow list・flow show は置き場の下のファイルを書き換えない。
func TestUpstreamNewerChangesNeitherTheCheckNorTheFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("ticket-light", "mine")
	codeBefore, checkBefore := f.checkJSON("mine")
	listBefore := listed(t, f.listFlows(), "mine")

	editDerivedFrom(t, dir, func(from map[string]any) { from["content_sha256"] = staleHash })
	files := f.flowsSnapshot()

	code, doc := f.checkJSON("mine")
	if code != codeBefore || !reflect.DeepEqual(doc, checkBefore) {
		t.Errorf("check changed: exit %d → %d\nbefore %+v\nafter  %+v", codeBefore, code, checkBefore, doc)
	}
	if text, textCode := f.checkText(); textCode != ExitOK || !strings.Contains(text, upstreamNotice) {
		t.Errorf("check text: exit %d\n%s", textCode, text)
	}
	listAfter := listed(t, f.listFlows(), "mine")
	if listAfter["upstream_newer"] != true {
		t.Fatalf("upstream_newer = %v, want true", listAfter["upstream_newer"])
	}
	for _, k := range []string{"ok", "problems", "content_sha256", "sha256"} {
		if !reflect.DeepEqual(listAfter[k], listBefore[k]) {
			t.Errorf("list %s changed: %v → %v", k, listBefore[k], listAfter[k])
		}
	}
	_ = f.showFlow("mine")

	if after := f.flowsSnapshot(); !reflect.DeepEqual(files, after) {
		t.Errorf("%s changed:\nbefore %v\nafter  %v", FlowsDir(f.ws), keysOfStrings(files), keysOfStrings(after))
	}
}

// 知らせが出ていても、検査を通らない複製は通らないまま（知らせが検査を直しも落としもしない）。
func TestUpstreamNewerDoesNotHideACheckFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("ticket-light", "mine")
	editDerivedFrom(t, dir, func(from map[string]any) { from["content_sha256"] = staleHash })
	writeFile(t, filepath.Join(dir, "flow.yaml"), "not: [a workflow\n", 0o644)

	text, code := f.checkText()
	if code == ExitOK || !strings.Contains(checkLine(t, text, "mine"), "通らなかった") {
		t.Errorf("flow check exit %d\n%s", code, text)
	}
}

// 比べる相手のハッシュは flow list が出す値と同じにする。flow list がシステムのフローのハッシュを出さない（検査を通らない）
// 環境では、比べずに知らせない。Codex のワークスペースで engine の無い llm のステップを持つシステムのフロー。
func TestUpstreamNewerFollowsTheHashFlowListPrints(t *testing.T) {
	t.Parallel()
	t.Run("codex workspace rejects a system flow without engine", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		dir := f.copyFlow("impl-minimal", "mine")
		editDerivedFrom(t, dir, func(from map[string]any) { from["content_sha256"] = staleHash })
		codex := func(e *Env) { e.PrimaryEngine = "codex" }

		flows := f.listFlowsWith(codex)
		if h := listed(t, flows, "impl-minimal")["content_sha256"]; h != "" {
			t.Fatalf("flow list prints a hash %v for impl-minimal in a Codex workspace; the test needs it empty", h)
		}
		if got := listed(t, flows, "mine")["upstream_newer"]; got != false {
			t.Errorf("list upstream_newer = %v, want false", got)
		}
		if got := f.showFlowWith("mine", codex)["upstream_newer"]; got != false {
			t.Errorf("show upstream_newer = %v, want false", got)
		}
		env, out, _ := f.env()
		codex(&env)
		Check(env, CheckOptions{})
		if strings.Contains(out.String(), upstreamNotice) {
			t.Errorf("check notice without a listed hash:\n%s", out)
		}
	})
	t.Run("no plugin", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		dir := f.copyFlow("spec-draft", "mine")
		editDerivedFrom(t, dir, func(from map[string]any) { from["content_sha256"] = staleHash })
		noPlugin := func(e *Env) {
			e.LookPath = func(string) (string, error) { return "", ErrLauncherNotFound }
		}
		flows := f.listFlowsWith(noPlugin)
		if listed(t, flows, "mine")["ok"] != false || listed(t, flows, "spec-draft")["content_sha256"] != "" {
			t.Fatalf("flow list without the plugin should not check anything: %v", listed(t, flows, "mine"))
		}
		if got := listed(t, flows, "mine")["upstream_newer"]; got != false {
			t.Errorf("list upstream_newer = %v, want false", got)
		}
		if got := f.showFlowWith("mine", noPlugin)["upstream_newer"]; got != false {
			t.Errorf("show upstream_newer = %v, want false", got)
		}
	})
}

// 検査が途中で止まった（置き場に置けない schemas/ がある）定義も、flow check・flow list・flow show の 3 つが同じ判定をする。
func TestUpstreamNewerAgreesAcrossCommandsWhenTheCheckStopsEarly(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("ticket-light", "mine")
	editDerivedFrom(t, dir, func(from map[string]any) { from["content_sha256"] = staleHash })
	writeFile(t, filepath.Join(FlowsDir(f.ws), "schemas", "x.json"), "{}\n", 0o644)

	text, code := f.checkText()
	if code == ExitOK {
		t.Fatalf("the check should fail with schemas/ in the flows directory\n%s", text)
	}
	checked := strings.Contains(checkLine(t, text, "mine"), upstreamNotice+"（ticket-light）")
	list, show := f.upstreamNewerOf("mine")
	if !checked || !list || !show {
		t.Errorf("upstream_newer: check %v, list %v, show %v; want all true", checked, list, show)
	}
}
