package harness

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
)

// 実際の codex-cli を手元の模擬モデルにつなぎ、送ってくる知らせの並びを記録する。
// 製品の起動の引数と会話処理（codexTalk）をそのまま使い、間で行を写すだけ。製品の挙動は変えない。
// 実行の方法と読み取ったことは docs/features/codex-notifications.md。CODEX_RECORD=<書き出す場所> のときだけ動く。

// ---- 模擬モデル ----

// reply は、モデルへの 1 回の要求に返すもの。
type reply struct {
	// done: 使用量を付けて終える。cut: 使用量を付けずに接続を切る。hang: 相手が切るまで待つ。
	// failed・incomplete: その名前の終わり（使用量付き）。400・500: HTTP の失敗。
	end   string
	items []object
}

// n 回目の要求の使用量は 110×n（入力 100・出力 10 の n 倍）。合計から、どの要求の分かが分かる。
const replyIn, replyOut = 100, 10

type fakeModel struct {
	*httptest.Server
	mu    sync.Mutex
	queue []reply
	key   string            // 最後の要求の認証
	asked int               // 受けた要求の数
	spent int64             // 使用量を送った分の合計
	heard []string          // 要求ごとの、今回の発言より後に入っていた内容。つなぎ直しで何を送り直すかが分かる
	other map[string]int    // モデルへの依頼ではない要求。中継せずに断る
	told  map[string]string // 道具の呼び出しごとの、モデルへ返された結果
	held  chan struct{}     // hang に入った
}

func newFakeModel() *fakeModel {
	m := &fakeModel{other: map[string]int{}, told: map[string]string{}, held: make(chan struct{}, 100)}
	m.Server = httptest.NewServer(m)
	return m
}

func (m *fakeModel) next(r *http.Request) (n int, out reply, ok bool) {
	var body struct {
		Input []struct {
			Type    string          `json:"type"`
			Role    string          `json:"role"`
			CallID  string          `json:"call_id"`
			Output  json.RawMessage `json:"output"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"input"`
	}
	b, _ := io.ReadAll(r.Body)
	_ = decode(b, &body)
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.Method != "POST" || r.URL.Path != "/v1/responses" {
		where := r.URL.Path
		if r.Method == "CONNECT" || r.URL.Host != "" { // 代理サーバとして頼まれた、外への通信
			where = r.Host
		}
		m.other[r.Method+" "+where]++
		return 0, out, false
	}
	m.asked++
	m.key = r.Header.Get("Authorization")
	var since []string
	for _, i := range body.Input {
		switch {
		case i.Role == "user":
			since = nil
		case i.Role == "assistant" && len(i.Content) > 0:
			since = append(since, fmt.Sprintf("文章 %q", i.Content[0].Text))
		case i.Type == "function_call_output":
			m.told[i.CallID] = string(i.Output)
			since = append(since, "道具の返事 "+cmp.Or(reExit.FindString(string(i.Output)), clip(string(i.Output), 160)))
		}
	}
	m.heard = append(m.heard, fmt.Sprintf("要求 %d: %s", m.asked, cmp.Or(strings.Join(since, "、"), "なし")))
	out = reply{end: "400"} // 用意した分より多く呼ばれたら断り、記録に失敗として残す
	if len(m.queue) > 0 {
		out, m.queue = m.queue[0], m.queue[1:]
	}
	if !slices.Contains([]string{"400", "500", "cut", "hang"}, out.end) {
		m.spent += int64((replyIn + replyOut) * m.asked)
	}
	return m.asked, out, true
}

func (m *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n, out, ok := m.next(r)
	switch {
	case !ok:
		http.Error(w, "この試験では使わない", http.StatusForbidden)
		return
	case out.end == "400":
		http.Error(w, `{"error":{"message":"模擬の拒否","type":"invalid_request_error"}}`, http.StatusBadRequest)
		return
	case out.end == "500":
		http.Error(w, `{"error":{"message":"模擬の障害"}}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(kind string, v object) {
		v["type"] = kind
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
		w.(http.Flusher).Flush()
	}
	id := fmt.Sprintf("resp_%d", n)
	send("response.created", object{"response": object{"id": id}})
	for i, item := range out.items {
		if item["type"] == "message" {
			open := object{"type": "message", "role": "assistant", "id": item["id"], "content": []object{}}
			send("response.output_item.added", object{"output_index": i, "item": open})
			send("response.output_text.delta", object{"output_index": i, "content_index": 0, "item_id": item["id"], "delta": item["content"].([]object)[0]["text"]})
		}
		send("response.output_item.done", object{"output_index": i, "item": item})
	}
	end := object{"id": id, "usage": object{"input_tokens": replyIn * n, "output_tokens": replyOut * n, "total_tokens": (replyIn + replyOut) * n,
		"input_tokens_details": object{"cached_tokens": 0}, "output_tokens_details": object{"reasoning_tokens": 0}}}
	switch out.end {
	case "hang":
		m.held <- struct{}{}
		<-r.Context().Done()
		return
	case "cut":
		return
	case "failed":
		end["status"], end["error"] = "failed", object{"code": "invalid_prompt", "message": "模擬の失敗"}
	case "incomplete":
		end["status"], end["incomplete_details"] = "incomplete", object{"reason": "max_output_tokens"}
	default:
		out.end = "completed"
	}
	send("response."+out.end, object{"response": end})
}

func says(text string) object {
	return object{"type": "message", "role": "assistant", "id": "msg_" + text, "content": []object{{"type": "output_text", "text": text}}}
}

func calls(id, tool string, args object) object {
	b, _ := json.Marshal(args)
	return object{"type": "function_call", "id": "fc_" + id, "call_id": id, "name": tool, "arguments": string(b)}
}

// runs は、何も変えないコマンドの実行。1 つの発言の中で、モデルをもう一度呼ばせる。
func runs(id string) object { return calls(id, "exec_command", object{"cmd": "echo ok"}) }

func inquires(id string) object {
	return calls(id, "request_user_input", object{"questions": []object{{"id": "q_" + id, "header": "確認", "question": "どちらにしますか（" + id + "）",
		"options": []object{{"label": "甲", "description": "甲にする"}, {"label": "乙", "description": "乙にする"}}}}})
}

func whole(items ...object) reply { return reply{"done", items} }
func hang(items ...object) reply  { return reply{"hang", items} }

// ---- 記録 ----

// note は記録した 1 行。識別子は、現れた順の短い名前に替える。
type note struct {
	dir    string // → 製品が送った、← Codex が送った、＝ 製品が読み取った
	method string
	turn   string
	id     string // 要求の番号
	item   string // 項目の種類と名前
	status string
	text   string
	total  int64 // 使用量の累計（入力と出力）
	proc   int   // 何回目の起動か
}

func (n note) String() string {
	s := n.dir + " " + n.method
	for _, f := range [][2]string{{" ", n.turn}, {" 番号", n.id}, {" ", n.item}, {" ", n.status}} {
		if f[1] != "" {
			s += f[0] + f[1]
		}
	}
	if n.text != "" {
		s += fmt.Sprintf(" %q", n.text)
	}
	if n.method == "thread/tokenUsage/updated" {
		s += fmt.Sprintf(" 累計=%d", n.total)
	}
	return s
}

// rig は、1 つの場面の 1 回の実行。
type rig struct {
	*testing.T
	model  *fakeModel
	req    Request
	brisk  bool // 応答が終わったら、待たずに次の発言を送る
	names  map[string]string
	kinds  map[string]int
	notes  []note
	sent   map[string]int64 // 発言 → その終わりまでに、模擬モデルが送った使用量の累計
	proc   int
	talk   *codexTalk
	group  *attempt.Group // 製品と同じ、起動と停止の部品
	in     io.WriteCloser
	errs   *bytes.Buffer
	lines  chan []byte
	asked  []*Ask
	opened bool
	ended  bool // いまの発言の応答が終わった
}

const quiet = 700 * time.Millisecond

func (r *rig) name(kind, id string) string {
	if id == "" {
		return ""
	}
	if r.names[id] == "" {
		r.kinds[kind]++
		r.names[id] = fmt.Sprintf("%s%d", kind, r.kinds[kind])
	}
	return r.names[id]
}

// Write は、製品が Codex へ書く行を写してから渡す。
func (r *rig) Write(b []byte) (int, error) {
	r.note("→", b)
	return r.in.Write(b)
}

func (r *rig) note(dir string, line []byte) {
	type turn struct {
		ID     string      `json:"id"`
		Status string      `json:"status"`
		Error  *codexError `json:"error"`
		Items  []codexItem `json:"items"`
	}
	var l struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Error  *codexError     `json:"error"`
		Result struct {
			Turn    turn            `json:"turn"`
			Answers json.RawMessage `json:"answers"`
		} `json:"result"`
		Params struct {
			TurnID    string          `json:"turnId"`
			ItemID    string          `json:"itemId"`
			RequestID json.RawMessage `json:"requestId"`
			WillRetry *bool           `json:"willRetry"`
			Turn      turn            `json:"turn"`
			Item      struct {
				ID   string `json:"id"`
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Status struct {
				Type string `json:"type"`
			} `json:"status"`
			Usage struct {
				Total codexTokens `json:"total"`
			} `json:"tokenUsage"`
			Error   *codexError `json:"error"`
			Message string      `json:"message"`
			Delta   string      `json:"delta"`
		} `json:"params"`
	}
	if !decode(line, &l) {
		r.Errorf("読めない行: %s", line)
		return
	}
	p := l.Params
	n := note{dir: dir, method: l.Method, proc: r.proc, id: strings.Trim(cmp.Or(string(p.RequestID), string(l.ID)), `"`), total: p.Usage.Total.Input + p.Usage.Total.Output,
		turn: r.name("T", cmp.Or(p.TurnID, p.Turn.ID, l.Result.Turn.ID)), status: cmp.Or(p.Turn.Status, p.Status.Type), text: cmp.Or(p.Item.Text, p.Delta)}
	if l.Method == "" {
		if n.method = "返事"; l.Result.Answers != nil {
			n.method = "質問への答え"
		}
	}
	if id := cmp.Or(p.Item.ID, p.ItemID); id != "" {
		n.item = strings.TrimSpace(p.Item.Type + " " + r.name("i", id))
	}
	if p.WillRetry != nil {
		n.status = fmt.Sprintf("willRetry=%t", *p.WillRetry)
	}
	for _, i := range p.Turn.Items {
		n.status += fmt.Sprintf(" items:%s", strings.TrimSpace(i.Type+" "+i.Text))
	}
	for _, e := range []*codexError{l.Error, p.Error, p.Turn.Error, {p.Message}} {
		if e != nil && e.Message != "" {
			n.text = r.clean(e.Message)
		}
	}
	r.notes = append(r.notes, n)
}

var (
	reUUID = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)
	reExit = regexp.MustCompile(`Process exited with code \d+`)
	rePort = regexp.MustCompile(`127\.0\.0\.1:\d+`)
)

// clean は、実行ごとに変わる値と、この PC の場所を消す。
func (r *rig) clean(s string) string {
	s = strings.ReplaceAll(s, filepath.Dir(r.req.WorkDir), "<一時>")
	return clip(rePort.ReplaceAllString(reUUID.ReplaceAllString(s, "<識別子>"), "127.0.0.1:<port>"), 200)
}

func (r *rig) start() {
	r.Helper()
	argv, env, err := TalkCommand(r.req)
	if err != nil {
		r.Fatal(err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		r.Fatal(err)
	}
	out, outW, err := os.Pipe()
	if err != nil {
		r.Fatal(err)
	}
	r.proc++
	r.in, r.errs, r.lines, r.opened = inW, &bytes.Buffer{}, make(chan []byte, 1000), false
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env, cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, r.req.WorkDir, inR, outW, r.errs
	r.group, err = attempt.Spawn(cmd)
	_, _ = inR.Close(), outW.Close()
	if err != nil {
		r.Fatal(err)
	}
	r.Cleanup(r.kill)
	go func(lines chan []byte) {
		defer close(lines)
		defer func() { _ = out.Close() }()
		sc := bufio.NewScanner(out)
		sc.Buffer(nil, 32<<20)
		for sc.Scan() {
			lines <- slices.Clone(sc.Bytes())
		}
	}(r.lines)
	talk, err := NewTalk(r.req, r, func() string { return "" })
	if err != nil {
		r.Fatal(err)
	}
	r.talk = talk.(*codexTalk)
	if _, err := r.talk.Open(); err != nil {
		r.Fatal(err)
	}
	r.until("会話が開く", func() bool { return r.opened })
	r.rest()
}

// kill は、待たずに強制終了する。製品がこの形で止めるのは、答えや枠を待って実行枠を返している間など。
func (r *rig) kill() {
	select {
	case <-r.group.Done():
	default:
		r.group.Kill()
	}
}

// restart は、プロセスを終わらせ、同じ会話を新しいプロセスで再開する。
func (r *rig) restart() { r.Helper(); r.stop(); r.start() }

func (r *rig) stop() {
	r.Helper()
	_ = r.in.Close()
	late := time.AfterFunc(20*time.Second, r.kill)
	for line := range r.lines {
		r.read(line)
	}
	<-r.group.Done()
	if !late.Stop() {
		r.Error("入力を閉じても Codex が終わらない")
	}
	r.req.Resume, r.req.SessionID = true, r.talk.thread
}

// hangUp は internal/talk の同じ名前の値。
const hangUp = 3 * time.Second

// cancel は、実行枠を持つ応答を製品が取り消すとき（internal/talk の keeper.hangUp）と同じ手順で止める。
// 入力を閉じて hangUp まで待ち、残れば TERM、KILL の順に止める。止め始めた後の知らせは、製品は読まないので、写すだけにする。
func (r *rig) cancel() {
	r.Helper()
	mark := func(s string) { r.notes = append(r.notes, note{dir: "・", method: s, proc: r.proc}) }
	mark("入力を閉じる")
	_ = r.in.Close()
	r.group.Watch()
	how := make(chan string, 1)
	go func() {
		s := "自分で終わった"
		select {
		case <-r.group.Done():
		case <-time.After(hangUp):
			s = "待っても終わらず、信号で止めた"
		}
		r.group.Stop()
		how <- s
	}()
	for line := range r.lines {
		r.note("←", line)
	}
	mark(<-how)
	r.count()
	r.req.Resume, r.req.SessionID = true, r.talk.thread
}

func (r *rig) read(line []byte) {
	r.note("←", line)
	events, err := r.talk.Line(line)
	if err != nil {
		r.Fatal(err)
	}
	for _, e := range events {
		n := note{dir: "＝", proc: r.proc}
		switch {
		case e.Opened != "":
			r.opened, n.method = true, "会話が開いた"
		case e.Kept:
			n.method = "発言を受け取った"
		case e.Ask != nil:
			r.asked = append(r.asked, e.Ask)
			n.method, n.id = "質問を見せる", strings.TrimPrefix(e.Ask.ID, "codex-")
		case e.Unasked != "":
			n.method, n.id = "質問の取り下げ", strings.TrimPrefix(e.Unasked, "codex-")
		case e.Doubted != "":
			n.method, n.id = "取り下げかもしれない", strings.TrimPrefix(e.Doubted, "codex-")
		case e.Early:
			n.method = "発言より先に動いた"
		case e.Done != nil:
			if !r.opened {
				r.Fatalf("会話が開かない: %s\n%s", e.Done.Error.Message, r.errs)
			}
			n.method, n.turn, n.text, n.status = "応答の終わり", r.name("T", r.talk.turn), e.Done.Text, "使用量=未計測"
			if u := e.Done.Usage; u != nil {
				n.total = u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.OutputTokens
				n.status = fmt.Sprintf("使用量=%d", n.total)
			}
			if e.Done.Error != nil {
				n.status += " 失敗"
			}
			r.ended = true
			r.count()
		}
		r.notes = append(r.notes, n)
	}
}

func (r *rig) count() {
	r.model.mu.Lock()
	defer r.model.mu.Unlock()
	r.sent[r.name("T", r.talk.turn)] = r.model.spent
}

func (r *rig) until(what string, ok func() bool) {
	r.Helper()
	late, tick := time.After(60*time.Second), time.NewTicker(10*time.Millisecond)
	defer tick.Stop()
	for !ok() {
		select {
		case line, open := <-r.lines:
			if !open {
				r.Fatalf("%s前に Codex が終わった: %s\n%s", what, r.errs, r.show())
			}
			r.read(line)
		case <-tick.C:
		case <-late:
			r.Fatalf("%sのを待ち切れない\n%s", what, r.show())
		}
	}
}

// rest は、知らせが quiet の間途絶えるまで読む。brisk なら待たない。
func (r *rig) rest() {
	for !r.brisk {
		select {
		case line, ok := <-r.lines:
			if !ok {
				return
			}
			r.read(line)
		case <-time.After(quiet):
			return
		}
	}
}

func (r *rig) send(rs ...reply) {
	r.Helper()
	r.model.mu.Lock()
	r.model.queue = rs
	r.model.mu.Unlock()
	r.ended, r.asked = false, nil
	if err := r.talk.Send("模擬の発言です", nil); err != nil {
		r.Fatal(err)
	}
}

func (r *rig) finish() {
	r.Helper()
	r.until("応答が終わる", func() bool { return r.ended })
	r.rest()
}

func (r *rig) turn(rs ...reply) { r.Helper(); r.send(rs...); r.finish() }

func (r *rig) question() *Ask {
	r.Helper()
	r.until("質問が届く", func() bool { return len(r.asked) > 0 })
	a := r.asked[0]
	r.asked = r.asked[1:]
	return a
}

func (r *rig) answer(a *Ask) {
	r.Helper()
	if err := r.talk.Answer(a.ID, map[string]string{a.Questions[0].Key: "甲"}); err != nil {
		r.Fatal(err)
	}
}

// interrupt は turn/interrupt を送る。製品は使わず、応答を止めるときはプロセスごと止める。記録のためだけに足す。
func (r *rig) interrupt() {
	r.Helper()
	r.until("発言が受け取られる", func() bool { return r.talk.turn != "" })
	if err := r.talk.call("turn/interrupt", object{"threadId": r.talk.thread, "turnId": r.talk.turn}, func(json.RawMessage, *codexError) ([]TalkEvent, error) { return nil, nil }); err != nil {
		r.Fatal(err)
	}
}

// stuck は、模擬モデルが返事の途中で待ち始めるまで読む。
func (r *rig) stuck() {
	r.Helper()
	r.until("模擬モデルが待ち始める", func() bool { return len(r.model.held) > 0 && r.talk.turn != "" })
	<-r.model.held
	r.rest()
}

// heard は、いまの発言の、method と文章の知らせが届くまで読む。
func (r *rig) heard(method, text string) {
	r.Helper()
	r.until(method+" が届く", func() bool {
		return slices.ContainsFunc(r.notes, func(n note) bool {
			return n.dir == "←" && n.method == method && n.text == text && n.turn == r.name("T", r.talk.turn)
		})
	})
}

func (r *rig) show() string { return showNotes(r.notes) }

func showNotes(notes []note) string {
	var s strings.Builder
	for i, n := range notes {
		if i > 0 && notes[i-1].proc != n.proc {
			fmt.Fprintf(&s, "---- %d 回目の起動（再開）\n", n.proc)
		}
		s.WriteString(n.String() + "\n")
	}
	return s.String()
}

// ---- 読み取り ----

// 調べること。
const (
	seenLate    = "完了の後に、その発言の使用量が、同じプロセスから届いた"
	seenReplay  = "再開の後に、前のプロセスの発言の累計が、前に届いたのと同じ値でもう一度届いた"
	seenMoved   = "再開の後に、前のプロセスの発言の累計が、前に届いたのと違う値で届いた"
	seenBehind  = "再開の後の、前のプロセスの発言の累計が、次の発言（turn/start）を送った後に届いた"
	seenShort   = "模擬モデルが送った使用量の一部が、その発言の累計に入らなかった"
	seenGrown   = "前の発言で累計に入らなかった分が、この発言の累計に現れた"
	seenOver    = "製品が、その発言で送られた量より多い使用量を伝えた"
	seenAgain   = "完了した文章が、もう一度届いた（同じ項目）"
	seenBack    = "途中の文章が、別の文章の後にもう一度届いた（同じ項目か、同じ本文）"
	seenReused  = "同じプロセスで、別の質問が前と同じ要求の番号を使った"
	seenRestart = "起動し直した後の質問が、前のプロセスと同じ要求の番号を使った"
)

var sights = []string{seenLate, seenReplay, seenMoved, seenBehind, seenShort, seenGrown, seenOver, seenAgain, seenBack, seenReused, seenRestart}

// inspect は、記録の並びから、調べることが起きた発言を探す。sent は、発言の終わりまでに模擬モデルが送った使用量の累計。
func inspect(notes []note, sent map[string]int64) map[string][]string {
	out := map[string][]string{}
	add := func(what, turn string) {
		if !slices.Contains(out[what], turn) {
			out[what] = append(out[what], turn)
		}
	}
	type spot struct {
		proc int
		key  string
	}
	ended, texts, used := map[spot]bool{}, map[spot][]note{}, map[spot]note{}
	total, gap := int64(0), int64(0)                   // 届いた累計と、前の発言の終わりまでに累計へ入らなかった量
	began, sending := map[string]int{}, map[int]bool{} // 発言 → 始まったプロセス、発言を送ったプロセス
	judged := map[string]bool{}
	judge := func(turn string) {
		now := sent[turn] - total
		if now > gap {
			add(seenShort, turn)
		} else if now < gap {
			add(seenGrown, turn)
		}
		gap, judged[turn] = now, true
	}
	for _, n := range notes {
		at := spot{n.proc, n.turn}
		switch {
		case n.dir == "＝" && n.method == "応答の終わり":
			if n.total > sent[n.turn]-sent[before(n.turn)] {
				add(seenOver, n.turn)
			}
			judge(n.turn)
		case n.dir == "→" && n.method == "turn/start":
			sending[n.proc] = true
		case n.dir != "←":
		case n.method == "thread/tokenUsage/updated":
			if was, ok := began[n.turn]; ok && was < n.proc { // 完了していてもいなくても、前のプロセスの発言
				if n.total == total {
					add(seenReplay, n.turn)
				} else {
					add(seenMoved, n.turn)
				}
				if sending[n.proc] {
					add(seenBehind, n.turn)
				}
			}
			if ended[at] {
				add(seenLate, n.turn)
			}
			total = max(total, n.total)
		case n.method == "turn/started": // 前の発言がプロセスごと止められて終わりを迎えていなければ、再開で届いた累計までで比べる
			began[n.turn] = n.proc
			if last := before(n.turn); sent[last] > 0 && !judged[last] {
				judge(last)
			}
		case n.method == "turn/completed":
			ended[at] = true
		case n.method == "item/completed" && strings.HasPrefix(n.item, "agentMessage"):
			for i, old := range texts[at] {
				if old.item == n.item {
					add(seenAgain, n.turn)
				}
				if (old.item == n.item || old.text == n.text) && i < len(texts[at])-1 {
					add(seenBack, n.turn)
				}
			}
			texts[at] = append(texts[at], n)
		case n.id != "" && strings.HasPrefix(n.method, "item/"):
			for old, was := range used {
				if old.key == n.id && (was.turn != n.turn || was.item != n.item || old.proc != n.proc) {
					if old.proc == n.proc {
						add(seenReused, n.turn)
					} else {
						add(seenRestart, n.turn)
					}
				}
			}
			used[spot{n.proc, n.id}] = n
		}
	}
	for _, turns := range out {
		slices.Sort(turns)
	}
	return out
}

// before は 1 つ前の発言の名前。
func before(turn string) string {
	var n int
	_, _ = fmt.Sscanf(turn, "T%d", &n)
	return fmt.Sprintf("T%d", n-1)
}

// 記録に現れなかったことを「観測しなかった」と書くには、現れたときに気づける必要がある。作った並びで確かめる。
func TestCodexRecordNotices(t *testing.T) {
	use := func(turn string, total int64) note {
		return note{dir: "←", method: "thread/tokenUsage/updated", turn: turn, total: total, proc: 1}
	}
	start := func(proc int, turn string) note {
		return note{dir: "←", method: "turn/started", turn: turn, proc: proc}
	}
	again := func(total int64) note { // 再開したプロセスから届く、T1 の累計
		return note{dir: "←", method: "thread/tokenUsage/updated", turn: "T1", total: total, proc: 2}
	}
	send := note{dir: "→", method: "turn/start", proc: 2}
	end := func(turn string) note { return note{dir: "←", method: "turn/completed", turn: turn, proc: 1} }
	told := func(turn string, n int64) note {
		return note{dir: "＝", method: "応答の終わり", turn: turn, total: n, proc: 1}
	}
	text := func(item, s string) note {
		return note{dir: "←", method: "item/completed", turn: "T1", item: "agentMessage " + item, text: s, proc: 1}
	}
	ask := func(proc int, turn, item, id string) note {
		return note{dir: "←", method: "item/tool/requestUserInput", turn: turn, item: item, id: id, proc: proc}
	}
	sent := map[string]int64{"T1": 100, "T2": 150}
	for name, c := range map[string]struct {
		notes []note
		want  []string
	}{
		"ふつう":                 {[]note{text("i1", "a"), use("T1", 80), text("i2", "b"), use("T1", 100), end("T1"), told("T1", 100), use("T2", 150), end("T2"), told("T2", 50)}, nil},
		"遅れて届き、次に上乗せ":         {[]note{use("T1", 80), end("T1"), told("T1", 80), use("T1", 100), use("T2", 150), end("T2"), told("T2", 70)}, []string{seenLate, seenShort, seenGrown, seenOver}},
		"知らせずに次の累計へ入る":        {[]note{use("T1", 80), end("T1"), told("T1", 80), use("T2", 150), end("T2"), told("T2", 70)}, []string{seenShort, seenGrown, seenOver}},
		"届かないまま":              {[]note{use("T1", 80), end("T1"), told("T1", 80), use("T2", 130), end("T2"), told("T2", 50)}, []string{seenShort}},
		"同じ文章が続けて届く":          {[]note{text("i1", "a"), text("i1", "a")}, []string{seenAgain}},
		"途中の文章が後で届く":          {[]note{text("i1", "a"), text("i2", "b"), text("i1", "a")}, []string{seenAgain, seenBack}},
		"別の項目として後で届く":         {[]note{text("i1", "a"), text("i2", "b"), text("i3", "a")}, []string{seenBack}},
		"番号の使い回し":             {[]note{ask(1, "T1", "i1", "0"), ask(1, "T2", "i2", "0")}, []string{seenReused}},
		"番号の使い回し（起動の後）":       {[]note{ask(1, "T1", "i1", "0"), ask(2, "T2", "i2", "0")}, []string{seenRestart}},
		"再開で同じ累計が届く":          {[]note{start(1, "T1"), use("T1", 100), end("T1"), told("T1", 100), again(100), send}, []string{seenReplay}},
		"再開で、発言を送った後に届く":      {[]note{start(1, "T1"), use("T1", 100), end("T1"), told("T1", 100), send, again(100)}, []string{seenReplay, seenBehind}},
		"再開で、知らされなかった分も届く":    {[]note{start(1, "T1"), use("T1", 80), again(100), send, start(2, "T2")}, []string{seenMoved}},
		"取り消した発言の分が、再開でも足りない": {[]note{start(1, "T1"), use("T1", 80), again(80), send, start(2, "T2")}, []string{seenReplay, seenShort}},
		"同じ質問の再送":             {[]note{ask(1, "T1", "i1", "0"), ask(1, "T1", "i1", "0")}, nil},
	} {
		got := inspect(c.notes, sent)
		for _, s := range sights {
			if slices.Contains(c.want, s) != (len(got[s]) > 0) {
				t.Errorf("%s: %q = %v", name, s, got[s])
			}
		}
	}
}

// ---- 場面 ----

var scenes = []struct {
	name, about string
	args        []string
	play        func(*rig)
}{
	{"1-turns", "複数の発言。1 プロセスで 4 回。T1 は文章だけ、T2 は途中の文章と道具の後に最後の文章、T3 は道具を 2 回、T4 は 1 回の返事に文章が 2 つ", nil, func(r *rig) {
		r.turn(whole(says("T1最後")))
		r.turn(whole(says("T2途中"), runs("p2")), whole(says("T2最後")))
		r.turn(whole(says("T3途中"), runs("p3a")), whole(says("T3途中の2"), runs("p3b")), whole(says("T3最後")))
		r.turn(whole(says("T4途中"), says("T4最後")))
	}},
	{"2-interrupt", "中断。T1 は 2 回目の返事の途中、T3 は 1 回目の返事の途中、T5 は途中の文章が届いた直後、T7 は使用量が届いた直後に中断する。偶数の発言はふつうに終える", nil, func(r *rig) {
		r.send(whole(says("T1途中"), runs("p1")), hang(says("T1未完")))
		r.stuck()
		r.interrupt()
		r.finish()
		r.turn(whole(says("T2最後")))
		r.send(hang(says("T3未完")))
		r.stuck()
		r.interrupt()
		r.finish()
		r.turn(whole(says("T4最後")))
		for i, when := range [][2]string{{"item/completed", "T5途中"}, {"thread/tokenUsage/updated", ""}} {
			n := 5 + 2*i
			r.send(whole(says(fmt.Sprintf("T%d途中", n)), runs(fmt.Sprintf("p%d", n))), whole(says(fmt.Sprintf("T%d最後", n))))
			r.until("発言が受け取られる", func() bool { return r.talk.turn != "" })
			r.heard(when[0], when[1])
			r.interrupt()
			r.finish()
			r.turn(whole(says(fmt.Sprintf("T%d最後", n+1))))
		}
	}},
	{"3-failure", "失敗。T1 は 2 回目の要求を HTTP 400 で断る。T3 は途中の文章の後に切断し、つなぎ直しで最後の文章を返す。T4 は 2 つの文章の後に切断し、つなぎ直しで同じ 2 つを返す。" +
		"T5 は response.failed、T6 は response.incomplete（どちらも使用量付き）。T7 は 2 回目の要求がずっと HTTP 500。T8 は 2 つの文章の後に切断し、つなぎ直しでは途中の文章だけを返して終える。T2 と T9 はふつうに終える", nil, func(r *rig) {
		r.turn(whole(says("T1途中"), runs("p1")), reply{end: "400"})
		r.turn(whole(says("T2最後")))
		r.turn(reply{"cut", []object{says("T3途中")}}, whole(says("T3最後")))
		r.turn(reply{"cut", []object{says("T4途中"), says("T4最後")}}, whole(says("T4途中"), says("T4最後")))
		r.turn(whole(says("T5途中"), runs("p5")), reply{"failed", []object{says("T5未完")}})
		r.turn(whole(says("T6途中"), runs("p6")), reply{"incomplete", []object{says("T6未完")}})
		r.turn(append([]reply{whole(says("T7途中"), runs("p7"))}, slices.Repeat([]reply{{end: "500"}}, 20)...)...)
		r.turn(reply{"cut", []object{says("T8途中"), says("T8最後")}}, whole(says("T8途中")))
		r.turn(whole(says("T9最後")))
	}},
	{"4-question", "質問。質問の道具を features.default_mode_request_user_input で使えるようにする（製品の起動では指定しない）。T1 は質問 1 つ、T2 は続けて 2 つ、T3 は答えを待つ間に中断、T4 は質問 1 つ。起動し直して T5 で質問 1 つ、T6 は答えを待つ間にプロセスを強制終了し、もう一度起動し直して T7 をふつうに終える",
		[]string{"-c", "features.default_mode_request_user_input=true"}, func(r *rig) {
			r.send(whole(says("T1途中"), inquires("a1")), whole(says("T1最後")))
			r.answer(r.question())
			r.finish()
			r.send(whole(inquires("a2")), whole(says("T2途中"), inquires("b2")), whole(says("T2最後")))
			r.answer(r.question())
			r.answer(r.question())
			r.finish()
			r.send(whole(says("T3途中"), inquires("a3")), whole(says("T3最後")))
			r.question()
			r.rest()
			r.interrupt()
			r.finish()
			r.send(whole(inquires("a4")), whole(says("T4最後")))
			r.answer(r.question())
			r.finish()
			r.restart()
			r.send(whole(inquires("a5")), whole(says("T5最後")))
			r.answer(r.question())
			r.finish()
			r.send(whole(says("T6途中"), inquires("a6")))
			r.question()
			r.rest()
			r.count()
			r.kill()
			r.restart()
			r.turn(whole(says("T7最後")))
		}},
	{"5-question-default", "質問（製品の起動のまま）。製品と同じ引数で、モデルが質問の道具を呼ぶ", nil, func(r *rig) {
		r.turn(whole(says("T1途中"), inquires("a1")), whole(says("T1最後")))
	}},
	{"6-resume", "再開。発言のたびに起動し直す。T1 と T2 はふつうに終える。T3 は 2 回目の返事の途中で中断。T5 は 2 回目の返事の途中で、待たずにプロセスを強制終了する（製品がふつうに応答を取り消す手順ではない。それは 8-resume-cancel）。T4 と T6 はその後の再開", nil, func(r *rig) {
		r.turn(whole(says("T1途中"), runs("p1")), whole(says("T1最後")))
		r.restart()
		r.turn(whole(says("T2途中"), runs("p2")), whole(says("T2最後")))
		r.restart()
		r.send(whole(says("T3途中"), runs("p3")), hang(says("T3未完")))
		r.stuck()
		r.interrupt()
		r.finish()
		r.restart()
		r.turn(whole(says("T4最後")))
		r.send(whole(says("T5途中"), runs("p5")), hang(says("T5未完")))
		r.stuck()
		r.count()
		r.kill()
		r.restart()
		r.turn(whole(says("T6最後")))
	}},
	{"7-interrupt-asking", "使用量の一部が届いた後の、質問の途中の中断。奇数の発言は、道具の後の 2 回目の要求で質問し、答えを待つ間に中断する。偶数の発言はふつうに終える。質問の道具は 4-question と同じ指定で使えるようにする",
		[]string{"-c", "features.default_mode_request_user_input=true"}, func(r *rig) {
			for n := 1; n < 10; n += 2 {
				r.send(whole(says(fmt.Sprintf("T%d途中", n)), runs(fmt.Sprintf("p%d", n))), whole(inquires(fmt.Sprintf("a%d", n))))
				r.question()
				r.rest()
				r.interrupt()
				r.finish()
				r.turn(whole(says(fmt.Sprintf("T%d最後", n+1))))
			}
		}},
	{"8-resume-cancel", "応答の取り消しと再開。奇数の発言は、製品が応答を取り消すときと同じ手順（入力を閉じて 3 秒待ち、残れば TERM、KILL）で止め、起動し直して偶数の発言をふつうに終える。" +
		"T1 は 2 回目の返事の途中、T3 は 1 回目の返事の途中、T5 は途中の文章が届いた直後、T7 は 1 回目の使用量が届いた直後に止める", nil, func(r *rig) {
		for n := 1; n < 8; n += 2 {
			text := func(s string) object { return says(fmt.Sprintf("T%d%s", n, s)) }
			first := whole(text("途中"), runs(fmt.Sprintf("p%d", n)))
			switch n {
			case 1:
				r.send(first, hang(text("未完")))
				r.stuck()
			case 3:
				r.send(hang(text("未完")))
				r.stuck()
			case 5, 7:
				r.send(first, whole(text("最後")))
				r.until("発言が受け取られる", func() bool { return r.talk.turn != "" })
				if n == 5 {
					r.heard("item/completed", "T5途中")
				} else {
					r.heard("thread/tokenUsage/updated", "")
				}
			}
			r.cancel()
			r.start()
			r.turn(whole(says(fmt.Sprintf("T%d最後", n+1))))
			if n < 7 {
				r.restart()
			}
		}
	}},
}

// recordModel は、codex-cli が道具と設定を決めるのに使う名前。応答するのは模擬モデル。
const recordModel = "gpt-6.2-sol"

func newRig(t *testing.T, m *fakeModel, args []string) *rig {
	t.Helper()
	exe, err := executable("codex", Config{Command: os.Getenv("CODEX_RECORD_CLI")})
	if err != nil {
		t.Fatal(err)
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"home", "codex", "work", "tmp"} {
		if err := os.Mkdir(filepath.Join(tmp, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// 環境は引き継がない。ログイン・設定・会話の保存先は空の一時ディレクトリだけになる。外への通信は模擬モデルへ向けて断る。
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(tmp, "home"), "CODEX_HOME=" + filepath.Join(tmp, "codex"), "TMPDIR=" + filepath.Join(tmp, "tmp"),
		"HTTPS_PROXY=" + m.URL, "HTTP_PROXY=" + m.URL, "ALL_PROXY=" + m.URL, "NO_PROXY=127.0.0.1"}
	extra := []string{"-c", `model_provider="fake"`, "-c", fmt.Sprintf(`model_providers.fake={name="fake",base_url=%q,wire_api="responses",request_max_retries=1,stream_max_retries=2}`, m.URL+"/v1")}
	return &rig{T: t, model: m, names: map[string]string{}, kinds: map[string]int{}, sent: map[string]int64{},
		req: Request{Harness: "codex", Access: "read", Model: recordModel, WorkDir: filepath.Join(tmp, "work"), Env: env, Config: Config{Command: exe, Sandbox: true, ExtraArgs: append(extra, args...)}}}
}

// aside は、文章・使用量・質問・発言の始まりと終わりのどれでもない知らせと、こちらから送ったもの。前後が入れ替わっても、別の並びとは数えない。
func (n note) aside() bool {
	return n.dir == "→" || slices.ContainsFunc([]string{"account/", "remoteControl/", "warning", "thread/started", "thread/status/", "thread/readState/", "thread/goal/", "item/commandExecution/outputDelta"},
		func(s string) bool { return strings.HasPrefix(n.method, s) })
}

// TestCodexRecord は、場面ごとに CODEX_RECORD_COUNT 回（既定 10）動かし、違う並びをすべて CODEX_RECORD へ書き出す。
// 奇数回は発言の合間に知らせが途絶えるのを待ち、偶数回は応答が終わったらすぐ次を送る。並びの良し悪しは決めず、最後まで動いたかだけを合否にする。
func TestCodexRecord(t *testing.T) {
	dir := os.Getenv("CODEX_RECORD")
	if dir == "" {
		t.Skip("CODEX_RECORD=<書き出す場所の絶対パス> で動く")
	}
	if !filepath.IsAbs(dir) {
		t.Fatal("CODEX_RECORD は絶対パスで指定する")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	times := seqEnv(t, "CODEX_RECORD_COUNT", 10)
	type order struct {
		key, shown  string
		calm, brisk int
	}
	for _, s := range scenes {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			var orders []*order
			seen, other, version := map[string]map[string]int{}, map[string]int{}, ""
			var mu sync.Mutex
			t.Run("回", func(t *testing.T) { // 全部の回が終わるのを待つ
				for i := range times {
					t.Run(fmt.Sprint(i+1), func(t *testing.T) {
						t.Parallel()
						m := newFakeModel()
						defer m.Close()
						r := newRig(t, m, s.args)
						r.brisk = i%2 == 1
						v := exec.Command(r.req.Config.Command, "--version")
						v.Env = r.req.Env
						out, err := v.Output()
						if err != nil {
							t.Fatal(err)
						}
						r.start()
						s.play(r)
						r.brisk = false // 最後だけは、いつも遅れて届くものを待つ
						r.rest()
						r.stop()

						mu.Lock()
						defer mu.Unlock()
						version = strings.TrimSpace(string(out))
						key := showNotes(slices.DeleteFunc(slices.Clone(r.notes), note.aside))
						at := slices.IndexFunc(orders, func(o *order) bool { return o.key == key })
						if at < 0 {
							at = len(orders)
							orders = append(orders, &order{key: key, shown: r.show() + "\n模擬モデルが受けた要求に、今回の発言より後のものとして入っていた内容\n" + strings.Join(m.heard, "\n") + "\n"})
						}
						if i%2 == 1 {
							orders[at].brisk++
						} else {
							orders[at].calm++
						}
						for what, turns := range inspect(r.notes, r.sent) {
							if seen[what] == nil {
								seen[what] = map[string]int{}
							}
							for _, turn := range turns {
								seen[what][turn]++
							}
						}
						for k, n := range m.other {
							other[k] += n
						}
					})
				}
			})
			if t.Failed() {
				return // 途中までの記録を、全部の記録と取り違えない
			}
			slices.SortStableFunc(orders, func(a, b *order) int { return b.calm + b.brisk - a.calm - a.brisk })
			var b strings.Builder
			fmt.Fprintf(&b, "%s（モデル名の指定 %s、応答は模擬）\n場面 %s: %s\n実行: %d 回、違う並び %d 通り\n\n調べたこと（起きた発言と回数）\n", version, recordModel, s.name, s.about, times, len(orders))
			for _, what := range sights {
				var found []string
				for turn, n := range seen[what] {
					found = append(found, fmt.Sprintf("%s（%d/%d 回）", turn, n, times))
				}
				slices.Sort(found)
				fmt.Fprintf(&b, "- %s: %s\n", what, cmp.Or(strings.Join(found, "、"), "この条件では観測しなかった"))
			}
			for i, o := range orders {
				fmt.Fprintf(&b, "\n==== 並び %d（合間に待つ %d 回、すぐ送る %d 回。最初の 1 回を写す）\n%s", i+1, o.calm, o.brisk, o.shown)
			}
			t.Logf("違う並び %d 通り。断った、モデルへの依頼以外の要求 %v", len(orders), other)
			if err := os.WriteFile(filepath.Join(dir, s.name+".txt"), []byte(b.String()), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
}
