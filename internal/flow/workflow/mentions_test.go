package workflow

import (
	"reflect"
	"strings"
	"testing"
)

// 指示文の @名前 の拾い方（AgentMentions）の試験。

func mentionNames(ms []Mention) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}

func TestAgentMentions_PickedForms(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"行頭", "@code-reviewer を呼ぶ", []string{"code-reviewer"}},
		{"読点の後", "レビュー役の、@finding-verifier を呼ぶ", []string{"finding-verifier"}},
		{"全角の括弧の中", "疑う役（@design-reviewer）を呼ぶ", []string{"design-reviewer"}},
		{"文の終わり", "呼ぶのは @code-reviewer.", []string{"code-reviewer"}},
		{"半角の空白の後", "call @code-reviewer now", []string{"code-reviewer"}},
		{"半角の括弧の中", "(@code-reviewer)", []string{"code-reviewer"}},
		{"数字で始まる名前", "@2nd-opinion を呼ぶ", []string{"2nd-opinion"}},
		{"末尾のハイフンは語に含めない", "@code-reviewer- を呼ぶ", []string{"code-reviewer"}},
		{"文の終わりの読点", "@code-reviewer、@design-reviewer。", []string{"code-reviewer", "design-reviewer"}},
		{"行の終わりのコロン", "@attestation-verifier:", []string{"attestation-verifier"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mentionNames(AgentMentions(c.body)); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("AgentMentions(%q) = %v, want %v", c.body, got, c.want)
			}
		})
	}
}

func TestAgentMentions_NotPicked(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"メールアドレス", "user@example.com に送る"},
		{"空白の後でも名前の後に ドット と英数字", "see @example.com for details"},
		{"インラインのコード", "`@code-reviewer` と書く"},
		{"インラインのコードの途中", "呼び方は `x @code-reviewer y` の形"},
		{"二重のバッククォートのインラインのコード", "``a ` @code-reviewer`` と書く"},
		{"フェンスのコードブロック", "前\n```\n@code-reviewer\n```\n後"},
		{"言語つきのフェンス", "前\n```bash\n@code-reviewer\n```\n後"},
		{"チルダのフェンス", "前\n~~~\n@code-reviewer\n~~~\n後"},
		{"閉じないフェンスは最後まで", "前\n```\n@code-reviewer\n後"},
		{"リポジトリ@ref（インラインのコード）", "`リポジトリ@ref/ファイル:行` の形で書く"},
		{"直前が英数字", "abc@code-reviewer"},
		{"直前が ドット", "a.@code-reviewer"},
		{"直前が アンダースコア", "a_@code-reviewer"},
		{"直前が パーセント", "50%@code-reviewer"},
		{"直前が プラス", "a+@code-reviewer"},
		{"直前が ハイフン", "a-@code-reviewer"},
		{"直前が スラッシュ", "a/@code-reviewer"},
		{"直前が @", "@@code-reviewer"},
		{"大文字で始まる", "@Code-Reviewer"},
		{"名前の規則に合わない", "@-code"},
		{"@ の後が空", "@ code-reviewer と @"},
		{"直後が 英数字（大文字）", "@codeReviewer"},
		{"直後が アンダースコア", "@code_reviewer"},
		{"直後が @", "@code@reviewer"},
		{"ハイフンの後が大文字", "@code-Reviewer"},
		{"直後が ドットと英数字", "@code-reviewer.md"},
		{"直後が ドットと数字", "@v1.2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := AgentMentions(c.body); len(got) != 0 {
				t.Fatalf("AgentMentions(%q) = %v, want none", c.body, got)
			}
		})
	}
}

func TestAgentMentions_BoundaryAfterCodeAndFence(t *testing.T) {
	// フェンスを閉じた後は、また拾う。インラインのコードの後も拾う。
	body := "```\n@code-reviewer\n```\n@design-reviewer を呼ぶ。`@x` の後の @finding-verifier も"
	got := mentionNames(AgentMentions(body))
	want := []string{"design-reviewer", "finding-verifier"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAgentMentions_FenceNeedsSameMarkAndLength(t *testing.T) {
	// 別の印・短い印では閉じない。閉じる印は同じ印で、開いた長さ以上。
	body := "````\n```\n@in-fence\n~~~\n@still-in-fence\n````\n@out"
	got := mentionNames(AgentMentions(body))
	if want := []string{"out"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAgentMentions_FenceOnlyAtLineStart(t *testing.T) {
	// 行頭でない ``` はフェンスの印ではない（インラインのコードの区切りとして読む）。
	body := "  ```\n@a\n"
	if got := mentionNames(AgentMentions(body)); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("got %v", got)
	}
}

func TestAgentMentions_ClosingFenceMustBeBare(t *testing.T) {
	// 閉じる印の後に文字が続く行は、閉じる印ではない。
	body := "```\n```bash\n@in\n```\n@out"
	got := mentionNames(AgentMentions(body))
	if want := []string{"out"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAgentMentions_UnmatchedBacktickIsLiteral(t *testing.T) {
	// 閉じないバッククォートは文字として読み、後ろの @名前 は拾う。
	if got := mentionNames(AgentMentions("a ` b @code-reviewer")); !reflect.DeepEqual(got, []string{"code-reviewer"}) {
		t.Fatalf("got %v", got)
	}
	// 空行で段落が切れるので、行をまたぐ組にはならない。
	if got := mentionNames(AgentMentions("a ` @one\n\n`b\n@two")); !reflect.DeepEqual(got, []string{"one", "two"}) {
		t.Fatalf("got %v", got)
	}
}

// インラインのコードは、段落の中なら行をまたぐ。
func TestAgentMentions_InlineCodeSpansLinesInAParagraph(t *testing.T) {
	if got := AgentMentions("前 `a\n@code-reviewer` 後"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if got := AgentMentions("a ` @one\n`b\n@two"); !reflect.DeepEqual(got, []Mention{{"two", 3}}) {
		t.Fatalf("got %v", got)
	}
	// 閉じた後の行は拾い、行の番号は数え続ける。
	if got := AgentMentions("`a\nb`\n@x\n"); !reflect.DeepEqual(got, []Mention{{"x", 3}}) {
		t.Fatalf("got %v", got)
	}
	// フェンスの行でも段落は切れる（フェンスの中のバッククォートと組にならない）。
	if got := AgentMentions("a ` @one\n```\n`\n```\n@two"); !reflect.DeepEqual(got, []Mention{{"one", 1}, {"two", 5}}) {
		t.Fatalf("got %v", got)
	}
}

func TestAgentMentions_DedupKeepsFirstLineAndOrder(t *testing.T) {
	body := "先頭\n@code-reviewer と @design-reviewer\n\n再び @code-reviewer と @design-reviewer、@finding-verifier"
	got := AgentMentions(body)
	want := []Mention{
		{Name: "code-reviewer", Line: 2},
		{Name: "design-reviewer", Line: 2},
		{Name: "finding-verifier", Line: 4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAgentMentions_Lines(t *testing.T) {
	body := "1\n2 @a\n3\n```\n5 @no\n```\n7 @b\r\n8 @c"
	got := AgentMentions(body)
	want := []Mention{{"a", 2}, {"b", 7}, {"c", 8}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAgentMentions_EmptyAndNone(t *testing.T) {
	for _, body := range []string{"", "mention なし", "@"} {
		if got := AgentMentions(body); len(got) != 0 {
			t.Fatalf("AgentMentions(%q) = %v", body, got)
		}
	}
}

// 組み込みの指示文の @ は、コードの外には無い（インラインのコードの中の リポジトリ@ref を拾わない）。
func TestAgentMentions_RepoRefInInlineCode(t *testing.T) {
	body := strings.Join([]string{
		"根拠は `リポジトリ@ref/ファイル:行` の形で書く。",
		"```text",
		"owner/repo@abcdef/path:1",
		"```",
	}, "\n")
	if got := AgentMentions(body); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
