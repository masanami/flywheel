package workflow

import "testing"

const setScalarsFixture = `# 先頭のコメント
schema: harness.workflow/v1
id: demo
limits:
  budget_usd: 5   # 全体の予算
  rework: 3       # 戻る回数
steps:
  # a のコメント
  a:
    kind: llm
    prompt: prompts/a.md
    budget_usd: 1.5   # 末尾のコメント
    timeout: "5m"
    on: { ok: { done: fin } }
  b:
    kind: command
    run: quality-gate
    timeout: 90s
    on: { ok: { done: fin } }
`

// 値の部分だけが変わり、コメント・引用符・キーの並び・ほかのステップのバイトは同じ。
func TestSetScalarsChangesOnlyTheValue(t *testing.T) {
	t.Parallel()
	got, err := SetScalars([]byte(setScalarsFixture), []ScalarEdit{
		{Path: []string{"steps", "a", "budget_usd"}, Value: "2.25"},
		{Path: []string{"steps", "a", "timeout"}, Value: "10m"},
		{Path: []string{"limits", "rework"}, Value: "4"},
		{Path: []string{"steps", "b", "timeout"}, Value: "2m"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `# 先頭のコメント
schema: harness.workflow/v1
id: demo
limits:
  budget_usd: 5   # 全体の予算
  rework: 4       # 戻る回数
steps:
  # a のコメント
  a:
    kind: llm
    prompt: prompts/a.md
    budget_usd: 2.25   # 末尾のコメント
    timeout: "10m"
    on: { ok: { done: fin } }
  b:
    kind: command
    run: quality-gate
    timeout: 2m
    on: { ok: { done: fin } }
`
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// フロースタイルと、値の前の複数バイトの文字があっても位置がずれない。
func TestSetScalarsFlowStyleAfterMultibyte(t *testing.T) {
	t.Parallel()
	in := "{schema: harness.workflow/v1, description: 説明, id: demo, limits: {rework: 3}, steps: {a: {kind: gate}}}\n"
	got, err := SetScalars([]byte(in), []ScalarEdit{{Path: []string{"limits", "rework"}, Value: "10"}})
	if err != nil {
		t.Fatal(err)
	}
	want := "{schema: harness.workflow/v1, description: 説明, id: demo, limits: {rework: 10}, steps: {a: {kind: gate}}}\n"
	if string(got) != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// 書いていない・別名・複数行・スカラーでないものは、何も書き換えずに誤りにする。
func TestSetScalarsRefuses(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		in   string
		path []string
	}{
		"key not written": {setScalarsFixture, []string{"steps", "b", "budget_usd"}},
		"no such step":    {setScalarsFixture, []string{"steps", "zzz", "timeout"}},
		"a mapping":       {setScalarsFixture, []string{"steps", "a", "on"}},
		"alias":           {"limits:\n  x: &v 3\n  rework: *v\n", []string{"limits", "rework"}},
		"not YAML":        {"limits: [\n", []string{"limits", "rework"}},
		"folded":          {"limits:\n  rework: >\n    3\n", []string{"limits", "rework"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := SetScalars([]byte(tc.in), []ScalarEdit{{Path: tc.path, Value: "1"}}); err == nil {
				t.Errorf("rewritten: %q", got)
			}
		})
	}
}
