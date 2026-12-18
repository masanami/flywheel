package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/adapters/github"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/server"
	"github.com/masanami/flywheel/internal/view"
)

// defaultCycleTrigger は `--trigger` を省略したときの周の契機
// （docs/features/m3-invoker-delegation.md §一括の操作（サイクル）「省略時は manual」）。
const defaultCycleTrigger = core.CycleTriggerManual

// runCycle は `flywheel cycle [--trigger <t>] [--side plan|exec|retro] [--detach]` の実装（#86。同 §一括の操作（サイクル））。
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
// --side を付けたらその側だけを、付けなければ進むものがある側を 1 つのプロセスで並べて走らせ、全部の側が終わってから終わる。
// 生きている別の cycle があれば core が locked を返す（--side が無いときは、走っている側を除いて走らせ、走らせる側が無ければ locked）。周の中の run の失敗は結果に示すだけで、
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

	side, err := sideFlag(a)
	if err != nil {
		return nil, err
	}

	if a.Bools["detach"] {
		return runCycleDetach(ctx, a, trigger, side)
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
	var run, running []core.CycleSide
	if side != core.CycleSideNone {
		work, err := a.Store.CountCycleWorkForSide(ctx, agent, conn, side)
		if err != nil {
			return nil, mapCoreErr(err)
		}
		if !work.Idle() {
			run = []core.CycleSide{side}
		}
	} else {
		readiness, err := a.Store.ReadCycleSideReadiness(ctx, agent, conn)
		if err != nil {
			return nil, mapCoreErr(err)
		}
		// 走っている側は、進むものの数えが 0 でも（排他が生きている）sides の already_running の要素にし、走らせない。
		for _, r := range readiness {
			switch {
			case r.Running:
				running = append(running, r.Side)
			case r.HasWork:
				run = append(run, r.Side)
			}
		}
		// 走らせる側が無く走っている側があるときは locked（sides を持つのは成功の出力だけなので、sides の形と矛盾しない）。
		if len(run) == 0 && len(running) > 0 {
			return nil, mapCoreErr(core.ErrLocked)
		}
	}
	if len(run) == 0 {
		defaults := []string{}
		if agent.DefaultsUsed {
			defaults = append(defaults, "agent.json")
		}
		res := view.FromCycleNotStarted(defaults, core.CycleNotStartedNothingToAdvance)
		if side == core.CycleSideNone {
			res.Sides = &[]view.CycleSideRun{}
		}
		return textOutput{
			json: res,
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
		var mu sync.Mutex
		onBegin = func(id string) {
			mu.Lock()
			defer mu.Unlock()
			_, _ = fmt.Fprintf(a.Stdout, "周 %s を開始した\n", id)
		}
	}

	input := core.CycleRunInput{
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
	}
	outcomes := runCycleSides(ctx, a, input, run)
	if side != core.CycleSideNone {
		o := outcomes[0]
		if o.err != nil {
			return nil, cycleRunError(o.err)
		}
		out := textOutput{json: view.FromCycleRunResult(o.res), text: cycleResultText(o.res)}
		if o.res.Cycle.EndReason == core.CycleEndRateLimited {
			out.exit = exitCycleRateLimited
		}
		return out, nil
	}
	return cycleSidesOutput(withRunningSides(outcomes, running))
}

// withRunningSides は、走っていて始めなかった側を、排他で断られた結果（res が nil・err が core.ErrLocked）として足し、
// 計画の側・実行の側・振り返りの側の順に並べる。
func withRunningSides(outcomes []sideOutcome, running []core.CycleSide) []sideOutcome {
	for _, s := range running {
		outcomes = append(outcomes, sideOutcome{side: s, err: core.ErrLocked})
	}
	slices.SortStableFunc(outcomes, func(a, b sideOutcome) int {
		rank := map[core.CycleSide]int{core.CycleSidePlan: 0, core.CycleSideExec: 1, core.CycleSideRetro: 2}
		return rank[a.side] - rank[b.side]
	})
	return outcomes
}

// sideOutcome は 1 つの側の周の結果。段の途中で失敗した周は res と err の両方を持つ。
type sideOutcome struct {
	side core.CycleSide
	res  *core.CycleRunResult
	err  error
}

// runCycleSides は sides の周を 1 つのプロセスで並べて走らせ、全部が終わってから、sides の順の結果を返す。
// どの側も、ほかの側の周が始まる（か、始められずに終わる）のを待ってから段を進めるので、周の走っている時間は重なる。
// 片方の側の失敗は、もう片方の側を止めない。終わり際の続きは、その側だけを切り離して始める。
func runCycleSides(ctx context.Context, a Args, in core.CycleRunInput, sides []core.CycleSide) []sideOutcome {
	ws := a.Store.Workspace()
	out := make([]sideOutcome, len(sides))
	var begun, done sync.WaitGroup
	begun.Add(len(sides))
	done.Add(len(sides))
	for i, side := range sides {
		go func() {
			defer done.Done()
			var once sync.Once
			arrive := func() { once.Do(begun.Done) }
			defer arrive()
			one := in
			one.Side = side
			one.OnBegin = func(id string) {
				if in.OnBegin != nil {
					in.OnBegin(id)
				}
				arrive()
				begun.Wait()
			}
			// 終わった理由が settled のサイクルは、排他を放した後に数え直して、いま始められるものがあれば次のサイクルを切り離して始める。
			if a.CycleStart != nil {
				one.Continue = func(context.Context) error {
					_, err := a.CycleStart(ws, core.CycleTriggerContinue, side)
					return err
				}
				one.StartSide = func(_ context.Context, other core.CycleSide) error {
					_, err := a.CycleStart(ws, core.CycleTriggerContinue, other)
					return err
				}
			}
			res, err := a.Store.RunCycle(ctx, one)
			out[i] = sideOutcome{side: side, res: res, err: err}
		}()
	}
	done.Wait()
	return out
}

// cycleRunError は周の失敗を CLI のエラーにする。
func cycleRunError(err error) *Error {
	var partial *core.PartialReleaseError
	if errors.As(err, &partial) {
		return withExecutedReleases(mapCoreErr(err), partial.Items)
	}
	return mapCoreErr(err)
}

// cycleSidesOutput は、--side を付けない cycle の出力。sides に、この起動で回した側の周と段と、すでに走っていて始めなかった側
// （数えの後にほかが先に始めて排他で断られた側を含む。cycle は reason が already_running の CycleStart・phases は出さない）を
// 計画の側・実行の側・振り返りの側の順に並べる。トップの cycle・phases は、この起動で回した側の値（実行の側を回したなら実行の側、
// 回していなければ計画の側）にし、振り返りの側と、走っていて始めなかった側の値にはしない。どの側も回せなかったら locked のエラー。
// 失敗した側があれば、回した側の結果を出したうえで、そのエラーを標準エラーへ書いて 0 でない終了コードで終わる
// （走らせたのが 1 つの側だけなら、エラーだけを返す）。
func cycleSidesOutput(outcomes []sideOutcome) (any, error) {
	var ran []sideOutcome
	var locked error
	for _, o := range outcomes {
		if o.res == nil && errors.Is(o.err, core.ErrLocked) {
			locked = o.err
			continue
		}
		ran = append(ran, o)
	}
	if len(ran) == 0 {
		return nil, mapCoreErr(locked)
	}
	if len(ran) == 1 && ran[0].err != nil {
		return nil, cycleRunError(ran[0].err)
	}

	var (
		top         view.CycleResponse
		sides       []view.CycleSideRun
		text        strings.Builder
		failed      *Error
		rateLimited bool
	)
	// outcomes は計画の側・実行の側・振り返りの側の順なので、振り返りの側を除いて最後に結果を持つ側がトップになる。
	haveTop := false
	for _, o := range outcomes {
		if o.res == nil && errors.Is(o.err, core.ErrLocked) {
			c := view.FromCycleStartReason(core.CycleStartAlreadyRunning)
			c.Side = string(o.side)
			sides = append(sides, view.CycleSideRun{Cycle: c, Side: string(o.side)})
			fmt.Fprintf(&text, "%s: %s", strings.TrimSuffix(cycleSideLabel(o.side), "・"), cycleStartText(c))
			continue
		}
		// 複数の側が失敗したときは、実行済みの release を持つ失敗を残す（エラーの文言にしか残らない）。
		var partial *core.PartialReleaseError
		if o.err != nil && (failed == nil || errors.As(o.err, &partial)) {
			failed = cycleRunError(o.err)
		}
		if o.res == nil {
			continue
		}
		r := view.FromCycleRunResult(o.res)
		phases := r.Phases
		sides = append(sides, view.CycleSideRun{ContinueError: r.ContinueError, Cycle: r.Cycle, Phases: &phases, Side: string(o.side)})
		// 振り返りの側の値はトップに入れない。
		if o.side != core.CycleSideRetro {
			top, haveTop = r, true
		}
		rateLimited = rateLimited || r.RateLimited
		text.WriteString(cycleResultText(o.res))
	}
	if !haveTop {
		if len(sides) == 0 || !slices.ContainsFunc(ran, func(o sideOutcome) bool { return o.res != nil }) {
			return nil, failed
		}
		// 回せたのが振り返りの側だけなら、トップの cycle・phases は空にする。
		for _, o := range ran {
			if o.res != nil {
				r := view.FromCycleRunResult(o.res)
				top = view.CycleResponse{AddedTasks: []view.AddedTask{}, ConfigDefaultsUsed: r.ConfigDefaultsUsed, Phases: []any{}, Started: r.Started}
			}
		}
	}
	top.RateLimited, top.Sides = rateLimited, &sides
	out := textOutput{json: top, text: text.String()}
	for _, o := range ran {
		if o.res != nil && o.res.Cycle.EndReason == core.CycleEndRateLimited {
			out.exit = exitCycleRateLimited
		}
	}
	if failed != nil {
		out.errOut = failed
		out.exit = failed.ExitCode
		if out.exit == 0 {
			out.exit = ExitCodeFor(failed.Code)
		}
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
	fmt.Fprintf(&b, "サイクル %s（%s契機: %s）: %s（消費 %.4f / 上限 %.2f USD）\n", c.ID, cycleSideLabel(c.Side), c.Trigger, result, c.SpentUSD, c.BudgetUSD)
	if c.EndReason != "" {
		fmt.Fprintf(&b, "  ラウンド %d 回・終わった理由: %s\n", c.Rounds, c.EndReason)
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
			if p.Backup.Archive != "" {
				fmt.Fprintf(&b, "（控え %s）", p.Backup.Archive)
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
	if res.ContinueErr != nil {
		fmt.Fprintf(&b, "  続きのサイクルを始められませんでした: %s\n", escapeControl(res.ContinueErr.Error()))
	}
	return b.String()
}

// cycleSideLabel は周の側の表示（側を分けない周は空）。
func cycleSideLabel(side core.CycleSide) string {
	switch side {
	case core.CycleSidePlan:
		return "計画の側・"
	case core.CycleSideExec:
		return "実行の側・"
	case core.CycleSideRetro:
		return "振り返りの側・"
	}
	return ""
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

// runCycleDetach は `flywheel cycle --detach` の実装。サイクルを始める処理を呼び、周の開始の合図が見えたらすぐ戻る
// （サイクルの終わりは待たない）。--side を付けたらその側を 1 回、付けなければ進むものがある側ごとに 1 回呼ぶ。
// 始められなかったときはエラーにする（操作の後の自動の開始と違い、始めることが依頼そのもの）。
func runCycleDetach(ctx context.Context, a Args, trigger string, side core.CycleSide) (any, error) {
	if a.CycleStart == nil {
		return nil, NewError(CodeInternalError, "サイクルを切り離して始める処理が無い")
	}
	if side == core.CycleSideNone {
		sides, err := server.ReadSideReadiness(ctx, a.Store)
		if err != nil {
			return nil, mapCoreErr(err)
		}
		started, err := server.StartSideCycles(a.Store.Workspace(), trigger, sides, a.CycleStart)
		if err != nil {
			return nil, NewError(CodeInternalError, err.Error())
		}
		text := cycleStartText(started.Cycle)
		if len(started.Sides) > 0 {
			var b strings.Builder
			for _, s := range started.Sides {
				fmt.Fprintf(&b, "%s: %s", strings.TrimSuffix(cycleSideLabel(core.CycleSide(s.Side)), "・"), cycleStartText(s.Cycle))
			}
			text = b.String()
		}
		return textOutput{json: started, text: text}, nil
	}
	l, err := a.CycleStart(a.Store.Workspace(), trigger, side)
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
	c.Side = string(side)
	return textOutput{json: view.WithCycle{Body: struct{}{}, Cycle: c}, text: cycleStartText(c)}, nil
}

// sideFlag は --side の値を読む（省略は core.CycleSideNone。plan・exec・retro 以外は usage_error）。
func sideFlag(a Args) (core.CycleSide, error) {
	v, ok := a.Values["side"]
	if !ok {
		return core.CycleSideNone, nil
	}
	side := core.CycleSide(v)
	if side != core.CycleSidePlan && side != core.CycleSideExec && side != core.CycleSideRetro {
		return core.CycleSideNone, NewError(CodeUsageError, "--side は plan か exec か retro")
	}
	return side, nil
}
