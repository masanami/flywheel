package cli

import (
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
)

// このファイルは #82（親要件 #77・docs/features/m3-invoker-delegation.md
// §指示文の歯止め）の禁止語検査のうち、4つの生成元（状態の語彙・
// flywheel のサブコマンド名・.flywheel/agent.json のキー・判断点の出力
// スキーマの閉集合の値）をすべて見られる internal/cli にだけ置ける検査を持つ:
//
//   - 埋め込みの実物（指示文・ブリーフの固定の節）が禁止語を含まないこと
//     （AC「指示文に…が現れると、禁止語のテストが失敗する」の裏付け＝
//     実物は現れていないことの確認）
//   - 各カテゴリの語を差し込んだフィクスチャで実際に失敗する（検出される）
//     ことの確認（AC-117〜120）
//   - 禁止の一覧がコードの定義から生成されること（AC-122）
//
// フィクスチャの検査は invoker.FindForbiddenTerms を実物の検査と共有する
// （検査関数を2つ持たない）。

// subcommandTokens は defaultCommands() の全 Path のトークンを重複無く返す
// （§指示文の歯止め「禁止語…flywheelのサブコマンド名…はコマンドの一覧から
// 生成される」の生成元。internal/cli が正本を持つ）。
func subcommandTokens() []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range defaultCommands() {
		for _, tok := range c.Path {
			if tok == "" || seen[tok] {
				continue
			}
			seen[tok] = true
			out = append(out, tok)
		}
	}
	return out
}

// stateCodesAndLabels は core.StatusVocabulary の Code・Label の全値を返す
// （§指示文の歯止め「状態のコードと表示名」の生成元）。
func stateCodesAndLabels(vocab []core.StatusVocabEntry) []string {
	var out []string
	for _, e := range vocab {
		out = append(out, string(e.Code), e.Label)
	}
	return out
}

// realForbiddenSources は、実際にバイナリへ埋め込む禁止語の一覧をコードの
// 定義から組み立てる（#84以降がCLIへ結線するときの生成の実例でもある）。
func realForbiddenSources() invoker.ForbiddenSources {
	return invoker.ForbiddenSources{
		StateCodesAndLabels: core.AcceptedStatusNames(),
		Subcommands:         subcommandTokens(),
		ConfigKeys:          core.AgentDeclarationKeys(),
		OutputClosedValues:  core.AllJudgmentOutputClosedValues(),
	}
}

// allEmbeddedPromptContents は判断点の指示文とブリーフの固定の節5つ、
// 再開の固定の文面3つの埋め込みの実物の中身を、名前つきで返す。
func allEmbeddedPromptContents(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, j := range []core.JudgmentPoint{core.JudgmentJ1, core.JudgmentJ2, core.JudgmentJ3, core.JudgmentJ5, core.JudgmentJ6, core.JudgmentJ8, core.JudgmentSV, core.JudgmentJ10} {
		body, err := invoker.Instructions(j)
		if err != nil {
			t.Fatalf("invoker.Instructions(%s): %v", j, err)
		}
		out[fmt.Sprintf("instructions:%s", j)] = body
	}
	sections, err := invoker.BriefFixedSections()
	if err != nil {
		t.Fatalf("invoker.BriefFixedSections(): %v", err)
	}
	for _, s := range sections {
		out["brief:"+s.ID] = s.Body
	}
	for _, k := range []core.ResumeKind{core.ResumeKindAnswer, core.ResumeKindInterrupted, core.ResumeKindRework} {
		body, err := invoker.ResumePrompt(k)
		if err != nil {
			t.Fatalf("invoker.ResumePrompt(%s): %v", k, err)
		}
		out["resume:"+string(k)] = body
	}
	return out
}

// TestRealPrompts_ContainNoForbiddenTerms は、実際に埋め込まれている指示文と
// ブリーフの固定の節が、コードの定義から生成した禁止語を1つも含まないことを
// 検証する。
func TestRealPrompts_ContainNoForbiddenTerms(t *testing.T) {
	t.Parallel()
	terms := invoker.ForbiddenTerms(realForbiddenSources())
	for name, content := range allEmbeddedPromptContents(t) {
		if hits := invoker.FindForbiddenTerms(content, terms); len(hits) != 0 {
			t.Errorf("%s contains forbidden term(s): %v\ncontent:\n%s", name, hits, content)
		}
	}
}

// TestForbiddenTerms_DetectsEachStateVocabularyValue は AC-117
// 「指示文に状態のコードか表示名が現れると、禁止語のテストが失敗する
// （語彙の8値のそれぞれを差し込んだフィクスチャで検証する）」を、
// 8値それぞれのコードと表示名の両方で検証する。
func TestForbiddenTerms_DetectsEachStateVocabularyValue(t *testing.T) {
	t.Parallel()
	terms := invoker.ForbiddenTerms(realForbiddenSources())
	for _, e := range core.StatusVocabulary {
		t.Run(string(e.Code)+"/code", func(t *testing.T) {
			fixture := "この節の本文は、後続のチケットで書く。状態は " + string(e.Code) + " である。"
			hits := invoker.FindForbiddenTerms(fixture, terms)
			if !slices.Contains(hits, string(e.Code)) {
				t.Errorf("FindForbiddenTerms(...) = %v, want it to contain the inserted state code %q", hits, e.Code)
			}
		})
		t.Run(string(e.Code)+"/label", func(t *testing.T) {
			fixture := "この節の本文は、後続のチケットで書く。状態は「" + e.Label + "」である。"
			hits := invoker.FindForbiddenTerms(fixture, terms)
			if !slices.Contains(hits, e.Label) {
				t.Errorf("FindForbiddenTerms(...) = %v, want it to contain the inserted state label %q", hits, e.Label)
			}
		})
	}
}

// TestForbiddenTerms_DetectsEachSubcommandName は AC-118
// 「指示文にflywheelのサブコマンド名が現れると、禁止語のテストが失敗する」を
// 検証する。
func TestForbiddenTerms_DetectsEachSubcommandName(t *testing.T) {
	t.Parallel()
	terms := invoker.ForbiddenTerms(realForbiddenSources())
	for _, tok := range subcommandTokens() {
		t.Run(tok, func(t *testing.T) {
			fixture := "この節の本文は、後続のチケットで書く。実行するコマンドは " + tok + " である。"
			hits := invoker.FindForbiddenTerms(fixture, terms)
			if !slices.Contains(hits, tok) {
				t.Errorf("FindForbiddenTerms(...) = %v, want it to contain the inserted subcommand %q", hits, tok)
			}
		})
	}
}

// TestForbiddenTerms_DetectsEachAgentDeclarationKey は AC-119
// 「指示文に.flywheel/agent.jsonのキー名が現れると、禁止語のテストが失敗する」
// を検証する（S/M/L・J1〜J5のような1〜2文字のキーも含む）。
func TestForbiddenTerms_DetectsEachAgentDeclarationKey(t *testing.T) {
	t.Parallel()
	terms := invoker.ForbiddenTerms(realForbiddenSources())
	for _, key := range core.AgentDeclarationKeys() {
		t.Run(key, func(t *testing.T) {
			fixture := "この節の本文は、後続のチケットで書く。キーは " + key + " である。"
			hits := invoker.FindForbiddenTerms(fixture, terms)
			if !slices.Contains(hits, key) {
				t.Errorf("FindForbiddenTerms(...) = %v, want it to contain the inserted config key %q", hits, key)
			}
		})
	}
}

// TestForbiddenTerms_DetectsEachOutputClosedValue は AC-120
// 「指示文に判断点の出力スキーマの閉集合の値が現れると、禁止語のテストが
// 失敗する」を検証する。
func TestForbiddenTerms_DetectsEachOutputClosedValue(t *testing.T) {
	t.Parallel()
	terms := invoker.ForbiddenTerms(realForbiddenSources())
	for _, v := range core.AllJudgmentOutputClosedValues() {
		t.Run(v, func(t *testing.T) {
			fixture := "この節の本文は、後続のチケットで書く。値は " + v + " である。"
			hits := invoker.FindForbiddenTerms(fixture, terms)
			if !slices.Contains(hits, v) {
				t.Errorf("FindForbiddenTerms(...) = %v, want it to contain the inserted output closed value %q", hits, v)
			}
		})
	}
}

// TestForbiddenTerms_GeneratedFromCode_PicksUpNewStateVocabularyValue は
// AC-122「禁止語の一覧は…コードの定義から生成される（状態の語彙に値を1つ
// 足したテスト用の定義で、一覧にその値が現れることで検証する）」を、
// 実際の生成経路（core.StatusVocabulary→stateCodesAndLabels）に1件だけ
// テスト用の値を加えた複製で検証する（core.StatusVocabulary 自体は
// 変更しない）。
func TestForbiddenTerms_GeneratedFromCode_PicksUpNewStateVocabularyValue(t *testing.T) {
	t.Parallel()
	extendedVocab := make([]core.StatusVocabEntry, len(core.StatusVocabulary), len(core.StatusVocabulary)+1)
	copy(extendedVocab, core.StatusVocabulary)
	extendedVocab = append(extendedVocab, core.StatusVocabEntry{
		Code:  core.Status("test_added_state_for_ac122"),
		Label: "テスト追加状態",
	})

	src := realForbiddenSources()
	src.StateCodesAndLabels = append(core.AcceptedStatusNames(), stateCodesAndLabels(extendedVocab[len(core.StatusVocabulary):])...)
	terms := invoker.ForbiddenTerms(src)

	found := false
	for _, term := range terms {
		if term == "test_added_state_for_ac122" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("ForbiddenTerms(...) does not contain the newly added state vocabulary value; the generation does not follow the code definition")
	}
}

// TestForbiddenTerms_DetectsJ6ClosedValues は、J6 の出力の閉集合の値
// （原因・層・mode・記憶の種類）が指示文に現れると検出されることを検証する。
func TestForbiddenTerms_DetectsJ6ClosedValues(t *testing.T) {
	t.Parallel()
	terms := invoker.ForbiddenTerms(realForbiddenSources())
	for _, v := range []string{"context", "permission", "performance", "connector_skill", "entry_skill", "knowledge", "create", "append", "tacit", "reference"} {
		hits := invoker.FindForbiddenTerms("本文に "+v+" がある。", terms)
		if !slices.Contains(hits, v) {
			t.Errorf("FindForbiddenTerms did not detect J6 closed value %q (hits=%v)", v, hits)
		}
	}
}

// TestForbiddenTerms_DetectsJ8ClosedValues は、J8 の出力の閉集合の値（指標・種類）が
// 指示文に現れると検出されることを検証する。
func TestForbiddenTerms_DetectsJ8ClosedValues(t *testing.T) {
	t.Parallel()
	terms := invoker.ForbiddenTerms(realForbiddenSources())
	for _, v := range []string{"rejection_rate", "resume_count", "cost_per_challenge", "approval_count", "add", "reduce", "improve_threshold", "J8"} {
		hits := invoker.FindForbiddenTerms("本文に "+v+" がある。", terms)
		if !slices.Contains(hits, v) {
			t.Errorf("FindForbiddenTerms did not detect J8 closed value %q (hits=%v)", v, hits)
		}
	}
}

// TestChatPrompt_PassesForbiddenTermsCheck は、対話の欄の指示文（chat.md）が語の検査を通ることを確かめる。
// 欄の指示文は flywheel のコマンド（answer・create・cycle status・cycle stop・show・list・approve・reject・pass）を名指しする役目を持つので、
// コマンドの名前の語（answer・create・status・cycle・stop・show・list・approve・reject・pass）と、answer のフラグ（--replan）の語 replan（スーパーバイザーの手の名前と同じ文字）だけは
// 禁止語から外し、残りの禁止語と金額の表記を検査する。
// answer のフラグ --hold の語 hold（保留の表の名前と同じ文字）は、禁止語から外さない。検査の前に、本文の中のフラグの表記 `--hold` だけを取り除く
// （stripHoldFlag）ので、`--hold` 以外の裸の hold は検出される。
// 要求を区切りに分ける節が名指しするコマンド（requirement create・dep add）の語（requirement・dep・add）と、
// 区切りの課題を取り下げる操作の語「取り下げ」（状態の表示名と同じ文字）も外す。
// 設定の変更のコマンド（settings set）の語（settings・set）と、大きさごとの枠のフラグ（--size-budget）の語 budget と、同時に動かす数のフラグ（--max-parallel-runs）の語 runs も外す。
// 分類した後の優先度を変えるコマンド（priority。flywheel#1726）の語 priority も外す。
// 仮決めの確認で使うコマンドの語（provisional・confirm・correct）も外す。
// 分けるかの問いへの回答の選択肢の識別（`answer --option split`）の語 split も外す。
func TestChatPrompt_PassesForbiddenTermsCheck(t *testing.T) {
	t.Parallel()
	terms := chatForbiddenTerms()
	if len(terms) == 0 {
		t.Fatal("no forbidden terms")
	}
	body, err := invoker.ChatInstructions()
	if err != nil {
		t.Fatal(err)
	}
	if hits := invoker.FindForbiddenTerms(stripHoldFlag(body), terms); len(hits) != 0 {
		t.Errorf("chat.md contains forbidden term(s): %v", hits)
	}
	// 検査が空回りしていない: 状態の語を足すと検出される。
	if hits := invoker.FindForbiddenTerms(stripHoldFlag(body)+"\n"+string(core.StatusVocabulary[0].Code), terms); len(hits) == 0 {
		t.Error("the check did not detect an inserted state code")
	}
}

// AC-b334a5bf: 要求づくりの手順は語の検査を通る。外すのは、手順が名指しする flywheel のコマンド（create）と、
// そのフラグ（--request-file）の語だけ。
func TestChatRequirementsPrompt_PassesForbiddenTermsCheck(t *testing.T) {
	t.Parallel()
	terms := slices.DeleteFunc(invoker.ForbiddenTerms(realForbiddenSources()), func(s string) bool {
		return s == "create"
	})
	if len(terms) == 0 {
		t.Fatal("no forbidden terms")
	}
	body, err := invoker.ChatRequirementsInstructions()
	if err != nil {
		t.Fatal(err)
	}
	if hits := invoker.FindForbiddenTerms(body, terms); len(hits) != 0 {
		t.Errorf("chat_requirements.md contains forbidden term(s): %v", hits)
	}
	// 検査が空回りしていない: 状態の語や金額の表記を足すと検出される。
	for _, bad := range []string{string(core.StatusVocabulary[0].Code), "$5"} {
		if hits := invoker.FindForbiddenTerms(body+"\n"+bad, terms); len(hits) == 0 {
			t.Errorf("the check did not detect the inserted %q", bad)
		}
	}
}

// chatForbiddenTerms は、対話の欄の指示文の検査が使う禁止語の一覧（全部の禁止語から、欄が名指しするコマンドとフラグの語だけを外したもの）。
// hold は外さない（TestChatPrompt_HoldIsForbiddenExceptTheFlag がこの一覧で確かめる）。
func chatForbiddenTerms() []string {
	return slices.DeleteFunc(invoker.ForbiddenTerms(realForbiddenSources()), func(s string) bool {
		return s == "answer" || s == "create" || s == "status" || s == "cycle" || s == "stop" || s == "replan" ||
			s == "show" || s == "list" || s == "approve" || s == "reject" || s == "pass" ||
			s == "provisional" || s == "confirm" || s == "correct" ||
			s == "requirement" || s == "dep" || s == "add" || s == "取り下げ" || s == "settings" || s == "set" || s == "budget" || s == "runs" || s == "priority" || s == "split"
	})
}

// holdFlagPattern は answer のフラグ `--hold` の表記。後ろが語の構成文字（英数字・_）か `-` のもの（`--hold-release` など別のフラグ）は含めない。
// RE2 に先読みが無いので後ろの 1 文字（または行末）を捕まえ、置換で戻す。
var holdFlagPattern = regexp.MustCompile(`--hold($|[^A-Za-z0-9_-])`)

// stripHoldFlag は本文の中のフラグの表記 `--hold` だけを取り除く（hold の語を禁止語から外さないための前処理）。
func stripHoldFlag(s string) string { return holdFlagPattern.ReplaceAllString(s, "$1") }

// 対話の欄の語の検査は hold を禁止語のままにし、フラグ `--hold` の表記だけを許す。
func TestChatPrompt_HoldIsForbiddenExceptTheFlag(t *testing.T) {
	t.Parallel()
	terms := chatForbiddenTerms()
	if !slices.Contains(terms, "hold") {
		t.Fatal("hold must stay in the forbidden terms")
	}
	if hits := invoker.FindForbiddenTerms(stripHoldFlag("`answer --hold <H-ID>` を付ける。`--hold` は要らない。"), terms); slices.Contains(hits, "hold") {
		t.Errorf("the --hold flag alone must not be detected: %v", hits)
	}
	if hits := invoker.FindForbiddenTerms(stripHoldFlag("`answer --hold <H-ID>` を付ける。hold を選ぶ。"), terms); !slices.Contains(hits, "hold") {
		t.Errorf("a bare hold must be detected: %v", hits)
	}
	// 別のフラグ `--hold-release` の hold は、`--hold` の表記ではないので検出される。
	if hits := invoker.FindForbiddenTerms(stripHoldFlag("`approve <ID> --hold-release` を付ける。"), terms); !slices.Contains(hits, "hold") {
		t.Errorf("hold in --hold-release must be detected: %v", hits)
	}
	// 行末・連続・バッククォートの直前の `--hold` は取り除かれる。
	if hits := invoker.FindForbiddenTerms(stripHoldFlag("`--hold` と --hold --hold\n--hold"), terms); slices.Contains(hits, "hold") {
		t.Errorf("the --hold flag at the end of a line / repeated must not be detected: %v", hits)
	}
}

// 区切りを分ける判断点の指示文は、出力の判定の値と判断点の ID が禁止の一覧に入っても検査を通る
// （判定の値は出力の型だけで子に伝える）。
func TestJ10Prompt_PassesForbiddenTermsWithItsOwnVerdictValues(t *testing.T) {
	t.Parallel()
	body, err := invoker.Instructions(core.JudgmentJ10)
	if err != nil {
		t.Fatal(err)
	}
	terms := append(invoker.ForbiddenTerms(realForbiddenSources()), "split", "single", "J10")
	if hits := invoker.FindForbiddenTerms(body, terms); len(hits) != 0 {
		t.Errorf("j10.md contains forbidden term(s): %v", hits)
	}
}
