package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは閲覧の API（docs/features/m4-ui-server.md §IF / API「閲覧の API」）。
// どれもストアへ書かない（中断した run を回収する経路は使わない）。

// getOnly は GET 以外を 404 で拒否する。
func getOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
		return false
	}
	return true
}

// withStore は {name} のワークスペースのストアを借りて h を呼ぶ。借りられなければ
// その理由のエラーを返す。
func withStore(fleet *Fleet, h func(w http.ResponseWriter, r *http.Request, st *core.Store)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		st, release, le := fleet.Acquire(r.Context(), r.PathValue("name"))
		if le != nil {
			writeError(w, le.Status, le.Code, le.Message)
			return
		}
		defer release()
		h(w, r, st)
	}
}

// cardRead は、ストアの読み取りの借りを持つ間に読むもの（gh の取得は含まない）。
type cardRead struct {
	ov    *core.Overview
	cands []core.WaitingExternalCandidate
}

// readForCards は name のストアを借りて fn を呼び、fn が返したら借りを返す。
func readForCards(ctx context.Context, fleet *Fleet, name string, fn func(st *core.Store) error) error {
	st, release, le := fleet.Acquire(ctx, name)
	if le != nil {
		return le
	}
	defer release()
	return fn(st)
}

// loadCardRunsFor は課題ごとにカードに要る実行を読む。要求が取り消されたら、残りの課題は読み始めない。
func loadCardRunsFor(ctx context.Context, cs []core.Challenge, load func(context.Context, core.Challenge) (*core.CardRuns, error)) ([]*core.CardRuns, error) {
	runs := make([]*core.CardRuns, 0, len(cs))
	for _, c := range cs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cr, err := load(ctx, c)
		if err != nil {
			return nil, err
		}
		runs = append(runs, cr)
	}
	return runs, nil
}

// loadCardOverview は status と同じ規則の Overview を読む。借りを持つのは基本の Overview と
// waiting_external の候補の導出の間だけで、gh によるチェックの取得は借りを返してから行う
// （遅い gh が状態更新の Lock を待たせないように）。
func loadCardOverview(ctx context.Context, st *core.Store) (*cardRead, error) {
	ov, err := baseOverview(ctx, st)
	if err != nil {
		return nil, err
	}
	return loadCardCandidates(ctx, st, ov)
}

// loadCardCandidates は組み立て済みの Overview ov に、waiting_external の候補を添える（Overview は組み立て直さない）。
func loadCardCandidates(ctx context.Context, st *core.Store, ov *core.Overview) (*cardRead, error) {
	cands, err := st.WaitingExternalCandidates(ctx)
	if err != nil {
		return nil, err
	}
	return &cardRead{ov: ov, cands: cands}, nil
}

// resolve は一覧用: 持っている結果ですぐ返し、GitHub へは裏で聞く。
func (c *cardRead) resolve(ctx context.Context, name string, checks *checkCache) *core.Overview {
	checks.prefetch(name, c.cands)
	c.ov.WaitingExternal = core.ResolveWaitingExternal(ctx, c.cands, checks.background(name))
	return c.ov
}

// resolveAwait は課題の詳細用: 60 秒以内の結果か、裏の問い合わせの結果を使い、無ければ要求の中で聞く。
func (c *cardRead) resolveAwait(ctx context.Context, name string, checks *checkCache) *core.Overview {
	c.ov.WaitingExternal = core.ResolveWaitingExternal(ctx, c.cands, checks.request(name))
	return c.ov
}

// writeLookupOrCoreError は借りられなかった（*LookupError）か、core のエラーかに応じて書く。
func writeLookupOrCoreError(w http.ResponseWriter, err error) {
	var le *LookupError
	if errors.As(err, &le) {
		writeError(w, le.Status, le.Code, le.Message)
		return
	}
	writeCoreError(w, err)
}

// agentDeclOrNil はワークスペースのエージェントの宣言を読む（読めなければ nil。宣言を読めなくても動かす）。
func agentDeclOrNil(st *core.Store) *core.AgentDeclaration {
	decl, err := core.LoadAgentDeclaration(st.Workspace())
	if err != nil {
		return nil
	}
	return decl
}

// baseOverview は waiting_external を入れない Overview（宣言を読めなくても動かす。CLI の status と同じ）。
func baseOverview(ctx context.Context, st *core.Store) (*core.Overview, error) {
	return st.GetOverviewFor(ctx, agentDeclOrNil(st))
}

func challengesHandler(fleet *Fleet, checks *checkCache, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		ctx := r.Context()
		opt := core.ListOptions{}
		if v := r.URL.Query().Get("status"); v != "" {
			opt.Status = &v
		}
		var cs []core.Challenge
		var runs []*core.CardRuns
		var read *cardRead
		var goals map[string][]core.Goal
		var issues map[string]int
		// ストアを読むのは 1 回の借りの中だけ（1 つの一貫した読み取り）。gh の取得は借りを返してから行う。
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) (err error) {
			if cs, err = st.ListChallenges(ctx, opt); err != nil {
				return err
			}
			if runs, err = loadCardRunsFor(ctx, cs, st.LoadCardRuns); err != nil {
				return err
			}
			if goals, err = st.ListChallengeGoals(ctx); err != nil {
				return err
			}
			if issues, err = st.ListIssueNumbers(ctx); err != nil {
				return err
			}
			read, err = loadCardOverview(ctx, st)
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		ov := read.resolve(ctx, r.PathValue("name"), checks)
		t := now()
		out := view.ListCardResponse{Challenges: make([]view.ChallengeCard, 0, len(cs))}
		for i, c := range cs {
			var issue *int
			if n, ok := issues[c.ID]; ok {
				issue = &n
			}
			out.Challenges = append(out.Challenges, view.FromChallengeCard(c, runs[i].Derive(c, ov, t), goals[c.ID], issue))
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// treeHandler は GET /api/v1/workspaces/{name}/tree（課題のツリー）。core の記録だけから作り、上流（GitHub）にも
// LLM にも問い合わせず、ストアへ書かない。予算の上限は、ワークスペースの宣言を読んで決める。
func treeHandler(fleet *Fleet, now func() time.Time) http.HandlerFunc {
	return withStore(fleet, func(w http.ResponseWriter, r *http.Request, st *core.Store) {
		t, err := st.ChallengeTree(r.Context(), agentDeclOrNil(st), now())
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromChallengeTree(t))
	})
}

// challengeHandler は GET …/challenges/{id}。状況（Overview）は 1 回の要求で 1 回だけ組み立て、カードとツリーで使い回す。
func challengeHandler(fleet *Fleet, checks *checkCache, cfg eventsConfig) http.HandlerFunc {
	now := cfg.now
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		ctx := r.Context()
		// カード・ツリー・タスクの稼働は同じ時刻の基準で導く。
		at := now()
		var d *core.ChallengeDetail
		var runs *core.CardRuns
		var read *cardRead
		var tree *core.TreeChallenge
		err := readForCards(ctx, fleet, r.PathValue("name"), func(st *core.Store) (err error) {
			if d, err = st.GetChallengeWithoutReap(ctx, r.PathValue("id")); err != nil {
				return err
			}
			if runs, err = st.LoadCardRuns(ctx, d.Challenge); err != nil {
				return err
			}
			ov, err := cfg.overview(ctx, st)
			if err != nil {
				return err
			}
			if tree, err = cfg.treeNode(ctx, st, d.ID, at, ov); err != nil {
				return err
			}
			read, err = loadCardCandidates(ctx, st, ov)
			return err
		})
		if err != nil {
			writeLookupOrCoreError(w, err)
			return
		}
		ov := read.resolveAwait(ctx, r.PathValue("name"), checks)
		runs.ApplyTaskActivities(d.Tasks, at)
		writeJSON(w, http.StatusOK, view.FromChallengeDetailCard(d, runs.Derive(d.Challenge, ov, at), *tree))
	}
}

func runsHandler(fleet *Fleet) http.HandlerFunc {
	return withStore(fleet, func(w http.ResponseWriter, r *http.Request, st *core.Store) {
		opt := core.RunListOptions{}
		if v := r.URL.Query().Get("challenge"); v != "" {
			opt.ChallengeID = &v
		}
		opt.OpenOnly = r.URL.Query().Get("open") == "true"
		if v := r.URL.Query().Get("since"); v != "" {
			since, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeCoreError(w, fmt.Errorf("%w: since must be an RFC3339 timestamp", core.ErrValidation))
				return
			}
			opt.Since = &since
		}
		// 束ねた確認の中身（課題の詳細の observation_groups の 1 要素を開く）。observed_first・observed_last の両方が要る。
		if q := r.URL.Query(); q.Get("observed_first") != "" || q.Get("observed_last") != "" {
			g := core.RunObservationRange{FirstRunID: q.Get("observed_first"), LastRunID: q.Get("observed_last")}
			if v := q.Get("contract_run"); v != "" {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil {
					writeCoreError(w, fmt.Errorf("%w: contract_run must be an integer", core.ErrValidation))
					return
				}
				g.ContractRunID = &n
			}
			if v := q.Get("task"); v != "" {
				g.TaskID = &v
			}
			opt.ObservationGroup = &g
		}
		rs, err := st.ListRunsWithoutReap(r.Context(), opt)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.RunsResponse{Runs: view.FromRuns(rs)})
	})
}

func runReportHandler(fleet *Fleet) http.HandlerFunc {
	return withStore(fleet, func(w http.ResponseWriter, r *http.Request, st *core.Store) {
		rep, err := st.ReadRunReport(r.Context(), r.PathValue("id"))
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, view.FromRunReport(rep))
	})
}

// needsHumanHandler は state が ok の各ワークスペースの status.needs_human を宣言の順に返す。
// 借りる・読むのに失敗したワークスペースは除き、名前を unreadable_workspaces に添える（残りは返す）。
// needs_human は GitHub を見ない（waiting_external を入れない）。
func needsHumanHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		statuses := fleet.Statuses(r.Context())
		out, err := collectNeedsHuman(r.Context(), fleet, statuses)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// collectNeedsHuman は statuses（判定した時点の状態）のうち ok のものを借りて読む。借りるのに失敗したものは、
// 要求が取り消されていればエラーにし、そうでなければ除いて名前を添える。
func collectNeedsHuman(ctx context.Context, fleet *Fleet, statuses []WorkspaceStatus) (view.NeedsHumanResponse, error) {
	out := view.NeedsHumanResponse{Workspaces: []view.WorkspaceNeedsHuman{}, UnreadableWorkspaces: []string{}}
	if err := ctx.Err(); err != nil {
		return view.NeedsHumanResponse{}, err // 状態の確認の途中で取り消された（statuses は途中まで）
	}
	for _, ws := range statuses {
		if ws.State != StateOK {
			continue
		}
		if err := ctx.Err(); err != nil {
			return view.NeedsHumanResponse{}, err // 要求の取り消し。残りのワークスペースは読まない
		}
		st, release, le := fleet.Acquire(ctx, ws.Name)
		if le != nil { // 判定の後に状態が変わった。除いて名前を添える
			if ctx.Err() != nil {
				return view.NeedsHumanResponse{}, ctx.Err() // 要求の取り消し。残りを返す意味が無い
			}
			out.UnreadableWorkspaces = append(out.UnreadableWorkspaces, ws.Name)
			continue
		}
		ov, err := baseOverview(ctx, st)
		release()
		if err != nil {
			if ctx.Err() != nil {
				return view.NeedsHumanResponse{}, err
			}
			out.UnreadableWorkspaces = append(out.UnreadableWorkspaces, ws.Name)
			continue
		}
		out.Workspaces = append(out.Workspaces, view.WorkspaceNeedsHuman{Name: ws.Name, NeedsHuman: view.FromNeedsHuman(ov)})
	}
	return out, nil
}

// questionsHandler は state が ok の全ワークスペースの未回答の保留を、
// raised_at 昇順（同時刻は workspace、次に challenge_id）で返す。借りる・読むのに失敗した
// ワークスペースは除き、名前を unreadable_workspaces に添える。
func questionsHandler(fleet *Fleet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !getOnly(w, r) {
			return
		}
		statuses := fleet.Statuses(r.Context())
		out, err := collectQuestions(r.Context(), fleet, statuses)
		if err != nil {
			writeCoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// collectQuestions は collectNeedsHuman と同じ規則で、ok のワークスペースの未回答の保留を読む。
func collectQuestions(ctx context.Context, fleet *Fleet, statuses []WorkspaceStatus) (view.QuestionsResponse, error) {
	qs := []view.Question{}
	unreadable := []string{}
	if err := ctx.Err(); err != nil {
		return view.QuestionsResponse{}, err
	}
	for _, ws := range statuses {
		if ws.State != StateOK {
			continue
		}
		if err := ctx.Err(); err != nil {
			return view.QuestionsResponse{}, err // 要求の取り消し。残りのワークスペースは読まない
		}
		st, release, le := fleet.Acquire(ctx, ws.Name)
		if le != nil {
			if ctx.Err() != nil {
				return view.QuestionsResponse{}, ctx.Err()
			}
			unreadable = append(unreadable, ws.Name)
			continue
		}
		hs, err := st.ListUnansweredHoldsFor(ctx, agentDeclOrNil(st))
		release()
		if err != nil {
			if ctx.Err() != nil {
				return view.QuestionsResponse{}, err
			}
			unreadable = append(unreadable, ws.Name)
			continue
		}
		for _, h := range hs {
			qs = append(qs, view.FromUnansweredHold(ws.Name, h))
		}
	}
	// raised_at は固定幅の UTC 表記なので文字列の比較が時刻の順になる。
	sort.SliceStable(qs, func(i, j int) bool {
		a, b := qs[i], qs[j]
		if a.RaisedAt != b.RaisedAt {
			return a.RaisedAt < b.RaisedAt
		}
		if a.Workspace != b.Workspace {
			return a.Workspace < b.Workspace
		}
		if len(a.ChallengeID) != len(b.ChallengeID) { // C-9 は C-10 より前
			return len(a.ChallengeID) < len(b.ChallengeID)
		}
		return a.ChallengeID < b.ChallengeID
	})
	return view.QuestionsResponse{Questions: qs, UnreadableWorkspaces: unreadable}, nil
}
