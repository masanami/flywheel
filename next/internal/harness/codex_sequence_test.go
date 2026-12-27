package harness

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Codex の会話へ届く知らせの順番や重複を機械で作り、どの順番でも守る性質を確かめる。
// 操作列を作る（draw）、起きるはずのことを操作列だけから決める（expect）、本物の codexTalk へ渡す（play）、比べて縮める（judge・shrink）、の順に読める。
// 探索の範囲と実行の方法は docs/features/chat.md の「知らせの順番を変えて確かめる」。

// seqOp は 1 つの操作。T2.ask=a#7 は「2 つ目の発言の質問 a が、要求の番号 7 で届く」。
// 送り手しか知らない事実（取り下げがどの質問のものか、など）も持つ。製品に渡すのは wire が作る行だけ。
//
//	resume             T0 だけ。前のプロセスの会話を再開する
//	send answer skip   利用者の側: 発言、質問への答え、答えずに続ける
//	reply refuse       turn/start への返事（受け付け、断り）
//	started text error usage ask resolved approve   途中の知らせ（usage は会話の累計）
//	completed failed interrupted   発言の終わり。=a なら、文章 a が終わりの知らせにも載る
//	lost               使ったのに届かない累計。何も渡さない（手で再現するときだけ使う）
type seqOp struct {
	turn          int
	kind, arg, id string
	other         bool // 末尾の ~。別のスレッドの知らせ
}

func (o seqOp) String() string {
	s := fmt.Sprintf("T%d.%s", o.turn, o.kind)
	if o.arg != "" {
		s += "=" + o.arg
	}
	if o.id != "" {
		s += "#" + o.id
	}
	if o.other {
		s += "~"
	}
	return s
}

func (o seqOp) name() string { return fmt.Sprintf("T%d.%s", o.turn, o.arg) } // 文章と質問の中身。どの発言のものか、読めば分かる

func (o seqOp) count() int { n, _ := strconv.Atoi(o.arg); return n }

func (o seqOp) ends() bool {
	return o.kind == "completed" || o.kind == "failed" || o.kind == "interrupted"
}

// byUser は、Codex から届くものではない操作。
func (o seqOp) byUser() bool {
	return slices.Contains([]string{"resume", "send", "answer", "skip", "lost"}, o.kind)
}

var reSeqOp = regexp.MustCompile(`^T(\d+)\.([a-z]+)(?:=(\w+))?(?:#(\w+))?(~)?$`)

func parseSeq(t *testing.T, s string) (ops []seqOp) {
	t.Helper()
	for _, f := range strings.Fields(s) {
		m := reSeqOp.FindStringSubmatch(f)
		if m == nil {
			t.Fatalf("読めない操作 %q", f)
		}
		n, _ := strconv.Atoi(m[1])
		ops = append(ops, seqOp{n, m[2], m[3], m[4], m[5] != ""})
	}
	return ops
}

func showSeq(ops []seqOp) string {
	var s []string
	for _, o := range ops {
		s = append(s, o.String())
	}
	return strings.Join(s, " ")
}

func rawID(id string) string {
	if _, err := strconv.Atoi(id); err == nil {
		return id
	}
	return strconv.Quote(id)
}

func seqReply(name string) string { return fmt.Sprintf(`{"reply":%q}`, name) }

// seqTokens は累計 n の内訳。項目ごとに違う割合にして、取り違えを見えるようにする。
func seqTokens(n int) object {
	return object{"inputTokens": 10 * n, "cachedInputTokens": 4 * n, "cacheWriteInputTokens": n, "outputTokens": 3 * n}
}

func (o seqOp) wire(call string) string {
	thread, turn := "th", fmt.Sprintf("T%d", o.turn)
	if o.other {
		thread = "another"
	}
	msg := object{"method": map[string]string{"started": "turn/started", "text": "item/completed", "error": "error", "usage": "thread/tokenUsage/updated",
		"ask": "item/tool/requestUserInput", "approve": "item/commandExecution/requestApproval", "resolved": "serverRequest/resolved"}[o.kind]}
	p := object{"threadId": thread, "turnId": turn}
	msg["params"] = p
	switch o.kind {
	case "reply":
		return fmt.Sprintf(`{"id":%s,"result":{"turn":{"id":%q}}}`, call, turn)
	case "refuse":
		return fmt.Sprintf(`{"id":%s,"error":{"message":"%s 拒否"}}`, call, turn)
	case "started":
		delete(p, "turnId")
		p["turn"] = object{"id": turn, "status": "inProgress"}
	case "completed", "failed", "interrupted":
		delete(p, "turnId")
		end := object{"id": turn, "status": o.kind, "items": []object{}}
		if o.arg != "" {
			end["items"] = []object{{"type": "agentMessage", "text": seqReply(o.name())}}
		}
		if o.kind == "failed" {
			end["error"] = object{"message": turn + " 失敗"}
		}
		msg["method"], p["turn"] = "turn/completed", end
	case "text":
		p["item"] = object{"type": "agentMessage", "text": seqReply(o.name())}
	case "error":
		p["error"] = object{"message": turn + " 途中の失敗"}
	case "usage":
		p["tokenUsage"] = object{"total": seqTokens(o.count())}
	case "ask", "approve":
		msg["id"], p["itemId"] = json.RawMessage(rawID(o.id)), "item-"+o.name()
		if o.kind == "ask" {
			p["questions"] = []object{{"id": o.name(), "question": o.name()}}
		}
	case "resolved": // どの発言のものかは書かれていない
		delete(p, "turnId")
		p["requestId"] = json.RawMessage(rawID(o.id))
	}
	b, _ := json.Marshal(msg)
	return string(b)
}

// ---- 作る ----

// draw は操作列を 1 つ作る。loose でなければ、知らせは一度ずつ、起きた順に届く（発言への返事との前後だけが変わる）。
// loose なら、そこへ再送・遅れ・欠落などの仮定を 1〜4 個加える。実機で起きると確かめたものではない。
func draw(r *rand.Rand, loose bool) (ops []seqOp) {
	one := func(n int) bool { return r.IntN(n) == 0 }
	total, ids := 0, 0
	if one(3) {
		total = 50
		ops = append(ops, seqOp{kind: "resume"}, seqOp{kind: "usage", arg: "50"})
	}
	newID := func() string {
		ids++
		if one(3) {
			return fmt.Sprintf("r%d", ids-1)
		}
		return strconv.Itoa(ids - 1) // こちらからの依頼の番号とも重なる
	}
	reuse := loose && one(3) // 別の発言の質問が、同じ番号を使う
	for n := range 1 + r.IntN(4) {
		turn := n + 1
		add := func(to *[]seqOp, kind, arg, id string) {
			*to = append(*to, seqOp{turn: turn, kind: kind, arg: arg, id: id})
		}
		add(&ops, "send", "", "")
		if one(12) {
			add(&ops, "refuse", "", "")
			continue
		}
		var notes []seqOp
		use := func() { total += 1 + r.IntN(40); add(&notes, "usage", strconv.Itoa(total), "") }
		add(&notes, "started", "", "")
		if one(3) {
			use()
		}
		if one(4) {
			add(&notes, "error", "", "")
		}
		if one(3) {
			add(&notes, "text", "early", "")
		}
		if one(5) {
			add(&notes, "approve", "", "ok"+strconv.Itoa(turn))
		}
		for q := range r.IntN(3) {
			arg, id := string(rune('a'+q)), "0"
			if !reuse {
				id = newID()
			} else if q > 0 {
				break
			}
			add(&notes, "ask", arg, id)
			if r.IntN(4) > 0 { // 残りは、答える前の取り下げ
				add(&notes, []string{"answer", "answer", "skip"}[r.IntN(3)], arg, "")
			}
			add(&notes, "resolved", arg, id)
		}
		end := []string{"completed", "completed", "completed", "failed", "interrupted"}[r.IntN(5)]
		last := ""
		if one(3) {
			last = "last"
		} else if end == "completed" || one(2) {
			add(&notes, "text", "final", "")
		}
		use()
		if end != "completed" && one(3) && notes[len(notes)-2].kind == "resolved" { // 質問に答えないまま終わる
			notes = slices.Delete(notes, len(notes)-2, len(notes)-1)
		}
		add(&notes, end, last, "")
		// 返事は、答えられるようになる前ならどこにでも来る。
		limit := slices.IndexFunc(notes, seqOp.byUser)
		if limit < 0 {
			limit = len(notes)
		}
		at := r.IntN(limit + 1)
		if one(3) {
			at = 0
		}
		ops = append(ops, slices.Insert(notes, at, seqOp{turn: turn, kind: "reply"})...)
	}
	if loose {
		for range 1 + r.IntN(4) {
			if next := disturb(r, slices.Clone(ops)); next != nil {
				if w := expect(next); w != nil && w.limit == "" { // 意味を成さないものと、答えの決まっていないものは使わない
					ops = next
				}
			}
		}
	}
	return ops
}

// disturb は仮定を 1 つ加える。加えられなければ nil。
func disturb(r *rand.Rand, ops []seqOp) []seqOp {
	at := r.IntN(len(ops))
	o, later := ops[at], at+1+r.IntN(len(ops)-at)
	if o.kind == "resume" || o.kind == "send" {
		return nil
	}
	if o.kind == "usage" {
		switch r.IntN(4) {
		case 0: // 遅れる
			return slices.Insert(slices.Delete(ops, at, at+1), later-1, o)
		case 1: // その発言の分が、まったく届かない
			return slices.DeleteFunc(ops, func(x seqOp) bool { return x.kind == "usage" && x.turn == o.turn })
		}
	}
	if (o.kind == "ask" || o.kind == "approve") && r.IntN(3) == 0 { // 問いが、その発言の終わりより遅れて初めて届く
		ops = slices.Insert(ops, later, o)
		return slices.DeleteFunc(slices.Delete(ops, at, at+1), func(x seqOp) bool { return o.arg != "" && x != o && x.name() == o.name() })
	}
	if r.IntN(6) == 0 && (o.kind == "text" || o.kind == "error" || o.kind == "usage" || o.ends()) {
		o.other = true
	}
	return slices.Insert(ops, later, o) // もう一度届く。答えなら、もう一度答える
}

// ---- 起きるはずのこと ----

const (
	usageNone  = iota // 未計測と伝える
	usageExact        // ちょうど n
	usageUpTo         // この発言の累計が途中までしか届いていない。未計測か、n を超えない値
)

type seqStep struct {
	events, writes []string
	usage          *Usage // play だけ
	usageRule, n   int    // expect だけ
	done           bool
}

type wanted struct {
	steps  []seqStep       // 操作と同じ並び
	traits map[string]bool // この操作列に含まれる状況
	limit  string          // いまの製品が守れないと分かっていて、仕様の判断が要る場面
}

// 状況の名前。assumed は、実機で確かめていない仮定。
var (
	usual   = []string{"再開", "返事より先の知らせ", "返事より先の完了", "断られた発言", "失敗", "中断", "答え", "答えずに続ける", "取り下げ", "答えのないまま終わる質問"}
	assumed = []string{"いまの発言の再送", "過去の発言の再送（返事を待つ間）", "過去の発言の再送（応答中）", "過去の発言の再送（合間）", "返事の再送", "答えの送り直し",
		"終わった発言の問いの遅れ", "使用量の遅れ", "使用量の欠落", "失敗や中断の使用量の欠落", "番号の使い回し", "別のスレッドの知らせ"}
)

func (w *wanted) assumptions() (out []string) {
	for _, a := range assumed {
		if w.traits[a] {
			out = append(out, a)
		}
	}
	return out
}

// expect は、操作列から起きるはずのことを決める。意味を成さない並び（応答中の発言など）なら nil。
// 製品の状態はまねず、「どの発言のものか」「初めてか」「発言への返事より後か」という事実だけで決める。
func expect(ops []seqOp) *wanted {
	w := &wanted{steps: make([]seqStep, len(ops)), traits: map[string]bool{}}
	first := func(k int) bool { return slices.Index(ops, ops[k]) == k }
	resumed := len(ops) > 0 && ops[0].kind == "resume"

	// 1. 並びを確かめ、それぞれの知らせの意味が決まる時点（heard）を求める。返事より先に届いた知らせは、返事の時点になる。
	heard := make([]int, len(ops))
	const (
		sent = iota + 1
		accepted
		refused
	)
	state, over, texts := map[int]int{}, map[int]bool{}, map[int]bool{}
	active, last, began := 0, 0, 0
	for k, o := range ops {
		heard[k] = k
		fresh := first(k) && !o.other
		switch o.kind {
		case "resume":
			if k > 0 || o.turn > 0 {
				return nil
			}
		case "lost":
			w.traits["使用量の欠落"] = true
		case "send":
			if active != 0 || o.turn <= last {
				return nil
			}
			active, last, began, state[o.turn] = o.turn, o.turn, k, sent
		case "reply", "refuse":
			if !fresh {
				if state[o.turn] < accepted {
					return nil
				}
				w.traits["返事の再送"] = true
				continue
			}
			if o.turn != active || state[active] != sent {
				return nil
			}
			for j := began + 1; j < k; j++ {
				if heard[j] = k; ops[j].turn == active && !ops[j].other {
					if o.kind == "refuse" {
						return nil
					}
					w.traits["返事より先の知らせ"] = true
				}
			}
			if over[active] {
				w.traits["返事より先の完了"] = true
			}
			state[active] = accepted
			if o.kind == "refuse" {
				state[active] = refused
			}
			if o.kind == "refuse" || over[active] {
				active = 0
			}
		case "answer", "skip":
			if state[o.turn] != accepted || !slices.ContainsFunc(ops[:k], func(x seqOp) bool { return x.kind == "ask" && x.name() == o.name() }) {
				return nil // まだ見えていない質問には答えられない
			}
		default:
			if o.turn == 0 {
				if o.kind != "usage" || !resumed {
					return nil
				}
				continue
			}
			if state[o.turn] == 0 || state[o.turn] == refused || o.other && (o.id != "" || o.kind == "started") {
				return nil
			}
			if o.kind == "resolved" && !slices.ContainsFunc(ops[:k], func(x seqOp) bool { return x.kind == "ask" && x.name() == o.name() && x.id == o.id }) {
				return nil
			}
			if !fresh || o.kind == "usage" {
				continue
			}
			if over[o.turn] {
				if o.kind != "ask" && o.kind != "approve" {
					return nil
				}
				w.traits["終わった発言の問いの遅れ"] = true
			}
			texts[o.turn] = texts[o.turn] || o.kind == "text"
			if o.ends() {
				if o.kind == "completed" && o.arg == "" && !texts[o.turn] {
					return nil
				}
				over[o.turn] = true
				if state[o.turn] == accepted {
					active = 0
				}
			}
		}
	}
	if active != 0 {
		return nil
	}

	// 2. 意味が決まる順にたどり、起きることを並べる。
	order := make([]int, len(ops))
	for k := range order {
		order[k] = k
	}
	slices.SortFunc(order, func(a, b int) int {
		late := func(k int) int { return min(heard[k]-k, 1) } // 返事そのものは、待っていた知らせより先
		return cmp.Or(cmp.Compare(heard[a], heard[b]), cmp.Compare(late(a), late(b)), cmp.Compare(a, b))
	})
	final, got := map[int]int{}, map[int]int{} // 発言ごとの、最後の累計と、届いた累計
	for _, o := range ops {
		if (o.kind == "usage" || o.kind == "lost") && !o.other {
			final[o.turn] = max(final[o.turn], o.count())
		}
	}
	turn, prev, live := 0, 0, false        // いまの発言、1 つ前に受け付けられた発言、応答が続いているか
	text, trouble := "", ""                // いまの発言の、最後の文章と途中の失敗
	waiting := map[string]string{}         // 番号 → 答えを待つ質問
	users := map[string]map[string]bool{}  // 番号 → 使った質問
	answered := map[string]bool{}          // 答えた質問
	finish := func(s *seqStep, d string) { // 応答の終わり
		s.events, s.done = append(s.events, d), true
		live = false
		clear(waiting)
	}
	for _, k := range order {
		o, s, fresh := ops[k], &w.steps[heard[k]], first(k)
		mine := live && o.turn == turn && !o.other
		if o.other {
			w.traits["別のスレッドの知らせ"] = true
			continue
		}
		if !fresh && !o.byUser() && o.kind != "reply" && o.kind != "refuse" {
			switch {
			case mine:
				w.traits["いまの発言の再送"] = true
			case heard[k] > k:
				w.traits["過去の発言の再送（返事を待つ間）"] = true
			case live:
				w.traits["過去の発言の再送（応答中）"] = true
			default:
				w.traits["過去の発言の再送（合間）"] = true
			}
		}
		switch o.kind {
		case "resume":
			w.traits["再開"] = true
		case "send":
			if turn != 0 && state[turn] == accepted {
				prev = turn
			}
			turn, live, text, trouble = o.turn, true, "", ""
			s.writes = append(s.writes, fmt.Sprintf("発言 T%d", o.turn))
		case "reply":
			if fresh {
				s.events = append(s.events, "受付")
			}
		case "refuse":
			if fresh {
				w.traits["断られた発言"] = true
				finish(s, seqEnd("", fmt.Sprintf("T%d 拒否", o.turn)))
			}
		case "text":
			if mine && fresh {
				text = o.name()
			} else if mine && text != o.name() {
				w.limit = "途中の文章が、後の文章より後にもう一度届く"
			}
		case "error":
			if mine {
				trouble = fmt.Sprintf("T%d 途中の失敗", o.turn)
			}
		case "approve":
			if mine && fresh {
				s.writes = append(s.writes, "断り #"+o.id)
			}
		case "ask":
			if users[o.id] == nil {
				users[o.id] = map[string]bool{}
			}
			users[o.id][o.name()] = true
			if len(users[o.id]) > 1 {
				w.traits["番号の使い回し"] = true
			}
			if mine && fresh {
				waiting[o.id] = o.name()
				s.events = append(s.events, "質問 "+o.name())
			}
		case "resolved": // 番号しか書かれていないので、使い回した番号では、本当の取り下げかどうかを見分けられない
			if q := waiting[o.id]; q == o.name() && len(users[o.id]) == 1 {
				w.traits["取り下げ"] = true
				delete(waiting, o.id)
				s.events = append(s.events, "取り下げ "+q)
			} else if q != "" {
				s.events = append(s.events, "取り下げの疑い "+q)
			}
		case "answer", "skip":
			if answered[o.name()] {
				w.traits["答えの送り直し"] = true
			}
			answered[o.name()] = true
			for id, q := range waiting {
				if q != o.name() {
					continue
				}
				delete(waiting, id)
				if o.kind == "skip" {
					w.traits["答えずに続ける"] = true
					s.writes = append(s.writes, "返事 #"+id+" map[]")
				} else {
					w.traits["答え"] = true
					s.writes = append(s.writes, fmt.Sprintf("返事 #%s map[%s:%s への答え]", id, q, q))
				}
			}
		case "usage":
			if o.turn > 0 && !mine && fresh || o.turn == 0 && turn > 0 && fresh {
				w.traits["使用量の遅れ"] = true
			}
			got[o.turn] = max(got[o.turn], o.count())
		case "completed", "failed", "interrupted":
			if !mine {
				continue
			}
			if len(waiting) > 0 {
				w.traits["答えのないまま終わる質問"] = true
			}
			if o.arg != "" && text == "" {
				text = o.name()
			}
			why := ""
			switch o.kind {
			case "failed":
				w.traits["失敗"], why = true, fmt.Sprintf("T%d 失敗", o.turn)
			case "interrupted":
				w.traits["中断"], why = true, cmp.Or(trouble, "interrupted")
			}
			finish(s, seqEnd(text, why))
			base, known := got[prev]
			if prev == 0 && !resumed {
				known = true // 新しい会話は 0 から始まる
			}
			switch {
			case got[turn] == 0 || !known:
				s.usageRule = usageNone
			case got[turn] < final[turn] || base < final[prev]:
				s.usageRule, s.n = usageUpTo, final[turn]-final[prev]
			default:
				s.usageRule, s.n = usageExact, got[turn]-base
			}
			if known && base < final[prev] {
				w.limit = "前の発言の累計が途中までしか届かない"
			}
			if final[turn] == 0 {
				w.traits["使用量の欠落"] = true
				if o.kind != "completed" {
					w.traits["失敗や中断の使用量の欠落"] = true
				}
			}
		}
	}
	return w
}

func seqEnd(text, why string) string {
	if why != "" {
		return fmt.Sprintf("終わり（%s） %s", why, text)
	}
	return "終わり " + text
}

// ---- 渡す ----

// stranger は、発言していないのに始まった知らない応答。これまでどおり、止める合図になる。最後に必ず加える。
const stranger = `{"method":"turn/started","params":{"threadId":"th","turn":{"id":"unknown","status":"inProgress"}}}`

// play は、操作列を本物の会話処理へ 1 行ずつ渡し、番人（internal/talk）に見える知らせと、Codex へ書いた行を記す。
// 番人がプロセスを止める結果（エラー、発言の外の動き、別の会話）になったら、そこでやめる。
// 実際のプロセスが残ることは、internal/talk の TestCodexLateNotesKeepTheProcess などが代役で確かめる。
func play(t *testing.T, home string, ops []seqOp) (steps []seqStep) {
	resumed := len(ops) > 0 && ops[0].kind == "resume"
	k, w := talkWith(t, Request{Harness: "codex", Env: []string{"CODEX_HOME=" + home}, Access: "read", Config: Config{Sandbox: true}, Resume: resumed, SessionID: "th"})
	if _, err := k.Open(); err != nil {
		t.Fatal(err)
	}
	if es := feed(t, k, `{"id":1,"result":{}}`, `{"id":2,"result":{"thread":{"id":"th"}}}`); len(es) != 1 || es[0].Opened != "th" {
		t.Fatalf("会話が開かない: %+v", es)
	}
	w.Reset()
	calls := map[int]string{}                               // 発言 → 依頼の番号
	asks, shown := map[string]string{}, map[string]string{} // 質問 → 回答に使う ID と、その逆。使い回した ID では、最後に見せた質問
	step := func(run func() ([]TalkEvent, error)) (s seqStep, stop bool) {
		defer func() {
			if x := recover(); x != nil {
				s.events, stop = append(s.events, fmt.Sprint("停止 panic: ", x)), true
			}
		}()
		es, err := run()
		for _, e := range es {
			d := ""
			switch {
			case e.Kept:
				d = "受付"
			case e.Ask != nil:
				q := e.Ask.Questions[0]
				d, asks[q.Key], shown[e.Ask.ID] = "質問 "+q.Text, e.Ask.ID, q.Text
			case e.Unasked != "":
				d = "取り下げ " + shown[e.Unasked]
			case e.Doubted != "":
				d = "取り下げの疑い " + shown[e.Doubted]
			case e.Early:
				d, stop = "停止 発言の外の動き", true
			case e.Done != nil:
				s.done, s.usage = true, e.Done.Usage
				var r struct{ Reply string }
				if f := e.Done.Error; f != nil {
					_ = json.Unmarshal([]byte(e.Done.Text), &r)
					if d = seqEnd(r.Reply, f.Message); f.Kind == "session" || f.Kind == Strayed {
						d, stop = "停止 "+d, true
					}
				} else {
					_ = json.Unmarshal(e.Done.Output, &r)
					d = seqEnd(r.Reply, "")
				}
			default:
				d = fmt.Sprintf("? %+v", e)
			}
			s.events = append(s.events, d)
		}
		if err != nil {
			s.events, stop = append(s.events, "停止 "+err.Error()), true
		}
		return s, stop
	}
	for _, o := range ops {
		s, stop := step(func() ([]TalkEvent, error) {
			switch o.kind {
			case "resume", "lost":
				return nil, nil
			case "send":
				return nil, k.Send(fmt.Sprintf("T%d", o.turn), nil)
			case "answer", "skip":
				if shown[asks[o.name()]] != o.name() {
					return nil, nil // 番号を使い回した前の質問への答えは、番人が質問ごとに付ける ID で止める
				}
				if o.kind == "skip" {
					return nil, k.Answer(asks[o.name()], nil)
				}
				return nil, k.Answer(asks[o.name()], map[string]string{o.name(): o.name() + " への答え"})
			}
			return k.Line([]byte(o.wire(calls[o.turn])))
		})
		for l := range bytes.Lines(w.Bytes()) {
			d, call := describeWrite(l)
			if s.writes = append(s.writes, d); call != "" && o.kind == "send" {
				calls[o.turn] = call
			}
		}
		w.Reset()
		if steps = append(steps, s); stop {
			return steps
		}
	}
	s, _ := step(func() ([]TalkEvent, error) { return k.Line([]byte(stranger)) })
	return append(steps, s)
}

func describeWrite(line []byte) (desc, call string) {
	var l struct {
		ID     json.RawMessage
		Method string
		Params struct{ Input []struct{ Text string } }
		Result *struct {
			Decision string
			Answers  map[string]struct{ Answers []string }
		}
	}
	if err := json.Unmarshal(line, &l); err != nil {
		return "読めない行 " + string(line), ""
	}
	id := strings.Trim(string(l.ID), `"`)
	switch {
	case l.Method == "turn/start" && len(l.Params.Input) == 1:
		return "発言 " + l.Params.Input[0].Text, string(l.ID)
	case l.Result != nil && l.Result.Decision == "decline":
		desc = "断り #" + id
	case l.Result != nil && l.Result.Answers != nil:
		got := map[string]string{}
		for q, a := range l.Result.Answers {
			got[q] = strings.Join(a.Answers, "|")
		}
		desc = fmt.Sprintf("返事 #%s %v", id, got)
	default:
		return "余分な行 " + strings.TrimSpace(string(line)), ""
	}
	if string(l.ID) != rawID(id) {
		desc += "（番号の型が違う）"
	}
	return desc, ""
}

// ---- 比べる ----

type broken struct {
	property  string
	want, got []string
}

const usageProperty = "使用量は、差が分かるときだけ伝え、前の発言の分を上乗せしない"

// 守る性質。頭の言葉で、関係する記録だけを取り出して比べる。
var properties = []struct {
	name  string
	heads []string
}{
	{"知っている過去の知らせや再送で、プロセスを止めない", []string{"停止", "?"}},
	{"発言の受け付けを、返事のときに 1 度だけ伝える", []string{"受付"}},
	{"いまの発言の完了だけで終わり、先に届いた内容を失わず、別の発言の内容を混ぜない", []string{"終わり"}},
	{"いまの発言の質問を、失わず、1 度だけ見せる", []string{"質問"}},
	{"質問の取り下げを取り違えない", []string{"取り下げ"}},
	{"利用者の答えを失わず、代わりの返事や余分な返事をしない", []string{"発言", "返事", "断り", "余分", "読めない"}},
}

// judge は、操作列を渡した結果が性質を守っていれば nil。
func judge(t *testing.T, home string, ops []seqOp, w *wanted) (*broken, []seqStep) {
	got := play(t, home, ops)
	want := append(slices.Clone(w.steps), seqStep{events: []string{"停止 発言の外の動き"}})
	list := func(steps []seqStep, heads ...string) (out []string) {
		for k, s := range steps {
			for _, d := range slices.Concat(s.events, s.writes) {
				if len(heads) == 0 || slices.ContainsFunc(heads, func(h string) bool { return strings.HasPrefix(d, h) }) {
					out = append(out, fmt.Sprintf("[%d] %s", k+1, d))
				}
			}
		}
		return out
	}
	for _, p := range properties {
		if a, b := list(want, p.heads...), list(got, p.heads...); !slices.Equal(a, b) {
			return &broken{p.name, a, b}, got
		}
	}
	if a, b := list(want), list(got); !slices.Equal(a, b) {
		return &broken{"知らせを、起きた順に伝える", a, b}, got
	}
	for k, s := range w.steps {
		if u := got[k].usage; s.done && !s.allows(u) {
			return &broken{usageProperty, []string{fmt.Sprintf("[%d] %s", k+1, s.usageText())}, []string{fmt.Sprintf("[%d] %s", k+1, showUsage(u))}}, got
		}
	}
	return nil, got
}

func usageOf(n int) Usage {
	x := int64(n) // seqTokens の内訳。入力は、キャッシュの分を除く
	return Usage{InputTokens: 5 * x, OutputTokens: 3 * x, CacheReadTokens: 4 * x, CacheWriteTokens: x}
}

func (s seqStep) allows(u *Usage) bool {
	switch s.usageRule {
	case usageExact:
		return u != nil && *u == usageOf(s.n)
	case usageUpTo:
		m := usageOf(s.n)
		return u == nil || u.InputTokens >= 0 && u.InputTokens <= m.InputTokens && u.OutputTokens >= 0 && u.OutputTokens <= m.OutputTokens &&
			u.CacheReadTokens >= 0 && u.CacheReadTokens <= m.CacheReadTokens && u.CacheWriteTokens >= 0 && u.CacheWriteTokens <= m.CacheWriteTokens
	}
	return u == nil
}

func (s seqStep) usageText() string {
	u := usageOf(s.n)
	switch s.usageRule {
	case usageExact:
		return showUsage(&u)
	case usageUpTo:
		return "未計測か、" + showUsage(&u) + " 以下"
	}
	return showUsage(nil)
}

func showUsage(u *Usage) string {
	if u == nil {
		return "未計測"
	}
	return fmt.Sprintf("使用量 %+v", *u)
}

// shrink は、同じ性質が破れたまま、操作を減らす。仮定も増やさない。
func shrink(t *testing.T, home string, ops []seqOp, b *broken) []seqOp {
	allowed := expect(ops).assumptions()
	for again := true; again; {
		again = false
		var drops []func(o seqOp, k int) bool
		for k, o := range ops {
			drops = append(drops, func(x seqOp, _ int) bool { return x.turn == o.turn },
				func(x seqOp, _ int) bool { return o.arg != "" && x.name() == o.name() }, // 質問と、その答えや取り下げ
				func(x seqOp, _ int) bool { return x == o }, func(_ seqOp, j int) bool { return j == k })
		}
		for _, drop := range drops {
			var less []seqOp
			for j, o := range ops {
				if !drop(o, j) {
					less = append(less, o)
				}
			}
			if len(less) == len(ops) || len(less) == 0 {
				continue
			}
			w := expect(less)
			if w == nil || w.limit != "" || slices.ContainsFunc(w.assumptions(), func(a string) bool { return !slices.Contains(allowed, a) }) {
				continue
			}
			if x, _ := judge(t, home, less, w); x != nil && x.property == b.property {
				ops, again = less, true
				break
			}
		}
	}
	return ops
}

// report は、破れた性質、操作ごとの期待と実際、そのまま実行できる再現の方法を並べる。
func report(ops []seqOp, w *wanted, b *broken, got []seqStep) string {
	var s strings.Builder
	fmt.Fprintf(&s, "\n性質: %s\n仮定: %s\n", b.property, cmp.Or(strings.Join(w.assumptions(), "、"), "なし（正常系）"))
	show := func(x seqStep) string { return cmp.Or(strings.Join(slices.Concat(x.events, x.writes), " / "), "-") }
	for k, o := range ops {
		have := "（ここまでに止まった）"
		if k < len(got) {
			have = show(got[k])
		}
		mark := " "
		if have != show(w.steps[k]) || got[k].done && !w.steps[k].allows(got[k].usage) {
			mark = "!"
		}
		fmt.Fprintf(&s, "%s [%d] %s\n      期待: %s\n      実際: %s\n", mark, k+1, o, show(w.steps[k]), have)
	}
	fmt.Fprintf(&s, "  [%d] 知らない応答の開始（停止の合図になる）\n期待: %s\n実際: %s\n", len(ops)+1, strings.Join(b.want, "、"), strings.Join(b.got, "、"))
	fmt.Fprintf(&s, "再現: CODEX_SEQ='%s' go test ./internal/harness -run '^TestCodexSequences$' -v\n", showSeq(ops))
	return s.String()
}

func seqEnv(t *testing.T, name string, or int) int {
	s := os.Getenv(name)
	if s == "" {
		return or
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		t.Fatalf("%s = %q", name, s)
	}
	return n
}

// 正常系は、知らせが一度ずつ、起きた順に届く。耐性は、実機で確かめていない再送・遅れ・欠落・番号の使い回しを加える。
// 既定では同じ種から作るので、いつも同じ操作列を調べる。CODEX_SEQ_SEED と CODEX_SEQ_COUNT で広げ、CODEX_SEQ で 1 つだけ再現する。
func TestCodexSequences(t *testing.T) {
	home := t.TempDir()
	if s := os.Getenv("CODEX_SEQ"); s != "" {
		ops := parseSeq(t, s)
		w := expect(ops)
		if w == nil {
			t.Fatal("意味を成さない操作列です")
		}
		if w.limit != "" {
			t.Logf("仕様の判断が要る場面: %s", w.limit)
		}
		b, got := judge(t, home, ops, w)
		if b != nil {
			t.Fatal(report(ops, w, b, got))
		}
		t.Log("性質を守っている")
		return
	}
	seed, count := seqEnv(t, "CODEX_SEQ_SEED", 1), seqEnv(t, "CODEX_SEQ_COUNT", 3000)
	for _, c := range []struct {
		name  string
		loose bool
		need  []string
	}{{"正常系", false, usual}, {"耐性", true, slices.Concat(usual, assumed)}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			seen, longest := map[string]int{}, 0
			for i := range count {
				ops := draw(rand.New(rand.NewPCG(uint64(seed), uint64(i))), c.loose)
				w := expect(ops)
				if w == nil || w.limit != "" || !c.loose && len(w.assumptions()) > 0 {
					t.Fatalf("作り方の誤り: %s", showSeq(ops))
				}
				if b, _ := judge(t, home, ops, w); b != nil {
					small := shrink(t, home, ops, b)
					w = expect(small)
					b, got := judge(t, home, small, w)
					t.Fatalf("%s縮める前: 種 %d の %d 番目 %s", report(small, w, b, got), seed, i, showSeq(ops))
				}
				for x := range w.traits {
					seen[x]++
				}
				longest = max(longest, len(ops))
			}
			t.Logf("%d 列、最長 %d 操作、含まれた状況 %v", count, longest, seen)
			// 合否は上の性質で決める。ここは、作り方が変わって調べたい状況を作らなくなったことに気づくため。
			for _, x := range c.need {
				if seen[x] == 0 && count >= 1000 {
					t.Errorf("状況 %q を 1 度も作っていない", x)
				}
			}
		})
	}
}

// ---- 検出できるか ----

// 過去のレビューで見つかった取り違えを 1 つずつ戻し、上の試験が気づくことを確かめる。
// 元のファイルは変えず、go test -overlay で差し替えた talk.go を別のプロセスで試す。時間がかかるので CODEX_SEQ_MUTANTS=1 のときだけ動く。
func TestCodexSequencesCatchPastMistakes(t *testing.T) {
	if os.Getenv("CODEX_SEQ_MUTANTS") == "" {
		t.Skip("CODEX_SEQ_MUTANTS=1 で動く")
	}
	source, err := filepath.Abs("talk.go")
	if err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	const (
		stops = iota
		_
		ends
		asks
		withdraws
		answers
		usage
	)
	name := func(i int) string {
		if i == usage {
			return usageProperty
		}
		return properties[i].name
	}
	for mistake, c := range map[string]struct {
		from, to string
		breaks   []int // 破れるはずの性質
	}{
		"返事より先の知らせを捨てる":        {"\t\tt.held = append(t.held, slices.Clone(line))\n", "", []int{ends, asks, answers}},
		"始まりの知らせで発言を決める":       {"\tp := l.Params\n", "\tp := l.Params\n\tif t.active && l.Method == \"turn/started\" {\n\t\tt.turn = p.Turn.ID\n\t}\n", []int{ends, asks, answers}},
		"別の発言の完了で終わる":          {"if !t.active || p.Turn.ID != t.turn {", "if !t.active {", []int{ends}},
		"別の発言の文章を混ぜる":          {"mine := t.active && !old", "mine := t.active", []int{ends}},
		"再送された質問に空の返事をする":      {"waiting || again {", "waiting || again {\n\t\t\tif waiting {\n\t\t\t\treturn nil, t.Answer(id, nil)\n\t\t\t}", []int{answers}},
		"再送された質問をもう一度見せる":      {"waiting || again {", "(waiting || again) && l.Method != \"item/tool/requestUserInput\" {", []int{asks}},
		"過去の質問に断りを返す":          {"if len(l.ID) > 0 && old && p.ThreadID == t.thread {", "if false {", []int{answers}},
		"使い回した番号の取り下げで質問を消す":   {"if len(t.seen[id]) > 1 {", "if false {", []int{withdraws}},
		"過去の始まりの知らせで止める":       {"if t.turns[cmp.Or(p.TurnID, p.Turn.ID)] {", "if false {", []int{stops}},
		"使用量の無い失敗の次に上乗せする":     {"if t.base != nil && t.total != nil && *t.total == *t.base {", "if t.base != nil && t.total != nil && *t.total == *t.base && p.Turn.Status == \"completed\" {", []int{usage}},
		"2 つ以上前の累計を基準にする":      {"if old && (!t.active && t.turn != \"\" || t.prev != \"\" && p.TurnID != t.prev) {", "if false {", []int{usage}},
		"いまの累計より後に届いた前の累計を捨てる": {"if old && t.base.under(total) {", "if old && t.total == t.base && t.base.under(total) {", []int{usage}},
		"過去の小さい累計で、いまの累計を巻き戻す": {"if t.total.under(total) {", "if true {", []int{usage}},
	} {
		t.Run(mistake, func(t *testing.T) {
			t.Parallel()
			if n := bytes.Count(code, []byte(c.from)); n != 1 {
				t.Fatalf("talk.go に、戻す場所が %d 個ある。書き換えに合わせて直す: %s", n, c.from)
			}
			dir := t.TempDir()
			changed, overlay := filepath.Join(dir, "talk.go"), filepath.Join(dir, "overlay.json")
			plan, _ := json.Marshal(object{"Replace": map[string]string{source: changed}})
			for p, b := range map[string][]byte{changed: bytes.Replace(code, []byte(c.from), []byte(c.to), 1), overlay: plan} {
				if err := os.WriteFile(p, b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("go", "test", "-count=1", "-overlay", overlay, "-run", "^TestCodexSequences$", ".")
			cmd.Env = append(os.Environ(), "CODEX_SEQ_MUTANTS=", "CODEX_SEQ=")
			out, err := cmd.CombinedOutput()
			found := regexp.MustCompile(`(?s)性質: ([^\n]+)\n.*?再現: CODEX_SEQ='([^']+)'`).FindAllSubmatch(out, -1)
			if err == nil || len(found) == 0 {
				t.Fatalf("気づかなかった（%v）:\n%s", err, out)
			}
			for _, f := range found {
				if !slices.ContainsFunc(c.breaks, func(i int) bool { return name(i) == string(f[1]) }) {
					t.Errorf("思った性質ではない: %s", f[1])
				}
				ops := parseSeq(t, string(f[2]))
				w := expect(ops)
				if b, got := judge(t, home, ops, w); b != nil {
					t.Errorf("元の talk.go でも破れる: %s", report(ops, w, b, got))
				}
				t.Logf("%s\n  仮定 %v\n  %s", f[1], w.assumptions(), f[2])
			}
		})
	}
}
