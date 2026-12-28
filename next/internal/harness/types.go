// Package harness は AI ハーネス（Claude Code・Codex・試験用の代役）の起動の引数と結果の読み取り。個別仕様はここに閉じ込める。
package harness

import (
	"encoding/json"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
)

// Config は、この PC でのハーネスの使い方。
type Config struct {
	Enabled   bool
	Command   string // 空なら名前のとおりの実行ファイル
	Sandbox   bool   // ハーネス自身のサンドボックス
	ExtraArgs []string
}

// Usage は使ったトークン。結果から読めなかったときは Outcome.Usage が nil になる。
type Usage struct {
	InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int64
}

// Failure は失敗の種類: usage_limit・transient・auth・session・schema・timeout・cancelled・spawn・lost・other。
type Failure struct {
	Kind    string
	Message string
	RetryAt *time.Time
}

func (f *Failure) Error() string { return f.Kind + ": " + f.Message }

// Request は 1 回の呼び出し。
type Request struct {
	Harness    string // 会話を続けるプロセスだけが使う。1 回ごとの依頼では、呼ぶ Harness が決まっている
	AttemptID  string
	Dir        string   // 試行のディレクトリ（プロンプト・スキーマ・出力の置き場）
	PrivateDir string   // 作業のプロセスに読ませない、管理側の置き場
	Secrets    []string // 管理側で求めた読ませない場所（isolate.SecretPaths）。絞った環境のプロセスで設定を作る依頼（会話）に渡す
	Hidden     []string // ほかに、この依頼だけで読ませない場所
	Exposed    bool     // Hidden を塞ぐ仕組みが効かないまま動かす（利用者が受け入れたときだけ）
	Model      string
	Effort     string
	Prompt     string
	Task       json.RawMessage // 依頼の事実。試験用の代役だけが使う
	Schema     json.RawMessage // 最終出力の JSON Schema
	SessionID  string          // 新規なら使う UUID（codex は無視してよい）、Resume なら続ける会話
	Resume     bool
	// SessionCostUSD は、Resume のとき、同じ会話で前の試行までに記録した費用の合計。
	// Claude は続きの実行で会話の累計を報告するので、Parse がこの分を引いてこの試行の費用にする。
	SessionCostUSD float64
	WorkDir        string
	ReadDirs       []string // 読んでよい追加の場所（参照リポジトリ・業務知識）
	WriteDirs      []string // 書いてよい追加の場所（キャッシュなど）
	Access         string   // none（道具なし）|read|write
	Env            []string // 隔離済みの環境（isolate.Env の結果）
	Config         Config
	TimeoutS       int
}

// Outcome は終わった試行から読み取ったもの。Error が nil なら Output は Schema に合う JSON。
type Outcome struct {
	Output      json.RawMessage
	Text        string
	SessionID   string
	ModelActual string
	Usage       *Usage   // nil は未計測。ゼロとは区別する
	CostUSD     *float64 // 同上
	Error       *Failure
}

// Harness は個別ハーネスとの接続。
type Harness interface {
	Name() string
	// Available は起動できるか（実行ファイルの有無と有効設定）。できなければ理由。
	Available(cfg Config) error
	// Spec は起動の内容を作り、必要なファイル（プロンプト・スキーマ・設定）を req.Dir に書く。
	Spec(req Request) (attempt.Spec, error)
	// Parse は終わった試行の出力を読む。
	Parse(req Request, res attempt.Result) Outcome
	// Limits は、この設定で強制できること・できないことの説明（画面に出す）。
	Limits(cfg Config) (enforced, notEnforced []string)
}
