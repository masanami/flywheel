package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// HookFence は、Codex の起動の引数で載せる「道具を使う前（PreToolUse）のフック」。
// 子が実行するコマンドを、実行の前に止められる（フックの command が終了コード 2 で終われば、そのコマンドは実行されない）。
//
// 載せ方（codex-cli 0.172.0 で、偽のモデル応答を返す手元のサーバを提供元にして 1 ターン動かして確かめた。flywheel#1512）:
//   - `-c hooks.PreToolUse=[…]` で、設定ファイルを触らずにフックを載せられる。スレッドの開始の `config` には載せられない（無視される）。
//   - 載せただけのフックは信頼されておらず（trustStatus が untrusted）、実行されずにコマンドが通る。`-c hooks.state={"<key>"={trusted_hash="<hash>"}}`
//     で、フックの識別（key）と内容の hash を信頼済みにすると実行される。key と hash は hooks/list で読む。
//   - ユーザーの設定が features.hooks=false でも、`-c features.hooks=true` で上書きできる。
//   - フックの command が終了コード 2 以外の失敗（起動できない・構文の誤り・終了コード 1）で終わると、コマンドは止まらずに通る（fail-open）。
//     止める側にしたいときは、command を `<呼び出し>; [ $? -eq 0 ] || exit 2` の形にする（呼び出しの構文が正しいことが前提）。
//     フックが時間の上限（既定 600 秒）を超えたときも止まらない。
//
// そのため、起動のたびに「フックが有効で、信頼済みで、載せたときの hash のまま」であることを確かめる（Run が確かめ、確かめられなければ失敗にする）。
type HookFence struct {
	// Command はフックの command（シェルが実行する 1 行）。
	Command string
}

type fenceCheck struct {
	dir, command, key, hash string
}

func (f HookFence) args() []string {
	return []string{
		"-c", "features.hooks=true",
		"-c", `hooks.PreToolUse=[{hooks=[{type="command",command=` + tomlString(f.Command) + `}]}]`,
	}
}

type hookInfo struct {
	Key         string `json:"key"`
	EventName   string `json:"eventName"`
	HandlerType string `json:"handlerType"`
	Command     string `json:"command"`
	Enabled     bool   `json:"enabled"`
	CurrentHash string `json:"currentHash"`
	TrustStatus string `json:"trustStatus"`
}

// ourHooks は hooks/list の結果のうち、command がフックの command と同じ preToolUse のもの。
func (c *Client) ourHooks(ctx context.Context, dir, command string) ([]hookInfo, error) {
	var out struct {
		Data []struct {
			Hooks []hookInfo `json:"hooks"`
		} `json:"data"`
	}
	if err := c.Call(ctx, "hooks/list", map[string]any{"cwds": []string{dir}}, &out); err != nil {
		return nil, fmt.Errorf("codex: cannot list hooks: %w", err)
	}
	var found []hookInfo
	for _, d := range out.Data {
		for _, h := range d.Hooks {
			if h.EventName == "preToolUse" && h.HandlerType == "command" && h.Command == command {
				found = append(found, h)
			}
		}
	}
	return found, nil
}

// checkFence は、StartFenced が起動したクライアントで、フックが有効・信頼済み・載せたときの hash のままかを確かめる。
// フェンス無しで起動したクライアントでは何もしない。
func (c *Client) checkFence(ctx context.Context) error {
	f := c.fence
	if f == nil {
		return nil
	}
	hooks, err := c.ourHooks(ctx, f.dir, f.command)
	if err != nil {
		return err
	}
	if len(hooks) != 1 {
		return fmt.Errorf("codex: the command fence hook is not loaded exactly once (found %d)", len(hooks))
	}
	h := hooks[0]
	if !h.Enabled || h.TrustStatus != "trusted" || h.Key != f.key || h.CurrentHash != f.hash {
		return fmt.Errorf("codex: the command fence hook is not active (enabled=%v trust=%q)", h.Enabled, h.TrustStatus)
	}
	return nil
}

// StartFenced は、フックを載せて信頼済みにした app-server を起動する。信頼済みにするには key と hash が要るので、
// 先に同じフックだけを載せた確認用のプロセスを起動して hooks/list で読み、止めてから、本番のプロセスを信頼済みの指定つきで起動する。
// 起動後の Initialize と、フックが有効であることの確認は Run が行う。
func StartFenced(ctx context.Context, bin, dir string, env []string, stderr io.Writer, f HookFence) (*Client, error) {
	if strings.TrimSpace(f.Command) == "" {
		return nil, errors.New("codex: empty fence hook command")
	}
	probe, err := start(bin, dir, env, io.Discard, f.args()...)
	if err != nil {
		return nil, err
	}
	var found []hookInfo
	err = probe.Initialize(ctx)
	if err == nil {
		found, err = probe.ourHooks(ctx, dir, f.Command)
	}
	probe.Close()
	if err != nil {
		return nil, err
	}
	if len(found) != 1 || found[0].Key == "" || found[0].CurrentHash == "" {
		return nil, fmt.Errorf("codex: the command fence hook was not loaded (found %d)", len(found))
	}
	key, hash := found[0].Key, found[0].CurrentHash
	args := append(f.args(), "-c", "hooks.state={"+tomlString(key)+"={trusted_hash="+tomlString(hash)+"}}")
	c, err := start(bin, dir, env, stderr, args...)
	if err != nil {
		return nil, err
	}
	c.fence = &fenceCheck{dir: dir, command: f.Command, key: key, hash: hash}
	return c, nil
}

// tomlString は TOML の基本文字列（`"…"`）にする。`-c` の値は TOML として読まれ、読めなければ生の文字列として扱われてしまうので、
// 区切りの引用符・バックスラッシュ・制御文字を必ずエスケープする。
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
