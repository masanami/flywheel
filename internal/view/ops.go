package view

import (
	"encoding/json"
	"fmt"

	"github.com/masanami/flywheel/internal/core"
)

// IngestItem は ingest の items の要素。対応の情報を積まない失敗の要素では
// challenge_id・upstream_state・policy_state・comments_count・upstream_updated_at が null。
type IngestItem struct {
	ChallengeID       *string  `json:"challenge_id"`
	CommentsCount     *int     `json:"comments_count"`
	Error             *string  `json:"error"`
	ExternalKey       string   `json:"external_key"`
	PolicyState       *string  `json:"policy_state"`
	Result            string   `json:"result"`
	Unread            []string `json:"unread"`
	UpstreamState     *string  `json:"upstream_state"`
	UpstreamUpdatedAt *string  `json:"upstream_updated_at"`
}

// IngestRepo は ingest の repos の要素。
type IngestRepo struct {
	Error    *string      `json:"error"`
	Excluded int          `json:"excluded"`
	Items    []IngestItem `json:"items"`
	Repo     string       `json:"repo"`
}

// IngestSource は ingest の sources の要素。
type IngestSource struct {
	ID                    string       `json:"id"`
	Repos                 []IngestRepo `json:"repos"`
	SelfAssigneesResolved bool         `json:"self_assignees_resolved"`
}

// IngestResponse は `ingest` の成功の形（cycle の取り込みの段の result も同じ）。
type IngestResponse struct {
	Sources []IngestSource `json:"sources"`
}

// IngestedItem は `ingest <指定>...` の ingested の要素（選んで課題にした Issue 1 件）。
type IngestedItem struct {
	ChallengeID string `json:"challenge_id"`
	Children    int    `json:"children"`
	ExternalKey string `json:"external_key"`
}

// IngestedResponse は `ingest <指定>...` の成功の形。list_failed_repos は開いている Issue の一覧を読めなかった
// リポジトリ、unresolved_sources は self_assignees を解決できなかった取り込み元の ID で、どちらもそこにある子孫は
// 子として記録していない（欠けているかもしれない）。全部を読めたときは空の配列。
type IngestedResponse struct {
	Ingested          []IngestedItem `json:"ingested"`
	ListFailedRepos   []string       `json:"list_failed_repos"`
	UnresolvedSources []string       `json:"unresolved_sources"`
}

// FromIngestSelectedResult は core.IngestSelectedResult を IngestedResponse へ変換する。
func FromIngestSelectedResult(res *core.IngestSelectedResult) IngestedResponse {
	items := make([]IngestedItem, 0, len(res.Ingested))
	for _, c := range res.Ingested {
		items = append(items, IngestedItem{ChallengeID: c.ChallengeID, Children: c.Children, ExternalKey: c.ExternalKey})
	}
	return IngestedResponse{
		Ingested:          items,
		ListFailedRepos:   append([]string{}, res.ListFailedRepos...),
		UnresolvedSources: append([]string{}, res.UnresolvedSources...),
	}
}

// FromIngestResult は core.IngestResult を IngestResponse へ変換する。
func FromIngestResult(res *core.IngestResult) IngestResponse {
	sources := make([]IngestSource, 0, len(res.Sources))
	for _, sr := range res.Sources {
		repos := make([]IngestRepo, 0, len(sr.Repos))
		for _, rr := range sr.Repos {
			items := make([]IngestItem, 0, len(rr.Items))
			for _, item := range rr.Items {
				// 対応の情報を積まない反映失敗（challenge_id が空）では comments_count も「不明」なので null。
				var commentsCount *int
				if item.ChallengeID != "" {
					c := item.CommentsCount
					commentsCount = &c
				}
				items = append(items, IngestItem{
					ChallengeID:       strOrNil(item.ChallengeID),
					CommentsCount:     commentsCount,
					Error:             item.Error,
					ExternalKey:       item.ExternalKey,
					PolicyState:       strOrNil(item.PolicyState),
					Result:            string(item.Result),
					Unread:            DiscrepancyKinds(item.Unread),
					UpstreamState:     strOrNil(item.UpstreamState),
					UpstreamUpdatedAt: strOrNil(item.UpstreamUpdatedAt),
				})
			}
			repos = append(repos, IngestRepo{Error: rr.Error, Excluded: rr.Excluded, Items: items, Repo: rr.Repo})
		}
		sources = append(sources, IngestSource{ID: sr.ID, Repos: repos, SelfAssigneesResolved: sr.SelfAssigneesResolved})
	}
	return IngestResponse{Sources: sources}
}

// PhaseItem は判断の段の items の要素。
type PhaseItem struct {
	ChallengeID string  `json:"challenge_id"`
	Outcome     *string `json:"outcome"`
	Result      string  `json:"result"`
	RunID       string  `json:"run_id"`
	Status      *string `json:"status"`
}

// PhaseNotStarted は判断の段の not_started の要素。detail は空文字のとき持たない。
// challenge_id は improve の段の failure_limit だけが持たない（それ以外の段は常に課題を持つ）。
type PhaseNotStarted struct {
	ChallengeID string `json:"challenge_id,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Reason      string `json:"reason"`
}

// ReleaseNotStarted は release の段と `op exec` の not_started の要素。operation_id を常に持つ。
type ReleaseNotStarted struct {
	ChallengeID string `json:"challenge_id"`
	Detail      string `json:"detail,omitempty"`
	OperationID string `json:"operation_id"`
	Reason      string `json:"reason"`
}

// ReleaseItem は release の段と `op exec` の items の要素。head とマージのコミットは無ければ null。
type ReleaseItem struct {
	ApprovedHead        *string `json:"approved_head"`
	ChallengeID         string  `json:"challenge_id"`
	ConsecutiveFailures int     `json:"consecutive_failures"`
	MergeCommit         *string `json:"merge_commit"`
	ObservedHead        *string `json:"observed_head"`
	OperationID         string  `json:"operation_id"`
	Result              string  `json:"result"`
	// Route は反映の依頼の経路（waiting_run | reflect_request | outside）。対応する契約の実行が無い・対応しない
	// 実行を待つときは null。
	Route *string `json:"route"`
}

// ReleaseTidied は release の段の、承認待ちの release の片付け 1 件。action は closed（PR がマージ済み、またはマージされずに閉じられていて closed にした。
// closed_reason は merged_outside | merged_unapproved | pr_closed）か reopened（検証の後に中身が変わった PR の release を置き換え、
// 完了の課題を検証中へ戻した。reopen_reason は content_changed、new_operation_id は新しい release）か needs_human（取り込みだけとも
// 中身の変更とも確かめられず、人間待ちにした）か skipped（検証中へ戻す前の読みで戻せず、飛ばした）。needs_human・skipped は wait_reason を持つ。
type ReleaseTidied struct {
	Action string `json:"action"`
	// CancelNote は action が closed のとき、対応する契約の実行を取り消せなかった理由（取り消せたか不要なら出さない）。
	CancelNote     *string `json:"cancel_note,omitempty"`
	ChallengeID    string  `json:"challenge_id"`
	ClosedReason   *string `json:"closed_reason,omitempty"`
	NewOperationID *string `json:"new_operation_id,omitempty"`
	OperationID    string  `json:"operation_id"`
	ReopenReason   *string `json:"reopen_reason,omitempty"`
	// WaitReason は action が needs_human（検証の後に動いた head が取り込みだけとも中身の変更とも確かめられず、人間待ちにした。
	// 人が承認するか検証中へ戻すかを選ぶ）か skipped（完了の課題を検証中へ戻す前の、タスクの契約の実行の読みで戻せず、飛ばした）のときの、理由。
	WaitReason *string `json:"wait_reason,omitempty"`
}

// ReleasePhase は release の段（cycle の phases の要素と `op exec` の phase が共有する）の形。
type ReleasePhase struct {
	Items      []ReleaseItem       `json:"items"`
	NotStarted []ReleaseNotStarted `json:"not_started"`
	Phase      string              `json:"phase"`
	Skipped    bool                `json:"skipped"`
	Tidied     []ReleaseTidied     `json:"tidied"`
}

// JudgmentPhase は分類・計画・検証の段の形（cycle の phases の要素と `--auto` の phase が共有する）。
type JudgmentPhase struct {
	Items      []PhaseItem       `json:"items"`
	NotStarted []PhaseNotStarted `json:"not_started"`
	Phase      string            `json:"phase"`
	Skipped    bool              `json:"skipped"`
}

// DelegationPhase は委譲の段（run）の形。
type DelegationPhase struct {
	Items      []PhaseItem       `json:"items"`
	NotStarted []PhaseNotStarted `json:"not_started"`
	Phase      string            `json:"phase"`
	Skipped    bool              `json:"skipped"`
}

// ImproveItem は improve の段と `improve` の items の要素。
type ImproveItem struct {
	Created []string `json:"created"`
	Linked  []string `json:"linked"`
	Result  string   `json:"result"`
	RunID   string   `json:"run_id"`
}

// ImprovePhase は improve の段の形（cycle の phases の要素と `improve` の phase が共有する）。
type ImprovePhase struct {
	Items      []ImproveItem     `json:"items"`
	NotStarted []PhaseNotStarted `json:"not_started"`
	Phase      string            `json:"phase"`
	Skipped    bool              `json:"skipped"`
}

// SuperviseHands は supervise の段の、手ごとの件数（そのサイクルで結果が executed の対処の記録。手の閉集合の 10 個を常に出す）。
type SuperviseHands struct {
	Answer        int `json:"answer"`
	ApprovePlan   int `json:"approve_plan"`
	Defer         int `json:"defer"`
	Escalate      int `json:"escalate"`
	Proceed       int `json:"proceed"`
	Replan        int `json:"replan"`
	Retry         int `json:"retry"`
	Reverify      int `json:"reverify"`
	SendBack      int `json:"send_back"`
	SplitFollowup int `json:"split_followup"`
}

// SupervisePhase は supervise の段の形（cycle の phases の要素）。Processed は、スーパーバイザーの判断点を 1 回呼んだ保留・子の問い・計画の承認待ちの数
// （結果が failed・rejected のものを含み、判断点を呼ばずに上げたものは含まない）。
type SupervisePhase struct {
	Hands      SuperviseHands    `json:"hands"`
	NotStarted []PhaseNotStarted `json:"not_started"`
	Phase      string            `json:"phase"`
	Processed  int               `json:"processed"`
	Skipped    bool              `json:"skipped"`
}

// FromSupervisePhase は supervise の段の結果を変換する。
func FromSupervisePhase(p core.CyclePhaseResult) SupervisePhase {
	h := p.SuperviseHands
	return SupervisePhase{
		Hands: SuperviseHands{
			Answer: h[core.HandAnswer], ApprovePlan: h[core.HandApprovePlan], Defer: h[core.HandDefer], Escalate: h[core.HandEscalate], Proceed: h[core.HandProceed], Replan: h[core.HandReplan], Retry: h[core.HandRetry],
			Reverify: h[core.HandReverify], SendBack: h[core.HandSendBack], SplitFollowup: h[core.HandSplitFollowup],
		},
		NotStarted: phaseNotStarted(p.NotStarted),
		Phase:      string(core.CyclePhaseSupervise),
		Processed:  p.SuperviseProcessed,
		Skipped:    p.Skipped,
	}
}

// BackupResult は backup の段の result（outcome は committed|unchanged|not_git|ignored|failed）。
type BackupResult struct {
	Archive *string `json:"archive"`
	Commit  *string `json:"commit"`
	Detail  *string `json:"detail"`
	Outcome string  `json:"outcome"`
}

// BackupPhase は backup の段の形（cycle の phases の最後の要素）。
type BackupPhase struct {
	Phase   string       `json:"phase"`
	Result  BackupResult `json:"result"`
	Skipped bool         `json:"skipped"`
}

// FromBackupPhase は backup の段の結果を変換する。
func FromBackupPhase(r core.BackupResult) BackupPhase {
	return BackupPhase{
		Phase:   string(core.CyclePhaseBackup),
		Result:  BackupResult{Archive: strOrNil(r.Archive), Commit: strOrNil(r.Commit), Detail: strOrNil(r.Detail), Outcome: string(r.Outcome)},
		Skipped: false,
	}
}

// IngestPhase は取り込みの段の形。skipped なら result は null。
type IngestPhase struct {
	Phase   string          `json:"phase"`
	Result  *IngestResponse `json:"result"`
	Skipped bool            `json:"skipped"`
}

// PhaseResponse は `--auto` の個別の操作と `run` の `{"phase": …}`。
type PhaseResponse struct {
	Phase any `json:"phase"`
}

func phaseItems(items []core.JudgmentAutoItem) []PhaseItem {
	out := make([]PhaseItem, 0, len(items))
	for _, it := range items {
		out = append(out, PhaseItem{
			ChallengeID: it.ChallengeID,
			Outcome:     strOrNil(it.Outcome),
			Result:      string(it.Result),
			RunID:       it.RunID,
			Status:      it.Status,
		})
	}
	return out
}

func phaseNotStarted(items []core.NotStarted) []PhaseNotStarted {
	out := make([]PhaseNotStarted, 0, len(items))
	for _, it := range items {
		out = append(out, PhaseNotStarted{ChallengeID: it.ChallengeID, Detail: it.Detail, Reason: string(it.Reason)})
	}
	return out
}

// FromJudgmentPhase は判断の段の結果を変換する。phase は `classify | plan | verify` の値。
func FromJudgmentPhase(phase string, skipped bool, res *core.JudgmentAutoResult) JudgmentPhase {
	return JudgmentPhase{Items: phaseItems(res.Items), NotStarted: phaseNotStarted(res.NotStarted), Phase: phase, Skipped: skipped}
}

// FromDelegationPhase は委譲の段（run）の結果を変換する。
func FromDelegationPhase(skipped bool, res *core.JudgmentAutoResult) DelegationPhase {
	return DelegationPhase{
		Items:      phaseItems(res.Items),
		NotStarted: phaseNotStarted(res.NotStarted),
		Phase:      "run",
		Skipped:    skipped,
	}
}

// FromImprovePhase は improve の段の結果を変換する。
func FromImprovePhase(items []core.ImproveItem, notStarted []core.NotStarted) ImprovePhase {
	out := make([]ImproveItem, 0, len(items))
	for _, it := range items {
		out = append(out, ImproveItem{
			Created: append([]string{}, it.Created...),
			Linked:  append([]string{}, it.Linked...),
			Result:  string(it.Result),
			RunID:   it.RunID,
		})
	}
	return ImprovePhase{Items: out, NotStarted: phaseNotStarted(notStarted), Phase: string(core.CyclePhaseImprove), Skipped: false}
}

// FromReleasePhase は release の段の結果を変換する。
func FromReleasePhase(skipped bool, items []core.ReleaseExecItem, notStarted []core.NotStarted, tidied []core.ReleaseTidyItem) ReleasePhase {
	outItems := make([]ReleaseItem, 0, len(items))
	for _, it := range items {
		ri := ReleaseItem{
			ApprovedHead:        strOrNil(it.ApprovedHead),
			ChallengeID:         it.ChallengeID,
			ConsecutiveFailures: it.ConsecutiveFailures,
			MergeCommit:         strOrNil(it.MergeCommit),
			ObservedHead:        strOrNil(it.ObservedHead),
			OperationID:         it.OperationID,
			Result:              string(it.Result),
			Route:               strOrNil(it.Route),
		}
		outItems = append(outItems, ri)
	}
	outTidied := make([]ReleaseTidied, 0, len(tidied))
	for _, t := range tidied {
		outTidied = append(outTidied, ReleaseTidied{
			Action:         string(t.Action),
			ChallengeID:    t.ChallengeID,
			ClosedReason:   strOrNil(string(t.ClosedReason)),
			NewOperationID: strOrNil(t.NewOperationID),
			OperationID:    t.OperationID,
			ReopenReason:   strOrNil(string(t.ReopenReason)),
			WaitReason:     strOrNil(t.WaitReason),
			CancelNote:     strOrNil(t.CancelNote),
		})
	}
	outNS := make([]ReleaseNotStarted, 0, len(notStarted))
	for _, it := range notStarted {
		outNS = append(outNS, ReleaseNotStarted{ChallengeID: it.ChallengeID, Detail: it.Detail, OperationID: it.OperationID, Reason: string(it.Reason)})
	}
	return ReleasePhase{Items: outItems, NotStarted: outNS, Phase: string(core.CyclePhaseRelease), Skipped: skipped, Tidied: outTidied}
}

// FromCyclePhase は cycle の段 1 つを phases の要素へ変換する。
func FromCyclePhase(p core.CyclePhaseResult) any {
	if p.Phase == core.CyclePhaseRelease {
		return FromReleasePhase(p.Skipped, p.ReleaseItems, p.NotStarted, p.ReleaseTidied)
	}
	if p.Phase == core.CyclePhaseBackup && p.Backup != nil {
		return FromBackupPhase(*p.Backup)
	}
	if p.Phase == core.CyclePhaseSupervise {
		return FromSupervisePhase(p)
	}
	if p.Phase == core.CyclePhaseImprove {
		return FromImprovePhase(p.ImproveItems, p.NotStarted)
	}
	if p.Phase == core.CyclePhaseIngest {
		out := IngestPhase{Phase: string(p.Phase), Skipped: p.Skipped}
		if p.Ingest != nil {
			r := FromIngestResult(p.Ingest)
			out.Result = &r
		}
		return out
	}
	res := &core.JudgmentAutoResult{Items: p.Items, NotStarted: p.NotStarted}
	if p.Phase == core.CyclePhaseRun {
		return FromDelegationPhase(p.Skipped, res)
	}
	return FromJudgmentPhase(string(p.Phase), p.Skipped, res)
}

// Cycle は cycle の周の記録。
type Cycle struct {
	BudgetUSD float64 `json:"budget_usd"`
	// EndReason は終わった理由（`settled`・`budget`・`stopped`・`rate_limited`・`stalled`・`error`・`interrupted`）。理由を持たない周は null。
	EndReason *string `json:"end_reason"`
	EndedAt   *string `json:"ended_at"`
	ID        string  `json:"id"`
	Result    string  `json:"result"`
	// Rounds は通した回りの数。
	Rounds int `json:"rounds"`
	// Side は周が受け持った側（plan・exec・retro）。
	Side      string  `json:"side,omitempty"`
	SpentUSD  float64 `json:"spent_usd"`
	StartedAt string  `json:"started_at"`
	Trigger   string  `json:"trigger"`
}

// CycleResponse は `cycle` の成功の形。
// 周を始めなかったとき（進められるものが無い）は、started が false・not_started_reason が理由・cycle が null・phases が空。
type CycleResponse struct {
	// AddedTasks はこの周で足したタスク（課題・題名・出どころ。無ければ []）。周を始めなかったときも []。
	AddedTasks         []AddedTask `json:"added_tasks"`
	ConfigDefaultsUsed []string    `json:"config_defaults_used"`
	// ContinueError は続きのサイクルを始められなかった理由（周の成否は変えない）。エラーが無ければ null。
	ContinueError    *string `json:"continue_error"`
	Cycle            *Cycle  `json:"cycle"`
	NotStartedReason *string `json:"not_started_reason"`
	Phases           []any   `json:"phases"`
	RateLimited      bool    `json:"rate_limited"`
	// Sides は、側を指定せず切り離さない `cycle` だけが出す、側ごとの要素（この起動で回した側の周と段と、すでに走っていて始めなかった側）。
	Sides   *[]CycleSideRun `json:"sides,omitempty"`
	Started bool            `json:"started"`
}

// CycleSideRun は CycleResponse の側ごとの要素。
type CycleSideRun struct {
	// ContinueError は、その側の続きのサイクルを始められなかった理由。エラーが無ければ null（始めなかった側も null）。
	ContinueError *string `json:"continue_error"`
	// Cycle は、この起動で回した側では周（*Cycle）、すでに走っていて始めなかった側では CycleStart（reason が already_running・started が偽）。
	Cycle any `json:"cycle"`
	// Phases は、この起動で回した側だけが持つ段の並び。すでに走っていて始めなかった側では出さない。
	Phases *[]any `json:"phases,omitempty"`
	Side   string `json:"side"`
}

// FromCycleNotStarted は、周を始めなかった（サイクルを回すと進むものが無い）ときの CycleResponse。
func FromCycleNotStarted(defaultsUsed []string, reason string) CycleResponse {
	if defaultsUsed == nil {
		defaultsUsed = []string{}
	}
	return CycleResponse{
		AddedTasks:         []AddedTask{},
		ConfigDefaultsUsed: defaultsUsed,
		NotStartedReason:   &reason,
		Phases:             []any{},
	}
}

// FromCycleRunResult は core.CycleRunResult を CycleResponse へ変換する。
func FromCycleRunResult(res *core.CycleRunResult) CycleResponse {
	c := res.Cycle
	phases := make([]any, 0, len(res.Phases))
	for _, p := range res.Phases {
		phases = append(phases, FromCyclePhase(p))
	}
	var continueError *string
	if res.ContinueErr != nil {
		msg := res.ContinueErr.Error()
		continueError = &msg
	}
	return CycleResponse{
		AddedTasks:         FromAddedTasks(res.AddedTasks),
		ConfigDefaultsUsed: res.ConfigDefaultsUsed,
		ContinueError:      continueError,
		Started:            true,
		Cycle: &Cycle{
			BudgetUSD: c.BudgetUSD,
			EndReason: endReasonPtr(c.EndReason),
			EndedAt:   ts(c.EndedAt),
			ID:        c.ID,
			Result:    string(c.Result),
			Rounds:    c.Rounds,
			Side:      string(c.Side),
			SpentUSD:  c.SpentUSD,
			StartedAt: FormatTimestamp(c.StartedAt),
			Trigger:   c.Trigger,
		},
		Phases:      phases,
		RateLimited: res.RateLimited,
	}
}

// endReasonPtr は終わった理由を JSON の値へ写す（空は null）。
func endReasonPtr(r core.CycleEndReason) *string {
	if r == "" {
		return nil
	}
	v := string(r)
	return &v
}

// SlotCleared は slot clear の slot オブジェクト。
type SlotCleared struct {
	Path   string `json:"path"`
	Repo   string `json:"repo"`
	SlotID string `json:"slot_id"`
	State  string `json:"state"`
}

// SlotResponse は `slot clear` の成功の形。
type SlotResponse struct {
	Slot SlotCleared `json:"slot"`
}

// FromSlot は core.Slot を SlotResponse へ変換する。
func FromSlot(s *core.Slot) SlotResponse {
	return SlotResponse{Slot: SlotCleared{Path: s.Path, Repo: s.Repo, SlotID: s.ID, State: s.State}}
}

// InitResponse は `init` の成功の形。
type InitResponse struct {
	// ClaudeSettingsCreated はワークスペースの Claude Code の設定のファイルを作ったか。
	ClaudeSettingsCreated bool   `json:"claude_settings_created"`
	Created               bool   `json:"created"`
	StorePath             string `json:"store_path"`
	Workspace             string `json:"workspace"`
}

// FromInitResult は core.InitResult を InitResponse へ変換する。
func FromInitResult(r *core.InitResult) InitResponse {
	return InitResponse{ClaudeSettingsCreated: r.ClaudeSettingsCreated, Created: r.Created, StorePath: r.StorePath, Workspace: r.Workspace}
}

// MarkReadResponse は `mark-read` の成功の形。
type MarkReadResponse struct {
	ChallengeID   string         `json:"challenge_id"`
	Changed       bool           `json:"changed"`
	SourceBinding *SourceBinding `json:"source_binding"`
}

// FromMarkReadResult は core.MarkReadResult を変換する。
func FromMarkReadResult(r *core.MarkReadResult) MarkReadResponse {
	return MarkReadResponse{ChallengeID: r.ChallengeID, Changed: r.Changed, SourceBinding: FromSourceBinding(r.SourceBinding)}
}

// BudgetResponse は `budget` の成功の形。review_usd は変えていなければ null。
// limit_usd・limit_reason は `--limit` のときだけ入る上限の額と理由（枠を改める形・理由の記録が無いときは null）。
type BudgetResponse struct {
	Approval    Approval `json:"approval"`
	ChallengeID string   `json:"challenge_id"`
	ImplUSD     float64  `json:"impl_usd"`
	LimitReason *string  `json:"limit_reason"`
	LimitUSD    *float64 `json:"limit_usd"`
	PlanVersion int      `json:"plan_version"`
	ReviewUSD   *float64 `json:"review_usd"`
}

// CycleStarted は、側を指定しないサイクルの切り離した開始（`POST /api/v1/workspaces/{name}/cycle` と `cycle --detach`）の成功の形。
// sides は進むものがある側と走っている側の要素。cycle は sides の実行の側の値（無ければ計画の側の値。どちらも無ければ no_work）。
type CycleStarted struct {
	Cycle CycleStart       `json:"cycle"`
	Sides []CycleSideStart `json:"sides"`
}

// CycleSideStart は CycleStarted の側ごとの要素。
type CycleSideStart struct {
	Cycle CycleStart `json:"cycle"`
	Side  string     `json:"side"`
}

// CycleStart は、操作（承認・回答など）が成立した後にサイクルを始めたかの結果（操作の出力のキー `cycle`）。
// reason は started・already_running・no_work・disabled・unavailable（CYCLE_START_REASON_CODES）。
type CycleStart struct {
	Reason string `json:"reason"`
	// ReleaseOnly は、サイクルは始めずに承認した課題の承認済みの release だけを流そうとしたときだけ出す（承認の後・auto_cycle が偽のとき）。
	ReleaseOnly *ReleaseOnlyStart `json:"release_only,omitempty"`
	// Side は始めようとした側（plan・exec・retro）。操作した課題がどちらの側にも居ないときは出さない。
	Side    string `json:"side,omitempty"`
	Started bool   `json:"started"`
}

// ReleaseOnlyStart は、承認の後に release だけを流す処理（`op exec --challenge`）を起動したかの結果。
type ReleaseOnlyStart struct {
	// ChallengeID は流す対象の課題（"C-<n>"）。
	ChallengeID string `json:"challenge_id"`
	// Error は起動できなかった、または起動の直後に子が失敗した理由（それ以外は出さない）。
	Error   string `json:"error,omitempty"`
	Started bool   `json:"started"`
}

// FromCycleStartReason は理由から CycleStart を作る（started は理由が started のときだけ真）。
func FromCycleStartReason(r core.CycleStartReason) CycleStart {
	return CycleStart{Reason: string(r), Started: r == core.CycleStartStarted}
}

// WithCycle は、操作の出力（最上位がオブジェクトの Body）に、キー `cycle` を足した形。
type WithCycle struct {
	Body  any
	Cycle CycleStart
	// Notice は、画面の操作の応答だけが持つ知らせ（nil なら足さない。CLI の出力は nil のまま）。
	Notice *OperationNotice
}

// MarshalJSON は Body のオブジェクトの末尾に "cycle" を足す（Body が空のオブジェクトなら cycle だけ）。
func (w WithCycle) MarshalJSON() ([]byte, error) {
	body, err := json.Marshal(w.Body)
	if err != nil {
		return nil, err
	}
	if len(body) < 2 || body[0] != '{' || body[len(body)-1] != '}' {
		return nil, fmt.Errorf("view: WithCycle の Body はオブジェクトでなければならない: %T", w.Body)
	}
	cyc, err := json.Marshal(w.Cycle)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, body[:len(body)-1]...)
	if len(body) > 2 {
		out = append(out, ',')
	}
	out = append(out, `"cycle":`...)
	out = append(out, cyc...)
	if w.Notice != nil {
		n, err := json.Marshal(w.Notice)
		if err != nil {
			return nil, err
		}
		out = append(out, `,"notice":`...)
		out = append(out, n...)
	}
	return append(out, '}'), nil
}

// CycleWatching は running.watching[] の要素（サイクルが見ている、終わっていない実行 1 件）。
// state は working・verifying・waiting_owner。task_id・title は、タスクに結び付かない実行では課題の値。
type CycleWatching struct {
	ChallengeID  string  `json:"challenge_id"`
	RunStartedAt string  `json:"run_started_at"`
	SpentUSD     float64 `json:"spent_usd"`
	State        string  `json:"state"`
	TaskID       *string `json:"task_id"`
	Title        string  `json:"title"`
}

// CycleRunning は走っているサイクルの様子（`running`）。
type CycleRunning struct {
	ActiveRuns int `json:"active_runs"`
	// BudgetUSD は次の起動の判定に使うサイクル 1 回の上限（shared_budget.limit_usd と同じ額）。宣言を読めないときは null。
	BudgetUSD *float64 `json:"budget_usd"`
	// MaxParallelRuns は宣言の同時に動かす数。宣言を読めないときは null（理由は settings_error）。
	MaxParallelRuns *int `json:"max_parallel_runs"`
	Rounds          int  `json:"rounds"`
	// SettingsError は宣言を読めない理由。読めるときは出さない。
	SettingsError string          `json:"settings_error,omitempty"`
	SpentUSD      float64         `json:"spent_usd"`
	StartedAt     string          `json:"started_at"`
	StopRequested bool            `json:"stop_requested"`
	Trigger       string          `json:"trigger"`
	Watching      []CycleWatching `json:"watching"`
}

// CycleScopeWait は対象の課題と範囲外の依存先の組。
type CycleScopeWait struct {
	ChallengeID  string `json:"challenge_id"`
	DependencyID string `json:"dependency_id"`
}

// CycleScope は保存済みの絞り込み設定と実効範囲。
type CycleScope struct {
	Descendants []string         `json:"descendants"`
	Missing     []string         `json:"missing"`
	Selected    []string         `json:"selected"`
	Waiting     []CycleScopeWait `json:"waiting"`
}

// CycleScopeRequest は選択の全置換または明示的な解除。
type CycleScopeRequest struct {
	Clear    bool     `json:"clear"`
	Selected []string `json:"selected"`
}

// FromCycleScope は core の絞り込み情報を JSON の形にする。
func FromCycleScope(s *core.CycleScope) *CycleScope {
	if s == nil {
		return nil
	}
	out := &CycleScope{Selected: s.Selected, Descendants: s.Descendants, Missing: s.Missing, Waiting: []CycleScopeWait{}}
	for _, w := range s.Waiting {
		out.Waiting = append(out.Waiting, CycleScopeWait{ChallengeID: w.ChallengeID, DependencyID: w.DependencyID})
	}
	return out
}

// CycleStatus は `GET /api/v1/workspaces/{name}/cycle` と `flywheel cycle status --json` の形。
// state は idle・running・stale。running は走っているサイクルの様子（走っていなければ null）、
// last_end_reason は最後に終わったサイクルの終わった理由（無ければ null）。running は複数の側が走っていれば、実行の側・計画の側・振り返りの側の順で最初の値。
// sides は計画の側・実行の側・振り返りの側の順の 3 要素。
type CycleStatus struct {
	LastEndReason *string           `json:"last_end_reason"`
	LastEndedAt   *string           `json:"last_ended_at"`
	LastResult    *string           `json:"last_result"`
	LastStartedAt *string           `json:"last_started_at"`
	Running       *CycleRunning     `json:"running"`
	Scope         *CycleScope       `json:"scope,omitempty"`
	SharedBudget  CycleSharedBudget `json:"shared_budget"`
	Sides         []CycleSideState  `json:"sides"`
	State         string            `json:"state"`
}

// CycleSideState は CycleStatus の側 1 つの状況（side は plan・exec・retro）。state はその側の排他だけで決まる。
// last_spent_usd はその側の最後に終わった周の使った額（終わった周が無ければ 0）。
type CycleSideState struct {
	LastEndReason *string       `json:"last_end_reason"`
	LastEndedAt   *string       `json:"last_ended_at"`
	LastResult    *string       `json:"last_result"`
	LastSpentUSD  float64       `json:"last_spent_usd"`
	LastStartedAt *string       `json:"last_started_at"`
	Running       *CycleRunning `json:"running"`
	Side          string        `json:"side"`
	State         string        `json:"state"`
}

// CycleSharedBudget は 3 つの側で共有する費用の上限の様子。limit_usd は宣言が読めなければ null、halted_by は
// いま効いている止まりの印の理由（無ければ null）。
type CycleSharedBudget struct {
	HaltedBy    *string  `json:"halted_by"`
	LimitUSD    *float64 `json:"limit_usd"`
	ReservedUSD float64  `json:"reserved_usd"`
	SpentUSD    float64  `json:"spent_usd"`
}

// FromCycleStatus は core.CycleStatus を CycleStatus へ変換する。
func FromCycleStatus(s *core.CycleStatus) CycleStatus {
	b := s.SharedBudget
	out := CycleStatus{
		Scope: FromCycleScope(s.Scope), State: string(s.State), Running: fromRunningCycle(s.Running), Sides: []CycleSideState{},
		SharedBudget: CycleSharedBudget{HaltedBy: strOrNil(string(b.HaltedBy)), LimitUSD: b.LimitUSD, ReservedUSD: b.ReservedUSD, SpentUSD: b.SpentUSD},
	}
	out.LastStartedAt, out.LastEndedAt, out.LastResult, out.LastEndReason = fromCycleLastValues(s.CycleLastValues)
	for _, side := range s.Sides {
		v := CycleSideState{Side: string(side.Side), State: string(side.State), Running: fromRunningCycle(side.Running), LastSpentUSD: side.LastSpentUSD}
		v.LastStartedAt, v.LastEndedAt, v.LastResult, v.LastEndReason = fromCycleLastValues(side.CycleLastValues)
		out.Sides = append(out.Sides, v)
	}
	return out
}

func fromCycleLastValues(v core.CycleLastValues) (startedAt, endedAt, result, endReason *string) {
	if v.LastResult != nil {
		r := string(*v.LastResult)
		result = &r
	}
	if v.LastEndReason != nil {
		r := string(*v.LastEndReason)
		endReason = &r
	}
	return ts(v.LastStartedAt), ts(v.LastEndedAt), result, endReason
}

func fromRunningCycle(r *core.RunningCycle) *CycleRunning {
	if r == nil {
		return nil
	}
	run := &CycleRunning{
		ActiveRuns: r.ActiveRuns, BudgetUSD: r.BudgetUSD, Rounds: r.Rounds, SettingsError: r.SettingsError,
		SpentUSD: r.SpentUSD, StartedAt: FormatTimestamp(r.StartedAt), StopRequested: r.StopRequested, Trigger: r.Trigger,
		Watching: []CycleWatching{},
	}
	if r.SettingsError == "" {
		limit := r.MaxParallelRuns
		run.MaxParallelRuns = &limit
	}
	for _, w := range r.Watching {
		run.Watching = append(run.Watching, CycleWatching{
			ChallengeID: w.ChallengeID, RunStartedAt: FormatTimestamp(w.RunStartedAt), SpentUSD: w.SpentUSD,
			State: string(w.State), TaskID: strOrNil(w.TaskID), Title: w.Title,
		})
	}
	return run
}

// CycleStop は `flywheel cycle stop --json` の形。requested は止める指示を書いたか（走っているサイクルが無ければ false）。
type CycleStop struct {
	CycleID   *string `json:"cycle_id"`
	Requested bool    `json:"requested"`
}

// FromCycleStopResult は core.CycleStopResult を CycleStop へ変換する。
func FromCycleStopResult(r *core.CycleStopResult) CycleStop {
	return CycleStop{CycleID: strOrNil(r.CycleID), Requested: r.Requested}
}

// ExportBody は `export` の成功の形の中身（書き出したファイルの絶対パスとスキーマの版）。
type ExportBody struct {
	Path          string `json:"path"`
	SchemaVersion int    `json:"schema_version"`
}

// ExportResponse は `export` の成功の形。
type ExportResponse struct {
	Export ExportBody `json:"export"`
}

// FromExportResult は core.ExportResult を ExportResponse へ変換する。
func FromExportResult(r *core.ExportResult) ExportResponse {
	return ExportResponse{Export: ExportBody{Path: r.Path, SchemaVersion: r.SchemaVersion}}
}

// ImportBody は `import` の成功の形の中身（読み込んだファイルの絶対パスとスキーマの版）。
type ImportBody struct {
	Path          string `json:"path"`
	SchemaVersion int    `json:"schema_version"`
}

// ImportResponse は `import` の成功の形。
type ImportResponse struct {
	Import ImportBody `json:"import"`
}

// FromImportResult は core.ImportResult を ImportResponse へ変換する。
func FromImportResult(r *core.ImportResult) ImportResponse {
	return ImportResponse{Import: ImportBody{Path: r.Path, SchemaVersion: r.SchemaVersion}}
}
