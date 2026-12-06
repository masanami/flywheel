package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/adapters/github"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/view"
)

// defaultCycleTrigger は `--trigger` を省略したときの周の契機
// （docs/features/m3-invoker-delegation.md §一括の操作（サイクル）「省略時は manual」）。
const defaultCycleTrigger = core.CycleTriggerManual

// runCycle は `flywheel cycle [--trigger <t>]` の実装（#86。同 §一括の操作（サイクル））。
// 宣言の読み込み・invoker と上流の取得の組み立てだけを行い、段の順・排他・周の開始と終了・
// 枠超過の伝播は core.Store.RunCycle に委ねる（P2「CLI は core の公開 API だけを呼ぶ」。
// 独自の遷移の規則を持たない）。
//
// 読み込み順（個別の操作と同じ形。どの段で失敗しても、それより後は行わず周も始めない）:
// agent.json の読み込み・検証 → RequirePositionFile → sources.json（無ければ取り込みの段は
// skipped。不備なら config_invalid）→ connectors.json（無ければ計画・委譲・検証の段は skipped。
// 不備なら config_invalid）→ サイクルを回すと進むものの数え（0 件なら、ここで「始めなかった」を返して
// 終わる。道具は探さない）→ 取り込みの段があれば gh の有無（無ければ
// upstream_unavailable）→ claude の有無（無ければ invoker_unavailable）→ RunCycle。
// 宣言の不備は環境の不備（gh・claude の不在）より先に報告する。
// 生きている別の cycle があれば core が locked を返す。周の中の run の失敗は結果に示すだけで、
// 終了コードは 0 のまま。ただし利用上限で途中終了したサイクルは、結果を出したうえで終了コード 3 で終わる。
func runCycle(a Args) (any, error) {
	ctx, stop := interruptContext()
	defer stop()
	ws := a.Store.Workspace()

	// --trigger の指定の有無を区別する（`--trigger ""` を省略の manual に化けさせない。
	// ingest の --source と同じ形）。空文字列は core が validation_failed にする。
	trigger := defaultCycleTrigger
	if v, ok := a.Values["trigger"]; ok {
		trigger = v
	}

	if a.Bools["detach"] {
		return runCycleDetach(a, trigger)
	}

	agent, err := core.LoadAgentDeclaration(ws)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	if err := agent.RequirePositionFile(ws); err != nil {
		return nil, mapCoreErr(err)
	}

	// 宣言はすべて読み・検証してから（どれかが不備なら config_invalid）、進められるものを数え、
	// 始めるときだけ gh・claude の有無を確かめる。読み込みはストアを変えないので、どの失敗でもサイクルは始まらない。
	var selected []core.SourceEntry
	hasSources := false
	sources, err := core.LoadSourcesDeclaration(ws)
	switch {
	case err == nil:
		sel, selErr := core.SelectSources(sources, nil)
		if selErr != nil {
			return nil, mapCoreErr(selErr)
		}
		selected, hasSources = sel, true
	case errors.Is(err, core.ErrConfigNotFound):
		// sources.json が無い: 取り込みの段は skipped（エラーにしない）。
	default:
		return nil, mapCoreErr(err)
	}

	var conn *core.ConnectorsDeclaration
	hasConnectors := false
	connDecl, err := core.LoadConnectorsDeclaration(ws)
	switch {
	case err == nil:
		conn, hasConnectors = connDecl, true
	case errors.Is(err, core.ErrConfigNotFound):
		// connectors.json が無い: 計画・委譲・検証の段は skipped（J2・J3・J5 を起動せず、エラーにしない）。
	default:
		return nil, mapCoreErr(err)
	}

	// サイクルを回すと進むものを数える（LLM を呼ばず、上流を読まない）。無ければサイクルを始めない（記録を作らず、
	// どの段も実行せず、バックアップも行わない。終了コードは 0）。数えからサイクルの記録までの間に対象が無くなることは許す。
	// 数えは道具を使わないので、gh・claude の有無を確かめる前に行う（進められるものが無いワークスペースでは、
	// 道具が無くても「始めなかった」で終わる。道具が要るのは、始めるときだけ）。
	work, err := a.Store.CountCycleWork(ctx, agent, conn)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	if work.Total == 0 {
		defaults := []string{}
		if agent.DefaultsUsed {
			defaults = append(defaults, "agent.json")
		}
		return textOutput{
			json: view.FromCycleNotStarted(defaults, core.CycleNotStartedNothingToAdvance),
			text: "進められるものが無いので、サイクルを始めなかった（理由: " + core.CycleNotStartedNothingToAdvance + "）\n",
		}, nil
	}

	var ingest *core.CycleIngestInput
	var ghClient *github.Client
	if hasSources {
		client, err := newIngestClient(a.lookPath())
		if err != nil {
			return nil, err
		}
		ghClient = client
		ingest = &core.CycleIngestInput{Sources: selected, Upstream: client, Channel: core.ChannelCLI}
	}
	var threads core.UpstreamThreadSource
	if hasConnectors {
		if ghClient != nil {
			threads = ghClient
		} else {
			threads = newUpstreamThreadSource(a.lookPath())
		}
	}

	launcher := invoker.NewLauncherForAgent(a.LookPath, agent.Engine())
	if err := launcher.Available(ctx); err != nil {
		if errors.Is(err, invoker.ErrClaudeNotFound) || errors.Is(err, invoker.ErrCodexNotFound) {
			return nil, NewError(CodeInvokerUnavailable, err.Error())
		}
		return nil, NewError(CodeInternalError, err.Error())
	}

	// 委譲と検証の段の口は、接続ツールの宣言があるときだけ組み立てる（無ければ段は skipped）。
	// 型つき nil を core へ渡さないよう、宣言が無いときは nil のインターフェース値のままにする。
	var (
		delegate  core.DelegationInvoker
		slotGit   core.SlotGit
		reconcile core.UpstreamBranchSource
		checks    core.UpstreamCheckSource
		diffs     core.UpstreamDiffSource
		bodies    core.UpstreamDescriptionSource
		headGit   core.HeadWorktreeGit
		compare   core.UpstreamCompareSource
		contract  core.ContractClient
	)
	if hasConnectors {
		delegate, slotGit, reconcile, checks = launcher, git.New(), newBranchSource(a.lookPath()), newCheckSource(a.lookPath())
		diffs, headGit = newDiffSource(a.lookPath()), git.New()
		compare, bodies = newCompareSource(a.lookPath()), newDescriptionSource(a.lookPath())
		contract = launcher
	}

	// 周の開始を標準出力へ知らせる（UI の server が起動の合図として読む）。--json では書かない。
	// 読み手が消えても EPIPE で落ちないよう SIGPIPE を無視し、書き込みの失敗は無視する。
	var onBegin func(string)
	if !a.Bools["json"] && a.Stdout != nil {
		// Ignore ではなく Notify にする（Ignore は exec した子にも引き継がれ、子のパイプ処理を変えてしまう）。
		// Notify 中は標準出力への書き込みが EPIPE を返すだけで、プロセスは落ちない。
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
		onBegin = func(id string) { _, _ = fmt.Fprintf(a.Stdout, "周 %s を開始した\n", id) }
	}

	// 終わった理由が settled のサイクルは、排他を放した後に数え直して、いま始められるものがあれば次のサイクルを切り離して始める。
	var cont func(context.Context) error
	if a.CycleStart != nil {
		cont = func(context.Context) error {
			_, err := a.CycleStart(ws, core.CycleTriggerContinue)
			return err
		}
	}

	res, err := a.Store.RunCycle(ctx, core.CycleRunInput{
		Trigger:      trigger,
		AgentDecl:    agent,
		Ingest:       ingest,
		ConnDecl:     conn,
		Invoker:      launcher,
		Upstream:     threads,
		Delegate:     delegate,
		Contract:     contract,
		Git:          slotGit,
		Reconcile:    reconcile,
		Checks:       checks,
		Diffs:        diffs,
		Descriptions: bodies,
		HeadGit:      headGit,
		Compare:      compare,
		// backup の段の口。connectors.json の有無にかかわらず組み立てる。
		WorkspaceGit: git.NewWorkspace(),
		BaseSync:     git.New(),
		OnBegin:      onBegin,
		Continue:     cont,
	})
	if err != nil {
		var partial *core.PartialReleaseError
		if errors.As(err, &partial) {
			return nil, withExecutedReleases(mapCoreErr(err), partial.Items)
		}
		return nil, mapCoreErr(err)
	}
	out := textOutput{json: view.FromCycleRunResult(res), text: cycleResultText(res)}
	if res.Cycle.EndReason == core.CycleEndRateLimited {
		out.exit = exitCycleRateLimited
	}
	return out, nil
}

// exitCycleRateLimited は、利用上限で判断点が落ちて終わったサイクルの終了コード。出力（周の結果）は書いたうえで、この値で終わる
// （0 は「完了」、1・2 はエラーコードの表の値なので、それらと見分けるための 3）。
const exitCycleRateLimited = 3

// cycleRateLimitedWords は、利用上限で途中終了したサイクルを、完了と見分けて示す語（flywheel cycle と cycle status で同じ語にする）。
const cycleRateLimitedWords = "利用上限で途中終了（完了ではない）"

// cycleResultText は --json 無しの cycle の表示（形式の安定は保証しない）。
func cycleResultText(res *core.CycleRunResult) string {
	var b strings.Builder
	c := res.Cycle
	result := string(c.Result)
	if c.EndReason == core.CycleEndRateLimited {
		result = cycleRateLimitedWords
	}
	fmt.Fprintf(&b, "サイクル %s（契機: %s）: %s（消費 %.4f / 上限 %.2f USD）\n", c.ID, c.Trigger, result, c.SpentUSD, c.BudgetUSD)
	if c.EndReason != "" {
		fmt.Fprintf(&b, "  回り %d 回・終わった理由: %s\n", c.Rounds, c.EndReason)
	}
	for _, p := range res.Phases {
		switch {
		case p.Skipped:
			fmt.Fprintf(&b, "  %s: スキップ\n", p.Phase)
		case p.Phase == core.CyclePhaseRelease:
			fmt.Fprintf(&b, "  %s: 処理 %d 件・片付け %d 件・未起動 %d 件\n", p.Phase, len(p.ReleaseItems), len(p.ReleaseTidied), len(p.NotStarted))
		case p.Phase == core.CyclePhaseBackup && p.Backup != nil:
			fmt.Fprintf(&b, "  %s: %s", p.Phase, p.Backup.Outcome)
			if p.Backup.Commit != "" {
				fmt.Fprintf(&b, "（コミット %s）", p.Backup.Commit)
			}
			if p.Backup.Detail != "" {
				fmt.Fprintf(&b, "（%s）", p.Backup.Detail)
			}
			b.WriteString("\n")
		case p.Phase == core.CyclePhaseImprove:
			var created, linked int
			for _, it := range p.ImproveItems {
				created += len(it.Created)
				linked += len(it.Linked)
			}
			fmt.Fprintf(&b, "  %s: J8 の起動 %d 件・起票 %d 件・紐づけ %d 件・未起動 %d 件\n", p.Phase, len(p.ImproveItems), created, linked, len(p.NotStarted))
		case p.Phase == core.CyclePhaseSettle:
			fmt.Fprintf(&b, "  %s: 解決した要求 %d 件\n", p.Phase, len(p.ResolvedRequirements))
		case p.Phase == core.CyclePhaseSupervise:
			var hands []string
			for _, h := range core.SupervisorHandValues() {
				if n := p.SuperviseHands[h]; n > 0 {
					hands = append(hands, fmt.Sprintf("%s %d", h, n))
				}
			}
			fmt.Fprintf(&b, "  %s: 処理 %d 件・手 [%s]・未起動 %d 件\n", p.Phase, p.SuperviseProcessed, strings.Join(hands, "・"), len(p.NotStarted))
		case p.Phase == core.CyclePhaseIngest:
			fmt.Fprintf(&b, "  %s: 取り込み元 %d 件\n", p.Phase, len(p.Ingest.Sources))
		default:
			fmt.Fprintf(&b, "  %s: 処理 %d 件・未起動 %d 件\n", p.Phase, len(p.Items), len(p.NotStarted))
		}
	}
	if len(res.AddedTasks) > 0 {
		fmt.Fprintf(&b, "  足したタスク: %d 件\n", len(res.AddedTasks))
		for _, t := range res.AddedTasks {
			fmt.Fprintf(&b, "    %s %s %s（出どころ: %s）\n", t.ChallengeID, t.TaskID, escapeControl(t.Title), t.Origin)
		}
	}
	if res.RateLimited {
		b.WriteString("  枠超過を記録したため、以降の判断の呼び出しは起動しませんでした\n")
	}
	return b.String()
}

// cycleStartText は、操作の後にサイクルを始めたかの表示（1 行）。画面の承認の後の表示と同じ文。
func cycleStartText(c view.CycleStart) string {
	switch core.CycleStartReason(c.Reason) {
	case core.CycleStartStarted:
		return "サイクルを始めました。\n"
	case core.CycleStartAlreadyRunning:
		return "走っているサイクルが、続きを進めます。\n"
	case core.CycleStartNoWork:
		return "いま進められるものが無いので、サイクルは始めていません。\n"
	case core.CycleStartDisabled:
		return "サイクルを自動で始めない設定です。\n"
	default:
		return "サイクルを始められませんでした。`flywheel cycle` で始められます。\n"
	}
}

// releaseOnlyText は、承認の後に release だけを流そうとしたときの表示（1 行。流そうとしていなければ空）。
func releaseOnlyText(r *view.ReleaseOnlyStart) string {
	switch {
	case r == nil:
		return ""
	case r.Started:
		return fmt.Sprintf("%s の承認済みの main マージ（release）だけを流し始めました（サイクルは始めていません）。\n", r.ChallengeID)
	default:
		return fmt.Sprintf("承認済みの main マージ（release）を流せませんでした（%s）。`flywheel op exec --challenge <C-ID>` で流せます。\n", escapeControl(r.Error))
	}
}

// withCycleOutput は、操作の出力に、サイクルを始めたかの結果（JSON のキー cycle・テキストの 1 行）を足す。
func withCycleOutput(data any, c view.CycleStart) any {
	to, ok := data.(textOutput)
	if !ok {
		text := "ok\n"
		if data != nil {
			text = fmt.Sprintf("%v\n", data)
		}
		to = textOutput{json: data, text: text}
	}
	body := to.json
	if body == nil {
		body = struct{}{}
	}
	text := to.text
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return textOutput{json: view.WithCycle{Body: body, Cycle: c}, text: text + cycleStartText(c) + releaseOnlyText(c.ReleaseOnly), exit: to.exit}
}

// ingestStartsCycle は、取り込み元（位置引数）を指定した ingest だけサイクルを始める。引数の無い取り込み（追従だけ）は始めない。
func ingestStartsCycle(a Args) string {
	if len(a.Positional) == 0 {
		return ""
	}
	return core.CycleTriggerIngest
}

// runCycleDetach は `flywheel cycle --detach` の実装。サイクルを始める処理を 1 回呼び、周の開始の合図が見えたらすぐ戻る
// （サイクルの終わりは待たない）。始められなかったときはエラーにする（操作の後の自動の開始と違い、始めることが依頼そのもの）。
func runCycleDetach(a Args, trigger string) (any, error) {
	if a.CycleStart == nil {
		return nil, NewError(CodeInternalError, "サイクルを切り離して始める処理が無い")
	}
	l, err := a.CycleStart(a.Store.Workspace(), trigger)
	if err != nil {
		return nil, NewError(CodeInternalError, err.Error())
	}
	reason := core.CycleStartStarted
	switch {
	case l.AlreadyRunning:
		reason = core.CycleStartAlreadyRunning
	case !l.Started:
		reason = core.CycleStartNoWork
	}
	c := view.FromCycleStartReason(reason)
	return textOutput{json: view.WithCycle{Body: struct{}{}, Cycle: c}, text: cycleStartText(c)}, nil
}
