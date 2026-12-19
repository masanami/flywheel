// Package core は flywheel の core の公開 API を持つ。CLI（internal/cli）は
// この配下の公開関数だけを呼び、状態機械・承認・作業ログの規則や
// internal/core/internal/store を直接扱わない（P2。Go の internal 規則で
// store 配下は internal/core からしか import できない）。
//
// 本チケットでは、ストアを開く・ワークスペースを決める・init を行う部分だけを
// 実装する（課題・状態機械・承認は後続チケット）。
package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// Store はワークスペースの開いたストアへのハンドル。呼び出し側は使い終えたら
// 必ず Close する。
type Store struct {
	db        *store.DB
	workspace string
	// flowExecutable は form: flow の委譲先のコマンドの先頭に置く、自分の実行ファイルの絶対パス（SetFlowExecutable が渡す）。
	flowExecutable string
	// file は OpenWorkspace が開いたときのストアのファイル（IsCurrent が差し替えを
	// 検出する）。nil なら IsCurrent は常に true。
	file os.FileInfo

	// slotMu は同じプロセスの中のスロットの割り当てを直列にする（acquireSlot の 1 回の試行の
	// 「検査・作業ツリーの切り替え〔prepareSlot〕→ busy にする〔assignSlot〕」を囲む）。
	// 並行の委譲（候補ごとの goroutine）が同じスロットを切り替え合わないため（#526）。
	slotMu sync.Mutex

	// now はテストが時刻を差し替えるためのフック。nil なら time.Now を使う
	// （#9 §A-6）。internal/core のテストだけがこのフィールドへ直接代入する
	// （*Store は同一パッケージから生成されるため、公開セッターは持たない）。
	now func() time.Time

	// actor は actor 解決の入力元のテスト用の差し替え。nil ならパッケージ変数 actorSource
	// （本番の既定）を使う。パッケージ変数を書き換えずにテストごとに actor を固定でき、
	// t.Parallel にできる。本番 API には注入口を露出しない。
	actor *actorSourceFuncs

	// answerOptionUse は、選択肢で答える回答の書き込みの中で選ばれた識別を読む core の中の使う側（answerOptionUse）。nil なら何もしない。
	// 回答の処理が呼ぶが、使う側を入れるのは試験だけ（本番の使う側は S4c-1 が足す）。
	answerOptionUse answerOptionUse

	// fixWriters はコンフリクトの解消の確かめ（J5）の結果を書く、宛先ごとの口（judgment_j5_fix.go）。nil の口は何も書かない（統合先宛ては writeIntegrationFix を既定にする。反映先宛ては別の実装が足す）。
	fixWriters j5FixWriters

	// delegationWait は委譲の枠待ちの再評価の間隔のテスト用の差し替え。0 なら
	// delegationWaitInterval（既定）を使う。同じ理由で、パッケージ変数を書き換えない。
	delegationWait time.Duration

	// delegationWaited は委譲の候補が枠待ちに入る（再評価の間隔だけ待つ）直前に呼ぶテスト用の欄。
	// nil なら何もしない（本番の挙動は変わらない）。テストの偽の委譲が、固定の時間ではなく
	// 「別の候補が枠待ちに入ったこと」で待ち合わせるために使う。
	delegationWaited func()

	// slotAssigned は、スロットの割り当てと run の記録が確定した直後（記録の区間があれば、その中で許可の数を解放する前）に
	// 呼ぶテスト用の欄。nil なら何もしない。
	slotAssigned func()

	// reopenReadDone は、完了から戻す操作（T18）の、戻す前の読みが終わり、戻す書き込みを始める直前に呼ぶテスト用の欄
	// （読みと書き込みの間に別のプロセスの反映の段が動く並びを作る）。nil なら何もしない。
	reopenReadDone func()

	// treeListRead は、課題のツリーの読み取りが課題の一覧を読み終えた直後（同じ読み取りのトランザクションの中）に呼ぶテスト用の欄。
	// nil なら何もしない。読み取りの途中に別の接続が書いても、結果が一覧と同じ時点でそろうことの確かめに使う。
	treeListRead func()

	// insertActivity はテストが作業ログへの書き込みを失敗させるためのフック。
	// nil なら defaultInsertActivity を使う（#9 §A-3 の失敗注入。本番 API には
	// 注入口を露出しない）。
	insertActivity func(tx *sql.Tx, row activityRow) error

	// insertOccurrence はテストが発生（occurrence）への書き込みを失敗させるための
	// フック。nil なら defaultInsertOccurrence を使う。insertActivity と違い
	// activityRecorder を通らない経路（launchDelegation の mutateSlots・RunJudgment の
	// db.Write）の発生の挿入にも効く（挿入は insertOccurrenceRow 1 か所を通るため）。
	insertOccurrence func(tx *sql.Tx, row occurrenceRow) error

	// insertChallenge はテストが改修課題（J8 の写像）の課題の挿入を失敗させるためのフック。
	// nil なら何もしない。非 nil なら insertChallengeRow の直前に呼び、エラーを返せば挿入しない。
	// insertActivity と同じ流儀で、本番 API には注入口を露出しない。
	insertChallenge func(tx *sql.Tx, key ImprovementKey) error

	// fileDeferredFault はテストが、SV が L の計画を承認するときの残りの起票（受け持たない受入基準 1 件の課題の作成）を、基準の識別ごとに
	// 失敗させるためのフック。nil なら何もしない。非 nil なら、課題を作る直前に呼び、エラーを返せばその起票は誤りで終わる（承認は巻き戻る）。
	// insertChallenge と同じ流儀で、本番 API には注入口を露出しない。
	fileDeferredFault func(tx *sql.Tx, criterionID string) error

	// beforeCommit はテストが「1 つの書き込みトランザクションが BEGIN IMMEDIATE の
	// 書き込みロックを保持したまま止まる」状況を作るためのフック。mutate が
	// 渡された fn を成功させた直後・コミットする前に呼ぶ。nil なら何もしない
	// （#10 AC-36 の並行テスト専用。本番 API には注入口を露出しない）。
	// テスト専用: 非テストコードから設定してはならない（設定すると書き込み
	// ロックを保持したまま止まり、他プロセスを busy_timeout まで待たせる）。
	// 本番の生成経路（openExistingAt・openAtForInit）が nil のままであることは
	// TestStore_ProductionOpenPathsLeaveBeforeCommitNil が固定する。
	beforeCommit func()

	// heartbeatInterval・staleAfter は #81（judgment.go）のテストが
	// defaultHeartbeatInterval（60秒）・defaultStaleAfter（300秒）を短く
	// 差し替えるためのフック。ゼロ値（本番）ならそれぞれの既定値を使う。
	heartbeatInterval time.Duration
	staleAfter        time.Duration

	// lockHeartbeatInterval・lockStaleAfter は #83（cycle.go）のテストが
	// defaultLockHeartbeatInterval（60秒）・defaultLockStaleAfter（300秒）を
	// 短く差し替えるためのフック。ゼロ値（本番）ならそれぞれの既定値を使う。
	// heartbeatInterval・staleAfter（run の heartbeat・stale の回収）とは別の
	// 概念（サイクルの排他ロックの heartbeat・stale の回収）のため、値は同じ
	// 既定でも独立したフィールドとして持つ。
	lockHeartbeatInterval time.Duration
	// parallelMu・lastLive・lastLiveOK は、最後に宣言を読めたときの、動いているサイクルへ効かせる欄の値（live_settings.go。
	// 動いているサイクルのメモリにだけ持つ）。
	parallelMu sync.Mutex
	lastLive   liveSettings
	lastLiveOK bool
	// liveConnMu・lastLiveOps・lastLiveOpsOK は、最後に読めた form: flow の委譲先の操作の並び（live_connectors.go）。
	liveConnMu    sync.Mutex
	lastLiveOps   liveFlowOperations
	lastLiveOpsOK bool
	// namedLockPoll は順番を決める排他（backup・base_sync）の空きを待つ間隔（0 なら defaultNamedLockPoll。テストが差し替える）。
	namedLockPoll time.Duration
	// backupInterruptedWait は中断された周が書き出しの順番を待つ長さ（0 なら backupTimeout。テストが差し替える）。
	backupInterruptedWait time.Duration
	lockStaleAfter        time.Duration

	// roundWait はサイクルの回りの間の待ち（CycleRunInput.Wait が nil のときの既定）。nil なら実時間の待ち。
	// 試験だけが差し替える。
	roundWait func(ctx context.Context, d time.Duration) error
}

// currentTime は now が設定されていればそれを、なければ time.Now() を返す。
func (s *Store) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Close はストアへの接続を閉じる。
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	return s.db.Close()
}

// Workspace はこのストアが開いているワークスペースの絶対パスを返す。
func (s *Store) Workspace() string { return s.workspace }

// StorePath はストアファイルの絶対パスを返す。
func (s *Store) StorePath() string { return s.db.Path() }

// wrapStoreErr は internal/store の sentinel error を core の sentinel error へ
// 写像する（internal/cli/errors.go の設計メモにある案 (a)）。ストアを開く経路
// （Init・OpenWorkspace）専用: 開く操作はアプリケーションレベルの sentinel
// （ErrNotFound 等）を返すことが無いため、既知の2値以外はすべて ErrStoreError に
// 分類してよい。
func wrapStoreErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrTooNew):
		return ErrStoreTooNew
	case errors.Is(err, store.ErrTooOld):
		return ErrStoreTooOld
	case errors.Is(err, store.ErrNoSchema):
		return fmt.Errorf("%w: %w", ErrStoreNotFound, err)
	case errors.Is(err, store.ErrBusy):
		return ErrStoreBusy
	default:
		return fmt.Errorf("%w: %w", ErrStoreError, err)
	}
}

// classifyReadWriteErr は Store.mutate（store.DB.Write 経由）・GetChallenge・
// ListChallenges・ListActivities（store.DB.Read 経由）が返すエラーを分類する。
// これらの経路は、開く操作（wrapStoreErr が対象）と異なり、渡した関数
// （fn）自身がアプリケーションレベルの sentinel（ErrNotFound・ErrValidation・
// ErrTerminalState・ErrActorUnavailable 等）を意図して返すことがあるため、
// wrapStoreErr をそのまま使うと store_error に化けてしまう（レビュー指摘:
// store.ErrBusy が internal/core の sentinel に写像されず、書き込みロック
// 競合時の create/edit が store_busy ではなく internal_error になっていた）。
// ここでは低レベルのストアエラー（SQLITE_BUSY・スキーマ版が新しすぎる）だけを
// 写像し、それ以外（アプリケーションの sentinel を含む）はそのまま返す。
func classifyReadWriteErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrTooNew):
		return ErrStoreTooNew
	case errors.Is(err, store.ErrTooOld):
		return ErrStoreTooOld
	case errors.Is(err, store.ErrBusy):
		return ErrStoreBusy
	default:
		return err
	}
}

// openExistingAt は dir/.flywheel/flywheel.db を、既に存在するときだけ開く
// （OpenWorkspace が使う）。store 層自身が「既存のみ開く」モードを強制する
// ため、呼び出し前の os.Stat が TOCTOU で外れても新規作成はされない
// （fail-closed を store 層で保証する＝完了条件）。
func openExistingAt(dir string) (*Store, error) {
	migrations, err := store.Migrations()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStoreError, err)
	}
	// 開く前に識別する（開く間に差し替えられても、IsCurrent が次に検出する安全側に倒れる）。
	info, _ := os.Stat(storeDBPath(dir))
	db, err := store.OpenExisting(storeDBPath(dir), migrations)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	s := &Store{db: db, workspace: dir, file: info}
	s.fixWriters = s.defaultFixWriters()
	return s, nil
}

// OpenWorkspace は init 以外のコマンドが使うワークスペースの決定規則で
// ストアを開く。見つからなければ ErrStoreNotFound を返し、ストアは作らない
// （fail-closed）。
//
//   - --workspace または環境変数 FLYWHEEL_WORKSPACE が明示されたときは、
//     親ディレクトリへは遡らず、その dir だけを見る（docs/features/m1-core.md
//     AC「--workspace <dir> を指定したコマンドは、カレントディレクトリに
//     関係なく <dir>/.flywheel/flywheel.db を使う」）。
//   - どちらも指定されていないときだけ、カレントディレクトリから親へ遡って
//     最初に見つかる .flywheel/flywheel.db を使う。
func OpenWorkspace(workspaceFlag string) (*Store, error) {
	base, explicit, err := resolveBaseDirExplicit(workspaceFlag)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStoreError, err)
	}

	if explicit {
		if !storeExistsAt(base) {
			return nil, ErrStoreNotFound
		}
		return openExistingAt(base)
	}

	dir, ok := findWorkspace(base)
	if !ok {
		return nil, ErrStoreNotFound
	}
	return openExistingAt(dir)
}

// InitResult は Init の結果。
type InitResult struct {
	Workspace string // ワークスペースの絶対パス
	StorePath string // ストアファイルの絶対パス
	Created   bool   // この呼び出しでストアを新規作成したか（false なら冪等な再実行）
	// ClaudeSettingsCreated はこの呼び出しでワークスペースの Claude Code の設定のファイルを作ったか。
	ClaudeSettingsCreated bool
}

// gitignoreContents は .flywheel/.gitignore の内容（D10: ストアを Git で追跡
// させない。付随ファイル -wal・-shm も除外する）。runs/ は #81
// （docs/features/m3-invoker-delegation.md §invoker の共通の規則「run の
// 保存先を作るとき、.flywheel/.gitignoreにrunsを除外する行が無ければ足す」）
// が足した。init の時点でこの行を含めておくことで、通常の運用（init が
// 必ず先に走る）では invoker 側の追記（internal/invoker/gitignore.go の
// ensureRunsGitignoreEntry。.gitignore が後から削除された場合の保険）に
// 頼らずに済む（self-review 指摘 round1: 2つの書き手が異なる既定内容で
// 新規作成すると、先に書いた側の内容だけが残る競合があった）。
const gitignoreContents = "# flywheel が生成する。手で編集しない。\nflywheel.db\nflywheel.db-wal\nflywheel.db-shm\nruns/\nworktrees/\nflow/\nspecs/\nrequirements/\nrequest-inbox/\nmigration-backup/\nbenchmark/\nexport.json\n"

// Init は `flywheel init` の本体。--workspace → 環境変数 FLYWHEEL_WORKSPACE →
// カレントディレクトリの順で対象のディレクトリを決め（親ディレクトリへの
// 遡り探索はしない＝PD6）、そこに .flywheel/flywheel.db を作る。既にあれば
// 何も変えずに成功する（冪等）。スキーマ版がこのバイナリの知る最新版より
// 新しければ、ストアのファイル・.gitignore のどちらも一切変えずに
// ErrStoreTooNew を返す。
//
// ワークスペースの .claude/settings.json が無ければ作る（writeClaudeSettingsIfMissing）。
//
// 順序は「ストアを開いて版の検査に成功した後に .gitignore を書く」（レビュー
// 指摘）: 版が新しすぎて開けない場合に .gitignore だけが書き換わる、という
// 部分適用を避ける。.gitignore は不在のときだけ作り、既存の内容（利用者が
// 追記した行を含む）には触れない（再実行は「何も変えずに成功」）。
func Init(workspaceFlag string) (*InitResult, error) {
	base, err := resolveBaseDir(workspaceFlag)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStoreError, err)
	}

	flywheelDir := filepath.Join(base, flywheelDirName)
	dbPath := storeDBPath(base)

	if err := os.MkdirAll(flywheelDir, 0o755); err != nil {
		return nil, fmt.Errorf("%w: create %s: %w", ErrStoreError, flywheelDir, err)
	}

	s, created, err := openAtForInit(base)
	if err != nil {
		return nil, err
	}
	if err := s.Close(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStoreError, err)
	}

	if err := writeGitignoreIfMissing(flywheelDir); err != nil {
		return nil, err
	}

	settingsCreated, err := writeClaudeSettingsIfMissing(base)
	if err != nil {
		return nil, err
	}

	return &InitResult{Workspace: base, StorePath: dbPath, Created: created, ClaudeSettingsCreated: settingsCreated}, nil
}

// MigrateResult は MigrateWorkspace の結果。Backup は移行の前に取った控え（VACUUM INTO の
// 1 ファイル）のパスで、移行が要らなかったときは空。
type MigrateResult struct {
	Workspace   string
	FromVersion int
	ToVersion   int
	Backup      string
	// GitignoreAdded は移行の後に .flywheel/.gitignore へ足した行（控えの前に足す migration-backup/ は含まない）。
	GitignoreAdded []string
}

// migrationBackupDirName はワークスペースの .flywheel の下で、明示の移行の前に取る控えの置き場。
const migrationBackupDirName = "migration-backup"

// MigrateWorkspace は workspaceDir（ワークスペースのディレクトリ。必須で、親へは遡らない）の既存の
// ストアを、明示の操作としてこのバイナリの最新版まで前方へ移行する。ストアを開く操作（OpenWorkspace）は
// 黙って移行しないので、移行してよい経路（更新・`flywheel migrate`）だけがこれを呼ぶ。
// 移行が要るときは、先に更新と同じ方式（読み取り専用で開いた VACUUM INTO）で控えを
// <workspace>/.flywheel/migration-backup/ の下へ取り、その後に移行する。
// ストアが無い・スキーマが無ければ ErrStoreNotFound、新しすぎれば ErrStoreTooNew を返し、
// どちらもファイルを変えない。移行済みならストアは変えない。
// 成功する回は、移行の要否に関わらず .flywheel/.gitignore へ足りない行を足す（AddMissingGitignoreLines）。
// ただし更新のために移行する子（MigrateWorkspaceUnderLease の HeldByUpdate）は足さない。
func MigrateWorkspace(ctx context.Context, workspaceDir string) (*MigrateResult, error) {
	return MigrateWorkspaceUnderLease(ctx, workspaceDir, nil)
}

// MigrateWorkspaceUnderLease は MigrateWorkspace と同じだが、lease が更新の排他を受け継いだもの
// （HeldByUpdate）なら、ワークスペース側の控えを取らない。更新はインストールの updates の下に
// 自分の控えを持ち、失敗したらそこから巻き戻すので、控えを二重に取らない。
func MigrateWorkspaceUnderLease(ctx context.Context, workspaceDir string, lease *InstallationLease) (*MigrateResult, error) {
	if workspaceDir == "" {
		return nil, fmt.Errorf("%w: the workspace directory is required (migrate never searches parent directories)", ErrValidation)
	}
	base, err := filepath.Abs(workspaceDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStoreError, err)
	}
	if !storeExistsAt(base) {
		return nil, ErrStoreNotFound
	}
	migrations, err := store.Migrations()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStoreError, err)
	}
	latest, err := LatestSchemaVersion()
	if err != nil {
		return nil, err
	}
	path := storeDBPath(base)
	from, err := store.ReadSchemaVersion(ctx, path)
	if err != nil {
		return nil, wrapStoreErr(err)
	}
	result := &MigrateResult{Workspace: base, FromVersion: from, ToVersion: latest}
	if from < latest && lease.HeldByUpdate() && lease.gitignorePass {
		// .gitignore だけを足す回は、移行がすべて済んだ後にしか呼ばれない。控えの無い移行をしない。
		return nil, fmt.Errorf("%w: the store at version %d needs migration; the .gitignore pass of an update does not migrate", ErrStoreError, from)
	}
	if from < latest && !lease.HeldByUpdate() {
		// 古い内容の .gitignore（migration-backup/ の行が無い）のワークスペースでも、ストア全体の写しを
		// Git に見せないよう、控えを書く前に行を足す。
		if err := ensureGitignoreDir(base, migrationBackupDirName); err != nil {
			return nil, err
		}
		dir := filepath.Join(base, flywheelDirName, migrationBackupDirName)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrStoreError, err)
		}
		dest := filepath.Join(dir, fmt.Sprintf("flywheel-v%d-%s.db", from, time.Now().UTC().Format("20060102T150405.000000000Z")))
		made, err := store.BackupForMigration(ctx, path, dest, latest)
		if err != nil {
			_ = os.Remove(dir) // 空のときだけ消える
			return nil, wrapStoreErr(err)
		}
		if made {
			result.Backup = dest
		}
	}
	if err := store.MigrateExisting(path, migrations); err != nil {
		if result.Backup != "" {
			return nil, fmt.Errorf("%w (the store before the migration is backed up at %s)", wrapStoreErr(err), result.Backup)
		}
		return nil, wrapStoreErr(err)
	}
	// 更新のために移行する子（HeldByUpdate）は .gitignore を変えない。更新は、移行がすべて成功した
	// 後に別の回（gitignorePass）で足す（addGitignoreLinesWithNewBinary）ので、巻き戻した更新で行だけが残らない。
	if lease.HeldByUpdate() && !lease.gitignorePass {
		return result, nil
	}
	added, err := AddMissingGitignoreLines(base)
	if err != nil {
		switch {
		case result.Backup != "":
			return nil, fmt.Errorf("the store was migrated (the store before the migration is backed up at %s) but .gitignore was not updated: %w", result.Backup, err)
		case from < latest:
			return nil, fmt.Errorf("the store was migrated but .gitignore was not updated: %w", err)
		}
		return nil, err
	}
	result.GitignoreAdded = added
	return result, nil
}

// openAtForInit は openAt と同じくストアを開く（存在しなければ作る）が、
// この呼び出しが新規作成だったか（store.DB.WasCreated）も返す。事前の
// os.Stat ではなく、開いた時点の PRAGMA user_version が 0 だったかで判定する
// （store.Open が読む値であり、呼び出し前後でファイルの状態を別途見る必要が
// ない）。
func openAtForInit(dir string) (*Store, bool, error) {
	migrations, err := store.Migrations()
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrStoreError, err)
	}
	db, err := store.OpenForInit(storeDBPath(dir), migrations)
	if err != nil {
		return nil, false, wrapStoreErr(err)
	}
	s := &Store{db: db, workspace: dir}
	s.fixWriters = s.defaultFixWriters()
	return s, db.WasCreated(), nil
}

// EnsureWorkspaceGitignore は workspace/.flywheel/.gitignore が無ければ、
// gitignoreContents（D10。flywheel.db・-wal・-shm・runs/を除外する）で作る。
// 既にあれば一切変更しない（writeGitignoreIfMissingと同じ規則を、workspace
// からの相対パスで呼べる形で公開する）。
//
// self-review 指摘（round3, code-reviewer PLAUSIBLE）: internal/invoker の
// ensureRunsGitignoreEntry が「.gitignoreが無ければ何もしない」に倒すと、
// §invoker の共通の規則「run の保存先を作るとき…runs/を除外する行が
// 無ければ足す」を「.gitignoreが元から無いケース」で満たせなくなる。
// invoker はこの関数を呼ぶことで、無ければ core が持つ完全な内容
// （flywheel.db等を含む）で作る（狭い内容の.gitignoreを作ってD10の保護を
// 失わせる経路を残さない）。
func EnsureWorkspaceGitignore(workspace string) error {
	return writeGitignoreIfMissing(filepath.Join(workspace, flywheelDirName))
}

func writeGitignoreIfMissing(flywheelDir string) error {
	path := filepath.Join(flywheelDir, ".gitignore")
	if _, statErr := os.Stat(path); statErr == nil {
		return nil
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("%w: stat %s: %w", ErrStoreError, path, statErr)
	}
	if err := os.WriteFile(path, []byte(gitignoreContents), 0o644); err != nil {
		return fmt.Errorf("%w: write %s: %w", ErrStoreError, path, err)
	}
	return nil
}
