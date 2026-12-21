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
// 承認は計画の承認と、完了確認（T13。課題の未承認の release を同時に承認する）。差し戻し（計画の却下・完了の差し戻し）は reject.go。
// 予算の増額・不可逆操作の単独の承認と差し戻しのエンドポイントは置かない（ルートが無いので 404）。経路 ui で受けられる
// 操作の範囲の強制は core（登録簿）が持ち、ここでは再実装しない。

// maxApproveBody は承認の要求本文の上限（本文は {"version": N} と release ごとの head だけ）。
const maxApproveBody = 16 << 10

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
		var (
			p  *core.ApprovalPreview
			ws string
		)
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) (err error) {
			p, err = st.PrepareApprovalFor(ctx, r.PathValue("id"), agentDeclOrNil(st))
			ws = st.Workspace()
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		rel, err := decideUIReleases(ctx, ws, p, heads())
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromApprovalPreview(p, rel.decisions))
	}
}

// approveBody は承認の要求本文。release_heads は完了確認で ① が示した release ごとの head
// （ApprovalRelease.head_sha。取れなかった release は null か省略）で、② は押した時点の head と照らす（楽観的照合）。
type approveBody struct {
	version      int
	releaseHeads map[string]*string
	// holdRelease は main マージを承認せずに完了だけを承認する印（T14。CLI の approve --hold-release と同じ）。
	holdRelease bool
	// provisionalIDs は ① の要約（provisional_ids）が見せた、人が承認すると認めたことになる見てほしいものの ID の組（省略は空の組）。
	provisionalIDs []string
}

// decodeApproveBody は本文が {"version": <整数>, "release_heads": {<OP-ID>: <head か null>}, "hold_release": <真偽>, "provisional_ids": [<PD-ID>…]}
// （release_heads・hold_release・provisional_ids は省略可）だけであることを厳密に検査する。
func decodeApproveBody(r *http.Request) (approveBody, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxApproveBody))
	if err != nil {
		return approveBody{}, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var body struct {
		Version      *int               `json:"version"`
		ReleaseHeads map[string]*string `json:"release_heads"`
		HoldRelease  bool               `json:"hold_release"`
		// ProvisionalIDs は文字列の配列でなければ復号で断る（null・省略は空の組）。
		ProvisionalIDs []string `json:"provisional_ids"`
	}
	if err := dec.Decode(&body); err != nil || body.Version == nil {
		return approveBody{}, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // 本文の後ろに続きがある
		return approveBody{}, false
	}
	return approveBody{version: *body.Version, releaseHeads: body.ReleaseHeads, holdRelease: body.HoldRelease, provisionalIDs: body.ProvisionalIDs}, true
}

// approveHandler は POST …/challenges/{id}/approve。計画の承認待ちなら計画の承認、完了確認待ちなら
// T13 の完了確認（同時に release を承認する）を行う。成立した後に、CLI の承認と同じ決まりでサイクルを始め（きっかけは approve）、応答に cycle を足す。
func approveHandler(fleet *Fleet, checks *checkCache, cfg eventsConfig, start CycleStarter, newSource func() core.UpstreamCheckSource) http.HandlerFunc {
	now := cfg.now
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, CodeNotFound, "not found")
			return
		}
		body, ok := decodeApproveBody(r)
		if !ok {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, `本文は {"version": <整数>, "release_heads": {<OP-ID>: <head か null>}, "hold_release": <真偽>, "provisional_ids": [<PD-ID>…]} だけを受け付ける`)
			return
		}
		version := body.version
		ctx := r.Context()
		id := r.PathValue("id")
		var (
			d    *core.ChallengeDetail
			runs *core.CardRuns
			tree *core.TreeChallenge
			read *cardRead
			dec  approveDecision
			path string
			np   noticeProbe
		)
		at := now() // カード・ツリー・タスクの稼働は同じ時刻の基準で導く
		// 完了確認と同時に承認する release の head は、ストアの借りを返してから取る（head は承認の根拠なので保持を通さない）。
		var (
			pre *core.ApprovalPreview
			ws  string
		)
		if err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) (err error) {
			pre, err = st.PrepareApproval(ctx, id)
			ws = st.Workspace()
			return err
		}); err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		// 計画にまだ入っていない直しが残る課題の完了は承認できない。gh の取得と head の照合より先に断る（差し戻せば計画を作り直せる）。
		if err := pre.CheckApprovable(); err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		rel, err := decideUIReleases(ctx, ws, pre, newSource())
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		// main マージを保留して完了だけを承認する印は、完了確認待ちにだけ付けられる。release は承認しないので、
		// ① の head との照合も要らない。
		if body.holdRelease {
			if pre.Kind != core.ApprovalKindCompletion {
				writeError(w, http.StatusBadRequest, CodeValidationFailed, "hold_release は完了確認待ちの課題にだけ付けられる")
				return
			}
			rel.hold = true
		}
		// ① で人が見た head と押した時点の head が食い違えば、承認せずに 409 で拒む（画面は ① を取り直す）。
		if pre.Kind == core.ApprovalKindCompletion && !body.holdRelease && !releaseHeadsMatch(rel.decisions, body.releaseHeads) {
			writeError(w, http.StatusConflict, CodeConflict, "main マージの PR の head が要約を読んだ後に変わりました。要約を読み直してください")
			return
		}
		err = readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) error {
			var err error
			d, runs, tree, read, err = approveAndRead(ctx, st, id, version, body.provisionalIDs, rel, at, cfg)
			if err != nil {
				return err
			}
			// 承認が成立した後（本人確認と版の検査を通った後）にだけ、CLI と同じ決まりでサイクルを始める（auto_cycle が偽なら、
			// 承認した課題に承認済みで未実行の release があるときだけ、その課題の release だけを流す）。
			dec, path = decideApproveStart(ctx, st, id, false), st.Workspace()
			np = probeNotice(ctx, st, id, core.CycleTriggerApprove, false)
			if pre.Kind == core.ApprovalKindPlan {
				np.proposal, _ = st.IsProposalChallenge(ctx, id)
			}
			return nil
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		// 子の起動と合図の待ちは、ワークスペースの借りを返した後に行う（借りを持ったまま待たない）。
		cyc := startApproveDecision(path, dec, start, cfg.startRelease)
		ov := read.resolveAwait(ctx, r.PathValue("name"), checks)
		runs.ApplyTaskActivities(d.Tasks, at)
		in := noticeInput{op: noticePlanApprove, probe: np, cycle: cyc}
		switch {
		case pre.Kind == core.ApprovalKindCompletion && body.holdRelease:
			in.op = noticeCompletionHold
		case pre.Kind == core.ApprovalKindCompletion:
			in.op = noticeCompletionApprove
			in.releaseApproved = releaseApprovedIn(rel)
		case np.proposal:
			in.op = noticeProposalAdopt
		}
		notice := buildNotice(in)
		writeJSON(w, http.StatusOK, view.WithCycle{Body: view.FromApprovedChallengeDetailCard(d, runs.Derive(d.Challenge, ov, at), tree), Cycle: cyc, Notice: &notice})
	}
}

// approveAndRead は状態から承認の種類を決めて承認し、承認後の課題の全体像を読む。
// 種類の判定（①）で状態が対象外なら、版の違いより先に invalid_transition で拒否する。
// 状況（Overview）は承認の確定の後に 1 回だけ組み立てる。承認が確定した後の課題のツリーの読み直しが失敗しても、
// 承認は通っているのでエラーにせず、ツリーだけを nil にして返す（失敗はログに残す。画面は次の読み直しでツリーを出す）。
func approveAndRead(ctx context.Context, st *core.Store, id string, version int, provisionalIDs []string, rel uiReleases, now time.Time, cfg eventsConfig) (*core.ChallengeDetail, *core.CardRuns, *core.TreeChallenge, *cardRead, error) {
	preview, err := st.PrepareApproval(ctx, id)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	att, err := core.Verify(core.ChannelUI, noneVerifier{}, "", preview.ChallengeID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	// 完了確認は T13。同じ操作で課題の未承認の release を承認する（判定で外した release は未承認のまま残す）。
	// 宣言が release の承認を許さないときは本番反映の保留つき（T14）にする。
	req := core.ApprovalRequest{
		ChallengeID:     preview.ChallengeID,
		ExpectedVersion: version,
		Decision:        core.ApprovalDecisionApproved,
		Agent:           agentDeclOrNil(st),
		// ① が見せた見てほしいものの組。② の時点の組と違えば core が conflict で断る（完了の承認以外では使われない）。
		ProvisionalIDs: provisionalIDs,
	}
	if preview.Kind == core.ApprovalKindCompletion {
		if rel.hold {
			req.HoldRelease = true
		} else {
			req.ReleaseHeads, req.ExcludedReleaseIDs, req.HeadSources = core.ReleaseHeadsOf(rel.decisions), core.ExcludedReleaseIDsOf(rel.decisions), rel.sources
		}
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

// uiReleases は画面の完了確認で同時に承認する release の判定（① の要約と ② の承認で同じものを使う）。
type uiReleases struct {
	// decisions は release ごとの判定（core.DecideCompletionReleases。CLI の approve と同じ規則）。
	decisions []core.ReleaseDecision
	// hold は宣言の chat_approvable_operations が release を含まない（読めないを含む）ので、本番反映の保留つきで承認すること。
	hold    bool
	sources core.ReleaseHeadSources
}

// decideUIReleases は完了確認待ちの課題について、release ごとの判定を core で行う。宣言が release の承認を
// 許さなければ全部を外し、保留つきにする。完了確認待ち以外は空。
func decideUIReleases(ctx context.Context, ws string, p *core.ApprovalPreview, src core.UpstreamCheckSource) (uiReleases, error) {
	var out uiReleases
	if p.Kind != core.ApprovalKindCompletion {
		return out, nil
	}
	out.sources.Checks = src
	if cmp, ok := src.(core.UpstreamCompareSource); ok {
		out.sources.Compare = cmp
	}
	ds, err := core.DecideCompletionReleases(ctx, ws, out.sources, p)
	if err != nil {
		return out, err
	}
	approvable, err := core.UIReleaseApprovable(ws)
	if err != nil || !approvable {
		// 宣言を読めないときも、release を承認しない側に倒す（core も保留を外した承認を断る）。
		out.hold = true
		ds = core.ExcludeAllReleases(ds, core.ReleaseExcludeUINotApprovable)
	}
	out.decisions = ds
	return out, nil
}

// releaseApprovedIn は、完了の承認で main マージも同時に承認したか（外した release だけ・保留つきは偽）。
func releaseApprovedIn(rel uiReleases) bool {
	if rel.hold {
		return false
	}
	for _, d := range rel.decisions {
		if d.Reason == "" {
			return true
		}
	}
	return false
}

// releaseHeadsMatch は、② の判定が ① の要約が示したものと同じかを返す。要求本文（seen。省略は null）は、① で
// 同時に承認されると示した release にはその head を、承認されないと示した release には null を持つ。② で同時に
// 承認する release はその head と、外す release（保留つきを含む）は null と一致し、本文に知らない release が無いこと。
// これで ① と ② の間に head が動いた場合も、同じ head のまま判定（外す・入れる・保留）が変わった場合も断る。
func releaseHeadsMatch(ds []core.ReleaseDecision, seen map[string]*string) bool {
	known := make(map[string]bool, len(ds))
	for _, d := range ds {
		known[d.Op.ID] = true
		var got, want string
		if h := seen[d.Op.ID]; h != nil {
			got = *h
		}
		if d.Reason == "" {
			want = d.Head
		}
		if got != want {
			return false
		}
	}
	for id := range seen {
		if !known[id] {
			return false
		}
	}
	return true
}
