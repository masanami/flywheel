package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const replySchema = `{"type":"object","additionalProperties":false,"required":["reply"],"properties":{"reply":{"type":"string"}}}`

func talkWith(t *testing.T, req Request) (Talk, *bytes.Buffer) {
	t.Helper()
	w := &bytes.Buffer{}
	req.Schema = json.RawMessage(replySchema)
	k, err := NewTalk(req, w, func() string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return k, w
}

func feed(t *testing.T, k Talk, lines ...string) (out []TalkEvent) {
	t.Helper()
	for _, l := range lines {
		es, err := k.Line([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, es...)
	}
	return out
}

func done(t *testing.T, es []TalkEvent) *Outcome {
	t.Helper()
	i := slices.IndexFunc(es, func(e TalkEvent) bool { return e.Done != nil })
	if i < 0 {
		t.Fatalf("応答の終わりがない: %+v", es)
	}
	return es[i].Done
}

func TestClaudeTalkReadsReplies(t *testing.T) {
	k, w := talkWith(t, Request{Harness: "claude", SessionID: "s", SessionCostUSD: 2})
	result := func(cost, output string) string {
		return `{"type":"result","subtype":"success","session_id":"s","result":"文","total_cost_usd":` + cost + `,"structured_output":` + output + `}`
	}
	// 費用は会話の累計で届く。再開の後の最初の応答も、前までの分を引く。
	if o := done(t, feed(t, k, result("2.5", `{"reply":"a"}`))); o.Error != nil || *o.CostUSD != 0.5 || string(o.Output) != `{"reply":"a"}` {
		t.Errorf("応答 = %+v", o)
	}
	if o := done(t, feed(t, k, result("2.75", `{"other":1}`))); o.Error != nil || *o.CostUSD != 0.25 || o.Output != nil || o.Text != "文" {
		t.Errorf("形の合わない応答は文章として残す: %+v", o)
	}
	// 別の会話が開いたら、応答として扱わない。
	other := `{"type":"system","subtype":"init","session_id":"other"}`
	if o := done(t, feed(t, k, other)); o.Error == nil || o.Error.Kind != "session" {
		t.Errorf("渡す前に開いた別の会話 = %+v", o)
	}
	if err := k.Send("x", nil); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{other, `{"type":"result","subtype":"success","session_id":"other","result":"文"}`} {
		if o := done(t, feed(t, k, line)); o.Error == nil || o.Error.Kind != Strayed {
			t.Errorf("渡した後に分かった別の会話 = %+v", o)
		}
	}
	if o := done(t, feed(t, k, `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s","errors":["No conversation found with session ID: s"]}`)); o.Error == nil || o.Error.Kind != "session" {
		t.Errorf("無い会話 = %+v", o.Error)
	}
	if err := k.Send("y", nil); err != nil {
		t.Fatal(err)
	}
	w.Reset()
	feed(t, k, `{"type":"control_request","request_id":"r","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"x"}}}`)
	if !strings.Contains(w.String(), `"behavior":"deny"`) {
		t.Errorf("質問でない確認への返事 = %s", w)
	}
	w.Reset()
	es := feed(t, k, `{"type":"control_request","request_id":"q","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"色は？","options":[{"label":"青"}]}],"keep":1}}}`,
		`{"type":"control_cancel_request","request_id":"q"}`)
	if len(es) != 2 || es[0].Ask == nil || es[1].Unasked != "q" {
		t.Errorf("取り下げた質問 = %+v", es)
	}
	if err := k.Answer("q", map[string]string{"色は？": "青"}); err != nil || w.Len() > 0 {
		t.Errorf("取り下げた質問に答えた: %s %v", w, err)
	}
}

// 再開では、発言を渡す前に、開いた会話を尋ねて確かめる。答えの形は Claude Code 2.1.358 のもの。
func TestClaudeTalkChecksResumedSession(t *testing.T) {
	status := func(id string) string {
		return `{"type":"control_response","response":{"subtype":"success","request_id":"flywheel-status","response":{"sections":[{"title":"Session","rows":[{"label":"Version","value":"2.1.358"},{"label":"Session ID","value":"` + id + `"}]}]}}}`
	}
	for line, want := range map[string]string{
		status("s"):     "",
		status("other"): "session",
		`{"type":"control_response","response":{"subtype":"error","request_id":"flywheel-status","error":"Unsupported control request subtype: get_status"}}`: "session",
	} {
		k, w := talkWith(t, Request{Harness: "claude", SessionID: "s", Resume: true})
		if o, err := k.Open(); o || err != nil || !strings.Contains(w.String(), `"subtype":"get_status"`) {
			t.Fatalf("開き方 = %v %v %s", o, err, w)
		}
		es := feed(t, k, line)
		if len(es) != 1 || want == "" && es[0].Opened != "s" || want != "" && (es[0].Done == nil || es[0].Done.Error.Kind != want) {
			t.Errorf("%s → %+v", line, es)
		}
	}
	// 先に届いた init で確かめた会話は、後から届く識別子の無い返事では失敗にしない。食い違う返事なら止める。
	k, _ := talkWith(t, Request{Harness: "claude", SessionID: "s", Resume: true})
	if _, err := k.Open(); err != nil {
		t.Fatal(err)
	}
	if es := feed(t, k, `{"type":"system","subtype":"init","session_id":"s"}`); len(es) != 1 || es[0].Opened != "s" {
		t.Errorf("init = %+v", es)
	}
	if es := feed(t, k, `{"type":"control_response","response":{"subtype":"success","request_id":"flywheel-status","response":{}}}`); len(es) != 0 {
		t.Errorf("識別子の無い返事 = %+v", es)
	}
	if es := feed(t, k, status("other")); len(es) != 1 || es[0].Done == nil || es[0].Done.Error.Kind != "session" {
		t.Errorf("食い違う返事 = %+v", es)
	}
	// 渡した後は、どの知らせに付いた識別子でも、エラーの結果でも、食い違えば止める。
	for _, line := range []string{
		`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"other","errors":["API Error: 529 overloaded"]}`,
		`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"other","errors":["usage limit reached"]}`,
		`{"type":"assistant","session_id":"other","message":{"model":"m"}}`,
		`{"type":"system","subtype":"status","session_id":"other","message":"notice"}`,
		`{"session_id":"other","type":1,"request":[],"response":"x","usage":"y","is_error":"z"}`,
		`{"type":"system","session_id":7}`,
	} {
		k, _ := talkWith(t, Request{Harness: "claude", SessionID: "s"})
		if err := k.Send("x", nil); err != nil {
			t.Fatal(err)
		}
		if es := feed(t, k, line); len(es) != 1 || es[0].Done == nil || es[0].Done.Error.Kind != Strayed {
			t.Errorf("%s → %+v", line, es)
		}
	}
	k, _ = talkWith(t, Request{Harness: "claude", SessionID: "s"})
	if o, err := k.Open(); !o || err != nil {
		t.Errorf("新しい会話 = %v %v", o, err)
	}
}

func TestCodexTalkStopsUserServers(t *testing.T) {
	home := t.TempDir()
	env := []string{"CODEX_HOME=" + home}
	open := func() (Talk, *bytes.Buffer) {
		k, w := talkWith(t, Request{Harness: "codex", Env: env, Access: "read", Resume: true, SessionID: "th", Config: Config{Sandbox: true}})
		if o, err := k.Open(); o || err != nil {
			t.Fatal(o, err)
		}
		w.Reset()
		feed(t, k, `{"id":1,"result":{}}`)
		return k, w
	}
	if _, w := open(); strings.Contains(w.String(), "config/read") || !strings.Contains(w.String(), `"threadId":"th"`) {
		t.Errorf("設定が無いとき = %s", w)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[mcp_servers.\"a.b\"]\ncommand='x'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	k, w := open()
	if strings.Contains(w.String(), "config/read") || !strings.Contains(w.String(), `"mcp_servers":{"a.b":{"enabled":false}}`) || !strings.Contains(w.String(), "thread/resume") {
		t.Errorf("開き方 = %s", w)
	}
	if o := done(t, feed(t, k, `{"id":2,"result":{"thread":{"id":"other"}}}`)); o.Error == nil || o.Error.Kind != "session" {
		t.Errorf("別の会話 = %+v", o)
	}
	// 止められるか分からなければ、会話を始めない。
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[profiles.p.mcp_servers.a]\ncommand = 'x'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	k, w = open()
	if !strings.Contains(w.String(), "config/read") || strings.Contains(w.String(), "thread/") {
		t.Fatalf("尋ねる前に開いた: %s", w)
	}
	w.Reset()
	if feed(t, k, `{"id":2,"result":{"config":{"mcp_servers":{"a":{}}}}}`); !strings.Contains(w.String(), `"mcp_servers":{"a":{"enabled":false}}`) {
		t.Errorf("尋ねた後の開き方 = %s", w)
	}
	k, w = open()
	w.Reset()
	if o := done(t, feed(t, k, `{"id":2,"error":{"message":"no"}}`)); o.Error == nil || w.Len() > 0 {
		t.Errorf("確かめられないとき = %+v %s", o, w)
	}
}

// 前のターンの知らせは、発言への返事の前に届いても後に届いても、いまの応答に混ぜない。いまのターンの知らせは、返事より先に届いても落とさない。
func TestCodexTalkKeepsTurnsApart(t *testing.T) {
	note := func(method, turn, rest string) string {
		return `{"method":"` + method + `","params":{"threadId":"th","turnId":"` + turn + `"` + rest + `}}`
	}
	started := func(turn string) string {
		return `{"method":"turn/started","params":{"threadId":"th","turn":{"id":"` + turn + `","status":"inProgress"}}}`
	}
	said := func(turn, text string) string {
		return note("item/completed", turn, `,"item":{"type":"agentMessage","text":"{\"reply\":\"`+text+`\"}"}`)
	}
	usage := func(turn, n string) string {
		return note("thread/tokenUsage/updated", turn, `,"tokenUsage":{"total":{"inputTokens":`+n+`,"outputTokens":0}}`)
	}
	ask := func(turn, id string) string {
		return `{"id":` + id + `,"method":"item/tool/requestUserInput","params":{"threadId":"th","turnId":"` + turn + `","questions":[{"id":"k","question":"` + turn + `"}]}}`
	}
	ended := func(turn, status string) string {
		return `{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"` + turn + `","status":"` + status + `","items":[{"type":"agentMessage","text":"{\"reply\":\"` + turn + `\"}"}]}}}`
	}
	resolved := func(id string) string {
		return `{"method":"serverRequest/resolved","params":{"threadId":"th","requestId":` + id + `}}`
	}
	old := []string{started("T1"), usage("T1", "100"), said("T1", "古い"), note("error", "T1", `,"error":{"message":"古い失敗"}`), ask("T1", "70"), ended("T1", "failed"), ended("T1", "completed")}
	same := slices.Clone(old) // 前の質問と同じ番号の質問が、いまのターンから届く
	same[4] = ask("T1", "80")
	now := []string{started("T2"), said("T2", "新しい"), ask("T2", "80"), resolved("80"), usage("T2", "130"), ended("T2", "completed")}
	const reply = `{"id":4,"result":{"turn":{"id":"T2"}}}`
	for name, lines := range map[string][]string{
		"返事の前に古い知らせ":      slices.Concat(old, []string{reply}, now),
		"返事の後に古い知らせ":      slices.Concat([]string{reply}, old, now),
		"いまの知らせが先着":       slices.Concat(now, []string{reply}),
		"古い知らせの後に先着":      slices.Concat(old, now, []string{reply}),
		"先着の後に古い知らせ":      slices.Concat(now[:5], old, []string{reply}, now[5:]),
		"返事を挟んで途中から古い知らせ": slices.Concat(now[:2], []string{reply}, now[2:5], old, now[5:]),
		"同じ番号の古い質問が先":     slices.Concat(same, now, []string{reply}),
		"同じ番号の古い質問が後":     slices.Concat(now[:3], same[4:5], now[3:], []string{reply}),
		"完了の後に古い使用量":      slices.Concat(now, []string{usage("T1", "100"), reply}),
		"完了と返事の後に古い使用量":   slices.Concat([]string{reply}, now, []string{usage("T1", "100"), usage("T2", "110")}),
		"先着した完了の後に古い知らせ":  slices.Concat(now, old, []string{reply}),
		"完了と返事の後に古い知らせ":   slices.Concat([]string{reply}, now, old, now[:1]),
		"始まる前に古い使用量":      slices.Concat([]string{usage("T0", "50"), reply, usage("T0", "50")}, now),
	} {
		t.Run(name, func(t *testing.T) {
			k, w := talkWith(t, Request{Harness: "codex", Env: []string{"CODEX_HOME=" + t.TempDir()}, Access: "read", Config: Config{Sandbox: true}})
			if _, err := k.Open(); err != nil {
				t.Fatal(err)
			}
			feed(t, k, `{"id":1,"result":{}}`, `{"id":2,"result":{"thread":{"id":"th"}}}`)
			if err := k.Send("一つ目", nil); err != nil {
				t.Fatal(err)
			}
			if o := done(t, feed(t, k, `{"id":3,"result":{"turn":{"id":"T1"}}}`, usage("T1", "100"), said("T1", "古い"), ended("T1", "completed"))); string(o.Output) != `{"reply":"古い"}` {
				t.Fatalf("一つ目 = %+v", o)
			}
			if err := k.Send("二つ目", nil); err != nil {
				t.Fatal(err)
			}
			w.Reset()
			var seen []string
			var o *Outcome
			for _, e := range feed(t, k, lines...) {
				switch {
				case e.Kept:
					seen = append(seen, "受付")
				case e.Ask != nil:
					seen = append(seen, "質問 "+e.Ask.Questions[0].Text)
				case e.Unasked != "":
					seen = append(seen, "取り下げ")
				case e.Doubted != "":
					seen = append(seen, "取り下げの疑い")
				case e.Done != nil:
					seen, o = append(seen, "終わり"), e.Done
				default:
					seen = append(seen, "?")
				}
			}
			want := "受付、質問 T2、取り下げ、終わり"
			if strings.HasPrefix(name, "同じ番号") {
				want = "受付、質問 T2、取り下げの疑い、終わり"
			}
			if got := strings.Join(seen, "、"); got != want {
				t.Fatalf("知らせ = %s", got)
			}
			if o.Error != nil || string(o.Output) != `{"reply":"新しい"}` || o.Usage == nil || o.Usage.InputTokens != 30 {
				t.Errorf("応答 = %+v %s %+v", o.Error, o.Output, o.Usage)
			}
			if w.Len() > 0 {
				t.Errorf("質問に、利用者の答えではない返事をした: %s", w)
			}
			if err := k.Send("三つ目", nil); err != nil {
				t.Fatal(err)
			}
			if o := done(t, feed(t, k, `{"id":5,"result":{"turn":{"id":"T3"}}}`, usage("T3", "170"), said("T3", "次"), ended("T3", "completed"))); o.Usage == nil || o.Usage.InputTokens != 40 {
				t.Errorf("次の応答の使用量 = %+v", o.Usage)
			}
		})
	}
}

// 番号を使い回した質問への取り下げは、どの質問のものか分からない。質問を消さず、答えを渡せるようにしておく。
// 使用量が完了より遅れて届いても、前のターンの分をいまの応答に含めない。
func TestCodexTalkDoubtsLateNotes(t *testing.T) {
	const (
		ask      = `{"id":900,"method":"item/tool/requestUserInput","params":{"threadId":"th","turnId":"%s","questions":[{"id":"k","question":"q"}]}}`
		resolved = `{"method":"serverRequest/resolved","params":{"threadId":"th","requestId":900}}`
		ended    = `{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"%s","status":"completed","items":[{"type":"agentMessage","text":"{\"reply\":\"a\"}"}]}}}`
		usage    = `{"method":"thread/tokenUsage/updated","params":{"threadId":"th","turnId":"%s","tokenUsage":{"total":{"inputTokens":%d,"outputTokens":0}}}}`
	)
	calls := 2
	var k Talk
	var w *bytes.Buffer
	open := func(t *testing.T) {
		k, w = talkWith(t, Request{Harness: "codex", Env: []string{"CODEX_HOME=" + t.TempDir()}, Access: "read", Config: Config{Sandbox: true}})
		if _, err := k.Open(); err != nil {
			t.Fatal(err)
		}
		feed(t, k, `{"id":1,"result":{}}`, `{"id":2,"result":{"thread":{"id":"th"}}}`)
		calls = 2
	}
	turn := func(t *testing.T, id string, lines ...string) []TalkEvent {
		if err := k.Send(id, nil); err != nil {
			t.Fatal(err)
		}
		calls++
		return feed(t, k, append([]string{fmt.Sprintf(`{"id":%d,"result":{"turn":{"id":"%s"}}}`, calls, id)}, lines...)...)
	}
	end := func(id string) string { return fmt.Sprintf(ended, id) }
	t.Run("取り下げ", func(t *testing.T) {
		open(t)
		if es := turn(t, "T1", fmt.Sprintf(ask, "T1"), resolved, fmt.Sprintf(ended, "T1")); len(es) != 4 || es[2].Unasked != "codex-900" {
			t.Fatalf("初めての番号 = %+v", es)
		}
		es := turn(t, "T2", fmt.Sprintf(ask, "T2"), resolved, resolved)
		if len(es) != 4 || es[1].Ask == nil || es[2].Doubted != "codex-900" || es[2].Unasked != "" {
			t.Fatalf("使い回した番号 = %+v", es)
		}
		// 応答の合間に無視した要求の番号も、使われたものとして数える。
		open(t)
		if es := turn(t, "T1", end("T1"), fmt.Sprintf(ask, "T1")); len(es) != 2 {
			t.Fatalf("終わったターンの質問 = %+v", es)
		}
		if es := turn(t, "T2", fmt.Sprintf(ask, "T2"), resolved); len(es) != 3 || es[2].Doubted != "codex-900" {
			t.Fatalf("合間に使われた番号 = %+v", es)
		}
		w.Reset()
		if err := k.Answer("codex-900", map[string]string{"k": "乙"}); err != nil || !strings.Contains(w.String(), `"id":900,"result"`) {
			t.Errorf("答え = %s %v", w, err)
		}
	})
	t.Run("再送", func(t *testing.T) {
		q := fmt.Sprintf(ask, "T1")
		for name, before := range map[string]bool{"受付の前から": true, "受付の後": false} {
			open(t)
			if err := k.Send("x", nil); err != nil {
				t.Fatal(err)
			}
			w.Reset()
			lines := []string{`{"id":3,"result":{"turn":{"id":"T1"}}}`, q, q}
			if before {
				lines = []string{q, q, lines[0], q}
			}
			if es := feed(t, k, lines...); len(es) != 2 || !es[0].Kept || es[1].Ask == nil || w.Len() > 0 {
				t.Fatalf("%s = %+v %s", name, es, w)
			}
			if err := k.Answer("codex-900", map[string]string{"k": "乙"}); err != nil {
				t.Fatal(err)
			}
			if es := feed(t, k, q, resolved, q); len(es) != 0 || strings.Count(w.String(), `"id":900`) != 1 || !strings.Contains(w.String(), "乙") {
				t.Errorf("%s 答えた後 = %+v %s", name, es, w)
			}
		}
		// 再送だけなら、番号の使い回しとはみなさない。
		open(t)
		w.Reset()
		if es := turn(t, "T1", q, q, resolved, q); len(es) != 3 || es[2].Unasked != "codex-900" || strings.Contains(w.String(), `"id":900`) {
			t.Errorf("取り下げの前後の再送 = %+v %s", es, w)
		}
	})
	u := func(id string, n int) string { return fmt.Sprintf(usage, id, n) }
	failed := func(id, status string) string {
		return strings.Replace(end(id), `"status":"completed"`, `"status":"`+status+`"`, 1)
	}
	// 累計が分かった後に、使用量の届かない失敗を挟む。
	for _, status := range []string{"failed", "interrupted", "completed"} {
		open(t)
		done(t, turn(t, "T1", u("T1", 100), end("T1")))
		done(t, turn(t, "T2", failed("T2", status)))
		if o := done(t, turn(t, "T3", u("T1", 100), u("T3", 180), end("T3"))); o.Usage != nil {
			t.Errorf("%s の後の使用量 = %+v", status, o.Usage)
		}
		if o := done(t, turn(t, "T4", u("T4", 200), end("T4"))); o.Usage == nil || o.Usage.InputTokens != 20 {
			t.Errorf("%s の次の次の使用量 = %+v", status, o.Usage)
		}
	}
	for name, c := range map[string]struct {
		first, second []string
		want          int64 // 0 は未計測
	}{
		"いまの累計の後に前の累計":   {[]string{end("T1")}, []string{u("T2", 130), u("T1", 100), end("T2")}, 30},
		"いまの累計の前に前の累計":   {[]string{end("T1")}, []string{u("T1", 100), u("T2", 130), end("T2")}, 30},
		"応答の合間に前の累計":     {[]string{end("T1"), u("T1", 100)}, []string{u("T2", 130), end("T2")}, 30},
		"前の途中の累計だけが先":    {[]string{u("T1", 80), end("T1")}, []string{u("T2", 130), u("T1", 100), u("T1", 80), end("T2")}, 30},
		"前の累計が届かない":      {[]string{end("T1")}, []string{u("T2", 130), end("T2")}, 0},
		"もっと前の累計では決めない":  {[]string{end("T1"), u("T0", 50)}, []string{u("T2", 130), u("T0", 50), end("T2")}, 0},
		"もっと前の累計では戻さない":  {[]string{u("T1", 100), end("T1")}, []string{u("T0", 50), u("T2", 130), u("T0", 50), end("T2")}, 30},
		"いまの累計が増えながら届く":  {[]string{u("T1", 100), end("T1")}, []string{u("T2", 110), u("T1", 100), u("T2", 130), u("T2", 110), end("T2")}, 30},
		"前が使用量なしで失敗":     {[]string{failed("T1", "failed")}, []string{u("T2", 130), end("T2")}, 0},
		"前が使用量なしで中断":     {[]string{failed("T1", "interrupted")}, []string{u("T2", 130), end("T2")}, 0},
		"失敗した前の累計が遅れて届く": {[]string{failed("T1", "failed")}, []string{u("T2", 130), u("T1", 100), end("T2")}, 30},
		"前が使用量ありで失敗":     {[]string{u("T1", 100), failed("T1", "failed")}, []string{u("T2", 130), end("T2")}, 30},
	} {
		t.Run(name, func(t *testing.T) {
			open(t)
			done(t, turn(t, "T1", c.first...))
			got := int64(0)
			if o := done(t, turn(t, "T2", c.second...)); o.Usage != nil {
				got = o.Usage.InputTokens
			}
			if got != c.want {
				t.Errorf("使用量 = %d want %d", got, c.want)
			}
			if o := done(t, turn(t, "T3", u("T3", 170), end("T3"))); o.Usage == nil || o.Usage.InputTokens != 40 {
				t.Errorf("次の使用量 = %+v", o.Usage)
			}
		})
	}
}

func TestCodexServersMissesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		toml     string
		names    []string
		complete bool
	}{
		"無い":         {"model = 'x'\n[tui]\na = 1\n", nil, true},
		"表":          {"model='x'\n[mcp_servers.a] # 注\ncommand='x'\nargs = [\n  'y',\n]\n[mcp_servers.a.env]\nK='v'\n[ mcp_servers . \"b.c\" ]\nurl='z'\n[tui]\nx=1\n", []string{"a", "b.c"}, true},
		"上の点付き":      {"mcp_servers.a.command = 'x'\n", []string{"a"}, true},
		"まとめた表":      {"[mcp_servers]\na = { command = 'x' }\n'b'.command = 'y'\n[tui]\nc = 1\n", []string{"a", "b"}, true},
		"注釈と空":       {"# [mcp_servers.old]\nmcp_servers = {}\n", nil, true},
		"1 行の表":      {"mcp_servers = { a = { command = 'x' } }\n", []string{"a"}, true},
		"まとめた表の複数行":  {"[mcp_servers]\na = { args = [\n'x'] }\n", []string{"a"}, true},
		"別の表の中":      {"[profiles.p.mcp_servers.a]\ncommand='x'\n", nil, false},
		"逃がした表":      {"[\"mcp\\u005fservers\".a]\ncommand='x'\n", []string{"a"}, true},
		"逃がした上の点付き":  {"\"\\u006dcp_servers\" . a.command = 'x'\n", []string{"a"}, true},
		"逃がした 1 行の表": {"\ufeff\"mcp\\U0000005fservers\"= { a = {} }\n", []string{"a"}, true},
		"値の逃がした文字":   {"a = \"x\\ny\"\nb = [\n  \"p\\\\q\",\n]\n[tui]\nc='\\'\n", nil, true},
		"引用符付きの表":    {"[\"mcp_servers\".a]\ncommand='x'\n", []string{"a"}, true},
		"逃がした名前":     {"[mcp_servers.\"a\\u0062\"]\ncommand='x'\n", []string{"ab"}, true},
		"複数行の文字列":    {"[mcp_servers]\na.command = 'x'\na.env.K = \"\"\"\n[general]\nx = \\\"\"\" \"\"\"\"\"\nb.command = 'y'\n[tui]\nc = '''\n[mcp_servers.z]\n'''\n", []string{"a", "b"}, true},
		"複数行の配列":     {"notify = [\n  '[mcp_servers.z]', # ]\n  { mcp = \"]\" },\n]\nmcp_servers.a = { env = { K = '''\n[x]\n''' }, args = [] }\nd = 1979-05-27 07:32:00Z\n[[projects]]\nx = 1.5e3\n", []string{"a"}, true},
		"文字列の中の名前":   {"note = 'mcp_servers'\n", nil, true},
		"表でない":       {"mcp_servers = []\n", nil, false},
		"表でないサーバ":    {"[mcp_servers]\na = 1\n", []string{"a"}, false},
		"閉じない文字列":    {"[mcp_servers.a]\nx = \"\"\"\n[mcp_servers.b]\n", []string{"a"}, false},
		"行の途中の余り":    {"[mcp_servers.a] x\n[mcp_servers.b]\n", []string{"a"}, false},
		"行末の逃がし":     {"[mcp_servers.a]\r\nx = \"\"\"\\\r\n  [tui] \\\\\"\"\"\r\ny = ''''z'''''\r\n[mcp_servers.b]\r\n", []string{"a", "b"}, true},
		"入れ子の値":      {"mcp_servers = { a = { args = [['x', \"\"\"\n]\"\"\"], [{ k = '}' }]] }, 'b c' = {} }\nmcp_servers2.z = 1\n", []string{"a", "b c"}, true},
		"サーバの中の同じ名前": {"[mcp_servers.a.env]\nmcp_servers = 'x'\n[mcp_servers.mcp_servers]\n", []string{"a", "mcp_servers"}, true},
		"表の配列":       {"[[mcp_servers.a]]\nx = 1\n", []string{"a"}, false},
		"知らない逃がし":    {"[mcp_servers.\"\\q\"]\n", nil, false},
		"改行に見える文字":   {"# 注\r[mcp_servers.a]\n", nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(c.toml), 0o600); err != nil {
				t.Fatal(err)
			}
			if names, complete := codexServers([]string{"HOME=/nowhere", "CODEX_HOME=" + filepath.Base(home)}, filepath.Dir(home)); !slices.Equal(names, c.names) || complete != c.complete {
				t.Errorf("名前 = %q %v", names, complete)
			}
		})
	}
	dir := t.TempDir() // 設定の場所を読めない
	if err := os.Mkdir(filepath.Join(dir, "config.toml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, complete := codexServers([]string{"CODEX_HOME=" + dir}, "/"); complete {
		t.Error("読めない設定を、無いとみなした")
	}
}
