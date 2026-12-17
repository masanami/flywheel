package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 設定の書き換え（画面の設定・`flywheel settings set`）。正本は宣言のファイル agent.json の 1 つだけで、ここで
// 許可した欄（auto_cycle・費用の上限・同時に動かす数・大きさごとの枠・autonomy〔書いてあれば supervisor も〕）の値のバイト列だけを差し替える（ほかのキー・順・書式は保つ）。ストアに上書きの値は持たない。
// 宣言は使うたびに読み直されるので、書いた値は次に読んだ時点から効く。走っているサイクルでも、次に始めるものと次の判断から効く。動いているタスクはそのまま続く（同時に動かす数は docs/features/settings-apply-to-next-start.md、ほかの設定は docs/features/settings-apply-to-running-cycle.md）。

// SettingsAttestationTarget は設定の変更の本人確認の対象。
const SettingsAttestationTarget = "settings"

// ActivityActionSettingsEdit は作業ログ（entity=settings）の action。
const ActivityActionSettingsEdit = "settings_edit"

// settingsActivityEntityID は作業ログの entity=settings の entity_id（対象は agent.json の 1 つ。表示形は "agent.json"）。
const settingsActivityEntityID = 1

// settingsCommitTimeout は書き換えた宣言のコミットの期限（フックや署名で git が止まっても返すため）。
const settingsCommitTimeout = 60 * time.Second

// SettingsUpdate は UpdateSettings の入力。nil の欄は変えない。
type SettingsUpdate struct {
	AutoCycle       *bool
	CycleBudgetUSD  *float64
	MaxRunBudgetUSD *float64
	// MaxParallelRuns は同時に動かす数（agent.json の max_parallel_runs）。1 以上の整数。
	MaxParallelRuns *int
	// Autonomy は自走のモード（agent.json の autonomy）。cautious・standard・delegated のどれか。
	Autonomy *AutonomyMode
	// SizeBudgets は大きさごとの枠（size_budgets_usd の S・M・L の impl・review）の変更。同じ大きさ・同じ種類は 1 回だけ。
	SizeBudgets []SizeBudgetEdit
	// ExpectedVersion は読んだときの版（WorkspaceSettings.Version）。空でなければ、いまの中身と違うとき書かずに
	// ErrConflict。空は照合しない（画面の経路では必須）。
	ExpectedVersion string
}

// SizeBudgetEdit は大きさごとの枠 1 件の変更。Size は S・M・L、Kind は impl か review。
type SizeBudgetEdit struct {
	Size string
	Kind string
	USD  float64
}

// SettingsSizeKeys は SizeBudgetEdit の Size に使える値の並び。
var SettingsSizeKeys = []string{"S", "M", "L"}

// SettingsSizeBudgetKinds は SizeBudgetEdit の Kind に使える値の並び。
var SettingsSizeBudgetKinds = []string{"impl", "review"}

// SettingsSizeBudgetKey は作業ログ・changed に出す、大きさごとの枠 1 件のキー（例: size_budgets_usd.S.impl）。
func SettingsSizeBudgetKey(size, kind string) string { return "size_budgets_usd." + size + "." + kind }

// SettingsUpdateResult は UpdateSettings の結果。
type SettingsUpdateResult struct {
	// Changed は書き換えたキー。無ければ空で、ファイルも作業ログも変えていない。
	Changed []string
	// Version は書いた後の版。
	Version string
	// Commit はワークスペースの Git へのコミットの結果。失敗しても書き込みは戻さない。
	Commit BackupResult
}

// PrepareSettingsUpdate は本人確認を求める前の値の検査（欄が 1 つも無い・上限が正の有限の数でないものは ErrValidation）。
func PrepareSettingsUpdate(in SettingsUpdate) error {
	if in.AutoCycle == nil && in.CycleBudgetUSD == nil && in.MaxRunBudgetUSD == nil && in.MaxParallelRuns == nil && in.Autonomy == nil && len(in.SizeBudgets) == 0 {
		return fmt.Errorf("%w: 変える欄がありません", ErrValidation)
	}
	if in.Autonomy != nil && !ValidAutonomyMode(string(*in.Autonomy)) {
		return fmt.Errorf("%w: 自走のモードは cautious・standard・delegated のどれかにしてください", ErrValidation)
	}
	if in.MaxParallelRuns != nil && *in.MaxParallelRuns < 1 {
		return fmt.Errorf("%w: 同時に動かす数は 1 以上の整数にしてください", ErrValidation)
	}
	seen := map[string]bool{}
	for _, e := range in.SizeBudgets {
		if !slices.Contains(SettingsSizeKeys, e.Size) {
			return fmt.Errorf("%w: 大きさは S・M・L のどれかにしてください", ErrValidation)
		}
		if !slices.Contains(SettingsSizeBudgetKinds, e.Kind) {
			return fmt.Errorf("%w: 枠の種類は impl か review にしてください", ErrValidation)
		}
		if !(e.USD > 0) || math.IsInf(e.USD, 0) {
			return fmt.Errorf("%w: 上限は 0 より大きい数にしてください", ErrValidation)
		}
		k := SettingsSizeBudgetKey(e.Size, e.Kind)
		if seen[k] {
			return fmt.Errorf("%w: %s を 2 回指定しています", ErrValidation, k)
		}
		seen[k] = true
	}
	for _, v := range []*float64{in.CycleBudgetUSD, in.MaxRunBudgetUSD} {
		if v != nil && (!(*v > 0) || math.IsInf(*v, 0)) {
			return fmt.Errorf("%w: 上限は 0 より大きい数にしてください", ErrValidation)
		}
	}
	return nil
}

// settingsVersion は宣言のファイルの中身の版（中身のハッシュ）。ファイルが無いときは中身が空のファイルと別の値にする。
func settingsVersion(data []byte, exists bool) string {
	if !exists {
		return "absent"
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// readAgentFile は agent.json を 1 回だけ読み、中身・有無・解釈した宣言を返す（版と値が同じ中身から出るようにする）。
// 検査は LoadAgentDeclaration と同じ。
func readAgentFile(base string) (data []byte, exists bool, decl *AgentDeclaration, err error) {
	path := agentFilePath(base)
	data, err = os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, defaultAgentDeclaration(), nil
	}
	if err != nil {
		return nil, false, nil, fmt.Errorf("%w: read %s: %w", ErrConfigInvalid, path, err)
	}
	decl, err = checkAgentDeclarationIn(base, data)
	if err != nil {
		return nil, false, nil, fmt.Errorf("%w: parse %s: %w", ErrConfigInvalid, path, err)
	}
	return data, true, decl, nil
}

// UpdateSettings は agent.json の許可した欄を書き換え、作業ログに前後の値を残し、そのファイルだけをワークスペースの
// Git にコミットする（push しない）。本人確認の対象は SettingsAttestationTarget。書く前に版を照らし（違えば
// ErrConflict）、書き換えた後の中身を読み込みと同じ検査に通す（通らなければ書かず ErrValidation）。いまの宣言が
// 読めなければ *SettingsDeclarationFile（config_invalid）で、何も書かない。
//
// 版の照合から書き込みまではストアの書き込みトランザクションの中で行い、flywheel どうしの書き換えを直列にする。
// git が nil のときは、コミットできなかった結果を返す。
func (s *Store) UpdateSettings(ctx context.Context, git WorkspaceGit, in SettingsUpdate, att Attestation) (*SettingsUpdateResult, error) {
	if !attestationPermits(att, SettingsAttestationTarget, actionSettingsEdit) {
		return nil, ErrVerificationRejected
	}
	if err := PrepareSettingsUpdate(in); err != nil {
		return nil, err
	}
	if att.channel == ChannelUI && in.ExpectedVersion == "" {
		return nil, fmt.Errorf("%w: 読んだ版がありません", ErrValidation)
	}

	path := agentFilePath(s.Workspace())
	// シンボリックリンクは、リンクを普通のファイルに置き換えず、指す先を書き換える。
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, &SettingsDeclarationFile{File: agentFileName, Err: err}
		}
		path = resolved
	}

	out := &SettingsUpdateResult{Changed: []string{}, Commit: BackupResult{Outcome: BackupUnchanged}}
	// restore は書いた後にトランザクションが失敗したとき、作業ログの無い書き換えを残さないための戻し。
	var restore func() error
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionSettingsEdit, ""); err != nil {
			return err
		}
		data, exists, decl, err := readAgentFile(s.Workspace())
		if err != nil {
			return &SettingsDeclarationFile{File: agentFileName, Err: err}
		}
		out.Version = settingsVersion(data, exists)
		if in.ExpectedVersion != "" && in.ExpectedVersion != out.Version {
			return ErrConflict
		}
		declared := map[string]json.RawMessage{}
		if exists {
			if declared, err = decodeStrictJSONObject(data); err != nil {
				return &SettingsDeclarationFile{File: agentFileName, Err: err}
			}
		}

		var edits []jsonEdit
		before, after := map[string]any{}, map[string]any{}
		add := func(key, literal string, old, next any) {
			if _, ok := declared[key]; ok && old == next {
				return
			}
			edits = append(edits, jsonEdit{key: key, value: literal})
			before[key], after[key] = old, next
			out.Changed = append(out.Changed, key)
		}
		if v := in.AutoCycle; v != nil {
			add("auto_cycle", strconv.FormatBool(*v), decl.AutoCycle, *v)
		}
		if v := in.CycleBudgetUSD; v != nil {
			add("cycle_budget_usd", strconv.FormatFloat(*v, 'f', -1, 64), decl.CycleBudgetUSD, *v)
		}
		if v := in.MaxRunBudgetUSD; v != nil {
			add("max_run_budget_usd", strconv.FormatFloat(*v, 'f', -1, 64), decl.MaxRunBudgetUSD, *v)
		}
		if v := in.MaxParallelRuns; v != nil {
			add("max_parallel_runs", strconv.Itoa(*v), decl.MaxParallelRuns, *v)
		}
		if v := in.Autonomy; v != nil {
			old := decl.Mode()
			_, written := declared["autonomy"]
			// 同じ値を明示済みなら何も変えない（supervisor も触らない）。
			if !written || old != *v {
				add("autonomy", strconv.Quote(string(*v)), string(old), string(*v))
				// supervisor が書いてあれば、モードと食い違わない値へ揃える（書いてなければ足さない）。
				if _, ok := declared["supervisor"]; ok {
					want := *v != AutonomyCautious
					add("supervisor", strconv.FormatBool(want), decl.Supervisor, want)
				}
			}
		}
		if len(in.SizeBudgets) > 0 {
			literal, changed, err := sizeBudgetsLiteral(data, exists, declared, decl, in.SizeBudgets)
			if err != nil {
				return &SettingsDeclarationFile{File: agentFileName, Err: err}
			}
			if len(changed) > 0 {
				edits = append(edits, jsonEdit{key: "size_budgets_usd", value: literal})
				for _, c := range changed {
					before[c.key], after[c.key] = c.old, c.next
					out.Changed = append(out.Changed, c.key)
				}
			}
		}
		if len(edits) == 0 {
			return nil
		}

		next, err := setTopLevelJSONValues(data, edits)
		if err != nil {
			return &SettingsDeclarationFile{File: agentFileName, Err: err}
		}
		if _, err := checkAgentDeclarationIn(s.Workspace(), next); err != nil {
			return fmt.Errorf("%w: 書き換えた後の %s が検査を通りません", ErrValidation, agentFileName)
		}
		att.addRelayTo(after)
		if err := rec.record("settings", settingsActivityEntityID, ActivityActionSettingsEdit, before, after); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		if err := replaceFile(path, next, mode); err != nil {
			return fmt.Errorf("%w: write %s: %w", ErrStoreError, agentFileName, err)
		}
		restore = func() error {
			if !exists {
				return os.Remove(path)
			}
			return replaceFile(path, data, mode)
		}
		out.Version = settingsVersion(next, true)
		return nil
	})
	if err != nil {
		if restore != nil {
			err = errors.Join(err, restore())
		}
		return nil, err
	}
	if len(out.Changed) > 0 {
		// 書き込みは済んでいるので、呼び出し元の打ち切り（画面を閉じた等）でコミットを止めない。
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settingsCommitTimeout)
		defer cancel()
		out.Commit = commitSettingsFile(cctx, git, s.Workspace(), path, "chore(flywheel): settings "+strings.Join(out.Changed, " "))
	}
	return out, nil
}

type sizeBudgetChange struct {
	key       string
	old, next float64
}

// sizeBudgetsLiteral は size_budgets_usd の新しい値（JSON のリテラル）と、実際に変わった枠の一覧を返す。
// 書いていない大きさ・種類は足し、書いてある値は、値が同じなら変えない。ほかのバイトは変えない。変わるものが無ければ
// 一覧が空。
func sizeBudgetsLiteral(data []byte, exists bool, declared map[string]json.RawMessage, decl *AgentDeclaration, in []SizeBudgetEdit) (string, []sizeBudgetChange, error) {
	keys, err := agentDeclaredKeys(data, exists)
	if err != nil {
		return "", nil, err
	}
	cur := map[string]SizeBudgetPair{"S": decl.SizeBudgetsUSD.S, "M": decl.SizeBudgetsUSD.M, "L": decl.SizeBudgetsUSD.L}
	var changes []sizeBudgetChange
	perSize := map[string][]jsonEdit{}
	for _, e := range in {
		old := cur[e.Size].Impl
		if e.Kind == "review" {
			old = cur[e.Size].Review
		}
		if keys.sizes[e.Size][e.Kind] && old == e.USD {
			continue
		}
		perSize[e.Size] = append(perSize[e.Size], jsonEdit{key: e.Kind, value: strconv.FormatFloat(e.USD, 'f', -1, 64)})
		changes = append(changes, sizeBudgetChange{key: SettingsSizeBudgetKey(e.Size, e.Kind), old: old, next: e.USD})
	}
	if len(changes) == 0 {
		return "", nil, nil
	}
	var sizes map[string]json.RawMessage
	raw := declared["size_budgets_usd"]
	if raw != nil {
		if err := json.Unmarshal(raw, &sizes); err != nil {
			return "", nil, err
		}
	}
	var sizeEdits []jsonEdit
	for _, size := range SettingsSizeKeys {
		edits := perSize[size]
		if len(edits) == 0 {
			continue
		}
		next, err := setObjectValues(sizes[size], edits)
		if err != nil {
			return "", nil, err
		}
		sizeEdits = append(sizeEdits, jsonEdit{key: size, value: strings.TrimRight(string(next), " \t\r\n")})
	}
	next, err := setObjectValues(raw, sizeEdits)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimRight(string(next), " \t\r\n"), changes, nil
}

// setObjectValues は JSON のオブジェクト raw（無い・空のオブジェクトなら nil か空）のキーの値を差し替え・足す。
// 空のとき（新しく作るとき）は 1 行の形（{"a": 1, "b": 2}）で作る。
func setObjectValues(raw []byte, edits []jsonEdit) ([]byte, error) {
	var members map[string]json.RawMessage
	if raw != nil {
		if err := json.Unmarshal(raw, &members); err != nil {
			return nil, err
		}
	}
	if len(members) > 0 {
		return setTopLevelJSONValues(raw, edits)
	}
	parts := make([]string, 0, len(edits))
	for _, e := range edits {
		parts = append(parts, strconv.Quote(e.key)+": "+e.value)
	}
	return []byte("{" + strings.Join(parts, ", ") + "}"), nil
}

// commitSettingsFile は path だけをパス指定でコミットする（backup の段と同じ条件。push しない）。
func commitSettingsFile(ctx context.Context, git WorkspaceGit, ws, path, message string) BackupResult {
	return commitWorkspacePaths(ctx, git, ws, []string{path}, message)
}

// commitWorkspacePaths は paths だけをパス指定でコミットする（どれかが Git の除外に当たれば ignored）。
func commitWorkspacePaths(ctx context.Context, git WorkspaceGit, ws string, paths []string, message string) BackupResult {
	if git == nil {
		return backupFailed("git is not available")
	}
	isTree, err := git.IsWorkTree(ctx, ws)
	if err != nil {
		return backupFailed("git: " + err.Error())
	}
	if !isTree {
		return BackupResult{Outcome: BackupNotGit}
	}
	for _, path := range paths {
		ignored, err := git.IsIgnored(ctx, ws, path)
		if err != nil {
			return backupFailed("git: " + err.Error())
		}
		if ignored {
			return BackupResult{Outcome: BackupIgnored}
		}
	}
	changed, err := git.HasChanges(ctx, ws, paths)
	if err != nil {
		return backupFailed("git: " + err.Error())
	}
	if !changed {
		return BackupResult{Outcome: BackupUnchanged}
	}
	reason, err := git.InterruptedState(ctx, ws)
	if err != nil {
		return backupFailed("git: " + err.Error())
	}
	if reason != "" {
		return backupFailed("not committed: " + reason)
	}
	sha, err := git.CommitPaths(ctx, ws, message, paths)
	if err != nil {
		return backupFailed("git commit: " + err.Error())
	}
	return BackupResult{Outcome: BackupCommitted, Commit: sha}
}

// replaceFile は一時ファイルへ書いてから path を置き換える。
func replaceFile(path string, data []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".agent-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	merr := f.Chmod(mode)
	serr := f.Sync()
	cerr := f.Close()
	err = errors.Join(werr, merr, serr, cerr)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// jsonEdit は最上位のキー 1 つの新しい値（JSON のリテラル）。
type jsonEdit struct{ key, value string }

// setTopLevelJSONValues は data（JSON のオブジェクト。空はファイルが無い）の最上位の値だけを差し替える。
// 無いキーは、最後の値の後ろへ先頭のキーと同じ字下げで足す。ほかのバイトは変えない。
func setTopLevelJSONValues(data []byte, edits []jsonEdit) ([]byte, error) {
	if len(data) == 0 {
		data = []byte("{}\n")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	open := int(dec.InputOffset())
	type span struct{ start, end int }
	spans := map[string][]span{}
	last := -1
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		last = int(dec.InputOffset())
		spans[key] = append(spans[key], span{last - len(raw), last})
	}

	type patch struct {
		span
		text string
	}
	var patches []patch
	var added []string
	for _, e := range edits {
		if found := spans[e.key]; len(found) > 0 {
			for _, sp := range found {
				patches = append(patches, patch{sp, e.value})
			}
			continue
		}
		added = append(added, strconv.Quote(e.key)+": "+e.value)
	}
	if len(added) > 0 {
		indent := string(data[open : open+len(data[open:])-len(bytes.TrimLeft(data[open:], " \t\r\n"))])
		if last < 0 {
			// 空のオブジェクト。
			end := open + bytes.IndexByte(data[open:], '}')
			patches = append(patches, patch{span{open, end}, "\n  " + strings.Join(added, ",\n  ") + "\n"})
		} else {
			if indent == "" {
				indent = " "
			}
			patches = append(patches, patch{span{last, last}, "," + indent + strings.Join(added, ","+indent)})
		}
	}

	// 後ろから当てると、前の位置がずれない。同じ位置では、値の差し替えより後ろへの追加を先に当てる。
	slices.SortFunc(patches, func(a, b patch) int {
		if a.start != b.start {
			return b.start - a.start
		}
		return b.end - a.end
	})
	out := slices.Clone(data)
	for _, p := range patches {
		out = slices.Concat(out[:p.start], []byte(p.text), out[p.end:])
	}
	return out, nil
}
