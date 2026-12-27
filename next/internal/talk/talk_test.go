package talk

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/resource"
)

// 時計を差し替え、実際の CLI と同じ入出力の代役を動かして、休止の時間と起動の回数を確かめる。

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "__leash" {
		os.Exit(Leash(os.Args[2]))
	}
	home, err := os.MkdirTemp("", "talk-home-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("CODEX_HOME", home) // 利用者の設定を読まない
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[mcp_servers.\"a.b\"]\ncommand = \"x\"\n"), 0o600); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

type clock struct {
	mu    sync.Mutex
	at    time.Time
	reads atomic.Uint64
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads.Add(1)
	return c.at
}

// add は時計を進め、番人が新しい時刻を見るまで待つ。
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(d)
	c.mu.Unlock()
	time.Sleep(4 * beat)
}

type bench struct {
	*testing.T
	*clock
	bin, conv string
	spec      Spec
	said      int
	need      string // 続きの発言に要る識別子
	ends      []chan error
	stop      func() // 最後の番人に終了の合図を送る
}

func newBench(t *testing.T, cli string, idle time.Duration) *bench {
	t.Helper()
	b := &bench{T: t, clock: &clock{at: time.Unix(1_800_000_000, 0)}, bin: t.TempDir(), conv: filepath.Join(t.TempDir(), "M-1")}
	stub, err := os.ReadFile("../e2e/testdata/stub-ai")
	b.ok(err)
	exe := filepath.Join(b.bin, cli)
	b.ok(os.WriteFile(exe, stub, 0o755))
	b.spec = Spec{Fleet: t.TempDir(), Slot: "chat", IdleMS: idle.Milliseconds(), SilenceMS: (20 * time.Minute).Milliseconds(),
		Request: harness.Request{Harness: cli, Model: "m", Access: "read", WorkDir: t.TempDir(), PrivateDir: t.TempDir(),
			Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["reply"],"properties":{"reply":{"type":"string"},"draft":{"type":"object","additionalProperties":false,"required":["title"],"properties":{"title":{"type":"string"}}}}}`),
			Config: harness.Config{Enabled: true, Sandbox: true, Command: exe}}}
	return b
}

func (b *bench) ok(err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

func (b *bench) until(what string, ok func() bool) {
	b.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			b.Fatal("待っても起きない: " + what)
		}
	}
}

func (b *bench) alive() bool {
	b.Helper()
	ok, err := Alive(b.conv)
	b.ok(err)
	return ok
}

// say は発言を渡す。番人が要るときは、差し替えた時計で動かす。
func (b *bench) say(text string) string {
	b.Helper()
	b.said++
	dir := filepath.Join(filepath.Dir(b.conv), "attempts", string(rune('a'+b.said)))
	alive := b.alive()
	b.ok(Deliver("/usr/bin/true", b.conv, b.spec, Turn{Dir: dir, Holder: "試験", Session: b.need, Prompt: "## 利用者の相談\n\n" + text}))
	if !alive {
		n, err := latest(b.conv)
		b.ok(err)
		end := make(chan error, 1)
		b.ends = append(b.ends, end)
		stop, done := make(chan struct{}), make(chan struct{})
		b.stop = sync.OnceFunc(func() { close(stop) })
		b.Cleanup(func(stop func()) func() { return func() { stop(); <-done } }(b.stop))
		k := &keeper{dir: process(b.conv, n), now: b.now}
		go func() { defer close(done); end <- k.run(stop) }()
		b.until("番人", b.alive)
	}
	return dir
}

func (b *bench) reply(dir string) harness.Outcome {
	b.Helper()
	b.until("応答", func() bool { return exists(dir, outcomeFile) })
	o, err := Outcome(dir, attempt.Result{})
	b.ok(err)
	// 結果ファイルが見えても、番人はまだ休止の起点を記録していないことがある。
	// 結果公開後に番人が時計を読むか、終了するまで仮想時刻を進めない。
	before := b.reads.Load()
	b.until("応答後の時刻確認", func() bool { return b.reads.Load() != before || !b.alive() })
	return o
}

func (b *bench) talk(text, want string) {
	b.Helper()
	if o := b.reply(b.say(text)); o.Error != nil || !strings.Contains(string(o.Output), want) {
		b.Fatalf("%q への応答 = %s %+v", text, o.Output, o.Error)
	}
}

func (b *bench) log(event string) (out []struct{ Resume, Session, Text string }) {
	b.Helper()
	raw, err := os.ReadFile(filepath.Join(b.bin, "talks.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	b.ok(err)
	for l := range bytes.Lines(raw[:bytes.LastIndexByte(raw, '\n')+1]) { // 書いている途中の行は、まだ数えない
		var x struct{ Event, Resume, Session, Text string }
		b.ok(json.Unmarshal(l, &x))
		if x.Event == event {
			out = append(out, struct{ Resume, Session, Text string }{x.Resume, x.Session, x.Text})
		}
	}
	return out
}

func each(t *testing.T, fn func(b *bench)) {
	for _, cli := range []string{"claude", "codex"} {
		t.Run(cli, func(t *testing.T) { t.Parallel(); fn(newBench(t, cli, Idle)) })
	}
}

func TestIdleIsThirtyMinutesFromTheLastReply(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		b.talk("条件は青", "発言 1 件")
		b.add(29 * time.Minute)
		b.talk("二つ目", "発言 2 件") // 30 分未満なら同じプロセス
		b.add(29 * time.Minute) // 最初の応答からは 58 分
		if !b.alive() || len(b.log("exit")) != 0 {
			b.Fatal("新しい応答から計り直していない")
		}
		b.add(time.Minute)
		b.until("休止", func() bool { return !b.alive() && len(b.log("exit")) == 1 })
		b.ok(<-b.ends[0])
		b.talk("三つ目", "条件は青 / 発言 3 件")
		if l := b.log("launch"); len(l) != 2 || l[0].Resume != "" || l[1].Resume != l[0].Session {
			b.Errorf("起動 = %+v", l)
		}
		if s, err := Load(b.conv); err != nil || s.Launches != 2 || !s.Kept || s.SessionID != b.log("launch")[0].Session {
			b.Errorf("会話 = %+v %v", s, err)
		}
	})
}

func TestQuestionsAndRepliesAreNotIdle(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		dir := b.say("[[遅い]]")
		b.until("発言", func() bool { return len(b.log("say")) == 1 })
		b.add(19 * time.Minute) // 応答中。出力が途絶えたとみなす 20 分には届かない
		if o := b.reply(dir); o.Error != nil {
			b.Fatal(o.Error)
		}
		dir = b.say("[[確認]]")
		b.until("質問", func() bool { return exists(dir, askFile) })
		b.add(48 * time.Hour)
		if !b.alive() || len(b.log("exit")) != 0 {
			b.Fatal("答えを待つ間に休止した")
		}
		ask, err := Asked(dir)
		b.ok(err)
		b.ok(Answer(dir, ask.ID, map[string]string{ask.Questions[0].Key: "甲"}))
		if err := Answer(dir, ask.ID, nil); !errors.Is(err, ErrAnswered) {
			b.Errorf("2 度目の答え = %v", err)
		}
		if o := b.reply(dir); !strings.Contains(string(o.Output), "答え 甲") {
			b.Errorf("答えた後 = %s %+v", o.Output, o.Error)
		}
		b.add(29 * time.Minute)
		if !b.alive() {
			b.Error("答えた後の応答から計り直していない")
		}
		if n := len(b.log("launch")); n != 1 {
			b.Errorf("起動 %d 回", n)
		}
	})
}

// 出力の途絶えた応答は止めて知らせる。送り直さず、次の発言は同じ会話を再開する。
func TestSilentReplyIsStoppedOnce(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		dir := b.say("[[遅い]]")
		b.until("発言", func() bool { return len(b.log("say")) == 1 })
		b.add(21 * time.Minute)
		if o := b.reply(dir); o.Error == nil || o.Error.Kind != "timeout" {
			b.Fatalf("途絶えた応答 = %+v", o.Error)
		}
		b.until("休止", func() bool { return !b.alive() })
		b.talk("次", "発言 2 件")
		if l := b.log("launch"); len(l) != 2 || l[1].Resume != l[0].Session || len(b.log("say")) != 2 {
			b.Errorf("起動 = %+v 発言 = %+v", l, b.log("say"))
		}
	})
}

// 設定の問い合わせに応じない Codex でも、利用者の MCP サーバを止めて会話を始める。送る前の失敗は、届いていないと分ける。
func TestCodexWithoutConfigRead(t *testing.T) {
	t.Parallel()
	b := newBench(t, "codex", Idle)
	b.ok(os.WriteFile(filepath.Join(b.bin, "broken"), nil, 0o600))
	b.ok(os.WriteFile(filepath.Join(b.bin, "silent"), nil, 0o600)) // 設定の問い合わせには、何も返さない
	if o := b.reply(b.say("始められない")); o.Error == nil || o.Error.Kind != "spawn" || len(b.log("say")) != 0 {
		b.Fatalf("送る前の失敗 = %+v", o.Error)
	}
	b.until("休止", func() bool { return !b.alive() })
	b.ok(os.Remove(filepath.Join(b.bin, "broken")))
	b.talk("始められる", "発言 1 件")
	raw, err := os.ReadFile(filepath.Join(b.bin, "talks.jsonl"))
	b.ok(err)
	if !strings.Contains(string(raw), `"mcp_servers": {"a.b": {"enabled": false}}`) {
		b.Errorf("MCP サーバを止めていない: %s", raw)
	}
}

// 渡す準備をしている発言があれば、休止までの時間を計り直す。
func TestWantedConversationStaysAwake(t *testing.T) {
	t.Parallel()
	b := newBench(t, "claude", Idle)
	b.talk("一つ目", "発言 1 件")
	b.add(29 * time.Minute)
	b.ok(Want(b.conv))
	time.Sleep(4 * beat)
	b.add(29 * time.Minute)
	if !b.alive() {
		b.Fatal("発言があるのに休止した")
	}
	b.talk("二つ目", "発言 2 件")
	b.add(30 * time.Minute)
	b.until("休止", func() bool { return !b.alive() })
	if n := len(b.log("launch")); n != 1 {
		b.Errorf("起動 %d 回", n)
	}
}

// 枠を待つ間に利用制限が分かれば、解けるまで送らない。
func TestQueuedTurnWaitsForLimit(t *testing.T) {
	t.Parallel()
	b := newBench(t, "claude", Idle)
	m := resource.New(b.spec.Fleet)
	soon := time.Now().Add(1500 * time.Millisecond)
	b.ok(m.Block("claude", "上限", &soon))
	dir := b.say("一つ目")
	b.until("待つ理由", func() bool { return strings.Contains(Waiting(dir), "利用制限") })
	if len(b.log("say")) != 0 {
		b.Fatal("制限中に送った")
	}
	if o := b.reply(dir); o.Error != nil || Waiting(dir) != "" {
		b.Errorf("解けた後 = %+v %q", o.Error, Waiting(dir))
	}
}

// 途絶えた応答や取り消した応答の枠は、ハーネスが止まってから返す。
func TestSlotIsHeldUntilHarnessStops(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(b *bench, dir string){
		"途絶": func(b *bench, _ string) { b.add(21 * time.Minute) },
		"取消": func(b *bench, dir string) { b.ok(attempt.Cancel(dir)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBench(t, "claude", Idle)
			m := resource.New(b.spec.Fleet)
			b.ok(m.SetLimits(map[string]int{"chat": 1}))
			dir := b.say("[[居座る]]")
			b.until("処理", func() bool { return len(b.log("work")) > 0 })
			go stop(b, dir)
			b.until("空いた枠", func() bool {
				l, _, err := m.Acquire("chat", "別の会話")
				b.ok(err)
				if l != nil {
					t.Cleanup(func() { _ = l.Close() })
				}
				return l != nil
			})
			n := len(b.log("work"))
			time.Sleep(400 * time.Millisecond)
			if got := len(b.log("work")); got != n {
				b.Errorf("枠を返した後も処理が続いた: %d → %d", n, got)
			}
			if o := b.reply(dir); o.Error == nil {
				b.Errorf("止めた応答 = %+v", o)
			}
		})
	}
}

// 質問が取り下げられても、実行枠を取り直すまで応答は進まない。
func TestWithdrawnQuestionWaitsForSlot(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		m := resource.New(b.spec.Fleet)
		b.ok(m.SetLimits(map[string]int{"chat": 1}))
		dir := b.say("[[取り下げ]]")
		b.until("質問", func() bool { return exists(dir, askFile) })
		var other *resource.Lease
		b.until("空いた枠", func() bool {
			l, _, err := m.Acquire("chat", "別の会話")
			b.ok(err)
			other = l
			return l != nil
		})
		b.ok(os.WriteFile(filepath.Join(b.bin, "withdraw"), nil, 0o600))
		b.until("取り下げ", func() bool { return !exists(dir, askFile) })
		time.Sleep(300 * time.Millisecond)
		n := len(b.log("work"))
		time.Sleep(1500 * time.Millisecond)
		if got := len(b.log("work")); got != n || n > 5 || exists(dir, outcomeFile) {
			b.Fatalf("枠が無いのに進んだ: %d → %d", n, got)
		}
		b.ok(other.Close())
		if o := b.reply(dir); o.Error != nil || len(b.log("work")) != 10 {
			b.Errorf("枠が空いた後 = %+v", o)
		}
		b.talk("次", "発言 2 件")
	})
}

// 枠を返した応答の途中で終わらせても、別の会話が枠を使っている間は、少しも進ませない。
func TestStoppingWithoutSlotDoesNotRun(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		cli, idle := b.spec.Request.Harness, Idle
		for name, c := range map[string]struct {
			say  string
			stop func(b *bench, dir string)
		}{
			"枠待ちで合図":  {"[[取り下げ]]", func(b *bench, _ string) { b.stop() }},
			"枠待ちで取消":  {"[[取り下げ]]", func(b *bench, dir string) { b.ok(attempt.Cancel(dir)) }},
			"答え待ちで合図": {"[[確認]]", func(b *bench, _ string) { b.stop() }},
			"答え待ちで取消": {"[[確認]]", func(b *bench, dir string) { b.ok(attempt.Cancel(dir)) }},
		} {
			b.Run(name, func(t *testing.T) {
				t.Parallel()
				b := newBench(t, cli, idle)
				m := resource.New(b.spec.Fleet)
				b.ok(m.SetLimits(map[string]int{"chat": 1}))
				dir := b.say(c.say)
				b.until("質問", func() bool { return exists(dir, askFile) })
				b.until("空いた枠", func() bool {
					l, _, err := m.Acquire("chat", "別の会話")
					b.ok(err)
					if l != nil {
						t.Cleanup(func() { _ = l.Close() })
					}
					return l != nil
				})
				if c.say == "[[取り下げ]]" {
					b.ok(os.WriteFile(filepath.Join(b.bin, "withdraw"), nil, 0o600))
					b.until("取り下げ", func() bool { return !exists(dir, askFile) })
				}
				time.Sleep(300 * time.Millisecond)
				n := len(b.log("work"))
				c.stop(b, dir)
				if o := b.reply(dir); o.Error == nil {
					b.Errorf("止めた応答 = %+v", o)
				}
				time.Sleep(1300 * time.Millisecond)
				if got := len(b.log("work")); got != n {
					b.Errorf("枠が無いのに進んだ: %d → %d", n, got)
				}
			})
		}
	})
}

// 管理側が実行枠の置き場を変えたら、動いている番人も新しい置き場の枠で待ち、使う。応答の途中でも移る。
func TestKeeperFollowsTheFleet(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		use := func() (*resource.Machine, func() *resource.Lease) {
			m := resource.New(b.TempDir())
			b.ok(m.SetLimits(map[string]int{"chat": 1}))
			return m, func() *resource.Lease {
				l, _, err := m.Acquire("chat", "別の会話")
				b.ok(err)
				return l
			}
		}
		one, takeOne := use()
		b.spec.Fleet = one.Home()
		b.talk("一つ目", "発言 1 件")

		two, takeTwo := use()
		hold := func(take func() *resource.Lease) (l *resource.Lease) { // 手放した直後は、同時に起動した子がロックを一瞬持つことがある
			b.until("枠", func() bool { l = take(); return l != nil })
			return l
		}
		held := hold(takeTwo)
		b.ok(Use(b.conv, two.Home())) // 休んでいる間に変わった
		b.spec.Fleet = two.Home()
		dir := b.say("二つ目")
		b.until("待つ理由", func() bool { return Waiting(dir) != "" })
		if len(b.log("say")) != 1 {
			b.Fatal("新しい置き場の枠を待っていない")
		}

		three, takeThree := use() // 枠を待つ間に変わった
		b.ok(Use(b.conv, three.Home()))
		if o := b.reply(dir); o.Error != nil {
			b.Fatal(o.Error)
		}
		b.ok(held.Close())

		b.spec.Fleet = three.Home()
		held = hold(takeTwo)
		dir = b.say("[[働く]]")
		b.until("処理", func() bool { return len(b.log("work")) > 1 })
		b.ok(Use(b.conv, two.Home())) // 応答の途中で変わり、空きが無い
		var free *resource.Lease
		b.until("前の置き場の枠", func() bool { free = takeThree(); return free != nil })
		b.ok(free.Close())
		time.Sleep(200 * time.Millisecond)
		n := len(b.log("work"))
		time.Sleep(700 * time.Millisecond)
		if got := len(b.log("work")); got != n || n > 12 {
			b.Fatalf("新しい置き場の枠が無いのに進んだ: %d → %d", n, got)
		}
		b.ok(held.Close())
		b.until("続き", func() bool { return len(b.log("work")) > n })
		if takeTwo() != nil {
			b.Error("新しい置き場の枠を使っていない")
		}
		b.ok(Use(b.conv, one.Home())) // 空きがあれば、止めずに移る
		b.until("移った枠", func() bool { free = takeTwo(); return free != nil })
		if takeOne() != nil {
			b.Error("移った先の枠を使っていない")
		}
		if o := b.reply(dir); o.Error != nil || len(b.log("work")) != 15 || len(b.log("launch")) != 1 {
			b.Errorf("応答 = %+v 処理 %d", o.Error, len(b.log("work")))
		}
		if l := takeOne(); l == nil {
			b.Error("応答の後に枠を返していない")
		}
	})
}

// 会話が開くのを待つ間に実行枠の置き場が変わったら、いまの置き場の枠を取るまで発言を渡さない。初めて開くときも、再開するときも。
func TestOpeningWaitsForTheCurrentFleet(t *testing.T) {
	t.Parallel()
	b := newBench(t, "codex", time.Minute) // Claude Code は、起動と同時に発言を受け取る
	opening := filepath.Join(b.bin, "opening")
	for n := range 2 {
		old, now := resource.New(b.TempDir()), resource.New(b.TempDir())
		b.ok(errors.Join(old.SetLimits(map[string]int{"chat": 1}), now.SetLimits(map[string]int{"chat": 1})))
		b.spec.Fleet = old.Home()
		b.ok(os.WriteFile(opening, nil, 0o600))
		dir := b.say("条件")
		b.until("会話を開く依頼", func() bool { return len(b.log("launch")) == n+1 })
		held, _, err := now.Acquire("chat", "別の会話")
		b.ok(err)
		b.ok(Use(b.conv, now.Home()))
		b.ok(os.Remove(opening))
		b.until("待つ理由", func() bool { return Waiting(dir) != "" })
		time.Sleep(10 * beat)
		if len(b.log("say")) != n {
			b.Fatal("いまの置き場の枠を取らずに渡した")
		}
		l, _, err := old.Acquire("chat", "別の会話")
		b.ok(err)
		if l == nil {
			b.Fatal("前の置き場の枠を返していない")
		}
		b.ok(errors.Join(l.Close(), held.Close()))
		if o := b.reply(dir); o.Error != nil || len(b.log("say")) != n+1 || len(b.log("launch")) != n+1 {
			b.Fatalf("応答 = %+v", o)
		}
		b.add(time.Minute) // 休止させて、次は再開で開く
		b.until("休止", func() bool { return !b.alive() })
	}
	if x := b.log("launch"); x[1].Resume != x[0].Session {
		b.Errorf("起動 = %+v", x)
	}
}

// 再開で別の会話が開いたら、発言を渡さずに知らせる。
func TestResumeIntoAnotherSessionIsRefused(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		b.talk("条件は青", "発言 1 件")
		b.add(Idle)
		b.until("休止", func() bool { return !b.alive() })
		other := filepath.Join(b.bin, "sessions", "other.json")
		b.ok(errors.Join(os.WriteFile(other, []byte(`["別の話"]`), 0o600), os.WriteFile(filepath.Join(b.bin, "stray"), []byte("other"), 0o600)))
		if o := b.reply(b.say("続き")); o.Error == nil || o.Error.Kind != "session" || len(b.log("say")) != 1 {
			b.Fatalf("別の会話 = %+v 発言 %+v", o.Error, b.log("say"))
		}
		b.until("停止", func() bool { return !b.alive() })
		b.ok(os.Remove(filepath.Join(b.bin, "stray")))
		b.talk("続き", "条件は青 / 発言 2 件")
	})
}

// 開いた会話を確かめられなければ、発言を渡さず、再開の失敗として知らせる。確かめられるようになれば、同じ会話を続ける。
func TestResumeWithoutStatusIsRefused(t *testing.T) {
	t.Parallel()
	for _, c := range [][2]string{{"claude", "silent"}, {"claude", "noisy"}, {"claude", "unsupported"}, {"claude", "AskUserQuestion"}, {"claude", "Write"},
		{"codex", "silent"}, {"codex", "noisy"}, {"codex", "unsupported"}, {"codex", "broken"}, {"codex", "exit"},
		{"codex", "item/tool/requestUserInput"}, {"codex", "item/commandExecution/requestApproval"}} {
		t.Run(c[0]+"/"+c[1], func(t *testing.T) {
			t.Parallel()
			b := newBench(t, c[0], Idle)
			status := filepath.Join(b.bin, "status")
			b.ok(os.WriteFile(status, []byte(c[1]), 0o600))
			b.talk("条件は青", "発言 1 件") // 新しい会話は、確かめずに始められる
			b.add(Idle)
			b.until("休止", func() bool { return !b.alive() })
			dir := b.say("続き")
			b.until("起動", func() bool { return len(b.log("launch")) == 2 })
			if c[1] == "silent" || c[1] == "noisy" { // 出力が続いても、上限は延びない
				time.Sleep(3 * beat)
				b.add(openWait - time.Second)
				time.Sleep(3 * beat)
				if exists(dir, outcomeFile) {
					b.Fatal("上限の前にやめた")
				}
				b.add(2 * time.Second)
			}
			if o := b.reply(dir); o.Error == nil || o.Error.Kind != "session" || len(b.log("say")) != 1 || len(b.log("answered")) != 0 {
				b.Fatalf("確かめられない再開 = %+v 発言 %+v 答え %d", o.Error, b.log("say"), len(b.log("answered")))
			}
			if s, err := Load(b.conv); err != nil || s.Lost == "" || s.SessionID != b.log("launch")[0].Session {
				b.Errorf("会話 = %+v %v", s, err)
			}
			b.until("停止", func() bool { return !b.alive() })
			b.ok(os.Remove(status))
			b.talk("続き", "条件は青 / 発言 2 件")
			if s, err := Load(b.conv); err != nil || s.Lost != "" {
				b.Errorf("再開した会話 = %+v %v", s, err)
			}
		})
	}
}

// 応答の後で別の会話と分かっても、止めて記録する。次の発言は、枠を待っていたものも、確かめずには渡さない。
func TestStrayedBetweenRepliesIsStopped(t *testing.T) {
	t.Parallel()
	for i, c := range [][2]string{{"claude", "late"}, {"claude", "late-error"}, {"claude", "late-odd"}, {"claude", "late-ask"}, {"claude", "late-approval"}, {"codex", "late-ask"}, {"codex", "late-approval"},
		{"claude", "late"}, {"claude", "late-error"}, {"claude", "late-odd"}, {"claude", "late-ask"}, {"claude", "late-approval"}, {"codex", "late-ask"}, {"codex", "late-approval"}} {
		how, waiting := c[1], i >= 7 // 後の半分は、次の発言が枠を待つ間に起きる
		t.Run(fmt.Sprint(c[0], "/", how, "/枠待ち ", waiting), func(t *testing.T) {
			t.Parallel()
			asks := how == "late-ask" || how == "late-approval" // 同じ会話からの求め。止めるが、再開の失敗にはしない
			b := newBench(t, c[0], Idle)
			slots := resource.New(b.spec.Fleet)
			b.ok(slots.SetLimits(map[string]int{"chat": 1}))
			b.talk("条件は青", "発言 1 件")
			b.add(Idle)
			b.until("休止", func() bool { return !b.alive() })
			status, hold := filepath.Join(b.bin, "status"), filepath.Join(b.bin, "hold")
			b.ok(errors.Join(os.WriteFile(status, []byte(how), 0o600), os.WriteFile(hold, nil, 0o600)))
			b.talk("続き", "条件は青 / 発言 2 件")
			if waiting {
				held, _, err := slots.Acquire("chat", "別の会話")
				b.ok(err)
				dir := b.say("その次")
				b.until("枠待ち", func() bool { return Waiting(dir) != "" })
				b.ok(errors.Join(os.Remove(status), os.Remove(hold)))
				if asks { // 待っていた発言は、再開を確かめてから渡る
					time.Sleep(4 * beat)
					b.ok(held.Close())
					if o := b.reply(dir); o.Error != nil || !strings.Contains(string(o.Output), "条件は青 / 発言 3 件") || len(b.log("launch")) != 3 || len(b.log("answered")) != 0 {
						b.Errorf("待っていた発言 = %+v %s", o.Error, o.Output)
					}
					return
				}
				if o := b.reply(dir); o.Error == nil || o.Error.Kind != "session" {
					b.Errorf("待っていた発言 = %+v", o.Error)
				}
				b.ok(held.Close())
			} else {
				b.ok(errors.Join(os.Remove(status), os.Remove(hold)))
			}
			b.until("停止", func() bool { return !b.alive() })
			if s, err := Load(b.conv); err != nil || (s.Lost == "") != asks || s.SessionID != b.log("launch")[0].Session || len(b.log("say")) != 2 || len(b.log("answered")) != 0 {
				b.Errorf("会話 = %+v %v 発言 %+v", s, err, b.log("say"))
			}
			b.talk("その次", "条件は青 / 発言 3 件")
			if x := b.log("launch"); len(x) != 3 || x[2].Resume != x[0].Session {
				b.Errorf("起動 = %+v", x)
			}
		})
	}
}

// 前の応答からの質問や完了は、いまの応答のものとして扱わない。処理が続いているのに枠を返さない。
func TestCodexQuestionFromAnotherTurnKeepsTheSlot(t *testing.T) {
	t.Parallel()
	b := newBench(t, "codex", Idle)
	slots := resource.New(b.spec.Fleet)
	b.ok(slots.SetLimits(map[string]int{"chat": 1}))
	b.talk("条件は青", "発言 1 件")
	for n, text := range []string{"[[古い質問]]", "[[前の通知]]"} {
		dir := b.say(text)
		b.until("処理", func() bool { return len(b.log("work")) >= 10*n+5 })
		l, _, err := slots.Acquire("chat", "別の会話")
		b.ok(err)
		if l != nil || exists(dir, askFile) || exists(dir, outcomeFile) {
			b.Fatal("前の応答からの知らせで枠を返した")
		}
		if o := b.reply(dir); o.Error != nil || !strings.Contains(string(o.Output), fmt.Sprintf("条件は青 / 発言 %d 件", n+2)) {
			b.Errorf("応答 = %+v %s", o.Error, o.Output)
		}
	}
	// 同じ番号の古い質問が先に届いても、利用者の答えだけがいまの質問に届く。
	// 同じ番号の古い取り下げが届いても、いまの質問は消えない。
	reply := func(dir string) {
		ask, err := Asked(dir)
		b.ok(err)
		if ask == nil {
			b.Fatal("質問が消えた")
		}
		b.ok(Answer(dir, ask.ID, map[string]string{ask.Questions[0].Key: "乙"}))
	}
	for n, text := range []string{"[[前の通知]] [[確認]]", "[[確認]] [[前の取り下げ]]"} {
		dir := b.say(text)
		b.until("質問", func() bool { return exists(dir, askFile) })
		time.Sleep(4 * beat)
		reply(dir)
		if o := b.reply(dir); o.Error != nil || !strings.Contains(string(o.Output), fmt.Sprintf("発言 %d 件 / 答え 乙", n+4)) {
			b.Errorf("答えの後の応答 = %+v %s", o.Error, o.Output)
		}
	}
	if len(b.log("launch")) != 1 || len(b.log("answered")) != 0 {
		b.Errorf("起動 = %+v 断り %d", b.log("launch"), len(b.log("answered")))
	}
	// 本当に取り下げられていても、枠を取り直すまでは進ませない。
	dir := b.say("[[取り下げ]]")
	b.until("質問", func() bool { return exists(dir, askFile) })
	var held *resource.Lease
	b.until("枠の返却", func() (ok bool) { // 質問は、枠を返すより少し先に見える
		l, _, err := slots.Acquire("chat", "別の会話")
		b.ok(err)
		held = l
		return l != nil
	})
	before := len(b.log("work"))
	b.ok(os.WriteFile(filepath.Join(b.bin, "withdraw"), nil, 0o600))
	time.Sleep(15 * beat)
	reply(dir)
	b.until("枠待ち", func() bool { return Waiting(dir) != "" })
	if n := len(b.log("work")) - before; n > 3 {
		b.Errorf("枠の無いまま進んだ: %d", n)
	}
	b.ok(held.Close())
	if o := b.reply(dir); o.Error != nil || !strings.Contains(string(o.Output), "発言 6 件") || len(b.log("launch")) != 1 {
		b.Errorf("取り下げの後の応答 = %+v %s", o.Error, o.Output)
	}
}

// 同じ質問が発言の受け付けをまたいで再送されても、1 度だけ尋ねる。利用者が答えて枠を取り直すまで進ませず、進む間は枠を持つ。
func TestCodexRepeatedQuestionIsAskedOnce(t *testing.T) {
	t.Parallel()
	b := newBench(t, "codex", Idle)
	slots := resource.New(b.spec.Fleet)
	b.ok(slots.SetLimits(map[string]int{"chat": 1}))
	dir := b.say("[[再送]] [[確認]]")
	b.until("質問", func() bool { return exists(dir, askFile) })
	ask, err := Asked(dir)
	b.ok(err)
	var held *resource.Lease
	b.until("枠の返却", func() bool {
		l, _, err := slots.Acquire("chat", "別の会話")
		b.ok(err)
		held = l
		return l != nil
	})
	time.Sleep(6 * beat)
	if now, err := Asked(dir); err != nil || now == nil || now.ID != ask.ID || len(b.log("work")) != 0 || exists(dir, outcomeFile) {
		b.Fatalf("答える前に進んだ: %+v %v 処理 %d", now, err, len(b.log("work")))
	}
	b.ok(Answer(dir, ask.ID, map[string]string{ask.Questions[0].Key: "乙"}))
	b.until("枠待ち", func() bool { return Waiting(dir) != "" })
	time.Sleep(4 * beat)
	if len(b.log("work")) != 0 {
		b.Fatal("枠を取り直す前に進んだ")
	}
	b.ok(held.Close())
	b.until("処理", func() bool { return len(b.log("work")) >= 3 })
	l, _, err := slots.Acquire("chat", "別の会話")
	b.ok(err)
	if l != nil || exists(dir, askFile) {
		b.Fatal("答えた後の再送で枠を返した")
	}
	if o := b.reply(dir); o.Error != nil || !strings.Contains(string(o.Output), "発言 1 件 / 答え 乙") {
		b.Errorf("応答 = %+v %s", o.Error, o.Output)
	}
	b.talk("続き", "発言 2 件")
	if len(b.log("launch")) != 1 || len(b.log("answered")) != 0 {
		b.Errorf("起動 = %+v 余分な返事 %d", b.log("launch"), len(b.log("answered")))
	}
}

// 先着した完了の前後に前のターンの知らせが届いても、プロセスを止めずに、次の発言で使い続ける。
func TestCodexLateNotesKeepTheProcess(t *testing.T) {
	t.Parallel()
	b := newBench(t, "codex", Idle)
	b.talk("条件は青", "発言 1 件")
	b.talk("[[先着]]", "条件は青 / 発言 2 件")
	time.Sleep(4 * beat)
	b.talk("[[先着]]", "条件は青 / 発言 3 件")
	b.talk("続き", "条件は青 / 発言 4 件")
	if !b.alive() || len(b.log("launch")) != 1 || len(b.log("answered")) != 0 {
		b.Errorf("起動 = %+v 断り %d", b.log("launch"), len(b.log("answered")))
	}
}

// 渡した後で別の会話と分かったら、届いたかもしれない失敗にして、すぐに止める。
func TestStrayedReplyIsStopped(t *testing.T) {
	t.Parallel()
	b := newBench(t, "claude", Idle)
	b.talk("条件は青", "発言 1 件")
	b.add(Idle)
	b.until("休止", func() bool { return !b.alive() })
	for name, text := range map[string]string{"sessions/other.json": `["別の話"]`, "stray": "other", "status": "wrong"} {
		b.ok(os.WriteFile(filepath.Join(b.bin, name), []byte(text), 0o600))
	}
	if o := b.reply(b.say("[[働く]]")); o.Error == nil || o.Error.Kind != harness.Strayed || len(b.log("work")) > 8 {
		b.Fatalf("別の会話 = %+v 処理 %d", o.Error, len(b.log("work")))
	}
	if s, err := Load(b.conv); err != nil || s.Lost == "" || s.SessionID != b.log("launch")[0].Session {
		b.Errorf("会話 = %+v %v", s, err)
	}
}

// 続きの発言を渡した後でも、再開に要る情報が無ければ、新しい会話で続けない。
func TestTurnNeedsItsSession(t *testing.T) {
	t.Parallel()
	each(t, func(b *bench) {
		b.need = "gone"
		if o := b.reply(b.say("続き")); o.Error == nil || o.Error.Kind != "session" || len(b.log("launch")) != 0 {
			b.Errorf("失った会話 = %+v %+v", o, b.log("launch"))
		}
	})
}

// 管理側が終わるときの休止の頼みは、答え待ちと応答の後まで待つ。頼みは取り消せる。
func TestQuitWaitsForTheReply(t *testing.T) {
	t.Parallel()
	b := newBench(t, "claude", Idle)
	dir := b.say("[[確認]]")
	b.until("質問", func() bool { return exists(dir, askFile) })
	b.ok(Quit(b.conv))
	time.Sleep(4 * beat)
	b.ok(Stay(b.conv))
	ask, err := Asked(dir)
	b.ok(err)
	b.ok(Answer(dir, ask.ID, nil))
	b.reply(dir)
	if !b.alive() {
		b.Fatal("取り消した頼みで休止した")
	}
	b.ok(Quit(b.conv))
	b.until("休止", func() bool { return !b.alive() })
}
