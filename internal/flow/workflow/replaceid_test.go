package workflow

import "testing"

// 最上位の id の値だけを書き換え、ほかのバイト（コメント・引用符・改行の形・ステップの中の id という名前）は変えない。
func TestReplaceID(t *testing.T) {
	t.Parallel()
	const tail = "steps:\n  id:\n    kind: gate\n"
	for _, tc := range []struct{ name, in, want string }{
		{"plain",
			"# id: old\nschema: harness.workflow/v1\nid: old\ndescription: old の説明\n" + tail,
			"# id: old\nschema: harness.workflow/v1\nid: new-name\ndescription: old の説明\n" + tail},
		{"quoted with a comment",
			"schema: harness.workflow/v1\nid:   \"old\"   # old\n" + tail,
			"schema: harness.workflow/v1\nid:   \"new-name\"   # old\n" + tail},
		{"CRLF",
			"schema: harness.workflow/v1\r\nid: 'old'\r\nsteps: {}\r\n",
			"schema: harness.workflow/v1\r\nid: 'new-name'\r\nsteps: {}\r\n"},
		{"flow style after multibyte characters",
			"{schema: harness.workflow/v1, description: 説明の old, id: old, steps: {a: {kind: gate}}}\n",
			"{schema: harness.workflow/v1, description: 説明の old, id: new-name, steps: {a: {kind: gate}}}\n"},
		{"value on the next line",
			"schema: harness.workflow/v1\nid:\n  old\n" + tail,
			"schema: harness.workflow/v1\nid:\n  new-name\n" + tail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ReplaceID([]byte(tc.in), "new-name")
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}

// 書き換えられない形（id が無い・別名・YAML として読めない）は誤りにする。
func TestReplaceIDRefuses(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]string{
		"no id":    "schema: harness.workflow/v1\nsteps:\n  a:\n    kind: gate\n",
		"alias":    "schema: harness.workflow/v1\ndescription: &d old\nid: *d\nsteps:\n  a:\n    kind: gate\n",
		"not YAML": "id: [\n",
		"a list":   "- id\n",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := ReplaceID([]byte(in), "new-name"); err == nil {
				t.Errorf("replaced: %q", got)
			}
		})
	}
}

// 名前の規則に合うが、引用符なしでは YAML が文字列と読まない id（null・true など）は、引用符を付けて書く。
func TestReplaceIDQuotesAValueThatIsNotAPlainString(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"null", "true", "false"} {
		for _, tc := range []struct{ in, want string }{
			{"id: old\n", "id: \"" + id + "\"\n"},
			{"id: 'old'\n", "id: '" + id + "'\n"},
		} {
			got, err := ReplaceID([]byte(tc.in), id)
			if err != nil || string(got) != tc.want {
				t.Errorf("ReplaceID(%q, %q) = %q, %v; want %q", tc.in, id, got, err, tc.want)
			}
		}
	}
}
