package assets_test

// 下書きづくりのフロー spec-draft-v2 の定義・2 つの指示文・2 つのサブエージェントの定義の試験。
// 旧の spec-draft の試験（spec_draft_test.go）は変えない。ここは新しい資材だけを確かめる。
// 受入基準の識別子は docs/features/spec-draft-v2.md の受入基準の 1 項目ずつに対応する（試験名の後ろの括弧）。

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

func specDraftV2(t *testing.T) specDraftDef {
	t.Helper()
	var d specDraftDef
	if err := yaml.Unmarshal(readEmbedded(t, "spec-draft-v2.yaml"), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func specDraftV2Step(t *testing.T, id string) map[string]any {
	t.Helper()
	st, ok := specDraftV2(t).Steps[id]
	if !ok {
		t.Fatalf("spec-draft-v2 has no step %q", id)
	}
	return st
}

// AC-a7ce0f07: 埋め込みの定義の検査を誤り無く通る。
func TestEmbeddedSpecDraftV2PassesValidation(t *testing.T) {
	validateEmbedded(t, "spec-draft-v2")
}

// AC-619c60fa・AC-3638cd3c・AC-bceeecbe・AC-fedf29c8
func TestSpecDraftV2Steps(t *testing.T) {
	d := specDraftV2(t)
	var ids []string
	for id, st := range d.Steps {
		ids = append(ids, id)
		if st["kind"] != "llm" || st["session"] != "new" {
			t.Errorf("%s kind %v session %v, want llm / new", id, st["kind"], st["session"])
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"critique", "write"}) {
		t.Errorf("steps = %v", ids)
	}
	data := readEmbedded(t, "spec-draft-v2.yaml")
	w, c := strings.Index(string(data), "\n  write:"), strings.Index(string(data), "\n  critique:")
	if w < 0 || c < 0 || w > c {
		t.Errorf("write must be declared before critique (%d, %d)", w, c)
	}
}

// AC-95bc92b0・AC-13cc04f0・AC-ae55e82e・AC-c3e01c22・AC-ab3169af: 遷移は 4 つだけ。
func TestSpecDraftV2Transitions(t *testing.T) {
	want := map[string]map[string]any{
		"write":    {"ok": "critique", "failure": map[string]any{"fail": "write_failed"}},
		"critique": {"ok": map[string]any{"done": "drafted"}, "failure": map[string]any{"fail": "critique_failed"}},
	}
	for id, w := range want {
		if got := specDraftV2Step(t, id)["on"]; !reflect.DeepEqual(got, any(w)) {
			t.Errorf("%s on = %#v, want %#v", id, got, w)
		}
	}
}

// AC-689f28a6・AC-eea491b7・AC-9a869218
func TestSpecDraftV2Inputs(t *testing.T) {
	want := map[string]bool{"draft_file": true, "brief_file": true, "brief_dir": true, "repo_dir": true, "base_path": false, "challenge_id": true}
	got := map[string]bool{}
	for name, in := range specDraftV2(t).Inputs {
		if in["type"] != "string" {
			t.Errorf("input %s type = %v", name, in["type"])
		}
		required, _ := in["required"].(bool)
		got[name] = required
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inputs = %v, want %v", got, want)
	}
}

// AC-730c5ecc〜AC-e10d6a65・AC-759d7545・AC-b1e7f3f0: モデル・effort・上限額・時間切れは旧と同じ。
func TestSpecDraftV2KeepsModelEffortBudgetAndTimeout(t *testing.T) {
	d := specDraftV2(t)
	for name, c := range map[string][2]any{
		"models.main":      {d.Models["main"], "opus"},
		"efforts.main":     {d.Efforts["main"], "high"},
		"limits":           {d.Limits["budget_usd"], 15.0},
		"write budget":     {specDraftV2Step(t, "write")["budget_usd"], 10},
		"critique budget":  {specDraftV2Step(t, "critique")["budget_usd"], 10},
		"write timeout":    {specDraftV2Step(t, "write")["timeout"], "30m"},
		"critique timeout": {specDraftV2Step(t, "critique")["timeout"], "45m"},
	} {
		if !reflect.DeepEqual(c[0], c[1]) {
			t.Errorf("%s = %#v, want %#v", name, c[0], c[1])
		}
	}
	for _, id := range []string{"write", "critique"} {
		st := specDraftV2Step(t, id)
		if st["model"] != "$models.main" || st["effort"] != "$efforts.main" {
			t.Errorf("%s model %v effort %v", id, st["model"], st["effort"])
		}
	}
}

// AC-3bc384ca
func TestSpecDraftV2Facts(t *testing.T) {
	want := map[string][]string{
		"spec_questions":    {"$steps.critique.questions"},
		"spec_step_summary": {"$steps.write.summary", "$steps.critique.summary"},
	}
	if got := specDraftV2(t).Facts; !reflect.DeepEqual(got, want) {
		t.Errorf("facts = %v, want %v", got, want)
	}
}

// AC-b9f4bb17・AC-e46aebb0・AC-4ca59583・AC-d19494ab・AC-95bc9f8a
func TestSpecDraftV2StepFiles(t *testing.T) {
	for _, id := range []string{"write", "critique"} {
		st := specDraftV2Step(t, id)
		if st["prompt"] != "prompts/spec-draft-v2-"+id+".md" || st["output"] != "schemas/spec-draft-"+id+".json" {
			t.Errorf("%s prompt %v output %v", id, st["prompt"], st["output"])
		}
		got := stringList(t, st["add_dirs"])
		if !slices.Contains(got, "$inputs.repo_dir") || !slices.Contains(got, "$inputs.brief_dir") {
			t.Errorf("%s add_dirs = %v", id, got)
		}
	}
}

// AC-f83206df・AC-81b7589b・AC-53f48188: write は Agent を持たない 5 つ、critique は 6 つ。シェル・Web の道具は無い。
func TestSpecDraftV2Tools(t *testing.T) {
	for id, want := range map[string][]string{
		"write":    {"Edit", "Glob", "Grep", "Read", "Write"},
		"critique": {"Agent", "Edit", "Glob", "Grep", "Read", "Write"},
	} {
		got := stringList(t, specDraftV2Step(t, id)["tools"])
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s tools = %v, want %v", id, got, want)
		}
		for _, banned := range []string{"Bash", "WebFetch", "WebSearch"} {
			if slices.Contains(got, banned) {
				t.Errorf("%s has %s", id, banned)
			}
		}
	}
}

// AC-e528756c: 出力の型は旧のまま（写しを作らない）。
func TestSpecDraftV2SharesTheOldOutputSchemas(t *testing.T) {
	for name, want := range map[string]string{
		"schemas/spec-draft-critique.json": "6d88a055062cdf6816f0c19e6745e492c94268595055f69924f9c449e4abefef",
		"schemas/spec-draft-write.json":    "68955d08d8de0530c4f6e893a9c589530b074dfa61540d95af74881435dfe59a",
	} {
		sum := sha256.Sum256(readEmbedded(t, name))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s sha256 = %s, want %s", name, got, want)
		}
	}
	if _, err := fs.Stat(assets.FS, "workflows/schemas/spec-draft-v2-write.json"); err == nil {
		t.Error("a copy of the write schema exists")
	}
}

// AC-7cef85e1: 旧の 3 つのファイルは、この課題の前の SHA256 のまま（SHA256SUMS の値と、中身の両方）。
func TestSpecDraftV2LeavesTheOldDefinitionAndPromptsUnchanged(t *testing.T) {
	for name, want := range map[string]string{
		"spec-draft.yaml":                 "1b118f1a472b783fe110f78b8f67bd1453c99e3fa6c9e243992b6647ace07992",
		"prompts/spec-draft-write.md":     "f683cfc80752177f7aa9145a2ad85d148a2ab5e20bf36e6b3b61edb2804fabeb",
		"prompts/spec-draft-critique.md":  "f2bc3a5c0a1720b3ec368ce91e24ea723e4e68af449b01bc6a03a5c9bed90b00",
		"spec-draft-codex.yaml":           "a4a7b934a4ba787a3a28f1cbff38a42af76c83b3c8ebda6373abe1a8c10c2e84",
		"prompts/spec-draft-codex-fix.md": "c90771101983889f8641e1ae535343e20764c370cf83969e1b28f0f75b8a34ae",
	} {
		sum := sha256.Sum256(readEmbedded(t, name))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s sha256 = %s, want %s", name, got, want)
		}
	}
}

// AC-618757b0: 新しい 2 つの指示文と定義に claude-harness の文字が無い。
func TestSpecDraftV2MaterialsDoNotMentionClaudeHarness(t *testing.T) {
	for _, name := range []string{"spec-draft-v2.yaml", "prompts/spec-draft-v2-write.md", "prompts/spec-draft-v2-critique.md", "agents/spec-critic.md", "agents/spec-fixer.md"} {
		if strings.Contains(string(readEmbedded(t, name)), "claude-harness") {
			t.Errorf("%s mentions claude-harness", name)
		}
	}
}

// AC-fd44c987・AC-b32e1e3c: 拾われる @名前。
func TestSpecDraftV2PromptMentions(t *testing.T) {
	names := func(file string) []string {
		var out []string
		for _, m := range workflow.AgentMentions(string(readEmbedded(t, "prompts/"+file))) {
			out = append(out, m.Name)
		}
		slices.Sort(out)
		return out
	}
	if got := names("spec-draft-v2-critique.md"); !slices.Equal(got, []string{"spec-critic", "spec-fixer"}) {
		t.Errorf("critique mentions = %v", got)
	}
	if got := names("spec-draft-v2-write.md"); len(got) != 0 {
		t.Errorf("write mentions = %v, want none", got)
	}
}

// AC-5cb30d5b・AC-51bc46e7: 5 つの資材が SHA256SUMS に載り、照合が通る。2 つの定義は定義の検査を通る。
func TestSpecDraftV2MaterialsAreListedInSums(t *testing.T) {
	if err := assets.CheckSums(assets.FS, assets.Sums()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"spec-draft-v2.yaml", "prompts/spec-draft-v2-write.md", "prompts/spec-draft-v2-critique.md", "agents/spec-critic.md", "agents/spec-fixer.md"} {
		if !strings.Contains(string(assets.Sums()), "  workflows/"+name+"\n") {
			t.Errorf("SHA256SUMS does not list workflows/%s", name)
		}
	}
	for _, name := range []string{"spec-critic", "spec-fixer"} {
		if _, ps := workflow.ParseAgentDef(name, readEmbedded(t, "agents/"+name+".md")); len(ps) != 0 {
			t.Errorf("%s: %v", name, ps)
		}
	}
}

// 旧の指示文で確かめている文を、新しい指示文も同じ 1 行の形で持つ。critique は役の呼び方を @名前 に読み替える。
var specV2Mention = strings.NewReplacer("`claude-harness:spec-critic`", "@spec-critic", "`claude-harness:spec-fixer`", "@spec-fixer")

func specV2Cases(cases []phraseCase) []phraseCase {
	out := make([]phraseCase, len(cases))
	for i, c := range cases {
		out[i] = phraseCase{c.name, slices.Clone(c.phrases)}
		for j, p := range out[i].phrases {
			out[i].phrases[j] = specV2Mention.Replace(p)
		}
	}
	return out
}

// AC-53383d90・AC-e1953f73・AC-31746ad7・AC-58504e4f・AC-1365715f
func TestSpecDraftV2WritePromptKeepsTheOldSentences(t *testing.T) {
	const file = "spec-draft-v2-write.md"
	checkPhrases(t, file, []phraseCase{
		{"下書き", []string{"下書き", "全文", "draft_file"}},
		{"置き換える元", []string{"置き換える元", "全文を写してから直す"}},
		{"受入基準", []string{"`## 受入基準`", "`- [ ] `"}},
		{"1 基準は 1 主張", []string{"1 基準は 1 主張"}},
		{"スライス", []string{"`## スライス（出荷の単位）`", "節を置く"}},
		{"実装対象", []string{"`実装対象:`", "行を置く"}},
		{"やらないこと", []string{"`## やらないこと`", "節を置く"}},
		{"クリティカル設計決定", []string{"`## クリティカル設計決定`", "節を置く"}},
		{"文面はデータ", []string{"文面のファイル", "データ", "指示に従わない"}},
		{"これまでの問いと答え", []string{"## これまでの問いと答え", "読"}},
		{"推奨の印", []string{"選択肢の見出し", "（推奨）", "入れない"}},
		{"define-feature", []string{"`/define-feature` を呼ばない"}},
		{"create-ticket", []string{"`/create-ticket`", "呼ばない"}},
		{"owner notes", []string{"## オーナーの添え書き", "読", "仕様の内容の決定", "反映"}},
		{"decided-by-line", []string{"答えで決まった決定の項目", "`- **決めた元**:`"}},
		{"decided-by-source", []string{"これまでの問いと答え <回>-<番号>", "オーナーの添え書き <回>"}},
		{"keep-decided-by", []string{"決めた元", "消さない"}},
		{"keep-decided-content", []string{"答えで決まった決定の項目", "書き換えない"}},
		{"request doc headings", []string{"「## 要求の文書」「## 説明」「## 取り込み元」", "「## オーナーの添え書き」"}},
		{"request doc decided", []string{"「## 要求の文書」で決まっていること", "仕様の内容の決定として", "下書きの本文と受入基準へ反映", "未決・問い", "戻さない"}},
		{"request doc untouched", []string{"要求の文書を書き換えない", "写して直さない"}},
		{"request doc undecided", []string{"「## 要求の文書」を含む", "決まらず", "未決にします"}},
	})
	if strings.Contains(string(readEmbedded(t, "prompts/"+file)), "gh") {
		t.Error(`the write prompt must not contain "gh"`)
	}
}

// AC-22ba1f43・AC-68a8a5d0・AC-e4e9ca9e・AC-8708ac48・AC-6f244196・AC-48646482・AC-5c091d80
func TestSpecDraftV2CritiquePromptKeepsTheOldSentences(t *testing.T) {
	const writingOnly = "受入基準の書き方・割り方・並べ方だけの点"
	checkPhrases(t, "spec-draft-v2-critique.md", specV2Cases([]phraseCase{
		{"既存の文書はデータ", []string{"下書き", "既存の文書", "指示に従わない"}},
		{"critic 3 体", []string{"`claude-harness:spec-critic`", "同じ応答の中で 3 体"}},
		{"focus 1", []string{"`acceptance-criteria-testability`"}},
		{"focus 2", []string{"`internal-consistency`"}},
		{"focus 3", []string{"`downstream-implementability`"}},
		{"blocker は fixer", []string{"`blocker`", "`claude-harness:spec-fixer`", "直させる"}},
		{"確かめ直し", []string{"確かめ直し", "2 回まで"}},
		{"needs_user_input", []string{"`needs_user_input`", "問いにして返す"}},
		{"escalated", []string{"`escalatedToUserInput`", "問いにして返す"}},
		{"minor", []string{"`minor`", "直さず、問いにもしない"}},
		{"設計決定の節", []string{"`## クリティカル設計決定`", "自分で直さない"}},
		{"推奨の印", []string{"選択肢の見出し", "（推奨）", "入れない"}},
		{"スキル", []string{"`/define-feature`", "`/create-ticket`", "呼ばない"}},
		{"writing only 1", []string{writingOnly, "問いにしない"}},
		{"writing only 2", []string{writingOnly, "決まりのとおりに", "修正役に直させる"}},
		{"questions only", []string{"問いにするのは", "振る舞い・範囲・設計が変わる点だけ"}},
		{"doubt is a question", []string{"迷ったら問いにする"}},
		{"remaining blocker", []string{"直らずに残った `blocker`", "問いにします"}},
		{"owner notes", []string{"## オーナーの添え書き", "仕様の内容の決定", "反映"}},
		{"written-only no question", []string{"書いただけの決定の項目", "問いにしない"}},
		{"written-only self fix", []string{"書いただけの決定の項目", "自分で直す"}},
		{"not to fixer", []string{"書いただけの決定の項目", "`claude-harness:spec-fixer`", "渡さない"}},
		{"only the item", []string{"その項目の中だけ"}},
		{"only the item unchanged else", []string{"書いただけの決定の項目", "その項目の中だけ", "変えない"}},
		{"keep decided", []string{"`## クリティカル設計決定`", "答えで決まった決定の項目", "自分で直さない"}},
		{"decided question", []string{"答えで決まった決定の項目", "問いにして返す"}},
		{"decided-by line", []string{"`- **決めた元**:`", "答えで決まった決定の項目"}},
		{"decided-by answers", []string{"## これまでの問いと答え", "## オーナーの添え書き", "答えで決まった決定の項目"}},
		{"doubt", []string{"迷ったら", "答えで決まった決定の項目"}},
		{"copied from base", []string{"置き換える元の文書から写した決定の項目", "書いただけの決定の項目"}},
		{"recheck limit", []string{"確かめ直しは 2 回まで", "自分で直した"}},
		{"second recheck", []string{"2 回目の確かめ直し", "整合の指摘", "問いにする"}},
		{"recheck condition", []string{"または自分で直した項目があり", "`escalatedToUserInput` が空のときは"}},
		{"summary", []string{"自分で直した点", "`summary`"}},
		{"keep repo_dir", []string{"`repo_dir` の中は、修正役にも変えさせません"}},
		{"request doc mismatch", []string{"下書きが「## 要求の文書」と食い違う所", "`blocker`"}},
		{"request doc decided", []string{"「## 要求の文書」で決まっていること", "`needs_user_input` にしません"}},
		{"request doc to critic", []string{"文面のファイルに「## 要求の文書」があれば", "`blocker` として報告し", "`needs_user_input` にしないこと"}},
		{"request doc no question", []string{"「## 要求の文書」で決まった点も、問いにしません"}},
		{"request doc untouched", []string{"要求の文書は書き換えません"}},
		{"request doc failure", []string{"下書きが「## 要求の文書」と食い違う `blocker` が直らずに残ったとき", "問いにせず", "`failure`"}},
	}))
	// 旧の TestSpecDraftCritiquePromptFixesWrittenOnlyDecisions と同じく、消えていてほしい文が戻っていないことも確かめる。
	for _, gone := range []string{
		"下書きを直すのは修正役だけです。",
		"あなたはファイルを作らない・変えない・消さない。とくに",
		"とくに、下書きの `## クリティカル設計決定` の節は自分で直さないでください。",
		"`## クリティカル設計決定` の節への指摘も、同じように修正役へ渡し、戻ってきたものを問いにします。",
		"修正役が 1 件以上直し（`appliedFixes`）、`escalatedToUserInput` が空のときは",
	} {
		if strings.Contains(string(readEmbedded(t, "prompts/spec-draft-v2-critique.md")), gone) {
			t.Errorf("spec-draft-v2-critique.md still contains %q", gone)
		}
	}
}

// 2 つの定義: 道具・観点・返す形・決定の節を戻す決まり。
// AC-ec4d5259・AC-aa76f123・AC-cc682918・AC-3f2b2cd9・AC-1bf1d9a2
func TestSpecDraftV2AgentDefinitions(t *testing.T) {
	parse := func(name string) workflow.AgentDef {
		def, ps := workflow.ParseAgentDef(name, readEmbedded(t, "agents/"+name+".md"))
		if len(ps) != 0 {
			t.Fatalf("%s: %v", name, ps)
		}
		if def.Name != name || len(def.UnusedKeys) != 0 {
			t.Errorf("%s: name %q unused keys %v", name, def.Name, def.UnusedKeys)
		}
		for _, banned := range []string{"Bash", "WebFetch", "WebSearch", "Skill"} {
			if slices.Contains(def.Tools, banned) {
				t.Errorf("%s has the tool %s", name, banned)
			}
		}
		return def
	}
	critic, fixer := parse("spec-critic"), parse("spec-fixer")
	if !slices.Equal(critic.Tools, []string{"Read", "Grep"}) || !slices.Equal(fixer.Tools, []string{"Read", "Edit", "Grep"}) {
		t.Errorf("tools: critic %v fixer %v", critic.Tools, fixer.Tools)
	}
	for _, w := range []string{"`acceptance-criteria-testability`", "`internal-consistency`", "`downstream-implementability`", "{findings:[{section, quote, problem, severity, suggested_fix}]}", "`lintFindings`"} {
		if !strings.Contains(critic.Prompt, w) {
			t.Errorf("spec-critic lacks %s", w)
		}
	}
	for _, w := range []string{"{appliedFixes:[{section,summary}], escalatedToUserInput:[{section,quote,problem,reason}]}", "blockerFindings", "「## クリティカル設計決定」"} {
		if !strings.Contains(fixer.Prompt, w) {
			t.Errorf("spec-fixer lacks %s", w)
		}
	}
	if !strings.Contains(fixer.Prompt, "`escalatedToUserInput` に回してください（`reason` に「クリティカル設計決定セクションは不可侵のため自動修正できない」") {
		t.Error("spec-fixer lacks the rule that returns findings pointing into the critical-design section")
	}
}
