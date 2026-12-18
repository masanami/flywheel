package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// --- .flywheel/agent.json（宣言）§IF / API ---
//
// docs/features/m3-invoker-delegation.md §IF / API「.flywheel/agent.json」に
// 定める形。読み込みと検証（LoadAgentDeclaration）・既定値の適用は本チケット
// （#79）の範囲。position_file を要求する J1・J2 の入口（classify・plan・
// cycle）への結線は #84〜#86 の範囲（このファイルは RequirePositionFile で
// 手段だけを用意する）。

// agentFileName はワークスペース直下の宣言ファイル名。
const agentFileName = "agent.json"

// agentFilePath は base の下の宣言ファイルの絶対パスを返す。
func agentFilePath(base string) string {
	return filepath.Join(base, flywheelDirName, agentFileName)
}

// 既定値（docs/features/m3-invoker-delegation.md §IF / API の例の値）。
// position_file だけは既定を持たない（AgentDeclaration.PositionFile の
// 零値 "" が「既定なし・未設定」を表す）。
const (
	defaultCycleBudgetUSD     = 300.0
	defaultMaxRunBudgetUSD    = 200.0
	defaultTimeoutJudgmentSec = 900
	defaultTimeoutDelegateSec = 14400
	defaultMaxParallelRuns    = 2
	// defaultReworkLimit は rework_limit の既定。完了の検証の「満たしていない」は保留を立てずに直しへ回し、1 回直しても満たさないとき（2 回目）に止める（flywheel#1975）。
	defaultReworkLimit  = 2
	defaultFailureLimit = 2
	// defaultImproveThreshold は improve_threshold の既定（改修の提案を作る発生の件数のしきい値）。
	defaultImproveThreshold = 10
	// proposal_limit の既定は defaultProposalLimit（proposal.go）。
	// defaultCyclePollIntervalSec は cycle_poll_interval_sec の既定（秒）。
	defaultCyclePollIntervalSec = 30

	// defaultMemoryDir は memory_dir の既定（ワークスペースからの相対パス）。
	defaultMemoryDir = "memory"
	// defaultMemoryWriteFiles・defaultMemoryWriteBytes は memory_write_limit の
	// 既定（1 回の J6 で書ける記憶の件数と、1 件の大きさ〔バイト〕）。
	defaultMemoryWriteFiles = 5
	defaultMemoryWriteBytes = 8192
)

// defaultChatApprovableOperations は chat_approvable_operations の既定（main マージ・削除・外への送信・その他の
// すべて。絞るのは宣言）。呼び出しごとに新しい切り片を返し、既定の値を共有して書き換えられないようにする。
func defaultChatApprovableOperations() []OperationKind {
	return []OperationKind{OperationKindRelease, OperationKindDelete, OperationKindExternalSend, OperationKindOther}
}

var defaultSizeBudgetsUSD = SizeBudgetsUSD{
	S: SizeBudgetPair{Impl: 30, Review: 25},
	M: SizeBudgetPair{Impl: 50, Review: 30},
	L: SizeBudgetPair{Impl: 100, Review: 40},
}

var defaultJudgmentBudgetUSD = JudgmentBudgetUSD{J1: 1, J2: 5, J3: 3, J4: 2, J5: 5, J6: 2, J8: 5, J10: 3, SV: 5}

// SizeBudgetPair はサイズ1段（S・M・L のいずれか）の実装・レビューの予算(USD)。
type SizeBudgetPair struct {
	Impl   float64
	Review float64
}

// SizeBudgetsUSD は size_budgets_usd（S・M・L の3段）。
type SizeBudgetsUSD struct {
	S SizeBudgetPair
	M SizeBudgetPair
	L SizeBudgetPair
}

// JudgmentBudgetUSD は judgment_budget_usd（判断点 J1〜J6・J8・J10・SV ごとの上限額）。
// J4 は宣言に書いてあっても読めるが、使わない（子の問いに答える判断点は、S4b-3 でスーパーバイザーの判断点へ移す）。
type JudgmentBudgetUSD struct {
	J1, J2, J3, J4, J5, J6, J8, J10, SV float64
}

// AgentTimeoutSec は timeout_sec（判断の呼び出し・委譲の時間の上限、秒）。
type AgentTimeoutSec struct {
	Judgment int
	Delegate int
}

// MemoryWriteLimit は memory_write_limit（1 回の J6 で書ける記憶の上限）。
type MemoryWriteLimit struct {
	// Files は 1 回の出力で書ける記憶の件数の上限。
	Files int
	// Bytes は 1 件の大きさの上限（作成は書くファイル全体、追記は足す分）。
	Bytes int
}

// AgentDeclaration は .flywheel/agent.json の中身（LoadAgentDeclaration の
// 戻り値）。ファイルが無い場合もこの型の値（全既定値）を返す
// （docs/features/m3-invoker-delegation.md「不在を『上限なし』に縮退させない」）。
type AgentDeclaration struct {
	Version           int
	PrimaryEngine     string // 未指定は Claude。
	PositionFile      string // "" は「省略・未設定」（既定を持たない）
	CycleBudgetUSD    float64
	SizeBudgetsUSD    SizeBudgetsUSD
	MaxRunBudgetUSD   float64
	JudgmentBudgetUSD JudgmentBudgetUSD
	TimeoutSec        AgentTimeoutSec
	MaxParallelRuns   int
	ReworkLimit       int
	FailureLimit      int
	// ImproveThreshold は improve_threshold（正の整数。既定 10）。
	ImproveThreshold int
	// ProposalLimit は proposal_limit（正の整数。計画の承認待ちに同時に並べる提案の数。既定 5）。
	ProposalLimit int
	// CyclePollIntervalSec は cycle_poll_interval_sec（1 以上の整数〔秒〕。既定 30）。
	CyclePollIntervalSec int
	// AutoCycle は auto_cycle（自動でサイクルを始めるか。既定は真）。
	AutoCycle bool
	// Supervisor は supervisor（スーパーバイザーの判断点を使うか。既定は真）。偽のとき、保留をスーパーバイザー待ちにしない
	// （区切り S4a までと同じ動き）。
	Supervisor bool
	// Autonomy は autonomy（自走のモード）に明示した値。書いていなければ空。効いているモードは Mode()、
	// モードから導いた「SV を使うか」は UsesSupervisor() で読む（Supervisor を直接読まない）。
	Autonomy AutonomyMode
	// SupervisorDeclared は agent.json が supervisor を書いていたか。
	SupervisorDeclared bool

	// MemoryDir は memory_dir（記憶の置き場。ワークスペースからの相対パスで、
	// filepath.Clean 済み。絶対パスとワークスペースの外へ出る値は読み込みで
	// config_invalid にする）。MemoryWriteLimit は memory_write_limit。
	MemoryDir        string
	MemoryWriteLimit MemoryWriteLimit
	// MemoryDirDeclared は agent.json が memory_dir を宣言していたか（省略して既定の
	// `memory` を使ったときは false）。backup の段は、宣言したときだけ memory_dir をコミットする。
	MemoryDirDeclared bool

	// BackupDir は backup_dir（ストアの控えの置き場。ワークスペースの外の絶対パスで filepath.Clean 済み）。
	// BackupDirDeclared が偽なら空で、既定の置き場（~/.local/share/flywheel/backups/）を使う。
	BackupDir         string
	BackupDirDeclared bool

	// ChatApprovableOperations は chat_approvable_operations（欄から承認できる不可逆操作の種類。
	// 項目が無いときはすべての種類〔release・delete・external_send・other〕。空の一覧は「どの種類も承認できない」で、項目が無いこととは別）。
	ChatApprovableOperations []OperationKind

	// DefaultsUsed は、agent.json 自体が無かった、または position_file を除く
	// いずれかのキー（ネストした葉の値を含む）が省略され既定値を適用した
	// ことを表す。呼び出し側（#86 の cycle 等）が `config_defaults_used` に
	// "agent.json" を含めるかどうかの判定に使う。
	DefaultsUsed bool
}

// AutonomyMode は自走のモード（agent.json の autonomy）。
type AutonomyMode string

const (
	// AutonomyCautious は控えめ（止まったものはすべてすぐ人へ。いまの supervisor が偽の振る舞い）。
	AutonomyCautious AutonomyMode = "cautious"
	// AutonomyStandard は標準（いまの supervisor が真の振る舞い）。
	AutonomyStandard AutonomyMode = "standard"
	// AutonomyDelegated は任せる（S1 では標準と同じ振る舞い）。
	AutonomyDelegated AutonomyMode = "delegated"
)

// AutonomyModes は受け付けるモードの並び。
var AutonomyModes = []AutonomyMode{AutonomyCautious, AutonomyStandard, AutonomyDelegated}

// ValidAutonomyMode は m が受け付けるモードか（完全一致）。
func ValidAutonomyMode(m string) bool {
	return slices.Contains(AutonomyModes, AutonomyMode(m))
}

// autonomyInvalidMessage は autonomy の値の誤りの文。
const autonomyInvalidMessage = "autonomy: must be one of cautious, standard, delegated"

// Mode は効いているモード。autonomy があればそれ、無ければ supervisor（偽は控えめ・真は標準）、どちらも無ければ標準。
func (d *AgentDeclaration) Mode() AutonomyMode {
	if d == nil {
		return AutonomyStandard
	}
	if d.Autonomy != "" {
		return d.Autonomy
	}
	if !d.Supervisor {
		return AutonomyCautious
	}
	return AutonomyStandard
}

// UsesSupervisor はモードから導いた「SV を使うか」（控えめは偽、標準・任せるは真）。宣言が無い（nil）ときは真。
// core の中の supervisor の振る舞いは、宣言の Supervisor ではなくこれを見る。
func (d *AgentDeclaration) UsesSupervisor() bool { return d.Mode() != AutonomyCautious }

// AutonomyIsDefault は autonomy も supervisor も書いていない既定のモードか。
func (d *AgentDeclaration) AutonomyIsDefault() bool {
	return d == nil || (d.Autonomy == "" && !d.SupervisorDeclared)
}

// defaultAgentDeclaration は agent.json が無い場合に使う、全既定値の
// AgentDeclaration を返す（PositionFile は既定を持たないため空文字列）。
func defaultAgentDeclaration() *AgentDeclaration {
	return &AgentDeclaration{
		Version:              1,
		CycleBudgetUSD:       defaultCycleBudgetUSD,
		SizeBudgetsUSD:       defaultSizeBudgetsUSD,
		MaxRunBudgetUSD:      defaultMaxRunBudgetUSD,
		JudgmentBudgetUSD:    defaultJudgmentBudgetUSD,
		TimeoutSec:           AgentTimeoutSec{Judgment: defaultTimeoutJudgmentSec, Delegate: defaultTimeoutDelegateSec},
		MaxParallelRuns:      defaultMaxParallelRuns,
		ReworkLimit:          defaultReworkLimit,
		FailureLimit:         defaultFailureLimit,
		ImproveThreshold:     defaultImproveThreshold,
		ProposalLimit:        defaultProposalLimit,
		CyclePollIntervalSec: defaultCyclePollIntervalSec,
		AutoCycle:            true,
		Supervisor:           true,

		MemoryDir:        defaultMemoryDir,
		MemoryWriteLimit: MemoryWriteLimit{Files: defaultMemoryWriteFiles, Bytes: defaultMemoryWriteBytes},

		ChatApprovableOperations: defaultChatApprovableOperations(),
		DefaultsUsed:             true,
	}
}

// LoadAgentDeclaration は base（ワークスペースの基点ディレクトリ）の下の
// .flywheel/agent.json を読み、検証する。ファイルが無ければエラーにせず、
// 全既定値の *AgentDeclaration（DefaultsUsed: true）を返す（sources.json とは
// 異なり、agent.json の不在は config_not_found ではない。§宣言「agent.json が
// 無い、またはキーを省略したときは…既定値として扱い」）。
//
// JSON として解釈できない・未知のキー（最上位・size_budgets_usd・
// judgment_budget_usd・timeout_sec のいずれの階層も）・型違い・金額が 0 以下・
// 整数であるべき値が整数でない場合はすべて ErrConfigInvalid（fail-closed。
// 何も起動・変更しない。読み込みは os.ReadFile の読み取りだけで、失敗時も
// ワークスペースには何も書かない）。
func LoadAgentDeclaration(base string) (*AgentDeclaration, error) {
	path := agentFilePath(base)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return defaultAgentDeclaration(), nil
		}
		return nil, fmt.Errorf("%w: read %s: %w", ErrConfigInvalid, path, err)
	}

	decl, err := checkAgentDeclarationIn(base, data)
	if err != nil {
		if errors.Is(err, ErrConfigInvalid) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: parse %s: %w", ErrConfigInvalid, path, err)
	}
	return decl, nil
}

// checkAgentDeclarationIn は checkAgentDeclaration に、base を知らないと決まらない検査
// （backup_dir がワークスペースの中でないこと）を足す。読み込みと設定の更新が同じ検査を使う。
func checkAgentDeclarationIn(base string, data []byte) (*AgentDeclaration, error) {
	decl, err := checkAgentDeclaration(data)
	if err != nil {
		return nil, err
	}
	if decl.BackupDirDeclared && backupDirInsideWorkspace(base, decl.BackupDir) {
		return nil, fmt.Errorf("%w: backup_dir: must be outside the workspace, got %q", ErrConfigInvalid, decl.BackupDir)
	}
	return decl, nil
}

// checkAgentDeclaration は中身を解釈して検査する（読み込みと、書き換える前の検査が同じ規則を使う）。
// 解釈の失敗はそのまま、検査の失敗は ErrConfigInvalid で返す。
func checkAgentDeclaration(data []byte) (*AgentDeclaration, error) {
	decl, err := parseAgentDeclaration(data)
	if err != nil {
		return nil, err
	}
	if err := decl.validate(); err != nil {
		return nil, err
	}
	return decl, nil
}

// JudgmentBudgetFor は判断点 j（J1〜J6・J8・J10・SV）の1回の呼び出しの上限額
// （judgment_budget_usd.<j>）を返す（#83・§予算ガード「判断の呼び出しの
// --max-budget-usd は、judgment_budget_usd の値」）。呼び出し元
// （#84〜#86の判断点の入口）は、この値を RunJudgmentInput.MaxBudgetUSD に
// 渡す。j が J1〜J6・J8 の外なら 0 を返す【仮定】（呼び出し元はJ1〜J6・J8の
// いずれかしか渡さない。core.JudgmentPoint.valid() で事前に検査されている前提）。
func (d *AgentDeclaration) JudgmentBudgetFor(j JudgmentPoint) float64 {
	switch j {
	case JudgmentJ1:
		return d.JudgmentBudgetUSD.J1
	case JudgmentJ2:
		return d.JudgmentBudgetUSD.J2
	case JudgmentJ3:
		return d.JudgmentBudgetUSD.J3
	case JudgmentJ4:
		return d.JudgmentBudgetUSD.J4
	case JudgmentJ5:
		return d.JudgmentBudgetUSD.J5
	case JudgmentJ6:
		return d.JudgmentBudgetUSD.J6
	case JudgmentJ8:
		return d.JudgmentBudgetUSD.J8
	case JudgmentJ10:
		return d.JudgmentBudgetUSD.J10
	case JudgmentSV:
		return d.JudgmentBudgetUSD.SV
	default:
		return 0
	}
}

// SizeBudgetFor はサイズ size の予算の既定（size_budgets_usd.<size>。#85・
// §J2「実装枠・レビュー対応枠の額が出力に無ければ、サイズとサイズごとの予算の
// 既定から決める」）を返す。size が S・M・L の外なら ok=false。
func (d *AgentDeclaration) SizeBudgetFor(size JudgmentSize) (SizeBudgetPair, bool) {
	switch size {
	case JudgmentSizeS:
		return d.SizeBudgetsUSD.S, true
	case JudgmentSizeM:
		return d.SizeBudgetsUSD.M, true
	case JudgmentSizeL:
		return d.SizeBudgetsUSD.L, true
	default:
		return SizeBudgetPair{}, false
	}
}

// RequirePositionFile は d.PositionFile が設定されており、base からの相対
// パスとして存在するファイルを指すことを確認する。J1・J2 の入口
// （#84〜#86。ここでは結線しない）がこれを呼ぶことを想定する
// （docs/features/m3-invoker-delegation.md「position_file が無い…または
// 指すファイルが無いときは、J1・J2 を起動せずに config_invalid で終わる」）。
func (d *AgentDeclaration) RequirePositionFile(base string) error {
	if d.PositionFile == "" {
		return fmt.Errorf("%w: position_file is required to run J1/J2", ErrConfigInvalid)
	}
	p := filepath.Join(base, d.PositionFile)
	if _, err := os.Stat(p); err != nil {
		return fmt.Errorf("%w: position_file %q does not exist: %w", ErrConfigInvalid, d.PositionFile, err)
	}
	return nil
}

var agentTopLevelKeys = map[string]bool{
	"version": true, "primary_engine": true, "position_file": true, "cycle_budget_usd": true,
	"size_budgets_usd": true, "max_run_budget_usd": true, "judgment_budget_usd": true,
	"timeout_sec": true, "max_parallel_runs": true, "rework_limit": true, "failure_limit": true, "improve_threshold": true,
	"proposal_limit":          true,
	"cycle_poll_interval_sec": true, "auto_cycle": true, "supervisor": true, "autonomy": true,
	"memory_dir": true, "memory_write_limit": true, "backup_dir": true,
	"chat_approvable_operations": true,
}

var memoryWriteLimitKeys = map[string]bool{"files": true, "bytes": true}

var sizeBudgetsSizeKeys = map[string]bool{"S": true, "M": true, "L": true}
var sizeBudgetPairKeys = map[string]bool{"impl": true, "review": true}
var judgmentBudgetKeys = map[string]bool{"J1": true, "J2": true, "J3": true, "J4": true, "J5": true, "J6": true, "J8": true, "J10": true, "SV": true}
var agentTimeoutSecKeys = map[string]bool{"judgment": true, "delegate": true}

// parseAgentDeclaration は data を AgentDeclaration へ変換する。省略された
// キー（position_file を除く。ネストした葉の値を含む）には既定値を入れ、
// DefaultsUsed をその旨立てる。
func parseAgentDeclaration(data []byte) (*AgentDeclaration, error) {
	raw, err := decodeStrictJSONObject(data)
	if err != nil {
		return nil, err
	}
	if err := rejectRemovedKeys(raw, []string{"conflict_prediction_budget_usd", "serial_judgment_cycle_budget_usd", "behind_update_limit", "chat_tools", "chat_max_turns", "chat_timeout_sec"}, "top-level"); err != nil {
		return nil, err
	}
	if err := rejectUnknownKeys(raw, agentTopLevelKeys, "top-level"); err != nil {
		return nil, err
	}

	decl := &AgentDeclaration{}
	usedDefault := false

	if v, ok := raw["version"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return nil, fmt.Errorf("version: %w", err)
		}
		decl.Version = i
	} else {
		decl.Version = 1
		usedDefault = true
	}

	if v, ok := raw["primary_engine"]; ok {
		if err := json.Unmarshal(v, &decl.PrimaryEngine); err != nil || (decl.PrimaryEngine != "claude" && decl.PrimaryEngine != "codex") {
			return nil, fmt.Errorf("primary_engine: must be claude or codex")
		}
	}
	if v, ok := raw["position_file"]; ok {
		// self-review 指摘: json.Unmarshal は非ポインタの string を null で
		// 変えない（"" のまま）ため、明示的な null を拒否せずに通すと
		// 「省略」と区別できず、型違いを静かに素通りさせてしまう。
		if isJSONNull(v) {
			return nil, fmt.Errorf("position_file: must not be null")
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return nil, fmt.Errorf("position_file: %w", err)
		}
		decl.PositionFile = s
	}
	// position_file を省略した場合は既定を持たない（usedDefault は立てない）。

	if v, ok := raw["cycle_budget_usd"]; ok {
		f, err := decodeUSDAmount(v)
		if err != nil {
			return nil, fmt.Errorf("cycle_budget_usd: %w", err)
		}
		decl.CycleBudgetUSD = f
	} else {
		decl.CycleBudgetUSD = defaultCycleBudgetUSD
		usedDefault = true
	}

	if v, ok := raw["max_run_budget_usd"]; ok {
		f, err := decodeUSDAmount(v)
		if err != nil {
			return nil, fmt.Errorf("max_run_budget_usd: %w", err)
		}
		decl.MaxRunBudgetUSD = f
	} else {
		decl.MaxRunBudgetUSD = defaultMaxRunBudgetUSD
		usedDefault = true
	}

	if v, ok := raw["max_parallel_runs"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return nil, fmt.Errorf("max_parallel_runs: %w", err)
		}
		decl.MaxParallelRuns = i
	} else {
		decl.MaxParallelRuns = defaultMaxParallelRuns
		usedDefault = true
	}

	if v, ok := raw["rework_limit"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return nil, fmt.Errorf("rework_limit: %w", err)
		}
		decl.ReworkLimit = i
	} else {
		decl.ReworkLimit = defaultReworkLimit
		usedDefault = true
	}

	if v, ok := raw["failure_limit"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return nil, fmt.Errorf("failure_limit: %w", err)
		}
		decl.FailureLimit = i
	} else {
		decl.FailureLimit = defaultFailureLimit
		usedDefault = true
	}

	if v, ok := raw["improve_threshold"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return nil, fmt.Errorf("improve_threshold: %w", err)
		}
		decl.ImproveThreshold = i
	} else {
		decl.ImproveThreshold = defaultImproveThreshold
		usedDefault = true
	}

	if v, ok := raw["proposal_limit"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return nil, fmt.Errorf("proposal_limit: %w", err)
		}
		decl.ProposalLimit = i
	} else {
		decl.ProposalLimit = defaultProposalLimit
		usedDefault = true
	}

	if v, ok := raw["cycle_poll_interval_sec"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return nil, fmt.Errorf("cycle_poll_interval_sec: %w", err)
		}
		decl.CyclePollIntervalSec = i
	} else {
		decl.CyclePollIntervalSec = defaultCyclePollIntervalSec
		usedDefault = true
	}

	if v, ok := raw["auto_cycle"]; ok {
		var b bool
		if isJSONNull(v) || json.Unmarshal(v, &b) != nil {
			return nil, fmt.Errorf("auto_cycle: must be a boolean")
		}
		decl.AutoCycle = b
	} else {
		decl.AutoCycle = true
		usedDefault = true
	}

	if v, ok := raw["supervisor"]; ok {
		var b bool
		if isJSONNull(v) || json.Unmarshal(v, &b) != nil {
			return nil, fmt.Errorf("supervisor: must be a boolean")
		}
		decl.Supervisor = b
		decl.SupervisorDeclared = true
	} else {
		decl.Supervisor = true
		usedDefault = true
	}

	if v, ok := raw["autonomy"]; ok {
		var str string
		if isJSONNull(v) || json.Unmarshal(v, &str) != nil || !ValidAutonomyMode(str) {
			return nil, errors.New(autonomyInvalidMessage)
		}
		decl.Autonomy = AutonomyMode(str)
	}

	if v, ok := raw["size_budgets_usd"]; ok {
		sb, used, err := parseSizeBudgets(v)
		if err != nil {
			return nil, fmt.Errorf("size_budgets_usd: %w", err)
		}
		decl.SizeBudgetsUSD = sb
		if used {
			usedDefault = true
		}
	} else {
		decl.SizeBudgetsUSD = defaultSizeBudgetsUSD
		usedDefault = true
	}

	if v, ok := raw["judgment_budget_usd"]; ok {
		jb, used, err := parseJudgmentBudgets(v)
		if err != nil {
			return nil, fmt.Errorf("judgment_budget_usd: %w", err)
		}
		decl.JudgmentBudgetUSD = jb
		if used {
			usedDefault = true
		}
	} else {
		decl.JudgmentBudgetUSD = defaultJudgmentBudgetUSD
		usedDefault = true
	}

	if v, ok := raw["timeout_sec"]; ok {
		ts, used, err := parseAgentTimeoutSec(v)
		if err != nil {
			return nil, fmt.Errorf("timeout_sec: %w", err)
		}
		decl.TimeoutSec = ts
		if used {
			usedDefault = true
		}
	} else {
		decl.TimeoutSec = AgentTimeoutSec{Judgment: defaultTimeoutJudgmentSec, Delegate: defaultTimeoutDelegateSec}
		usedDefault = true
	}

	if v, ok := raw["memory_dir"]; ok {
		dir, err := parseMemoryDir(v)
		if err != nil {
			return nil, fmt.Errorf("memory_dir: %w", err)
		}
		decl.MemoryDir = dir
		decl.MemoryDirDeclared = true
	} else {
		decl.MemoryDir = defaultMemoryDir
		usedDefault = true
	}

	if v, ok := raw["backup_dir"]; ok {
		dir, err := parseBackupDir(v)
		if err != nil {
			return nil, fmt.Errorf("backup_dir: %w", err)
		}
		decl.BackupDir = dir
		decl.BackupDirDeclared = true
	}

	if v, ok := raw["memory_write_limit"]; ok {
		lim, used, err := parseMemoryWriteLimit(v)
		if err != nil {
			return nil, fmt.Errorf("memory_write_limit: %w", err)
		}
		decl.MemoryWriteLimit = lim
		if used {
			usedDefault = true
		}
	} else {
		decl.MemoryWriteLimit = MemoryWriteLimit{Files: defaultMemoryWriteFiles, Bytes: defaultMemoryWriteBytes}
		usedDefault = true
	}

	if v, ok := raw["chat_approvable_operations"]; ok {
		ops, err := parseChatApprovableOperations(v)
		if err != nil {
			return nil, fmt.Errorf("chat_approvable_operations: %w", err)
		}
		decl.ChatApprovableOperations = ops
	} else {
		decl.ChatApprovableOperations = defaultChatApprovableOperations()
		usedDefault = true
	}

	decl.DefaultsUsed = usedDefault
	return decl, nil
}

// parseChatApprovableOperations は chat_approvable_operations を解釈する。空の一覧は受理する
// （どの種類も欄から承認できない）。決まった種類（OperationKind の 4 値）以外・文字列以外・null は拒否する。
// 重複は 1 つにまとめ、宣言の順を保つ。
func parseChatApprovableOperations(raw json.RawMessage) ([]OperationKind, error) {
	if isJSONNull(raw) {
		return nil, fmt.Errorf("must not be null")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("must be an array of operation kinds: %w", err)
	}
	ops := []OperationKind{}
	seen := map[OperationKind]bool{}
	for i, item := range items {
		if isJSONNull(item) {
			return nil, fmt.Errorf("[%d]: must not be null", i)
		}
		var s string
		if err := json.Unmarshal(item, &s); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		k, ok := ParseOperationKind(s)
		if !ok || string(k) != s {
			return nil, fmt.Errorf("[%d]: unknown operation kind %q", i, s)
		}
		if !seen[k] {
			seen[k] = true
			ops = append(ops, k)
		}
	}
	return ops, nil
}

// ChatCanApprove は欄から種類 kind の不可逆操作を承認できるか（chat_approvable_operations に含まれるか）を返す。
func (d *AgentDeclaration) ChatCanApprove(kind OperationKind) bool {
	for _, k := range d.ChatApprovableOperations {
		if k == kind {
			return true
		}
	}
	return false
}

// parseMemoryDir は memory_dir を解釈する。空・null・文字列以外・絶対パス・
// ワークスペースの外へ出る相対パス（字面で ".." に始まる）は拒否する。
func parseMemoryDir(raw json.RawMessage) (string, error) {
	if isJSONNull(raw) {
		return "", fmt.Errorf("must not be null")
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", err
	}
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("must not be empty")
	}
	if filepath.IsAbs(s) || strings.HasPrefix(s, "/") {
		return "", fmt.Errorf("must be a path relative to the workspace, got %q", s)
	}
	clean := filepath.Clean(s)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("must stay inside the workspace, got %q", s)
	}
	return clean, nil
}

// parseBackupDir は backup_dir を解釈する。空・null・文字列以外・絶対パスでない値は拒否する。
// ワークスペースの中かどうかは base を知る LoadAgentDeclaration が検査する（backupDirInsideWorkspace）。
func parseBackupDir(raw json.RawMessage) (string, error) {
	if isJSONNull(raw) {
		return "", fmt.Errorf("must not be null")
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("must be a string: %w", err)
	}
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("must not be empty")
	}
	if !filepath.IsAbs(s) {
		return "", fmt.Errorf("must be an absolute path, got %q", s)
	}
	// ".." はシンボリックリンクの解決の前に字面で畳むと別の場所を指すので、含む値は断る。
	for _, part := range strings.Split(filepath.ToSlash(s), "/") {
		if part == ".." {
			return "", fmt.Errorf("must not contain \"..\", got %q", s)
		}
	}
	return filepath.Clean(s), nil
}

// backupDirInsideWorkspace は dir がワークスペース自身かその下かを返す。存在する最も近い親までシンボリックリンクを
// 解決し、残りのパスをつないで比べる（無いフォルダも比べられる）。
func backupDirInsideWorkspace(base, dir string) bool {
	b, d := resolveExistingPrefix(base), resolveExistingPrefix(dir)
	rel, err := filepath.Rel(b, d)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// parseMemoryWriteLimit は memory_write_limit（files・bytes）を解釈する。
// 省略した葉には既定値を入れ、used を立てる。正の整数でない値は拒否する。
func parseMemoryWriteLimit(raw json.RawMessage) (MemoryWriteLimit, bool, error) {
	if isJSONNull(raw) {
		return MemoryWriteLimit{}, false, fmt.Errorf("must not be null")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return MemoryWriteLimit{}, false, err
	}
	if err := rejectUnknownKeys(m, memoryWriteLimitKeys, "memory_write_limit"); err != nil {
		return MemoryWriteLimit{}, false, err
	}
	result := MemoryWriteLimit{Files: defaultMemoryWriteFiles, Bytes: defaultMemoryWriteBytes}
	used := false
	for _, leaf := range []struct {
		key    string
		target *int
	}{{"files", &result.Files}, {"bytes", &result.Bytes}} {
		v, ok := m[leaf.key]
		if !ok {
			used = true
			continue
		}
		i, err := decodeIntLiteral(v)
		if err != nil {
			return MemoryWriteLimit{}, false, fmt.Errorf("%s: %w", leaf.key, err)
		}
		*leaf.target = i
	}
	return result, used, nil
}

// decodeIntLiteral は raw を「整数のリテラル」として解釈する。小数点・指数表記
// （"1.0"・"1.5"・"1e3" など）は、整数キーの表記として認めない仮定
// （feature-implementer #79 の仮定。json.Number の文字列表現に '.'・'e'・'E' が
// 一切含まれないことを求める。返却の「置いた仮定」に明記する）。
func decodeIntLiteral(raw json.RawMessage) (int, error) {
	n, err := decodeJSONNumber(raw)
	if err != nil {
		return 0, err
	}
	s := string(n)
	if strings.ContainsAny(s, ".eE") {
		return 0, fmt.Errorf("must be an integer literal without a decimal point or exponent, got %s", s)
	}
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("must be an integer, got %s", s)
	}
	return int(i), nil
}

// decodeUSDAmount は raw を金額（USD）として解釈する。小数を認める仮定
// （feature-implementer #79 の仮定。金額は USD なので小数が自然）。
func decodeUSDAmount(raw json.RawMessage) (float64, error) {
	n, err := decodeJSONNumber(raw)
	if err != nil {
		return 0, err
	}
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil {
		return 0, fmt.Errorf("must be a number, got %s", n)
	}
	return f, nil
}

// parseSizeBudgets は size_budgets_usd の値（S・M・L の3段）を解釈する。
// S・M・L のいずれか、またはその中の impl・review のいずれかが省略された
// 場合は、その葉だけに既定値を入れ、used を立てる（部分指定を許す仮定。
// 返却の「置いた仮定」に明記する）。
func parseSizeBudgets(raw json.RawMessage) (SizeBudgetsUSD, bool, error) {
	// self-review 指摘: json.Unmarshal(null, &m) は m=nil を無エラーで返す
	// ため、"size_budgets_usd": null が「省略」と区別できず全既定値へ静かに
	// フォールバックしてしまう。明示的な null は型違いとして拒否する。
	if isJSONNull(raw) {
		return SizeBudgetsUSD{}, false, fmt.Errorf("must not be null")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return SizeBudgetsUSD{}, false, err
	}
	if err := rejectUnknownKeys(m, sizeBudgetsSizeKeys, "size_budgets_usd"); err != nil {
		return SizeBudgetsUSD{}, false, err
	}

	result := SizeBudgetsUSD{}
	used := false

	sizes := []struct {
		key    string
		def    SizeBudgetPair
		target *SizeBudgetPair
	}{
		{"S", defaultSizeBudgetsUSD.S, &result.S},
		{"M", defaultSizeBudgetsUSD.M, &result.M},
		{"L", defaultSizeBudgetsUSD.L, &result.L},
	}
	for _, sz := range sizes {
		v, ok := m[sz.key]
		if !ok {
			*sz.target = sz.def
			used = true
			continue
		}
		pair, pairUsed, err := parseSizeBudgetPair(v, sz.def)
		if err != nil {
			return SizeBudgetsUSD{}, false, fmt.Errorf("%s: %w", sz.key, err)
		}
		*sz.target = pair
		if pairUsed {
			used = true
		}
	}
	return result, used, nil
}

func parseSizeBudgetPair(raw json.RawMessage, def SizeBudgetPair) (SizeBudgetPair, bool, error) {
	if isJSONNull(raw) {
		return SizeBudgetPair{}, false, fmt.Errorf("must not be null")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return SizeBudgetPair{}, false, err
	}
	if err := rejectUnknownKeys(m, sizeBudgetPairKeys, "size pair"); err != nil {
		return SizeBudgetPair{}, false, err
	}

	pair := def
	used := false
	if v, ok := m["impl"]; ok {
		f, err := decodeUSDAmount(v)
		if err != nil {
			return SizeBudgetPair{}, false, fmt.Errorf("impl: %w", err)
		}
		pair.Impl = f
	} else {
		used = true
	}
	if v, ok := m["review"]; ok {
		f, err := decodeUSDAmount(v)
		if err != nil {
			return SizeBudgetPair{}, false, fmt.Errorf("review: %w", err)
		}
		pair.Review = f
	} else {
		used = true
	}
	return pair, used, nil
}

func parseJudgmentBudgets(raw json.RawMessage) (JudgmentBudgetUSD, bool, error) {
	if isJSONNull(raw) {
		return JudgmentBudgetUSD{}, false, fmt.Errorf("must not be null")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return JudgmentBudgetUSD{}, false, err
	}
	if err := rejectRemovedKeys(m, []string{"J9"}, "judgment_budget_usd"); err != nil {
		return JudgmentBudgetUSD{}, false, err
	}
	if err := rejectUnknownKeys(m, judgmentBudgetKeys, "judgment_budget_usd"); err != nil {
		return JudgmentBudgetUSD{}, false, err
	}

	result := defaultJudgmentBudgetUSD
	used := false
	fields := []struct {
		key    string
		target *float64
	}{
		{"J1", &result.J1}, {"J2", &result.J2}, {"J3", &result.J3}, {"J4", &result.J4}, {"J5", &result.J5}, {"J6", &result.J6}, {"J8", &result.J8}, {"J10", &result.J10}, {"SV", &result.SV},
	}
	for _, f := range fields {
		v, ok := m[f.key]
		if !ok {
			used = true
			continue
		}
		val, err := decodeUSDAmount(v)
		if err != nil {
			return JudgmentBudgetUSD{}, false, fmt.Errorf("%s: %w", f.key, err)
		}
		*f.target = val
	}
	return result, used, nil
}

func parseAgentTimeoutSec(raw json.RawMessage) (AgentTimeoutSec, bool, error) {
	if isJSONNull(raw) {
		return AgentTimeoutSec{}, false, fmt.Errorf("must not be null")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return AgentTimeoutSec{}, false, err
	}
	if err := rejectUnknownKeys(m, agentTimeoutSecKeys, "timeout_sec"); err != nil {
		return AgentTimeoutSec{}, false, err
	}

	result := AgentTimeoutSec{Judgment: defaultTimeoutJudgmentSec, Delegate: defaultTimeoutDelegateSec}
	used := false
	if v, ok := m["judgment"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return AgentTimeoutSec{}, false, fmt.Errorf("judgment: %w", err)
		}
		result.Judgment = i
	} else {
		used = true
	}
	if v, ok := m["delegate"]; ok {
		i, err := decodeIntLiteral(v)
		if err != nil {
			return AgentTimeoutSec{}, false, fmt.Errorf("delegate: %w", err)
		}
		result.Delegate = i
	} else {
		used = true
	}
	return result, used, nil
}

// validate は d が §IF / API・§受入基準「宣言」の規則を満たすかを検査する。
// 最初に見つけた違反を ErrConfigInvalid として返す（fail-closed。sources.go の
// validate と同じ方針）。
func (d *AgentDeclaration) validate() error {
	if d.Version != 1 {
		return fmt.Errorf("%w: version must be 1, got %d", ErrConfigInvalid, d.Version)
	}
	if d.CycleBudgetUSD <= 0 {
		return fmt.Errorf("%w: cycle_budget_usd must be > 0, got %v", ErrConfigInvalid, d.CycleBudgetUSD)
	}
	if d.MaxRunBudgetUSD <= 0 {
		return fmt.Errorf("%w: max_run_budget_usd must be > 0, got %v", ErrConfigInvalid, d.MaxRunBudgetUSD)
	}

	sizePairs := []struct {
		name string
		pair SizeBudgetPair
	}{
		{"S", d.SizeBudgetsUSD.S}, {"M", d.SizeBudgetsUSD.M}, {"L", d.SizeBudgetsUSD.L},
	}
	for _, sp := range sizePairs {
		if sp.pair.Impl <= 0 {
			return fmt.Errorf("%w: size_budgets_usd.%s.impl must be > 0, got %v", ErrConfigInvalid, sp.name, sp.pair.Impl)
		}
		if sp.pair.Review <= 0 {
			return fmt.Errorf("%w: size_budgets_usd.%s.review must be > 0, got %v", ErrConfigInvalid, sp.name, sp.pair.Review)
		}
	}

	judgments := []struct {
		name string
		val  float64
	}{
		{"J1", d.JudgmentBudgetUSD.J1}, {"J2", d.JudgmentBudgetUSD.J2}, {"J3", d.JudgmentBudgetUSD.J3},
		{"J4", d.JudgmentBudgetUSD.J4}, {"J5", d.JudgmentBudgetUSD.J5}, {"J6", d.JudgmentBudgetUSD.J6}, {"J8", d.JudgmentBudgetUSD.J8}, {"J10", d.JudgmentBudgetUSD.J10}, {"SV", d.JudgmentBudgetUSD.SV},
	}
	for _, j := range judgments {
		if j.val <= 0 {
			return fmt.Errorf("%w: judgment_budget_usd.%s must be > 0, got %v", ErrConfigInvalid, j.name, j.val)
		}
	}

	if d.TimeoutSec.Judgment <= 0 {
		return fmt.Errorf("%w: timeout_sec.judgment must be a positive integer, got %d", ErrConfigInvalid, d.TimeoutSec.Judgment)
	}
	if d.TimeoutSec.Delegate <= 0 {
		return fmt.Errorf("%w: timeout_sec.delegate must be a positive integer, got %d", ErrConfigInvalid, d.TimeoutSec.Delegate)
	}
	if d.MaxParallelRuns <= 0 {
		return fmt.Errorf("%w: max_parallel_runs must be a positive integer, got %d", ErrConfigInvalid, d.MaxParallelRuns)
	}
	if d.ReworkLimit <= 0 {
		return fmt.Errorf("%w: rework_limit must be a positive integer, got %d", ErrConfigInvalid, d.ReworkLimit)
	}
	if d.FailureLimit <= 0 {
		return fmt.Errorf("%w: failure_limit must be a positive integer, got %d", ErrConfigInvalid, d.FailureLimit)
	}
	if d.ImproveThreshold <= 0 {
		return fmt.Errorf("%w: improve_threshold must be a positive integer, got %d", ErrConfigInvalid, d.ImproveThreshold)
	}
	if d.ProposalLimit <= 0 {
		return fmt.Errorf("%w: proposal_limit must be a positive integer, got %d", ErrConfigInvalid, d.ProposalLimit)
	}
	if d.CyclePollIntervalSec <= 0 {
		return fmt.Errorf("%w: cycle_poll_interval_sec must be a positive integer, got %d", ErrConfigInvalid, d.CyclePollIntervalSec)
	}
	if d.MemoryWriteLimit.Files <= 0 {
		return fmt.Errorf("%w: memory_write_limit.files must be a positive integer, got %d", ErrConfigInvalid, d.MemoryWriteLimit.Files)
	}
	if d.MemoryWriteLimit.Bytes <= 0 {
		return fmt.Errorf("%w: memory_write_limit.bytes must be a positive integer, got %d", ErrConfigInvalid, d.MemoryWriteLimit.Bytes)
	}

	return nil
}

// Engine is the configured AI provider; omission preserves Claude behavior.
func (d *AgentDeclaration) Engine() string {
	if d != nil && d.PrimaryEngine == "codex" {
		return "codex"
	}
	return "claude"
}
