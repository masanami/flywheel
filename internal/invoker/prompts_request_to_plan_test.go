package invoker

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは docs/features/request-to-plan.md の、計画を作る判断点の指示文と対話の欄の指示文の基準を、
// 文書を読む試験で確かめる。

// promptSection は body の見出し heading の節（次の「## 」の見出しの前まで）を返す。
func promptSection(t *testing.T, body, heading string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, "\n"+heading+"\n")
	if !ok {
		t.Fatalf("the prompt lacks the section %q", heading)
	}
	sec, _, _ := strings.Cut(rest, "\n## ")
	return sec
}

// promptLine は sec のうち prefix で始まる行を返す。
func promptLine(t *testing.T, sec, prefix string) string {
	t.Helper()
	for _, l := range strings.Split(sec, "\n") {
		if strings.HasPrefix(l, prefix) {
			return l
		}
	}
	t.Fatalf("no line starts with %q", prefix)
	return ""
}

func requirePhrases(t *testing.T, where, body string, phrases ...string) {
	t.Helper()
	for _, p := range phrases {
		if !strings.Contains(body, p) {
			t.Errorf("%s lacks %q", where, p)
		}
	}
}

func j2Instructions(t *testing.T) string {
	t.Helper()
	got, err := Instructions(core.JudgmentJ2)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// 分け方は 3 つの観点で比べてから 1 つに決め、決めた分け方と理由を方針に書く。
func TestInstructions_J2ComparesTaskSplitsFromThreeViewpoints(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 選び方の指針"), "- タスクへの分け方は")
	requirePhrases(t, "the task split rule", line,
		"依存を最小にする", "機能を縦に切る", "層ごとに分ける",
		"分け方を比べ", "1 つに決め", "3 つの観点の名前", "決めた分け方と理由", "要約（方針）に書く")
}

// 「読むもの」は区画「受入基準」を説明する。
func TestInstructions_J2DescribesTheAcceptanceCriteriaSection(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 読むもの"), "- 「受入基準」:")
	requirePhrases(t, "the 「受入基準」 bullet", line, "仕様の文書", "あるときだけ", "識別", "先頭 80 文字")
}

// covers には区画の識別を写して作らず、受け持たない基準は deferred_criteria に理由つきで書く。
func TestInstructions_J2DescribesCoversAndDeferredCriteria(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 判断"), "   - 受け持つ受入基準")
	requirePhrases(t, "the covers rule", line,
		"covers", "そのまま写す", "作らない", "deferred_criteria", "理由（reason", "2000 文字以内",
		"どれにも無い基準があると不正", "区画に無い識別", "区画が無いときは")
}

// 受け持ち済みの基準は、済みの印で見分け、covers にも deferred_criteria にも書かなくてよい。
func TestInstructions_J2DescribesTheDoneMark(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 判断"), "   - 受け持つ受入基準")
	requirePhrases(t, "the covers rule", line,
		"印「済み」の付いた基準は受け持ち済み", "済みの印の基準は covers にも deferred_criteria にも書かなくてよい")
	for _, old := range []string{"件数しか出ない", "確かめられない基準", "区画「承認した計画」に出る識別"} {
		if strings.Contains(j2Instructions(t), old) {
			t.Errorf("j2.md still contains %q", old)
		}
	}
}

// 仕様の文書は読むだけで、直しはタスクにする。
func TestInstructions_J2OnlyReadsTheSpecDocument(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 判断"), "   - 仕様の文書")
	requirePhrases(t, "the spec document rule", line, "読むだけ", "タスクにする以外の形で直さない")
}

// 「足す」の形の呼び出しの節は、区画「受入基準」を読み、covers の識別をそこから写すことを述べる。
func TestInstructions_J2ExpandSectionDescribesCovers(t *testing.T) {
	sec := promptSection(t, j2Instructions(t), "## 足す形の呼び出し")
	requirePhrases(t, "the section 足す形の呼び出し", sec, "「受入基準」（あるときだけ）", "covers には、区画「受入基準」の識別をそのまま写す", "区画が無ければ空")
}

// j2SpecDraftLine は j2.md の、下書きをリポジトリへ入れるタスクの決め方の行。
func j2SpecDraftLine(t *testing.T) string {
	t.Helper()
	return promptLine(t, promptSection(t, j2Instructions(t), "## 判断"), "   - 下書きを入れるタスク")
}

// AC-115: 印「下書き」があるときは、下書きをリポジトリへ入れるタスクを 1 件だけ決めて lands_spec を真にする。
func TestInstructions_J2DecidesExactlyOneTaskThatLandsTheSpecDraft(t *testing.T) {
	requirePhrases(t, "the spec draft rule", j2SpecDraftLine(t),
		"印「下書き」があるとき", "下書きをリポジトリへ入れるタスクを 1 件だけ決め", "lands_spec を真にする")
}

// AC-116: タスクが 1 件の計画では、そのタスクが文書を入れることと実装の両方を行う。
func TestInstructions_J2TheOnlyTaskLandsTheSpecAndImplements(t *testing.T) {
	requirePhrases(t, "the spec draft rule", j2SpecDraftLine(t),
		"タスクが 1 件の計画では、そのタスクが文書を入れることと実装の両方を行う")
}

// AC-117: タスクが 2 件以上の計画では、文書を入れるタスクを最初に置き、ほかのタスクの前提にする。
func TestInstructions_J2PutsTheSpecLandingTaskFirstAsAPrerequisite(t *testing.T) {
	requirePhrases(t, "the spec draft rule", j2SpecDraftLine(t),
		"2 件以上の計画では、文書を入れるタスクを最初に置き", "ほかのすべてのタスクの前提にする")
}

// AC-148（Issue #1343）: 区画「受入基準」に「リポジトリへ入れた」の行があるときは、どのタスクの lands_spec も真にしない。
// 下書きでない課題（印が無い）でも同じ（計画の検査がどちらも不正にする）。
func TestInstructions_J2MarksNoTaskWithoutADraftOrAfterItIsLanded(t *testing.T) {
	requirePhrases(t, "the spec draft rule", j2SpecDraftLine(t),
		"区画「受入基準」に「リポジトリへ入れた」の行があるときと、印が無いときは、どのタスクの lands_spec も真にしない")
}

// AC-149（Issue #1343）: 下書きを入れた後かどうかを、前の計画の本文から見分けさせない。
func TestInstructions_J2DoesNotReadTheLandingFromThePreviousPlanBody(t *testing.T) {
	if old := "前の計画の本文の「リポジトリへ入れるのは」"; strings.Contains(j2Instructions(t), old) {
		t.Errorf("j2.md still contains %q", old)
	}
}

// 計画の点検は、終わっていない前提の課題がこの計画の触れる対象を決めるときは、計画を出さず人に問い、
// 進める回答があれば問い直さずに、食い違いうる受入基準を挙げる。待つ回答でも問い直さず、依存にして計画を出す（Issue #1829）。
func TestJ2Prompt_AsksBeforePlanningWhenAnUnfinishedPrerequisiteDecidesTheSameTarget(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 計画の点検"), "- 上流の課題やコメントから、この課題の前提になる")
	requirePhrases(t, "the unfinished prerequisite rule", line,
		"前提になる別の課題がまだ終わっておらず", "この計画の触れる対象（同じファイル・同じ決まり・同じ上限の値など）を決めると読める",
		"計画を出さず 2 を選び", "前提が既定ブランチへ入るのを待つか、いまの決まりのまま進めるかを人に問う",
		"進める回答が「保留の記録」か「問いと回答」にあれば問い直さず", "食い違いうる受入基準を計画の本文に挙げる",
		"待つ回答でも問い直さず、前提の課題を依存に書いて計画を出す")
}

// AC-118・AC-407: j2.md の上限は、本文のバイト数に 300 を足した値。
func TestJ2Prompt_LimitIsTheBodySizePlusTheHeadroom(t *testing.T) {
	size := len(j2Instructions(t))
	if limit := judgmentPromptLimit["j2.md"]; limit != size+j2HeadroomBytes {
		t.Errorf("j2.md limit %d bytes, want %d (size %d + %d)", limit, size+j2HeadroomBytes, size, j2HeadroomBytes)
	}
}

// AC-408（docs/features/request-to-plan-s2b.md。S2a の天井 20 KiB を置き換える）: j2.md の上限は天井を超えない。
// 天井は AC-408 の 21 KiB から、区画「要求の文書」の 1 行（docs/features/request-document.md の AC-324520e6）を入れるために 22 KiB へ、取り込み元の範囲の基準（docs/features/partial-source-issue-scope.md）を入れるために 23 KiB（23552）へ、範囲外の達成条件の外し方と変えない資材の値を固定しない規律を入れるために 24 KiB（24576。既存の文を削ると振る舞いが変わるため）へ、選択肢ごとの「選ぶとどうなるか」の決まりと、実際に届く値の確かめと残りの登録の書き方を入れるために 25 KiB（25600）へ、分けるかの問いの規則（S3）と、依頼の要約と違う点の書き方を、それぞれ入れるために 27 KiB（27648）へ、その 2 つを合わせるために 29 KiB（29696）へ、タスク本文の自己完結・対象の列挙・要求の未決の点を論点にする規律を入れるために 30 KiB（30720。既存の規則を削ると振る舞いが変わるため）へ、作り直しの上限の書き方と、最後に文書を通して合わせる決まりを入れるために 31 KiB（31744。同じ理由）へ上げた（理由は prompts.go の judgmentPromptLimit のコメント）。
func TestJ2Prompt_LimitIsWithinTheCap(t *testing.T) {
	if limit := judgmentPromptLimit["j2.md"]; limit > 31744 {
		t.Errorf("j2.md limit %d bytes, want <= 31744", limit)
	}
}

// chatRequestDocument は chat.md の節「要求の文書」を返す。
func chatRequestDocument(t *testing.T) string {
	t.Helper()
	return promptSection(t, chatInstructions(t), "## 要求の文書")
}

// 節「仕様づくりの後」は無く、節「要求の文書」がある。
func TestChatInstructions_HasTheRequestDocumentSectionInsteadOfAfterTheSpecSkill(t *testing.T) {
	ins := chatInstructions(t)
	if strings.Contains(ins, "## 仕様づくりの後") {
		t.Error("chat.md still has the section 仕様づくりの後")
	}
	if !strings.Contains(ins, "\n## 要求の文書\n") {
		t.Error("chat.md lacks the section 要求の文書")
	}
	if strings.Contains(ins, "仕様づくりも") {
		t.Error("chat.md still lists 仕様づくり among what the chat does itself")
	}
}

// 対話の欄は仕様の文書を書かない。
func TestChatInstructions_DoesNotWriteTheSpecDocument(t *testing.T) {
	requirePhrases(t, "chat.md の要求の文書", chatRequestDocument(t),
		"要望の受付・壁打ち・要求の文書まで", "仕様の文書は書かない")
}

// 仕様づくりのスキルと Issue を作るスキルを呼ばない。
func TestChatInstructions_DoesNotCallTheSpecAndIssueSkills(t *testing.T) {
	requirePhrases(t, "chat.md の要求の文書", chatRequestDocument(t),
		"仕様づくりのスキル（`/define-feature`）と Issue を作るスキルを呼ばない")
}

// flywheel create に --spec・--spec-base を付けない。
func TestChatInstructions_DoesNotPassSpecFlagsToCreate(t *testing.T) {
	requirePhrases(t, "chat.md の要求の文書", chatRequestDocument(t),
		"`flywheel create` に `--spec`・`--spec-base` を付けない")
}

// 清書した要求の文書は、全文を示して確かめてから課題を作る。
func TestChatInstructions_ShowsTheWholeCleanCopyBeforeCreating(t *testing.T) {
	requirePhrases(t, "chat.md の要求の文書", chatRequestDocument(t),
		"AI が清書した全文をオーナーに示して確かめてから使う", "確かめずに課題を作らない")
}

// 要求の文書は request-inbox の下のファイルに書き、--request-file で課題を作る。
func TestChatInstructions_WritesTheRequestDocumentToTheInboxAndCreatesWithRequestFile(t *testing.T) {
	requirePhrases(t, "chat.md の要求の文書", chatRequestDocument(t),
		"`.flywheel/request-inbox/` の下のファイルに書き", "`flywheel create --title <題名> --request-file <パス>` で課題を作る")
}

// 決まっていないことを推測で埋めない。課題ができたら分類へ進むと伝えて終え、後から直さない。
func TestChatInstructions_DoesNotFillGapsAndDoesNotEditAfterCreating(t *testing.T) {
	requirePhrases(t, "chat.md の要求の文書", chatRequestDocument(t),
		"埋めるために推測しない", "次に分類へ進むことをオーナーに伝えて終える", "後から直さない")
}

// 要求の文書は課題の Issue の本文として公開されうることを、作る前に伝える。
func TestChatInstructions_WarnsThatTheRequestDocumentMayBePublished(t *testing.T) {
	requirePhrases(t, "chat.md の要求の文書", chatRequestDocument(t),
		"課題の Issue の本文として GitHub に公開されうる", "課題を作る前に、オーナーに伝える")
}

// 区切りに分けるときは、--request-file で要求の文書を持つ要求の記録を作る。
func TestChatInstructions_SplittingCreatesTheRequirementWithRequestFile(t *testing.T) {
	requirePhrases(t, chatSliceHeading, promptSection(t, chatInstructions(t), chatSliceHeading),
		"`flywheel requirement create --title <題名> --request-file <パス>` で、要求の文書を持つ要求の記録を作り")
}

// AC-127: chat.md の上限は、前の値（5,060 バイト）より大きく、本文のバイト数以上。
func TestChatPrompt_LimitIsRaisedAndCoversTheBody(t *testing.T) {
	ins, err := ChatInstructions()
	if err != nil {
		t.Fatal(err)
	}
	limit := judgmentPromptLimit[chatPromptFile]
	if limit <= 5060 || limit < len(ins) {
		t.Errorf("chat.md limit %d bytes, want > 5060 and >= %d", limit, len(ins))
	}
}

// AC-213 の天井を S1 の 7200 バイトから仮決めの確認の節（616 バイト）の分と、使うフローを変える案内の 1 行（300 バイト。
// docs/features/plan-flow-selection.md）の分だけ上げる。
func TestChatPrompt_LimitIsWithinTheCap(t *testing.T) {
	if limit := judgmentPromptLimit[chatPromptFile]; limit > 10218 {
		t.Errorf("chat.md limit %d bytes, want <= 10218", limit)
	}
}

// AC-18086e97（docs/features/plan-approval-summary.md）: j2.md の論点の項は、問いの選択肢ごとに「選ぶとどうなるか」を 1 文で example に書く決まりを持つ。
// 出力の型は変えない（example は既にある欄）。
func TestJ2Prompt_TopicOptionsCarryAOneSentenceOutcomeInExample(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 判断"), "   - 論点（topics）:")
	requirePhrases(t, "the topic option rule", line,
		"選択肢 2〜5 個", "その選択肢を選ぶとどうなるかを 1 文で書いた example", "選択肢ごとに必ず書く")
}

// 計画の点検: 既存の仕組みが出す値は、出す側のコードで確かめた実際に届く値を body に書き、
// 出す側の形を入力にした試験を達成条件に入れる。
func TestJ2Prompt_ChecksTheValueTheExistingMechanismActuallyDelivers(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 計画の点検"), "- 計画の条件・対象の判定・試験が、既存の仕組みが出す値や形を前提にするとき")
	requirePhrases(t, "the delivered value rule", line,
		"その値を出す側のコードを読み", "受け手に実際に届く値（途中の変換の後の値）をタスクの body に書く", "読めなければ『未確認』と添える",
		"出す側が実際に出す形を入力にした試験で、機能が働くこと", "手で作った値だけの試験を根拠にしない")
}

// 選び方の指針: 大きすぎる課題の残りは、同じ課題で足す前提にせず、別の課題としての登録を書く。
func TestJ2Prompt_WritesTheRemainderAsARegistrationNotAReplan(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 選び方の指針"), "- 担当範囲の課題を")
	requirePhrases(t, "the oversized rule", line,
		"最初の区切りまでを計画とする", "同じ課題で後から計画を作り直して足す前提にしない", "追う先が無くなるため",
		"課題を終える前に別の課題として登録が要ること（登録済みの分は除く）", "approval_brief の what と最後のタスクの body の末尾に書く",
		"登録は親かオーナーの段とし、委譲の子の手順や達成条件に入れない")
	if strings.Contains(line, "残りは最後のタスクの body の末尾に書く。") {
		t.Errorf("the old remainder rule is still there")
	}
	sec := promptSection(t, j2Instructions(t), "## 計画の点検")
	requirePhrases(t, "the child issue rule", sec, "続きの課題の登録は、上流の Issue の起票に当たらない")
}
