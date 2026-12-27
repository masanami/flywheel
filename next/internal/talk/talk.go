// Package talk は、会話ごとにハーネスを起動したまま続ける。
//
// 会話の記憶はハーネスが持つ。ここが持つのは、再開に要る識別子と、動いているプロセスへ発言を渡す窓口だけ。
// プロセスは管理側から独立した番人（Main）が見るので、管理側が再起動しても応答は途切れない。
//
//	<会話>/session.json  再開に要る情報。書くのは番人だけ
//	<会話>/lock          番人が持つ。同じ会話のハーネスは同時に 1 つしか動かない
//	<会話>/fleet         実行枠の置き場。管理側が変えると、動いている番人もこちらを使う
//	<会話>/gate          発言を渡すことと、番人が終わることの順番を決める一瞬のロック
//	<会話>/p<n>/         起動ごとの、発言の受け口と設定
package talk

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/harness"
)

// Idle は、応答が終わってから次の発言が無いプロセスを止めるまでの時間。
const Idle = 30 * time.Minute

const (
	sessionFile = "session.json"
	specFile    = "spec.json"
	childFile   = "child.json"
	lockFile    = "lock"
	gateFile    = "gate"
	fleetFile   = "fleet"
	closedFile  = "closed"
	quitFile    = "quit"
	wantedFile  = "wanted"
	inboxDir    = "inbox"
	stderrFile  = "0.err"
	aliveFile   = "alive-" // 起動ごとに、ハーネス自身が持つロック。番人が突然終わっても、残っている間は実行枠が空かない

	askFile     = "ask.json"
	answerFile  = "answer.json"
	outcomeFile = "outcome.json"
	waitFile    = "wait"
)

// Session は、会話を再開するための情報。
type Session struct {
	Conversation  string            `json:"conversation"` // この情報を持つ会話（Spec と同じ値）。別の会話の情報と取り違えない
	Harness       string            `json:"harness"`
	Model         string            `json:"model"`
	Effort        string            `json:"effort"`
	Method        string            `json:"method"`
	MethodVersion string            `json:"methodVersion"`
	SessionID     string            `json:"sessionId"` // Claude Code のセッション、Codex のスレッド
	Kept          bool              `json:"kept"`      // 発言を渡し始めたか、ハーネスが保存した。以後は必ずこの識別子で再開する
	Lost          string            `json:"lost,omitempty"`
	CostUSD       float64           `json:"costUsd"`
	Refs          []domain.Ref      `json:"refs"`            // 起動したときに読めるようにした参照
	Facts         map[string]string `json:"facts,omitempty"` // 会話に伝えた記録の値。変わった分だけを次に伝える
	Launches      int               `json:"launches"`        // ハーネスを起動した回数
}

// Spec は、プロセスを起動するときの内容。Fleet のほかは、動いている間は変わらない。
type Spec struct {
	Conversation  string          `json:"conversation"` // ほかのワークスペースの会話とも重ならない名前
	Request       harness.Request `json:"request"`      // Env は番人の環境として渡し、ここには書かない
	Method        string          `json:"method"`
	MethodVersion string          `json:"methodVersion"`
	Refs          []domain.Ref    `json:"refs"`
	Fleet         string          `json:"-"` // 実行枠の置き場。動いている間も変わりうるので、Use で渡す
	Slot          string          `json:"slot"`
	IdleMS        int64           `json:"idleMs"`
	SilenceMS     int64           `json:"silenceMs"` // 応答の途中で、出力がこれだけ途絶えたら止める
}

// Turn は 1 つの発言。Dir はその試行のディレクトリ。
type Turn struct {
	Dir     string            `json:"dir"`
	Holder  string            `json:"holder"`
	Owner   string            `json:"owner,omitempty"` // 枠を使うワークスペースと実行。画面が、自分の仕事かを見分ける
	Run     string            `json:"run,omitempty"`
	Prompt  string            `json:"prompt"`
	Task    json.RawMessage   `json:"task"`
	Facts   map[string]string `json:"facts"`
	Session string            `json:"session"` // 続ける会話の識別子。空なら、まだ始まっていない会話
}

// Load は、まだ始まっていない会話なら空の Session を返す。
func Load(dir string) (Session, error) {
	s, err := read[Session](filepath.Join(dir, sessionFile))
	if s == nil {
		s = &Session{}
	}
	return *s, err
}

// Alive は、発言を受けられるプロセスが動いているか。
func Alive(dir string) (bool, error) {
	held, err := locked(filepath.Join(dir, lockFile))
	if err != nil || !held {
		return false, err
	}
	n, err := latest(dir)
	return n > 0 && !exists(process(dir, n), closedFile), err
}

// Deliver は発言を渡す。動いているプロセスがあればそれへ、無ければ起動してから渡す。渡すだけで、応答は待たない。
func Deliver(exe, dir string, spec Spec, turn Turn) error {
	if err := errors.Join(os.MkdirAll(dir, 0o700), os.MkdirAll(turn.Dir, 0o700)); err != nil {
		return err
	}
	gate, err := lock(filepath.Join(dir, gateFile))
	if err != nil {
		return err
	}
	defer unlock(gate)
	if err := Use(dir, spec.Fleet); err != nil {
		return err
	}
	alive, err := Alive(dir)
	if err != nil {
		return err
	}
	n, err := latest(dir)
	if err != nil {
		return err
	}
	if !alive {
		n++
	}
	p := process(dir, n)
	if err := os.MkdirAll(filepath.Join(p, inboxDir), 0o700); err != nil {
		return err
	}
	if err := write(filepath.Join(p, inboxDir, filepath.Base(turn.Dir)+".json"), turn); err != nil || alive {
		return err
	}
	env := spec.Request.Env
	spec.Request.Env = nil
	if err := write(filepath.Join(p, specFile), spec); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(p, "keeper.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := exec.Command(exe, "__talk", p)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = p, append([]string{}, env...), log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(filepath.Join(p, inboxDir)) // 起動できなかった発言を、後から誰も拾わないようにする
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// Use は、会話が使う実行枠の置き場を fleet にする。動いている番人も、次に枠を見るときから従う。
func Use(dir, fleet string) error {
	if now, err := read[string](filepath.Join(dir, fleetFile)); err == nil && now != nil && *now == fleet {
		return nil
	}
	return write(filepath.Join(dir, fleetFile), fleet)
}

// Want は、渡す準備をしている発言があることを知らせる。休止までの時間を計り直す。
func Want(dir string) error {
	if !exists(dir, gateFile) {
		return nil
	}
	gate, err := lock(filepath.Join(dir, gateFile))
	if err != nil {
		return err
	}
	defer unlock(gate)
	n, err := latest(dir)
	if err != nil {
		return err
	}
	if alive, err := Alive(dir); err != nil || !alive {
		return err
	}
	return os.WriteFile(filepath.Join(process(dir, n), wantedFile), nil, 0o600)
}

// Waiting は、応答を始める前に待っている理由。無ければ空。
func Waiting(attemptDir string) string {
	b, _ := os.ReadFile(filepath.Join(attemptDir, waitFile))
	return string(b)
}

// Quit は、いまの応答が終わったら休止するよう頼む。Stay はそれを取り消す。
func Quit(dir string) error {
	n, err := latest(dir)
	if err != nil || n == 0 {
		return err
	}
	if alive, err := Alive(dir); err != nil || !alive {
		return err
	}
	return os.WriteFile(filepath.Join(process(dir, n), quitFile), nil, 0o600)
}

func Stay(dir string) error {
	n, err := latest(dir)
	if err != nil || n == 0 {
		return err
	}
	if err := os.Remove(filepath.Join(process(dir, n), quitFile)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Asked は、試行の途中で答えを待つ質問。無ければ nil。
func Asked(attemptDir string) (*harness.Ask, error) {
	a, err := read[harness.Ask](filepath.Join(attemptDir, askFile))
	if a == nil || exists(attemptDir, answerFile) {
		return nil, err
	}
	return a, err
}

type answer struct {
	ID      string            `json:"id"`
	Answers map[string]string `json:"answers"` // nil なら答えずに続ける
}

// ErrAnswered は、質問がもう答えを待っていない。
var ErrAnswered = errors.New("この質問は、もう答えを待っていません")

// Used は、質問への答えをハーネスに伝えたか。伝える前に質問が終わった答えは使われない。
func Used(attemptDir, id string) bool { return exists(attemptDir, usedFile(id)) }

func usedFile(id string) string { return "answer-" + id + ".json" }

// Answer は質問に 1 度だけ答える。
func Answer(attemptDir, id string, answers map[string]string) error {
	a, err := Asked(attemptDir)
	if err != nil {
		return err
	}
	if a == nil || a.ID != id {
		return ErrAnswered
	}
	tmp := filepath.Join(attemptDir, ".answer-"+harness.NewSessionID())
	if err := write(tmp, answer{ID: id, Answers: answers}); err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := os.Link(tmp, filepath.Join(attemptDir, answerFile)); errors.Is(err, fs.ErrExist) {
		return ErrAnswered
	} else if err != nil {
		return err
	}
	return nil
}

// Outcome は終わった試行の結果。
func Outcome(attemptDir string, res attempt.Result) (harness.Outcome, error) {
	o, err := read[harness.Outcome](filepath.Join(attemptDir, outcomeFile))
	if err != nil {
		return harness.Outcome{}, err
	}
	if o != nil {
		return *o, nil
	}
	f := &harness.Failure{Kind: "lost", Message: "応答の途中で処理が終わりました"}
	if res.Status == "not_started" {
		f = &harness.Failure{Kind: "spawn", Message: "会話の処理を始められませんでした: " + res.Error}
	}
	return harness.Outcome{Error: f}, nil
}

// ---- ファイルとロック ----

func process(dir string, n int) string { return filepath.Join(dir, "p"+strconv.Itoa(n)) }

// latest は最後に起動したプロセスの番号。無ければ 0。
func latest(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	last := 0
	for _, e := range entries {
		if s, ok := strings.CutPrefix(e.Name(), "p"); ok {
			if n, err := strconv.Atoi(s); err == nil {
				last = max(last, n)
			}
		}
	}
	return last, err
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// read はファイルが無ければ nil, nil。
func read[T any](path string) (*T, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := new(T)
	if err := json.Unmarshal(b, v); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return v, nil
}

// write は途中の内容を見せないよう、一時ファイルから rename する。
func write(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

func flock(f *os.File, how int) error {
	for {
		if err := syscall.Flock(int(f.Fd()), how); err != syscall.EINTR {
			return err
		}
	}
}

func lock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flock(f, syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func unlock(f *os.File) {
	_ = flock(f, syscall.LOCK_UN)
	_ = f.Close()
}

func locked(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer unlock(f)
	err = flock(f, syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}
