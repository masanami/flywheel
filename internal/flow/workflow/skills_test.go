package workflow

import (
	"strings"
	"testing"
)

// llm のステップの任意のキー skills（フローのフォルダーの skills/<名前>/ のスキルの名前の並び）の読み込みと検査。
// スキルのファイルの有無は internal/flow が確かめる。ここは定義の文法と、Codex のステップ・tools の検査。

func TestSkillsAreLoadedOnAnLLMStep(t *testing.T) {
	path, scripts := setup(t, "w", withLLMStep(t, "    skills: [api-review, release-notes]\n"))
	wf, err := LoadAndValidate(path, Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(wf.Step("c").Skills, ","); got != "api-review,release-notes" {
		t.Fatalf("skills = %q", got)
	}
}

func TestSkillsAreOptional(t *testing.T) {
	path, scripts := setup(t, "w", withLLMStep(t, ""))
	wf, err := LoadAndValidate(path, Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	if wf.Step("c").Skills != nil {
		t.Fatalf("skills = %v, want none", wf.Step("c").Skills)
	}
}

func TestSkillsAreRejected(t *testing.T) {
	cases := []struct{ name, line, want string }{
		{"an empty list", "    skills: []\n", "skills must be a non-empty list"},
		{"a scalar", "    skills: api-review\n", "skills must be a non-empty list"},
		{"a path", "    skills: [\"../x\"]\n", "must match"},
		{"an upper case name", "    skills: [Api]\n", "must match"},
		{"a name with a slash", "    skills: [a/b]\n", "must match"},
		{"a duplicate", "    skills: [a, a]\n", "duplicate value"},
		{"tools without Read", "    skills: [a]\n    tools: [Bash]\n", "tools must include Read"},
		{"a Codex step", "    skills: [a]\n    engine: codex\n", "not supported by a Codex step"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path, scripts := setup(t, "w", withLLMStep(t, c.line))
			_, err := LoadAndValidate(path, Options{ScriptsDir: scripts})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestSkillsOnANonLLMStepAreRejected(t *testing.T) {
	err := check(t, mutate(t, "    run: tool\n    with: { n: $inputs.n }\n", "    run: tool\n    skills: [a]\n    with: { n: $inputs.n }\n"))
	if err == nil || !strings.Contains(err.Error(), "skills is only allowed on an llm step") {
		t.Fatalf("err = %v", err)
	}
}

func TestSkillsWithReadInToolsPass(t *testing.T) {
	path, scripts := setup(t, "w", withLLMStep(t, "    skills: [a]\n    tools: [Read, Bash]\n"))
	if _, err := LoadAndValidate(path, Options{ScriptsDir: scripts}); err != nil {
		t.Fatal(err)
	}
}
