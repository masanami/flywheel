package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは承認の API（docs/features/m4-ui-server.md §IF / API「書き込みの API」）。
// 置くのは計画の承認と、完了の承認（T13。課題の未承認の release を同時に承認する）だけで、差し戻し・回答・予算の増額・
// 不可逆操作の単独の承認のエンドポイントは置かない（ルートが無いので 404）。経路 ui で受けられる
// 操作の範囲の強制は core（登録簿）が持ち、ここでは再実装しない。

// maxApproveBody は承認の要求本文の上限（本文は {"version": N} だけ）。
const maxApproveBody = 4 << 10

// noneVerifier は方式 none の Verifier。確認の入力を求めず、actor は CLI と同じ規則で解決する。
type noneVerifier struct{}

func (noneVerifier) Method() core.Verification { return core.VerificationNone }

func (noneVerifier) Evidence() core.RelayEvidence { return core.RelayEvidence{} }

func (noneVerifier) Confirm(string, string) (string, error) { return core.CurrentActor() }

// approvalSummaryHandler は GET …/challenges/{id}/approval。release の PR の head の取得は、
// ストアの読み取りの借りを返してから行う（status と同じ）。head は承認の根拠なので、
// status のチェックのような保持（TTL）を通さずに毎回取る。
func approvalSummaryHandler(fleet *Fleet, heads func() core.UpstreamCheckSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		ctx := r.Context()
		var p *core.ApprovalPreview
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) (err error) {
			p, err = st.PrepareApprovalFor(ctx, r.PathValue("id"), agentDeclOrNil(st))
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		hs := core.ResolveReleaseHeads(ctx, p.PendingReleases, heads())
		writeJSON(w, http.StatusOK, view.FromApprovalPreview(p, hs))
	}
}

// decodeApproveBody は本文が {"version": <整数>} だけであることを厳密に検査する。
func decodeApproveBody(r *http.Request) (int, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxApproveBody))
	if err != nil {
		return 0, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var body struct {
		Version *int `json:"version"`
	}
	if err := dec.Decode(&body); err != nil || body.Version == nil {
		return 0, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // 本文の後ろに続きがある
		return 0, false
	}
	return *body.Version, true
}

// approveHandler は POST …/challenges/{id}/approve。計画承認待ちなら計画の承認、完了確認待ちなら
// T13 の完了の承認（同時に release を承認する）を行う。成立した後に、CLI の承認と同じ決まりでサイクルを始め（きっかけは approve）、応答に cycle を足す。
func approveHandler(fleet *Fleet, checks *checkCache, cfg eventsConfig, start CycleStarter, newSource func() core.UpstreamCheckSource) http.HandlerFunc {
	now := cfg.now
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		version, ok := decodeApproveBody(r)
		if !ok {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"version": <整数>} だけを受け付ける`)
			return
		}
		ctx := r.Context()
		id := r.PathValue("id")
		var (
			d    *core.ChallengeDetail
			runs *core.CardRuns
			tree *core.TreeChallenge
			read *cardRead
			cyc  core.CycleStartReason
			path string
		)
		at := now() // カード・ツリー・タスクの稼働は同じ時刻の基準で導く
		// 完了の承認と同時に承認する release の head は、ストアの借りを返してから取る（head は承認の根拠なので保持を通さない）。
		var pre *core.ApprovalPreview
		if err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) (err error) {
			pre, err = st.PrepareApproval(ctx, id)
			return err
		}); err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		var rel releaseApproval
		if pre.Kind == core.ApprovalKindCompletion {
			rel = resolveReleaseApproval(ctx, pre, newSource())
		}
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) error {
			var err error
			d, runs, tree, read, err = approveAndRead(ctx, st, id, version, rel, at, cfg)
			if err != nil {
				return err
			}
			// 承認が成立した後（本人確認と版の検査を通った後）にだけ、CLI と同じ決まりでサイクルを始める。
			cyc, path = decideCycleStart(ctx, st, false), st.Workspace()
			return nil
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		// 子の起動と合図の待ちは、ワークスペースの借りを返した後に行う（借りを持ったまま待たない）。
		if cyc == core.CycleStartStarted {
			cyc = startDecidedCycle(path, core.CycleTriggerApprove, start)
		}
		ov := read.resolve(ctx, checks)
		runs.ApplyTaskActivities(d.Tasks, at)
		writeJSON(w, http.StatusOK, view.WithCycle{Body: view.FromApprovedChallengeDetailCard(d, runs.Derive(d.Challenge, ov, at), tree), Cycle: view.FromCycleStartReason(cyc)})
	}
}

// approveAndRead は状態から承認の種類を決めて承認し、承認後の課題の全体像を読む。
// 種類の判定（①）で状態が対象外なら、版の違いより先に invalid_transition で拒否する。
// 状況（Overview）は承認の確定の後に 1 回だけ組み立てる。承認が確定した後の課題のツリーの読み直しが失敗しても、
// 承認は通っているのでエラーにせず、ツリーだけを nil にして返す（失敗はログに残す。画面は次の読み直しでツリーを出す）。
func approveAndRead(ctx context.Context, st *core.Store, id string, version int, rel releaseApproval, now time.Time, cfg eventsConfig) (*core.ChallengeDetail, *core.CardRuns, *core.TreeChallenge, *cardRead, error) {
	preview, err := st.PrepareApproval(ctx, id)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", preview.ChallengeID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	// 完了の承認は T13。同じ操作で課題の未承認の release を承認する（head を取れなかった release は外し、未承認のまま残す）。
	req := core.ApprovalRequest{
		ChallengeID:     preview.ChallengeID,
		ExpectedVersion: version,
		Decision:        core.ApprovalDecisionApproved,
		Agent:           agentDeclOrNil(st),
	}
	if preview.Kind == core.ApprovalKindCompletion {
		req.ReleaseHeads, req.ExcludedReleaseIDs, req.HeadSources = rel.heads, rel.excluded, rel.sources
	}
	_, _, err = st.ExecuteApproval(ctx, req, att)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	d, err := st.GetChallengeWithoutReap(ctx, preview.ChallengeID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	runs, err := st.LoadCardRuns(ctx, d.Challenge)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	ov, err := cfg.overview(ctx, st)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	tree, err := cfg.treeNode(ctx, st, d.ID, now, ov)
	if err != nil {
		cfg.logFn()("approve %s: 承認は確定したが、課題のツリーの読み直しに失敗した（応答の tree は null）: %v", d.ID, err)
		tree = nil
	}
	read, err := loadCardCandidates(ctx, st, ov)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return d, runs, tree, read, nil
}

// releaseApproval は完了の承認と同時に承認する release の入力（① で取った head・外した release・core が head を評価する口）。
type releaseApproval struct {
	heads    []core.ReleaseHead
	excluded []string
	sources  core.ReleaseHeadSources
}

// resolveReleaseApproval は未承認の release ごとに PR の head を取り、取れたものを承認する組にし、
// 外すものは下の条件で外して未承認のまま残す。
func resolveReleaseApproval(ctx context.Context, pre *core.ApprovalPreview, src core.UpstreamCheckSource) releaseApproval {
	var out releaseApproval
	out.sources.Checks = src
	if cmp, ok := src.(core.UpstreamCompareSource); ok {
		out.sources.Compare = cmp
	}
	for _, h := range core.ResolveReleaseHeads(ctx, pre.PendingReleases, src) {
		// head を取れない・承認を取り消した release（merged_unapproved）・検証の head と異なる head の release は、
		// 画面では承認の対象にせず未承認のまま残す（取り込みだけかの判定は CLI の承認で行う）。
		if v, ok := pre.VerifiedHeadSHAs[h.Operation.ID]; h.HeadSHA == nil || pre.ReapprovalForbidden[h.Operation.ID] || (ok && v != *h.HeadSHA) {
			out.excluded = append(out.excluded, h.Operation.ID)
			continue
		}
		out.heads = append(out.heads, h)
	}
	return out
}
