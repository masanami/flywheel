package flow

// 複製（flow copy --json。画面の複製の API が internal/invoker 越しに起動する）の、結果の構造・誤りの種類・同時の複製の試験。置き場・内部の名前・表示名・
// 派生元の記録の決め方は flow copy と同じで、ここは「構造で返ること」「誤りの種類」「同時の複製」だけを確かめる。

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// 結果は新しい内部の名前・表示名・できたフォルダー・写した指示文の本数。表示名は渡さず、複製の口が「<元の表示名> のコピー」・
// 「… のコピー 2」を付ける。標準出力・標準エラーには何も書かない。元がシステムでもカスタムでも、置き場はこのワークスペースのカスタム。
// できた直後のフローは flow check を通る。
func TestCopyFlowReturnsTheResultAndTheCopyPassesTheCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	for _, tc := range []struct{ source, name, display string }{
		{"impl", "impl-copy", "標準 のコピー"},
		{"impl", "impl-copy-2", "標準 のコピー 2"},
		{"hello", "hello-copy", "hello のコピー"},
	} {
		env, out, errb := f.env()
		res, err := copyFlow(env.withDefaults(), CopyOptions{Source: tc.source})
		if err != nil {
			t.Fatalf("copy %s: %v", tc.source, err)
		}
		if res.Name != tc.name || res.DisplayName != tc.display {
			t.Errorf("copy %s = %q / %q, want %q / %q", tc.source, res.Name, res.DisplayName, tc.name, tc.display)
		}
		if res.SourceName != tc.source {
			t.Errorf("source_name = %q, want %q", res.SourceName, tc.source)
		}
		if want := filepath.Join(FlowsDir(f.ws), tc.name); res.Path != want {
			t.Errorf("path = %s, want %s", res.Path, want)
		}
		if got := len(copiedPrompts(t, res.Path)); got != res.PromptsCopied || got == 0 {
			t.Errorf("prompts_copied = %d, the folder has %d", res.PromptsCopied, got)
		}
		if out.Len() != 0 || errb.Len() != 0 {
			t.Errorf("CopyFlow wrote to the streams: %q %q", out.String(), errb.String())
		}
		cenv, cout, cerr := f.env()
		cenv.PrimaryEngine = "claude"
		if code := Check(cenv, CheckOptions{Names: []string{tc.name}}); code != ExitOK {
			t.Errorf("flow check %s = %d\n%s%s", tc.name, code, cout.String(), cerr.String())
		}
	}
}

// 元が無ければ ErrCopySourceMissing、複製できない元（名前が規則に合わない・検査に落ちる）は ErrCopyRefused で、置き場に何も残さない。
// 理由の文面は flow copy が標準エラーへ出すものと同じ。
func TestCopyFlowSaysWhyAndWritesNothingWhenTheSourceCannotBeCopied(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	path := f.placeFlow("hello", "hello")
	writeFile(t, path, "id: hello\nsteps: [\n", 0o644)
	before := f.flowsSnapshot()
	for _, tc := range []struct {
		source string
		want   error
	}{
		{"no-such-flow", ErrCopySourceMissing},
		{"Bad_Name", ErrCopyRefused},
		{"hello", ErrCopyRefused},
	} {
		env, _, _ := f.env()
		_, err := copyFlow(env.withDefaults(), CopyOptions{Source: tc.source})
		if !errors.Is(err, tc.want) {
			t.Fatalf("copy %s: err = %v, want %v", tc.source, err, tc.want)
		}
		if errors.Is(err, ErrCopyRefused) == errors.Is(err, ErrCopySourceMissing) {
			t.Errorf("copy %s: err must be exactly one of the two kinds: %v", tc.source, err)
		}
		// flow copy の標準エラーと同じ文面。
		cenv, _, cerr := f.env()
		if code := Copy(cenv, CopyOptions{Source: tc.source}); code == ExitOK || cerr.String() != "flywheel flow: 複製しない: "+err.Error()+"\n" {
			t.Errorf("copy %s: exit %d stderr %q, want the same reason as %q", tc.source, code, cerr.String(), err)
		}
	}
	f.assertNothingCopied(before)
}

// 同時に複製しても、内部の名前も表示名も重ならない（番号は書く直前の一覧で数え、同じワークスペースの複製は 1 つずつ）。
func TestCopyFlowAtTheSameTimeNeverGivesTheSameNames(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	const n = 6
	results := make([]copyDoc, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		env, _, _ := f.env()
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i], errs[i] = copyFlow(env.withDefaults(), CopyOptions{Source: "ticket-light"})
		}()
	}
	close(start)
	wg.Wait()
	var names, displays []string
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("copy %d: %v", i, errs[i])
		}
		names, displays = append(names, results[i].Name), append(displays, results[i].DisplayName)
	}
	slices.Sort(names)
	slices.Sort(displays)
	if len(slices.Compact(slices.Clone(names))) != n || len(slices.Compact(slices.Clone(displays))) != n {
		t.Errorf("duplicated: %v / %v", names, displays)
	}
	entries, err := os.ReadDir(FlowsDir(f.ws))
	if err != nil || len(entries) != n {
		t.Errorf("flows/ = %d entries (%v), want %d", len(entries), err, n)
	}
	if m, _ := filepath.Glob(filepath.Join(f.ws, ".flywheel", "flow", ".copy-*")); len(m) != 0 {
		t.Errorf("staging left behind: %v", m)
	}
}

// 主の AI が codex のワークスペースで組み込みの impl-heavy を複製すると、複製される元は impl-heavy-codex になる。結果の source_name は
// 実際に複製した元の名前（頼まれた名前でなく）で、派生元の記録 derived_from.name と同じ。
func TestCopyFlowNamesTheDefinitionActuallyCopiedWhenThePrimaryEngineIsCodex(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	env.PrimaryEngine = "codex"
	res, err := copyFlow(env.withDefaults(), CopyOptions{Source: "impl-heavy"})
	if err != nil {
		t.Fatal(err)
	}
	if res.SourceName != "impl-heavy-codex" {
		t.Fatalf("source_name = %q, want impl-heavy-codex", res.SourceName)
	}
	b, err := os.ReadFile(filepath.Join(res.Path, "flow.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta flowMetaDoc
	if err := json.Unmarshal(b, &meta); err != nil || meta.DerivedFrom.Name != res.SourceName {
		t.Errorf("derived_from.name = %q (%v), want %q", meta.DerivedFrom.Name, err, res.SourceName)
	}
}

// 複製できなかったときは、標準出力に何も出さず、理由は標準エラーに出す。終了コードは、元が無ければ ExitCopySourceMissing・複製できない元なら
// ExitCopyRefused・そのほかは ExitFailed（--json でも同じ）。何も書かない。
func TestCopyExitCodeNamesTheKindOfFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	before := f.flowsSnapshot()
	for source, want := range map[string]int{"no-such-flow": ExitCopySourceMissing, "Bad_Name": ExitCopyRefused} {
		for _, asJSON := range []bool{false, true} {
			env, out, errb := f.env()
			if code := Copy(env, CopyOptions{Source: source, JSON: asJSON}); code != want || out.Len() != 0 || errb.Len() == 0 {
				t.Errorf("copy %s (json %v) = %d stdout %q stderr %q, want exit %d with only a reason on stderr", source, asJSON, code, out.String(), errb.String(), want)
			}
		}
	}
	f.assertNothingCopied(before)
}
