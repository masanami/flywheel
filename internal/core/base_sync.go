package core

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"time"
)

// baseSyncTimeout は手元 1 つの取得と早送りの期限（origin が応答しなくても、判断点を起動する前に周が止まり続けないための上限）。
// 期限切れは failed（detail に理由）。テストが差し替える。
var baseSyncTimeout = 120 * time.Second

// このファイルは、サイクルの始めに、ワークスペースの手元のリポジトリ（worktree のスロットの元のクローン。
// 宣言の slots.base）を origin から取得し、既定ブランチを早送りする規則を持つ。判断点が古い手元を読まないための手当てで、
// どのリポジトリをいつ進めてよいかは core が決め、git の起動（fetch と早送り）は BaseCloneSync の実装
// （internal/adapters/git）が担う。強制しない（reset・force をしない）。判断点には取得の道具を渡さない。

// ActivityActionBaseSync は作業ログ（entity=cycle）の action。周の始めの、手元の取得と早送りの結果（リポジトリごと）を残す。
const ActivityActionBaseSync = "base_sync"

// BaseSyncOutcome は手元 1 つの結果の閉集合。
type BaseSyncOutcome string

// BaseSyncOutcome の 4 値。
const (
	// BaseSyncFastForwarded は既定ブランチを origin の先頭まで早送りした。
	BaseSyncFastForwarded BaseSyncOutcome = "fast_forwarded"
	// BaseSyncUpToDate は、既に origin の既定ブランチに追いついていた。
	BaseSyncUpToDate BaseSyncOutcome = "up_to_date"
	// BaseSyncSkipped は、安全に進められない状態（未コミットの変更・既定ブランチ以外・途中の状態・クローンが無い）のため進めなかった。
	BaseSyncSkipped BaseSyncOutcome = "skipped"
	// BaseSyncFailed は、取得か早送りに失敗した（早送りできない分岐を含む）。
	BaseSyncFailed BaseSyncOutcome = "failed"
)

// BaseCloneSync は手元のリポジトリの取得と早送りの口。実装は internal/adapters/git。どの口も push・reset・force をしない。
type BaseCloneSync interface {
	// FetchOrigin は clone の origin の ref を取得する（作業ツリー・ローカルのブランチは変えない）。
	FetchOrigin(ctx context.Context, clone string) error
	// CountBehind は、origin/<branch> にあって clone のローカルの <branch> に無いコミットの数を返す。
	CountBehind(ctx context.Context, clone, branch string) (int, error)
	// FastForward は clone の checkout 中のブランチ <branch> を origin/<branch> へ早送りだけで進める（`merge --ff-only`）。
	// 早送りできないときは何も変えず error。
	FastForward(ctx context.Context, clone, branch string) error
}

// BaseSyncItem は手元 1 つの結果。Behind は取得の後に数えた、origin の既定ブランチより遅れているコミット数
// （早送りした場合は、進める前の数。数えられなければ 0）。Detail は skipped・failed の理由。
type BaseSyncItem struct {
	Repo    string          `json:"repo"`
	Path    string          `json:"path"`
	Outcome BaseSyncOutcome `json:"outcome"`
	Behind  int             `json:"behind"`
	Detail  string          `json:"detail,omitempty"`
}

// SyncBaseClones は宣言の worktree のスロットの元のクローンごとに、取得し、進めてよければ既定ブランチを早送りする。
// 失敗はエラーにせず結果の outcome で返す（周を止めない）。未コミットの変更があるとき・既定ブランチ以外にいるとき・途中の状態の
// ときは進めず、取得だけして遅れの数を結果に残す。
func (s *Store) SyncBaseClones(ctx context.Context, conn *ConnectorsDeclaration, git SlotGit, sync BaseCloneSync) []BaseSyncItem {
	if conn == nil || git == nil || sync == nil {
		return nil
	}
	var items []BaseSyncItem
	for _, repo := range conn.Repos {
		if slotProvider(repo.Slots.Provider) != slotProviderWorktree {
			continue
		}
		items = append(items, s.syncBaseClone(ctx, repo, git, sync))
	}
	return items
}

func (s *Store) syncBaseClone(ctx context.Context, repo ConnectorRepo, git SlotGit, sync BaseCloneSync) BaseSyncItem {
	ctx, cancel := context.WithTimeout(ctx, baseSyncTimeout)
	defer cancel()
	path := filepath.Join(s.workspace, repo.Slots.Base)
	it := BaseSyncItem{Repo: repo.Name, Path: path}
	fail := func(what string, err error) BaseSyncItem {
		it.Outcome, it.Detail = BaseSyncFailed, what+": "+err.Error()
		return it
	}
	st, err := git.Inspect(ctx, SlotTree{Path: path})
	if err != nil {
		return fail("inspect", err)
	}
	if !st.Exists {
		it.Outcome, it.Detail = BaseSyncSkipped, "the clone does not exist"
		return it
	}
	if !remoteMatches(st.OriginURL, repo.Remote) {
		it.Outcome = BaseSyncSkipped
		it.Detail = fmt.Sprintf("origin (%q) is not the declared remote %s", st.OriginURL, repo.Remote)
		return it
	}
	if err := sync.FetchOrigin(ctx, path); err != nil {
		return fail("fetch", err)
	}
	behind, countErr := sync.CountBehind(ctx, path, repo.DefaultBranch)
	it.Behind = behind
	skip := func(reason string) BaseSyncItem {
		it.Outcome = BaseSyncSkipped
		it.Detail = fmt.Sprintf("%s; %d commits behind origin/%s", reason, behind, repo.DefaultBranch)
		return it
	}
	switch {
	case st.Dirty:
		return skip("uncommitted changes")
	case st.Branch == "":
		return skip("not on a branch (detached HEAD)")
	case st.Branch != repo.DefaultBranch:
		return skip("on branch " + st.Branch + ", not " + repo.DefaultBranch)
	case countErr != nil:
		return fail("count", countErr)
	case behind == 0:
		it.Outcome = BaseSyncUpToDate
		return it
	}
	if err := sync.FastForward(ctx, path, repo.DefaultBranch); err != nil {
		return fail("fast-forward", err)
	}
	it.Outcome = BaseSyncFastForwarded
	return it
}

// recordBaseSync は周の始めの結果を作業ログ（entity=cycle）へ 1 行で残す。items が空なら何も残さない。
func (s *Store) recordBaseSync(ctx context.Context, cycleID string, items []BaseSyncItem) error {
	if len(items) == 0 {
		return nil
	}
	id, ok := parseCycleID(cycleID)
	if !ok {
		return ErrValidation
	}
	return s.mutate(ctx, ChannelCLI, func(_ *sql.Tx, rec *activityRecorder) error {
		return rec.record("cycle", id, ActivityActionBaseSync, nil, map[string]any{"repos": items})
	})
}
