package workflow

import (
	"strings"
	"testing"
)

// owner_text（関門の止まった所の文と、渡す値ごとの表示名・選ぶと何が起きるか）の読み取りと検査。
// 基にするのは llmBase の review ゲート（inputs: [respond, ready]）。

const reviewGateHead = "    requested_action: wait for the review\n    inputs: [respond, ready]\n"

func ownerTextDef(t *testing.T, ownerText string) string {
	t.Helper()
	if n := strings.Count(llmBase, reviewGateHead); n != 1 {
		t.Fatalf("review gate fragment occurs %d times", n)
	}
	return llmWithA(strings.Replace(llmBase, reviewGateHead, reviewGateHead+ownerText, 1))
}

const goodOwnerText = "    owner_text:\n      situation: レビューを待っています。\n      options:\n" +
	"        respond: { label: 続ける, effect: 指摘に対応する }\n" +
	"        ready: { label: 進める, effect: マージへ進む }\n"

func TestOwnerTextIsAcceptedAndRead(t *testing.T) {
	path, scripts := setup(t, "w", ownerTextDef(t, goodOwnerText))
	wf, err := LoadAndValidate(path, Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	ot := wf.Step("review").OwnerText
	if ot == nil || ot.Situation != "レビューを待っています。" || len(ot.Options) != 2 {
		t.Fatalf("owner_text = %+v", ot)
	}
	if o := ot.Option("respond"); o == nil || o.Label != "続ける" || o.Effect != "指摘に対応する" {
		t.Fatalf("respond = %+v", o)
	}
	if wf.Step("deviation").OwnerText != nil {
		t.Fatal("a gate without owner_text must have none")
	}
}

func TestOwnerTextRejections(t *testing.T) {
	opt := func(label, effect string) string {
		return "      options:\n        respond: { label: \"" + label + "\", effect: \"" + effect + "\" }\n        ready: { label: 進める, effect: マージへ進む }\n"
	}
	long := func(n int) string { return strings.Repeat("あ", n) }
	cases := []struct{ name, text, want string }{
		{"value not in inputs", goodOwnerText + "        extra: { label: x, effect: y }\n", "is not one of the gate inputs"},
		{"missing value", "    owner_text:\n      situation: s\n      options:\n        respond: { label: a, effect: b }\n", "owner_text.options needs ready"},
		{"no options", "    owner_text:\n      situation: s\n", "owner_text.options needs respond"},
		{"empty situation", "    owner_text:\n      situation: \"\"\n" + opt("a", "b"), "situation must not be empty"},
		{"blank situation", "    owner_text:\n      situation: \"  \"\n" + opt("a", "b"), "situation must not be empty"},
		{"empty label", "    owner_text:\n      situation: s\n" + opt("", "b"), "label must not be empty"},
		{"empty effect", "    owner_text:\n      situation: s\n" + opt("a", ""), "effect must not be empty"},
		{"newline in situation", "    owner_text:\n      situation: \"a\\nb\"\n" + opt("a", "b"), "situation must be a single line"},
		{"newline in label", "    owner_text:\n      situation: s\n" + opt("a\\nb", "b"), "label must be a single line"},
		{"newline in effect", "    owner_text:\n      situation: s\n" + opt("a", "b\\nc"), "effect must be a single line"},
		{"duplicate label", "    owner_text:\n      situation: s\n      options:\n        respond: { label: 同じ, effect: a }\n        ready: { label: 同じ, effect: b }\n", "is the same as the label"},
		{"situation too long", "    owner_text:\n      situation: " + long(121) + "\n" + opt("a", "b"), "situation is longer than 120"},
		{"label too long", "    owner_text:\n      situation: s\n" + opt(long(31), "b"), "label is longer than 30"},
		{"effect too long", "    owner_text:\n      situation: s\n" + opt("a", long(81)), "effect is longer than 80"},
		{"unknown key", "    owner_text:\n      situation: s\n      title: t\n" + opt("a", "b"), `unknown key "title"`},
		{"situation not a string", "    owner_text:\n      situation: [a]\n" + opt("a", "b"), "situation must be a string"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := check(t, ownerTextDef(t, c.text))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
}

// 長さの上限ちょうどは通る（コードポイントで数える）。
func TestOwnerTextLengthLimitsCountCodePoints(t *testing.T) {
	long := func(n int) string { return strings.Repeat("あ", n) }
	text := "    owner_text:\n      situation: " + long(120) + "\n      options:\n" +
		"        respond: { label: " + long(30) + ", effect: " + long(80) + " }\n" +
		"        ready: { label: b, effect: c }\n"
	if err := check(t, ownerTextDef(t, text)); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerTextOnlyForInputGates(t *testing.T) {
	text := "    owner_text:\n      situation: s\n      options:\n        merged: { label: a, effect: b }\n        open: { label: c, effect: d }\n"
	y := llmWithA(strings.Replace(llmBase, "    requested_action: a person merges\n", "    requested_action: a person merges\n"+text, 1))
	err := check(t, y)
	if err == nil || !strings.Contains(err.Error(), "owner_text is only valid for type input") {
		t.Fatalf("an observe gate must not take owner_text: %v", err)
	}
	// ゲートでないステップのキーは文法が拒否する。
	y = llmWithA(strings.Replace(llmBase, "  impl:\n    kind: llm\n", "  impl:\n    kind: llm\n    owner_text: { situation: s, options: {} }\n", 1))
	if err := check(t, y); err == nil || !strings.Contains(err.Error(), `unknown key "owner_text"`) {
		t.Fatalf("a non-gate step must not take owner_text: %v", err)
	}
}

// 上書きを重ねた定義も同じ検査を通り、owner_text はそのまま残る。
func TestOwnerTextSurvivesOverrides(t *testing.T) {
	wf, err := loadImplHeavy(t, ov(LayerArg, "limits: { rework: 1 }\n"))
	if err != nil {
		t.Fatal(err)
	}
	ot := wf.Step("quality-failed").OwnerText
	if ot == nil || ot.Option("fix") == nil || ot.Option("fix").Label != "試験を直す" {
		t.Fatalf("owner_text after an override = %+v", ot)
	}
}
