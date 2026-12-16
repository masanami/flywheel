package core

// このファイルは、分けるかの保留（選択肢と問いの文）を作る。

import (
	"context"
	"fmt"
	"strings"
)

// 分けるかの保留の選択肢の識別。
const (
	sliceSplitOptionSplit  = "split"
	sliceSplitOptionSingle = "single"
)

// sliceSplitHoldOptions は分けるかの保留の選択肢（この並び）。先頭が推奨。
func sliceSplitHoldOptions() []HoldOption {
	return []HoldOption{
		{ID: sliceSplitOptionSplit, Label: "この案で分ける"},
		{ID: sliceSplitOptionSingle, Label: "分けずに 1 つの課題で進める"},
	}
}

// sliceSplitQuestion は分けるかの保留の問いの文。区切りごとに題名・要旨・範囲を並べ、要旨・範囲・理由の改行は残す。
// 判断点が書いた 2 行目からは字下げする（問いの文の項目の行と見分ける）。長さは切らない（保留の問いの文に上限は無い）。
func sliceSplitQuestion(p sliceSplitProposal, evidencePath string) string {
	lines := []string{fmt.Sprintf("この課題は、区切り 1 つに収まらないと見ました。次の %d つの課題に分ける案を作りました。推奨: %s",
		len(p.Slices), sliceSplitHoldOptions()[0].Label)}
	for i, sl := range p.Slices {
		after := ""
		if len(sl.DependsOn) > 0 {
			after = "。" + sliceNumbers(sl.DependsOn, "・") + " の後"
		}
		head := fmt.Sprintf("%d. %s", i+1, oneLine(sl.Title))
		tail := fmt.Sprintf("（リポジトリ: %s%s）", sl.Repo, after)
		if len(sliceTextLines(sl.Summary)) == 1 {
			lines = append(lines, head+" — "+oneLine(sl.Summary)+tail)
		} else {
			// 後の空の行が無いと、画面の表示で範囲の行が要旨の箇条書きの続きになる。
			lines = append(lines, head+tail, "   "+sliceTextField("要旨:", "   ", sl.Summary), "")
		}
		lines = append(lines, "   "+sliceTextField("範囲:", "   ", sl.Scope))
	}
	// 前の空の行が無いと、画面の表示で理由が最後の区切りの項目の中に入る。
	lines = append(lines, "", sliceTextField("分ける理由:", "  ", p.Reason))
	if len(sliceTextLines(p.Reason)) > 1 {
		// 空の行が無いと、次の行が理由の箇条書きの続きに表示される。
		lines = append(lines, "")
	}
	lines = append(lines,
		"調べた根拠: "+evidencePath,
		"案を直したいときは、この案で分けてから、対話の欄で課題を足す・取り下げる・依存を直してください")
	return strings.Join(lines, "\n")
}

// insertSliceSplitHold は分けるかの保留（課題を止める保留。戻り先は分類済）の行を、保留へ進める遷移の書き込みの中で書く。
// 止まり方は渡さないので、スーパーバイザー待ちにならない。どの保留がこれかは、区切りを分ける記録の hold_id で見分ける。
func insertSliceSplitHold(ctx context.Context, tc *transitionCtx, p sliceSplitProposal, evidencePath string) (int64, error) {
	return insertHoldWithOptions(ctx, tc, sliceSplitQuestion(p, evidencePath), HoldKindHuman, StatusClassified, nil,
		HoldOptionsInput{FallbackTitle: "この課題を複数の課題に分けるか", Options: sliceSplitHoldOptions(), Required: true})
}
