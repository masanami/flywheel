// Package attempt は、AI・コマンドのプロセスを管理側から独立して動かし、結果をファイルに残す。
// 管理側が不在でもプロセスは続き、復帰した管理側は同じディレクトリから状態を照合する。
package attempt

import "time"

// Spec は 1 回の試行で動かすもの。<dir>/spec.json に書く。
type Spec struct {
	AttemptID string    `json:"attempt_id"`
	Commands  []Command `json:"commands"` // 順に動かす。AI は 1 件
	Env       []string  `json:"env"`      // KEY=VALUE の全体（管理側の環境は引き継がない）
	StdinFile string    `json:"stdin_file,omitempty"`
	TimeoutS  int       `json:"timeout_s,omitempty"` // 全体の制限時間
	StopOnErr bool      `json:"stop_on_err,omitempty"`
}

type Command struct {
	Label string   `json:"label,omitempty"`
	Argv  []string `json:"argv"`
	Dir   string   `json:"dir"`
}

// Result は <dir>/result.json。一時ファイルからの rename で 1 度だけ書く。
type Result struct {
	Status    string          `json:"status"` // exited|timeout|cancelled|spawn_error|not_started|lost
	ExitCode  int             `json:"exit_code"`
	Commands  []CommandResult `json:"commands"`
	Error     string          `json:"error,omitempty"`
	StartedAt time.Time       `json:"started_at"`
	EndedAt   time.Time       `json:"ended_at"`
}

// CommandResult の出力の全文は <dir>/<n>.out（標準出力）・<dir>/<n>.err。Tail は両方の末尾（最大 8KB）。
type CommandResult struct {
	Label    string `json:"label,omitempty"`
	ExitCode int    `json:"exit_code"`
	Tail     string `json:"tail"`
	Millis   int64  `json:"millis"`
}

// Status は試行の照合の結果。
type Status string

const (
	StatusStarting Status = "starting" // 起動の途中（まだ started.json が無い）
	StatusRunning  Status = "running"  // ロックが持たれている
	StatusFinished Status = "finished" // result.json がある
	StatusDead     Status = "dead"     // ロックが空き、結果が無い（プロセスは全部終わっている）
	StatusOrphan   Status = "orphan"   // 見張りが居なくなり、子だけがロックを持っている（生死の判断を保留する）
)
