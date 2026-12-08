package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/adapters/github"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/view"
)

// runVerifyAuto は `flywheel verify --auto [<C-ID>]` の実装（J5。docs/features/
// m3-invoker-delegation.md §J5 検証）。宣言の読み込み・invoker・上流と PR のチェックの取得の
// 組み立て・周の開始と終了だけを行い、対象の選び方・CI の待ち・入力・出力の写像は
// core.Store.VerifyAutoJ5 に委ねる（P2「CLI は core の公開 API だけを呼ぶ」）。
//
// 読み込み順（run と同じ形）: agent.json・connectors.json の読み込み・検証 → claude の有無 → 周の開始
// （BeginCycle trigger "verify --auto"）→ VerifyAutoJ5 → EndCycle。どの段で失敗しても、それより
// 後の段（claude の起動・gh の取得）は行わない。`--auto` と `--result met` などの同時指定は
// 引数の検査（OneOfGroups）が usage_error にする。
func runVerifyAuto(a Args) (any, error) {
	ctx, stop := interruptContext()
	defer stop()
	ws := a.Store.Workspace()

	decl, err := core.LoadAgentDeclaration(ws)
	if err != nil {
		return nil, mapCoreErr(err)
	}

	// connectors.json が無ければ PR の head を取り出さない（J5 は差分だけを読む）。
	conn, err := core.LoadConnectorsDeclaration(ws)
	if err != nil && !errors.Is(err, core.ErrConfigNotFound) {
		return nil, mapCoreErr(err)
	}

	launcher := invoker.NewLauncherForAgent(a.LookPath, decl.Engine())
	if err := launcher.Available(ctx); err != nil {
		if errors.Is(err, invoker.ErrClaudeNotFound) || errors.Is(err, invoker.ErrCodexNotFound) {
			return nil, NewError(CodeInvokerUnavailable, err.Error())
		}
		return nil, NewError(CodeInternalError, err.Error())
	}

	cyc, err := a.Store.BeginCycle(ctx, core.BeginCycleInput{
		Trigger:   "verify --auto",
		BudgetUSD: decl.CycleBudgetUSD,
		Exclusive: false,
		Side:      core.CycleSideExec,
	})
	if err != nil {
		return nil, mapCoreErr(err)
	}

	var challengeID *string
	if len(a.Positional) == 1 {
		challengeID = &a.Positional[0]
	}

	res, runErr := a.Store.VerifyAutoJ5(ctx, core.J5AutoInput{
		ChallengeID:  challengeID,
		AgentDecl:    decl,
		Invoker:      launcher,
		Upstream:     newUpstreamThreadSource(a.lookPath()),
		Checks:       newCheckSource(a.lookPath()),
		Diffs:        newDiffSource(a.lookPath()),
		Descriptions: newDescriptionSource(a.lookPath()),
		HeadGit:      git.New(),
		Compare:      newCompareSource(a.lookPath()),
		Connectors:   conn,
		CycleID:      cyc.ID,

		MergeableRetries:  core.J5MergeableRetries,
		MergeableInterval: core.J5MergeableInterval,
	})

	endResult := core.CycleResultCompleted
	if runErr != nil {
		endResult = core.CycleResultAborted
	}
	// 周は起動できたかどうかに関わらず必ず終える（plan --auto と同じ）。
	if _, endErr := a.Store.EndCycle(context.WithoutCancel(ctx), cyc.ID, endResult); endErr != nil && runErr == nil {
		return nil, mapCoreErr(endErr)
	}
	if runErr != nil {
		return nil, mapCoreErr(runErr)
	}

	return textOutput{
		json: view.PhaseResponse{Phase: view.FromJudgmentPhase("verify", false, res)},
		text: judgmentPhaseText("検証の対象はありませんでした\n", res),
	}, nil
}

// newDiffSource は J5 の起動の前の PR の差分の取得を組み立てる（取得できないときは newCheckSource と同じ）。
func newDiffSource(lp lookPathFunc) core.UpstreamDiffSource {
	client, err := github.New(github.Options{Timeout: ingestGHTimeout, LookPath: lp})
	if err != nil {
		return unavailableCheckSource{err: err}
	}
	return client
}

// newDescriptionSource は J5 の起動の前の成果物の説明文（PR の本文）の取得を組み立てる（取得できないときは各取得が失敗し、
// J5 は止まらず説明文の区画に失敗が書かれる）。
func newDescriptionSource(lp lookPathFunc) core.UpstreamDescriptionSource {
	client, err := github.New(github.Options{Timeout: ingestGHTimeout, LookPath: lp})
	if err != nil {
		return unavailableCheckSource{err: err}
	}
	return client
}

// newCheckSource は J5 の起動の前の PR のチェックの取得（`gh api` の GET だけ）を組み立てる。
// `gh` が PATH に無いときは、どの取得も失敗する実装を返す（PR の無い課題は取得を呼ばないので
// `gh` が無くても検証できる。PR のある課題は、取得の失敗として起動されず、not_started に
// upstream_fetch_failed で出る）。
func newCheckSource(lp lookPathFunc) core.UpstreamCheckSource {
	client, err := github.New(github.Options{Timeout: ingestGHTimeout, LookPath: lp})
	if err != nil {
		return unavailableCheckSource{err: err}
	}
	return client
}

// newCompareSource は release の head の変化の判定（検証の後に入ったコミットの取得）を組み立てる
// （取得できないときは newCheckSource と同じ）。
func newCompareSource(lp lookPathFunc) core.UpstreamCompareSource {
	client, err := github.New(github.Options{Timeout: ingestGHTimeout, LookPath: lp})
	if err != nil {
		return unavailableCheckSource{err: err}
	}
	return client
}

type unavailableCheckSource struct{ err error }

func (u unavailableCheckSource) CompareCommits(context.Context, string, string, string) (core.UpstreamComparison, error) {
	return core.UpstreamComparison{}, fmt.Errorf("上流を取得できません: %w", u.err)
}

func (u unavailableCheckSource) GetPullRequestChecks(context.Context, string, int) (core.UpstreamPullRequestChecks, error) {
	return core.UpstreamPullRequestChecks{}, fmt.Errorf("上流を取得できません: %w", u.err)
}

func (u unavailableCheckSource) GetArtifactDescription(context.Context, string, int) (core.UpstreamArtifactDescription, error) {
	return core.UpstreamArtifactDescription{}, fmt.Errorf("上流を取得できません: %w", u.err)
}

func (u unavailableCheckSource) GetCompareDiff(context.Context, string, string, string) (string, error) {
	return "", fmt.Errorf("上流を取得できません: %w", u.err)
}
