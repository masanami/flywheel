package invoker

import (
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
)

// chatViewingSectionLabel は「いま見ているもの」のデータの区画の名前。
const chatViewingSectionLabel = "いま見ているもの"

// chatOwnerHeading は、実行エンジンへ送る文の中で、オーナーの発言の前に置く見出し。
const chatOwnerHeading = "# オーナーの発言\n\n"

// chatFlywheelSectionLabel は「flywheel の文」のデータの区画の名前。
const chatFlywheelSectionLabel = "flywheel の文"

// chatUtteranceText は実行エンジンへ送る文を組み立てる: flywheel の文（まだ渡していない分を記録した順に 1 つの
// データの区画へ。課題の題名・問いの文など外部由来の文字列を含むので、データの区画に入れる）・いま見ているもの
// （同じくデータの区画に入れる）・オーナーの発言の順。どちらも無ければ省く。全文の読み取りは、この形から
// オーナーの発言を取り出す（ownerUtterance）。
func chatUtteranceText(text string, v *core.ChatViewing, flywheelTexts []string) string {
	var b strings.Builder
	hasViewing := v != nil && (v.ChallengeID != "" || v.TaskID != "" || v.Title != "" || v.TaskTitle != "")
	if hasViewing || len(flywheelTexts) > 0 {
		b.WriteString(dataSectionGuardNote)
		b.WriteString("\n\n")
	}
	if len(flywheelTexts) > 0 {
		b.WriteString(WrapDataSection(chatFlywheelSectionLabel, strings.Join(flywheelTexts, "\n\n")))
		b.WriteString("\n")
	}
	if hasViewing {
		var c strings.Builder
		if v.ChallengeID != "" || v.Title != "" {
			fmt.Fprintf(&c, "課題: %s %s\n", v.ChallengeID, v.Title)
		}
		if v.TaskID != "" || v.TaskTitle != "" {
			fmt.Fprintf(&c, "タスク: %s %s\n", v.TaskID, v.TaskTitle)
		}
		b.WriteString(WrapDataSection(chatViewingSectionLabel, c.String()))
		b.WriteString("\n")
	}
	b.WriteString(chatOwnerHeading)
	b.WriteString(text)
	b.WriteString("\n")
	return b.String()
}

// ownerUtterance は chatUtteranceText の形の文からオーナーの発言だけを取り出す。その形でなければ、そのまま返す。
// 区画の中の区切りに見える行は無害にしてあるので、各区画の終わりの行は、その区画の終わりになる。
func ownerUtterance(sent string) string {
	rest := sent
	if after, ok := strings.CutPrefix(sent, dataSectionGuardNote+"\n\n"); ok {
		rest = after
		for _, label := range []string{chatFlywheelSectionLabel, chatViewingSectionLabel} {
			if !strings.HasPrefix(rest, dataSectionBeginPrefix+label+dataSectionBeginSuffix+"\n") {
				continue
			}
			_, after, found := strings.Cut(rest, "\n"+dataSectionEnd+"\n\n")
			if !found {
				return sent
			}
			rest = after
		}
	}
	body, ok := strings.CutPrefix(rest, chatOwnerHeading)
	if !ok {
		return sent
	}
	return strings.TrimSuffix(body, "\n")
}

// buildConversationArgs は会話ごとに起動したまま続ける実行エンジンの起動の引数を組み立てる。入力も出力も
// stream-json（--verbose が無いと出力は始まらない）で、許可の確認と問いは標準入出力で呼び出し元へ渡させる。
// 許可の正本は実行エンジンの設定のファイルなので、設定の出どころ・道具の許可と禁止・許可の扱いは指定しない。
// ターン数の上限も指定しない。発言は引数に現れない（標準入力で送る）。
func buildConversationArgs(in core.ChatStartInput, instructions string) []string {
	args := []string{
		"-p",
		chatSessionFlag(in.Resume), in.SessionID,
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		// 標準入力から受けた発言を、読んだときに出力へ返させる（追加の指示を読んだかを知るため。flywheel#1475）。
		"--replay-user-messages",
		"--permission-prompts", "host",
		"--permission-prompt-tool", "stdio",
		"--append-system-prompt", instructions,
	}
	if in.Settings.Model != "" {
		args = append(args, "--model", in.Settings.Model)
	}
	if in.Settings.Effort != "" {
		args = append(args, "--effort", in.Settings.Effort)
	}
	return args
}

// chatSessionFlag は会話の識別を渡す引数の名前（続きなら --resume、新しい会話なら --session-id）。
func chatSessionFlag(resume bool) string {
	if resume {
		return "--resume"
	}
	return "--session-id"
}

// chatCompactCommand は圧縮を頼む文の先頭。実行エンジンがコマンドとして動かすため、文の先頭に置く。
const chatCompactCommand = "/compact"

// chatCompactText は圧縮を頼む文を組み立てる: /compact か /compact <残してほしいこと>。残してほしいことの前後の空白は
// 除く。何が書かれていても、先頭は /compact のままで、ほかのコマンドにならない。
func chatCompactText(keep string) string {
	keep = strings.TrimSpace(keep)
	if keep == "" {
		return chatCompactCommand
	}
	return chatCompactCommand + " " + keep
}
