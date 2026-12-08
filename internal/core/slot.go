package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// このファイルは実行スロットの規則（親要件チケット #98 §実行スロット・
// §プロバイダ worktree。M3H7・M3H8・M3P37・M3P45・M3P47）を持つ: 行の作成・
// 割り当てと解放（ストアのトランザクション）・割り当て前の検査・払い出し・
// needs_attention と `slot clear`・status の一覧。
//
// slot の書き込みは作業ログ（activity）に載せない（M3P11）。flywheel は
// スロットの作業ツリーの変更を消さない（reset・clean・checkout -- をしない）。
// git の起動は SlotGit（internal/adapters/git）の口を通す。

// worktreeSlotsDir はプロバイダ worktree のスロットの置き場（ワークスペースからの
// 相対。`<リポジトリ名>/<SL-ID>` をその下に作る。起草者の仮定）。
var worktreeSlotsDir = filepath.Join(".flywheel", "worktrees")

// Slot は slot 表の 1 行の公開形。ID・RunID は表示形（"SL-<n>"・"R-<n>"）。
// AttentionReason は State が needs_attention の理由（"" は無し）。
type Slot struct {
	ID              string
	Repo            string
	Provider        string
	Path            string
	State           string
	RunID           *string
	AttentionReason string
	// AttentionAt は needs_attention に入れた時刻（移行前から needs_attention の行は nil）。
	AttentionAt *time.Time
}

func slotFromRow(r *slotRow) Slot {
	return Slot{
		ID: r.ID, Repo: r.Repo, Provider: string(r.Provider), Path: r.Path,
		State: string(r.State), RunID: r.RunID, AttentionReason: r.AttentionReason, AttentionAt: r.AttentionAt,
	}
}

// SlotAssignment は AcquireSlot が割り当てたスロット。RunID は bind が返した run
// の表示形。
type SlotAssignment struct {
	SlotID string
	Repo   string
	Path   string
	RunID  string
	// BaseBranch は割り当て前の検査（と worktree の先頭の切り替え）の後の、スロットの作業ツリーの現在のブランチ
	// （detached HEAD なら ""）。委譲の後の照合が、報告にブランチが無いときに
	// 「子が今回作ったブランチか」を判定する基準になる（メモリ上の値）。
	BaseBranch string
	// HeldBy・HeldBranch は、追従するブランチ（HeldBranch）を置き場の中のスロットの外の作業ツリー
	// （HeldBy のパス）が checkout していたため、スロットを既定のブランチへそろえて起動したことを表す
	// （そうでなければ空。メモリ上の値）。
	HeldBy     string
	HeldBranch string
}

// SlotBinder は AcquireSlot が、スロットを busy にするのと同じトランザクションの
// 中で呼ぶ。スロットの内部整数 ID を受け取り、そのスロットを使う run を作って
// （insertRun の SlotID に渡す）その run の内部整数 ID を返す。
type SlotBinder func(tx *sql.Tx, slotID int64) (runID int64, err error)

// slotCandidates は repo の宣言に従って使いうるスロットの行を id 昇順で返す
// （宣言の provider と一致する行のうち、clone は宣言のパスの行、worktree は
// 先頭の count 本）。宣言から外れた行は選ばない（消さない）。
func slotCandidates(rows []slotRow, repo ConnectorRepo, workspace string) []slotRow {
	p := slotProvider(repo.Slots.Provider)
	var out []slotRow
	switch p {
	case slotProviderClone:
		declared := map[string]bool{}
		for _, rel := range repo.Slots.Paths {
			declared[filepath.Join(workspace, rel)] = true
		}
		for _, r := range rows {
			if r.Repo == repo.Name && r.Provider == p && declared[r.Path] {
				out = append(out, r)
			}
		}
	case slotProviderWorktree:
		for _, r := range rows {
			if r.Repo == repo.Name && r.Provider == p && len(out) < repo.Slots.Count {
				out = append(out, r)
			}
		}
	}
	return out
}

func loadSlotRows(ctx context.Context, tx *sql.Tx) ([]slotRow, error) {
	rows, err := tx.QueryContext(ctx, slotSelectColumns+" ORDER BY id ASC")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []slotRow
	for rows.Next() {
		r, err := scanSlotRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ensureRepoSlots は repo の宣言に足りないスロットの行を idle で作る
// （clone: 宣言のパスごとに 1 行。worktree: count に足りない分。既にある行・
// 宣言から外れた行は変えない）。
func ensureRepoSlots(ctx context.Context, tx *sql.Tx, repo ConnectorRepo, workspace string) error {
	rows, err := loadSlotRows(ctx, tx)
	if err != nil {
		return err
	}
	switch slotProvider(repo.Slots.Provider) {
	case slotProviderClone:
		have := map[string]bool{}
		for _, r := range rows {
			if r.Repo == repo.Name && r.Provider == slotProviderClone {
				have[r.Path] = true
			}
		}
		for _, rel := range repo.Slots.Paths {
			p := filepath.Join(workspace, rel)
			if have[p] {
				continue
			}
			have[p] = true
			if _, err := insertSlot(ctx, tx, insertSlotInput{Repo: repo.Name, Provider: slotProviderClone, Path: p}); err != nil {
				return err
			}
		}
	case slotProviderWorktree:
		have := 0
		for _, r := range rows {
			if r.Repo == repo.Name && r.Provider == slotProviderWorktree {
				have++
			}
		}
		for ; have < repo.Slots.Count; have++ {
			// パスに SL-ID を含めるため、行の作成後に確定する（UNIQUE(repo, path) に
			// 当たらないよう、仮のパスは 1 行ごとに確定してから次の行を作る）。
			r, err := insertSlot(ctx, tx, insertSlotInput{Repo: repo.Name, Provider: slotProviderWorktree, Path: "pending"})
			if err != nil {
				return err
			}
			path := filepath.Join(workspace, worktreeSlotsDir, repo.Name, r.ID)
			if _, err := tx.ExecContext(ctx, `UPDATE slot SET path = ? WHERE id = ?`, path, mustParseSlotID(r.ID)); err != nil {
				return err
			}
		}
	}
	return nil
}

func mustParseSlotID(s string) int64 {
	n, _ := parseSlotID(s)
	return n
}

// EnsureSlots は repo の宣言に足りないスロットの行を idle で作る（委譲の段・
// run の開始時に呼ぶ。clone: 宣言のパスごと。worktree: count 本。起草者の仮定）。
// clone のパスにディレクトリは作らない。
func (s *Store) EnsureSlots(ctx context.Context, repo ConnectorRepo) error {
	if slotProvider(repo.Slots.Provider) == slotProviderWorktree {
		// 置き場 .flywheel/worktrees/<リポジトリ名>/ の外へ払い出さない。
		if !filepath.IsLocal(repo.Name) || strings.ContainsAny(repo.Name, `/\`) {
			return fmt.Errorf("%w: repo name %q is not usable as a worktree directory name", ErrValidation, repo.Name)
		}
		if err := ensureWorktreesIgnored(s.workspace); err != nil {
			return err
		}
	}
	err := s.mutateSlots(ctx, func(tx *sql.Tx) error {
		return ensureRepoSlots(ctx, tx, repo, s.workspace)
	})
	return classifyReadWriteErr(err)
}

// ensureWorktreesIgnored は .flywheel/.gitignore に worktrees/ の行が無ければ足す
// （払い出した作業ツリーを Git で追跡させない）。
func ensureWorktreesIgnored(workspace string) error {
	return ensureGitignoreDir(workspace, "worktrees")
}

// ensureGitignoreDir は .flywheel/.gitignore にディレクトリ name の行が無ければ足す
// （.gitignore が無ければ core の既定の内容で作る）。`!name/` で打ち消した行があれば、利用者が
// それを Git に見せると決めたものとして足さない（gitignoreLineCovers）。
func ensureGitignoreDir(workspace, name string) error {
	if err := EnsureWorkspaceGitignore(workspace); err != nil {
		return err
	}
	_, err := appendMissingGitignoreLines(filepath.Join(workspace, flywheelDirName, ".gitignore"), []string{name + "/"})
	return err
}

// mutateSlots は slot の書き込みトランザクション（作業ログに載せない）。
func (s *Store) mutateSlots(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return s.db.Write(ctx, fn)
}

// ListSlots は全スロットを id 昇順で返す。
func (s *Store) ListSlots(ctx context.Context) ([]Slot, error) {
	var out []Slot
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := loadSlotRows(ctx, tx)
		if err != nil {
			return err
		}
		for i := range rows {
			out = append(out, slotFromRow(&rows[i]))
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// prepareSlot は割り当て前の検査（払い出しを含む）を行い、満たさない理由を返す
// （"" は割り当てられる）。git は SlotGit だけを通して呼ぶ。
// git を起動できない（ErrGitUnavailable）・ctx の取り消しのように、スロットの
// 作業ツリーに原因が無い失敗は理由にせず err で返す（スロットを needs_attention
// にしない）。
//
// worktree のスロットは、検査を通った後に作業ツリーの先頭を揃える（switchSlotTree）:
// 前の課題のブランチに残っていれば base（既定ブランチ）へ detach し、want（既存の PR の
// ブランチの追従）があればそのブランチへ切り替える。切り替えた後のブランチを返す。
func (s *Store) prepareSlot(ctx context.Context, git SlotGit, repo ConnectorRepo, slot slotRow, choice slotChoice) (string, string, *slotBranchHeldError, error) {
	tree := SlotTree{Path: slot.Path}
	if slot.Provider == slotProviderWorktree {
		base := filepath.Join(s.workspace, repo.Slots.Base)
		tree.BaseClone = base
		if _, err := git.EnsureWorktree(ctx, WorktreeRequest{
			BaseClone: base, Path: slot.Path, Ref: "refs/heads/" + repo.DefaultBranch,
		}); err != nil {
			if isEnvironmentFailure(ctx, err) {
				return "", "", nil, err
			}
			return "provisioning the worktree failed: " + oneLine(err.Error()), "", nil, nil
		}
	}
	st, err := git.Inspect(ctx, tree)
	if err != nil && isEnvironmentFailure(ctx, err) {
		return "", "", nil, err
	}
	switch {
	case err != nil:
		return "inspecting the working tree failed: " + oneLine(err.Error()), "", nil, nil
	case !st.Exists:
		return "the slot path does not exist: " + slot.Path, "", nil, nil
	case !st.PointerOK:
		return "the working tree's .git pointer does not point at this worktree of the base clone: " + oneLine(st.PointerProblem), "", nil, nil
	case st.Dirty:
		return "the working tree has uncommitted changes", "", nil, nil
	case !remoteMatches(st.OriginURL, repo.Remote):
		return fmt.Sprintf("origin (%q) is not the declared remote %s", st.OriginURL, repo.Remote), "", nil, nil
	}
	if slot.Provider != slotProviderWorktree {
		return "", st.Branch, nil, nil
	}
	if choice.KeepTree {
		return "", st.Branch, nil, nil
	}
	return s.switchSlotTree(ctx, git, repo, slot, tree, st, choice.Branch)
}

// errSlotBranchHeld は、want のブランチを他のスロットが checkout していて外せない
// （idle だが未コミットの変更がある等。待っても解けない）ことを表す。このスロットは
// この割り当てでは使わず、needs_attention にもしない。
var errSlotBranchHeld = errors.New("core: the branch is checked out in another slot that cannot release it")

// slotBranchHeldError は、want のブランチをスロットの外の作業ツリー（Path。分からなければ空）が
// checkout している（git が同じブランチを 2 つの作業ツリーで開かせない）ことを表す。errors.Is で
// errSlotBranchHeld として扱える。置き場の中の作業ツリーが持つときは、スロットを既定のブランチへ
// そろえて起動し、この値を割り当ての記録（HeldBy）に使う。置き場の外が持つときは、スロットを使わず、
// 起動しない理由の詳細（slotUnavailableError）にする。
type slotBranchHeldError struct {
	Branch string
	Path   string
}

func (e *slotBranchHeldError) Error() string { return errSlotBranchHeld.Error() + ": " + e.describe() }

func (e *slotBranchHeldError) Is(target error) bool { return target == errSlotBranchHeld }

func (e *slotBranchHeldError) describe() string {
	if e.Path == "" {
		return fmt.Sprintf("branch %s is checked out in another working tree", e.Branch)
	}
	return fmt.Sprintf("branch %s is checked out in %s", e.Branch, e.Path)
}

// slotUnavailableError は ErrSlotUnavailable に、使えるスロットが無い理由の詳細（ブランチとそれを持つ
// 作業ツリーのパス）を添えたもの。not_started の detail になる。
type slotUnavailableError struct{ Detail string }

func (e *slotUnavailableError) Error() string { return ErrSlotUnavailable.Error() + ": " + e.Detail }

func (e *slotUnavailableError) Is(target error) bool { return target == ErrSlotUnavailable }

// slotUnavailableDetail は err が持つ、使えるスロットが無い理由の詳細（無ければ ""）。
func slotUnavailableDetail(err error) string {
	var ue *slotUnavailableError
	if errors.As(err, &ue) {
		return ue.Detail
	}
	return ""
}

// inWorktreePlacement は p が repo の作業ツリーの置き場（.flywheel/worktrees/<リポジトリ名>/）の
// 中にあるか（置き場そのものは含めない）。シンボリックリンクは解決して比べる。
func (s *Store) inWorktreePlacement(repo ConnectorRepo, p string) bool {
	area := filepath.Join(s.workspace, worktreeSlotsDir, repo.Name)
	resolve := func(x string) string {
		x = filepath.Clean(x)
		if r, err := filepath.EvalSymlinks(x); err == nil {
			return r
		}
		return x
	}
	rel, err := filepath.Rel(resolve(area), resolve(p))
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// errSlotBranchBusy は、want のブランチを使用中（busy）の他のスロットが checkout していることを
// 表す。その委譲が終われば外せるので、委譲の割り当ては待って取り直す（waitForBranchHolder）。
// 待たない呼び出し元には ErrSlotUnavailable として見える。
var errSlotBranchBusy = fmt.Errorf("%w: the branch is checked out in a busy slot", ErrSlotUnavailable)

// switchSlotTree は worktree のスロットの作業ツリーの先頭を、これから始める委譲に合わせる。
//   - want が無い: 別の課題のブランチに残っていれば base へ detach する（detached なら何もしない）
//   - want がある: 現在のブランチが want なら何もしない。そうでなければ、want を checkout
//     している他のスロットの作業ツリー（idle・変更なしのものだけ）を base へ外してから、
//     このスロットで want を checkout する（同じブランチを 2 つの作業ツリーで checkout できない）
func (s *Store) switchSlotTree(ctx context.Context, git SlotGit, repo ConnectorRepo, slot slotRow, tree SlotTree, st SlotTreeState, want string) (string, string, *slotBranchHeldError, error) {
	ref := "refs/heads/" + repo.DefaultBranch
	if want == "" || !plausibleBranchName(want) {
		want = ""
	}
	if (want == "" && st.Branch == "") || (want != "" && st.Branch == want) {
		return "", st.Branch, nil, nil
	}
	if want != "" {
		var rows []slotRow
		if err := s.db.Read(ctx, func(tx *sql.Tx) error {
			var err error
			rows, err = loadSlotRows(ctx, tx)
			return err
		}); err != nil {
			return "", "", nil, classifyReadWriteErr(err)
		}
		for _, o := range slotCandidates(rows, repo, s.workspace) {
			if o.ID == slot.ID {
				continue
			}
			ot := SlotTree{Path: o.Path, BaseClone: tree.BaseClone}
			ost, err := git.Inspect(ctx, ot)
			if err != nil {
				if isEnvironmentFailure(ctx, err) {
					return "", "", nil, err
				}
				continue
			}
			if !ost.Exists || !ost.PointerOK || ost.Branch != want {
				continue
			}
			if o.State == slotStateBusy {
				return "", "", nil, errSlotBranchBusy
			}
			if o.State != slotStateIdle || ost.Dirty {
				return "", "", nil, errSlotBranchHeld
			}
			// 外す直前に、そのスロットの状態をストアから読み直す。上の一覧を読んだ後に他の
			// プロセスが割り当てて子を起動していれば、その作業ツリーの先頭を動かさない。
			cur, err := s.reloadSlotState(ctx, o.ID)
			if err != nil {
				return "", "", nil, err
			}
			if cur == slotStateBusy {
				return "", "", nil, errSlotBranchBusy
			}
			if cur != slotStateIdle {
				return "", "", nil, errSlotBranchHeld
			}
			if err := git.SwitchTree(ctx, ot, SlotSwitch{Ref: ref}); err != nil {
				if isEnvironmentFailure(ctx, err) {
					return "", "", nil, err
				}
				return "", "", nil, errSlotBranchHeld
			}
		}
	}
	if err := git.SwitchTree(ctx, tree, SlotSwitch{Branch: want, Ref: ref}); err != nil {
		if isEnvironmentFailure(ctx, err) {
			return "", "", nil, err
		}
		if errors.Is(err, ErrBranchCheckedOutElsewhere) {
			// 走査の外（ベースのクローン・宣言の数を超えたスロット・子の一時の作業ツリー等）の作業ツリーが
			// want を持つ。このスロットの欠陥ではないので needs_attention にしない。
			held := &slotBranchHeldError{Branch: want}
			var he *BranchCheckedOutElsewhereError
			if errors.As(err, &he) {
				held.Path = he.Path
			}
			isSlot, serr := s.isSlotPath(ctx, repo, held.Path)
			if serr != nil {
				return "", "", nil, serr
			}
			if held.Path == "" || isSlot || !s.inWorktreePlacement(repo, held.Path) {
				// 置き場の外、またはスロット自身（走査で外せなかったもの）が持つ: このスロットは使わない
				// （理由は not_started の詳細に出る）。
				return "", "", nil, held
			}
			// 置き場の中の作業ツリー（前の委譲の子の一時の作業ツリー）が持つ: ブランチへは切り替えず、
			// スロットを既定のブランチへそろえて起動する。子は自分の作業ツリーで作業を続ける。
			if err := git.SwitchTree(ctx, tree, SlotSwitch{Ref: ref}); err != nil {
				if isEnvironmentFailure(ctx, err) {
					return "", "", nil, err
				}
				return "switching the working tree failed: " + oneLine(err.Error()), "", nil, nil
			}
			after, err := git.Inspect(ctx, tree)
			if err != nil {
				if isEnvironmentFailure(ctx, err) {
					return "", "", nil, err
				}
				return "inspecting the working tree failed: " + oneLine(err.Error()), "", nil, nil
			}
			return "", after.Branch, held, nil
		}
		return "switching the working tree failed: " + oneLine(err.Error()), "", nil, nil
	}
	after, err := git.Inspect(ctx, tree)
	if err != nil {
		if isEnvironmentFailure(ctx, err) {
			return "", "", nil, err
		}
		return "inspecting the working tree failed: " + oneLine(err.Error()), "", nil, nil
	}
	return "", after.Branch, nil, nil
}

// isSlotPath は p が repo のスロットの行（どの状態でも）のパスかを返す。
func (s *Store) isSlotPath(ctx context.Context, repo ConnectorRepo, p string) (bool, error) {
	if p == "" {
		return false, nil
	}
	var rows []slotRow
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		rows, err = loadSlotRows(ctx, tx)
		return err
	}); err != nil {
		return false, classifyReadWriteErr(err)
	}
	resolve := func(x string) string {
		x = filepath.Clean(x)
		if r, err := filepath.EvalSymlinks(x); err == nil {
			return r
		}
		return x
	}
	want := resolve(p)
	for _, r := range rows {
		if r.Repo == repo.Name && resolve(r.Path) == want {
			return true, nil
		}
	}
	return false, nil
}

// reloadSlotState は id（表示形）のスロットの現在の状態をストアから読む（無ければ ""）。
func (s *Store) reloadSlotState(ctx context.Context, slotID string) (slotState, error) {
	var st slotState
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		id, _ := parseSlotID(slotID)
		cur, err := loadSlotByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur != nil {
			st = cur.State
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return "", err
	}
	return st, nil
}

func isEnvironmentFailure(ctx context.Context, err error) bool {
	return errors.Is(err, ErrGitUnavailable) || ctx.Err() != nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// AcquireSlot は repo の使えるスロットを 1 本選び、割り当て前の検査（worktree は
// 初回の払い出しを含む）を通ったものを、bind が返す run に割り当てて busy にする
// （M3P45・M3P47・M3H8）。割り当ては 1 つのストアのトランザクションの中で行い、
// 2 つのプロセスが同じスロットを取らない。検査に失敗したスロットは割り当てずに
// needs_attention にして理由を記録し、次の idle のスロットを試す。needs_attention・
// busy のスロットは選ばない。使えるスロットが無ければ ErrSlotUnavailable。
func (s *Store) AcquireSlot(ctx context.Context, git SlotGit, repo ConnectorRepo, bind SlotBinder) (*SlotAssignment, error) {
	return s.acquireSlot(ctx, git, repo, bind, slotChoice{}, nil)
}

// slotChoice は AcquireSlot の候補の絞り込み（再開が元のスロットを使うための指定）。
// Only が空でなければ、そのスロット（表示形）だけを候補にする。Prefer が空でなければ、
// そのスロットが idle のとき先に試す（他のスロットも候補に残す）。
type slotChoice struct {
	Only   string
	Prefer string
	// Branch は worktree のスロットで、起動前に checkout しておく既存のブランチ
	// （既存の PR の追従。空なら base へ揃える）。
	Branch string
	// KeepTree は作業ツリーの先頭を動かさない（ブランチが分からない再開が、元の状態を引き継ぐ）。
	KeepTree bool
}

// recording は run の記録と許可の数の解放の区間（許可を持たない割り当ては nil）。区間に入れるのは assignSlot の記録だけ。
func (s *Store) acquireSlot(ctx context.Context, git SlotGit, repo ConnectorRepo, bind SlotBinder, choice slotChoice, recording runRecordingSection) (*SlotAssignment, error) {
	if git == nil || bind == nil {
		return nil, ErrValidation
	}
	if err := s.EnsureSlots(ctx, repo); err != nil {
		return nil, err
	}
	tried := map[string]bool{}
	var held *slotBranchHeldError
	for {
		next, err := s.nextIdleSlot(ctx, repo, tried, choice)
		if err != nil {
			return nil, err
		}
		if next == nil {
			if held != nil {
				return nil, &slotUnavailableError{Detail: held.describe()}
			}
			return nil, ErrSlotUnavailable
		}
		tried[next.ID] = true

		a, retry, err := s.tryAcquireSlot(ctx, git, repo, *next, bind, choice, recording)
		var he *slotBranchHeldError
		if errors.As(err, &he) {
			held = he
			continue
		}
		if err != nil {
			return nil, err
		}
		if !retry {
			return a, nil
		}
	}
}

// tryAcquireSlot は slot の 1 回の試行（検査・作業ツリーの切り替え → busy にする）を、同じ
// プロセスの他の割り当てと直列に行う（slotMu）。retry=true は次の候補を試す。
// 待ち（waitForBranchHolder・waitForOriginalSlot の sleep）はこの外で行うので、ロックを持ったまま待たない。
func (s *Store) tryAcquireSlot(ctx context.Context, git SlotGit, repo ConnectorRepo, slot slotRow, bind SlotBinder, choice slotChoice, recording runRecordingSection) (*SlotAssignment, bool, error) {
	s.slotMu.Lock()
	defer s.slotMu.Unlock()
	// 一覧を読んだ後に同じプロセスの他の割り当てが取っていれば、作業ツリーに触れずに次へ。
	cur, err := s.reloadSlotState(ctx, slot.ID)
	if err != nil {
		return nil, false, err
	}
	if cur != slotStateIdle {
		return nil, true, nil
	}
	reason, baseBranch, heldBy, err := s.prepareSlot(ctx, git, repo, slot, choice)
	if errors.Is(err, errSlotBranchBusy) {
		// どのスロットでもそのブランチは checkout できないので、他を試さずに返す。
		return nil, false, errSlotBranchBusy
	}
	if errors.Is(err, errSlotBranchHeld) {
		var he *slotBranchHeldError
		if errors.As(err, &he) {
			return nil, true, he
		}
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if reason != "" {
		if err := s.markSlotNeedsAttention(ctx, slot, reason); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	a, err := s.assignSlot(ctx, slot, bind, recording)
	if err != nil {
		return nil, false, err
	}
	if a == nil {
		return nil, true, nil
	}
	a.BaseBranch = baseBranch
	if heldBy != nil {
		a.HeldBy, a.HeldBranch = heldBy.Path, heldBy.Branch
	}
	return a, false, nil
}

func (s *Store) nextIdleSlot(ctx context.Context, repo ConnectorRepo, tried map[string]bool, choice slotChoice) (*slotRow, error) {
	var found *slotRow
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := loadSlotRows(ctx, tx)
		if err != nil {
			return err
		}
		cands := slotCandidates(rows, repo, s.workspace)
		if choice.Prefer != "" {
			for _, r := range cands {
				if r.ID == choice.Prefer && r.State == slotStateIdle && !tried[r.ID] {
					r := r
					found = &r
					return nil
				}
			}
		}
		for _, r := range cands {
			if choice.Only != "" && r.ID != choice.Only {
				continue
			}
			if r.State == slotStateIdle && !tried[r.ID] {
				r := r
				found = &r
				return nil
			}
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return found, nil
}

// markSlotNeedsAttention は slot がまだ idle なら needs_attention にして理由を
// 記録する（別のプロセスが割り当て済みのスロットは変えない）。
func (s *Store) markSlotNeedsAttention(ctx context.Context, slot slotRow, reason string) error {
	err := s.mutateSlots(ctx, func(tx *sql.Tx) error {
		id, _ := parseSlotID(slot.ID)
		cur, err := loadSlotByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur == nil || cur.State != slotStateIdle {
			return nil
		}
		_, err = updateSlotStateAt(ctx, tx, id, slotStateNeedsAttention, nil, reason, s.currentTime())
		return err
	})
	return classifyReadWriteErr(err)
}

// assignSlot はトランザクションの中で slot がまだ idle であることを確かめ、bind が
// 作る run に割り当てて busy にする。他のプロセスが先に取っていれば (nil, nil)。
//
// recording が非 nil なら、記録の書き込みと許可の数の解放を 1 つの区間で行う。解放するのは割り当てが確定したときだけで、
// 割り当てなかったとき（呼び出し元が次の候補や取り直しへ進みうる）は、許可の数を持ったまま返す。
// 錠を取る順は slotMu → 区間（delegationScheduler.mu）。区間を持ったまま slotMu を取らないこと。
func (s *Store) assignSlot(ctx context.Context, slot slotRow, bind SlotBinder, recording runRecordingSection) (*SlotAssignment, error) {
	var out *SlotAssignment
	if recording != nil {
		recording.Lock()
		defer recording.Unlock()
	}
	// bind はサイクルの費用の上限で断ることがある（writeLaunch。断った場合は何も割り当てない）。
	err := s.writeLaunch(ctx, func(tx *sql.Tx) error {
		id, _ := parseSlotID(slot.ID)
		cur, err := loadSlotByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur == nil || cur.State != slotStateIdle {
			return nil
		}
		runID, err := bind(tx, id)
		if err != nil {
			return err
		}
		if _, err := updateSlotState(ctx, tx, id, slotStateBusy, &runID, ""); err != nil {
			return err
		}
		out = &SlotAssignment{SlotID: cur.ID, Repo: cur.Repo, Path: cur.Path, RunID: formatRunID(runID)}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		if errors.Is(err, errActiveSlotRunExists) {
			return nil, nil
		}
		return nil, err
	}
	if out != nil {
		if s.slotAssigned != nil {
			s.slotAssigned()
		}
		if recording != nil {
			recording.MarkInsertedLocked()
		}
	}
	return out, nil
}

// ReleaseSlot は busy のスロットを idle に戻す（委譲の run が終わった時点で呼ぶ。
// run の終了（result の確定）が先で、終了していない run が残ったままでは同じ
// スロットを次の run に割り当てられない〈idx_run_active_slot〉。
// 子が問いを出して終わった後、回答を待つ間は保持しない）。busy でなければ
// 何もしない。スロットが無い・形式不正は ErrNotFound。
func (s *Store) ReleaseSlot(ctx context.Context, slotID string) error {
	id, ok := parseSlotID(slotID)
	if !ok {
		return ErrNotFound
	}
	err := s.mutateSlots(ctx, func(tx *sql.Tx) error {
		return releaseSlot(ctx, tx, id)
	})
	return classifyReadWriteErr(err)
}

// releaseSlot は run を終わらせるトランザクションの中から呼べる形。
func releaseSlot(ctx context.Context, tx *sql.Tx, id int64) error {
	cur, err := loadSlotByID(ctx, tx, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return ErrNotFound
	}
	if cur.State != slotStateBusy {
		return nil
	}
	_, err = updateSlotState(ctx, tx, id, slotStateIdle, nil, "")
	return err
}

// ClearSlot は needs_attention のスロットを idle に戻す（`flywheel slot clear`。
// 人が作業ツリーを確かめた後に使う。本人確認も端末も要らず、作業ログに載せない）。
// 形式不正・スロットが無いは ErrNotFound（課題の ID と同じく fail-closed）、
// needs_attention でなければ ErrInvalidTransition（使用中のスロットを idle にしない）。
func (s *Store) ClearSlot(ctx context.Context, slotID string) (*Slot, error) {
	id, ok := parseSlotID(slotID)
	if !ok {
		return nil, ErrNotFound
	}
	var out Slot
	err := s.mutateSlots(ctx, func(tx *sql.Tx) error {
		cur, err := loadSlotByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur == nil {
			return ErrNotFound
		}
		if cur.State != slotStateNeedsAttention {
			return ErrInvalidTransition
		}
		r, err := updateSlotState(ctx, tx, id, slotStateIdle, nil, "")
		if err != nil {
			return err
		}
		out = slotFromRow(r)
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &out, nil
}

// SlotAttention は status の needs_human.slots の 1 件（needs_attention のスロット）。
// RunID は使用中の run で、needs_attention のスロットは使用中でないため通常 nil。
type SlotAttention struct {
	SlotID string
	Repo   string
	Path   string
	RunID  *string
	Reason string
	// AttentionAt は needs_attention に入れた時刻（移行前から needs_attention の行は nil）。
	AttentionAt *time.Time
}

func listSlotsNeedingAttention(ctx context.Context, tx *sql.Tx) ([]SlotAttention, error) {
	rows, err := tx.QueryContext(ctx, slotSelectColumns+" WHERE state = 'needs_attention' ORDER BY id ASC")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]SlotAttention, 0)
	for rows.Next() {
		r, err := scanSlotRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, SlotAttention{SlotID: r.ID, Repo: r.Repo, Path: r.Path, RunID: r.RunID, Reason: r.AttentionReason, AttentionAt: r.AttentionAt})
	}
	return out, rows.Err()
}

// slotBranchHeldNoteFile は、追従するブランチをスロットの外の作業ツリーが持っていたため、スロットを
// 既定のブランチへそろえて起動したことを残す、run の保存先（.flywheel/runs/<runID>/）のファイル名。
const slotBranchHeldNoteFile = "slot-branch-held.txt"

// recordSlotBranchHeld は a がブランチを持つ作業ツリーを避けて起動した割り当てなら、その事実（ブランチと
// 作業ツリーのパス）を run の保存先へ書き、周の結果の補足（Note）にする文を返す（そうでなければ ""）。
// 書けなくても委譲は止めないが、書けなかったことと理由を補足の後ろに足す（補足は周の結果にも出る）。
//
// ストアの既存の記録には置かない: run の output は子の報告、error は失敗の理由（runs が失敗として出す）、
// 作業ログには run 系を載せない（M3H7）、run_artifact の種類は子の成果物（branch・pr・commit）の閉集合で、
// どれもスキーマを変えずに「避けた作業ツリー」を入れる形ではない。
func (s *Store) recordSlotBranchHeld(a *SlotAssignment) string {
	if a == nil || a.HeldBy == "" {
		return ""
	}
	note := fmt.Sprintf("branch %s was checked out in %s (outside the slot); the slot %s was aligned to the default branch instead",
		a.HeldBranch, a.HeldBy, a.SlotID)
	dir := runDirPath(s.workspace, a.RunID)
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, slotBranchHeldNoteFile), []byte(note+"\n"), 0o600)
	}
	if err != nil {
		note += fmt.Sprintf(" (writing %s failed: %s)", slotBranchHeldNoteFile, oneLine(err.Error()))
	}
	return note
}
