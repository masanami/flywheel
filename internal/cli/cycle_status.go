package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは `flywheel cycle status`・`flywheel cycle stop`（docs/features/core-redesign.md
// §走っているサイクルを見る・止める）。値と表示の区分は core が決め、ここは読んで出すだけ。
// 委譲の子の環境からの実行は、コマンドの照合より前に runWithLookPath が断る。

// watchStateWords は見ているタスクの様子の語。
var watchStateWords = map[core.WatchState]string{
	core.WatchStateWorking:      "作業中",
	core.WatchStateVerifying:    "検証待ち",
	core.WatchStateWaitingOwner: "対応待ち",
}

// cycleSideWords は側の語。
var cycleSideWords = map[core.CycleSide]string{
	core.CycleSidePlan:  "計画の側",
	core.CycleSideExec:  "実行の側",
	core.CycleSideRetro: "振り返りの側",
}

// cycleSideLine は側 1 つの行（走っているか・使った額・終わった理由）。使った額は、走っていればその周の、
// 走っていなければ最後に終わった周の額。
func cycleSideLine(s core.CycleSideStatus) string {
	state, spent, reasonLabel := "走っていません", s.LastSpentUSD, "終わった理由"
	switch {
	case s.Running != nil:
		state, spent, reasonLabel = "走っています", s.Running.SpentUSD, "前回の終わった理由"
	case s.State == core.CycleStateStale:
		state = "走っていません（排他が古いまま）"
	}
	reason := "なし"
	if s.LastEndReason != nil {
		reason = string(*s.LastEndReason)
	}
	return fmt.Sprintf("%s: %s・使った額 %.4f USD・%s %s\n", cycleSideWords[s.Side], state, spent, reasonLabel, reason)
}

func runCycleStatus(a Args) (any, error) {
	ctx := context.Background()
	cs, err := a.Store.ReadCycleStatus(ctx)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	// チェックの結果を待っているもの（status の「外を待っているもの」と同じ読み取り）は、テキストで使う場面でだけ読む
	// （--json は件数を持たないので、gh を呼ばない）。
	waitingChecks := 0
	if !a.Bools["json"] && cs.Running != nil && len(cs.Running.Watching) == 0 {
		waiting, err := a.Store.ListWaitingExternal(ctx, newCheckSource(a.lookPath()))
		if err != nil {
			return nil, mapCoreErr(err)
		}
		waitingChecks = len(waiting)
	}
	return textOutput{json: view.FromCycleStatus(cs), text: cycleStatusText(cs, time.Now(), waitingChecks)}, nil
}

func runCycleStop(a Args) (any, error) {
	side, err := sideFlag(a)
	if err != nil {
		return nil, err
	}
	res, err := a.Store.RequestCycleStop(context.Background(), side)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	text := "走っているサイクルは無いので、何もしませんでした。\n"
	if side != core.CycleSideNone {
		text = fmt.Sprintf("%sに走っているサイクルは無いので、何もしませんでした。\n", cycleSideWords[side])
	}
	if res.Requested {
		text = fmt.Sprintf("走っているサイクル（%s）に止める指示を残しました。段の切れ目で読んで終えます（段の途中では効きません。委譲先の実行は取り消しません）。\n", strings.Join(res.CycleIDs, ", "))
	}
	return textOutput{json: view.FromCycleStopResult(res), text: text}, nil
}

// cycleStatusText は --json 無しの `cycle status` の表示（形式の安定は保証しない）。now は経過時間の基準。
// waitingChecks はチェックの結果を待っているものの件数（見ているタスクが無いときの表示に使う）。
func cycleStatusText(cs *core.CycleStatus, now time.Time, waitingChecks int) string {
	var b strings.Builder
	if scope := cs.Scope; scope != nil {
		if len(scope.Selected) == 0 {
			b.WriteString("サイクルの対象: すべての課題\n")
		} else {
			fmt.Fprintf(&b, "絞り込み中: %d 件（%s）\n", len(scope.Selected), strings.Join(scope.Selected, ", "))
			if len(scope.Descendants) > 0 {
				fmt.Fprintf(&b, "  自動追加: %s\n", strings.Join(scope.Descendants, ", "))
			}
			if len(scope.Missing) > 0 {
				fmt.Fprintf(&b, "  消失: %s\n", strings.Join(scope.Missing, ", "))
			}
			for _, w := range scope.Waiting {
				fmt.Fprintf(&b, "  %s: 範囲外の依存先 %s の完了・main マージ待ち\n", w.ChallengeID, w.DependencyID)
			}
		}
	}
	for _, s := range cs.Sides {
		b.WriteString(cycleSideLine(s))
	}
	if r := cs.Running; r != nil {
		fmt.Fprintf(&b, "サイクルが走っています（始まった時刻: %s・きっかけ: %s・ラウンド %d 回）\n", view.FormatTimestamp(r.StartedAt), r.Trigger, r.Rounds)
		if r.SettingsError != "" {
			fmt.Fprintf(&b, "  作業中 %d 件。設定を読めないので、最後に読めた値で動いています（読めない理由: %s）\n", r.ActiveRuns, escapeControl(r.SettingsError))
		} else {
			fmt.Fprintf(&b, "  作業中 %d 件 / 上限 %d 件\n", r.ActiveRuns, r.MaxParallelRuns)
		}
		if r.BudgetUSD != nil {
			fmt.Fprintf(&b, "  費用 %.4f / 上限 %.2f USD\n", r.SpentUSD, *r.BudgetUSD)
		} else {
			// 設定を読めない間は、上限の額を出さない（このコマンドは、サイクルが最後に読めた値を知らない）。
			fmt.Fprintf(&b, "  費用 %.4f（上限は設定を読めないので出しません）\n", r.SpentUSD)
		}
		if r.StopRequested {
			b.WriteString("  止める指示を受けています（段の途中では読まないので、次の段の切れ目まで続きます）\n")
		}
		switch {
		case len(r.Watching) > 0:
		case waitingChecks > 0:
			fmt.Fprintf(&b, "  チェックの結果を待っているもの: %d 件（flywheel status の「外を待っているもの」に出ます）\n", waitingChecks)
		default:
			b.WriteString("  見ているタスクはありません\n")
		}
		for _, w := range r.Watching {
			target := w.ChallengeID
			if w.TaskID != "" {
				target += " " + w.TaskID
			}
			fmt.Fprintf(&b, "  %s  %s  %s  経過 %s  %.4f USD\n", target, w.Title, watchStateWords[w.State], elapsedText(now.Sub(w.RunStartedAt)), w.SpentUSD)
		}
		return b.String()
	}
	if cs.State == core.CycleStateStale {
		b.WriteString("サイクルは走っていません（排他が古いまま残っています。次のサイクルが回収します）\n")
	} else {
		b.WriteString("サイクルは走っていません\n")
	}
	if cs.LastEndedAt == nil {
		b.WriteString("終わったサイクルはまだありません\n")
		return b.String()
	}
	fmt.Fprintf(&b, "最後のサイクルの終わった時刻: %s\n", view.FormatTimestamp(*cs.LastEndedAt))
	if cs.LastEndReason == nil {
		return b.String()
	}
	fmt.Fprintf(&b, "終わった理由: %s\n", *cs.LastEndReason)
	switch *cs.LastEndReason {
	case core.CycleEndBudget:
		b.WriteString("費用の上限で止まりました。続けるには、宣言の cycle_budget_usd（サイクルの費用の上限）を上げて、サイクルを始め直してください\n")
	case core.CycleEndStalled:
		b.WriteString("進まないので止まりました\n")
	case core.CycleEndRateLimited:
		// flywheel cycle の表示と揃える（オーナーの決定 2026-12-03・#1398）。
		b.WriteString(cycleRateLimitedWords + "\n")
	}
	return b.String()
}

// elapsedText は経過時間を、秒・分・時間のうち大きい単位 1 つで書く。
func elapsedText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d 秒", int(max(d, 0).Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d 分", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d 時間 %d 分", int(d.Hours()), int(d.Minutes())%60)
	}
}
