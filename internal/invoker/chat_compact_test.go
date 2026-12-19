package invoker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 圧縮（/compact。docs/features/chat-session.md の S5）の試験。写しは実物の実行エンジン（claude 2.1.351）の出力
// （testdata/README.md）。

// compactLines は testdata の写しを 1 行ずつ返す。
func compactLines(t *testing.T, name string) []string {
	t.Helper()
	var out []string
	for _, l := range captureLines(t, name) {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// compactDrop は、match が真の行を除いた写しを返す。
func compactDrop(lines []string, match func(m map[string]any) bool) []string {
	var out []string
	for _, l := range lines {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil && match(m) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// compactEdit は、match が真の行を edit で書き換えた写しを返す。
func compactEdit(t *testing.T, lines []string, match func(m map[string]any) bool, edit func(m map[string]any)) []string {
	t.Helper()
	var out []string
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		if match(m) {
			edit(m)
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			l = string(b)
		}
		out = append(out, l)
	}
	return out
}

func isSubtype(typ, subtype string) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["type"] == typ && m["subtype"] == subtype }
}

func isType(typ string) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["type"] == typ }
}

func joinLines(lines []string) string { return strings.Join(lines, "\n") + "\n" }

// compactRun は圧縮を頼み、頼んだ圧縮の終わりまでの途中の分を返す。
func compactRun(t *testing.T, resume bool, keep string, out string, step fakeStep) (*convRecord, string) {
	t.Helper()
	stdinLog := filepath.Join(t.TempDir(), "stdin.log")
	in := startInput(t)
	in.Resume = resume
	step.Read, step.Out = !step.Exit, out
	conv, rec := startFake(t, fakeClaudeFixture{StdinLogPath: stdinLog, ExitCode: 1, Script: []fakeStep{step}}, in)
	if err := conv.Compact(context.Background(), keep); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	rec.waitEnds(t, 1)
	return rec, stdinLog
}

// AC-3cd47a15・AC-f72cef05: 圧縮は /compact か /compact <残してほしいこと> だけを渡す。普通の発言は、/model や /compact で
// 始まっていても必ず見出しの後ろに入る。残してほしいことが /clear でも、先頭は /compact のまま。
func TestCompact_TheOnlyTextSentIsTheCompactCommand(t *testing.T) {
	stdinLog := filepath.Join(t.TempDir(), "stdin.log")
	conv, _ := startFake(t, fakeClaudeFixture{StdinLogPath: stdinLog, Script: []fakeStep{{Read: true}, {Read: true}, {Read: true}, {Read: true}, {Read: true}, {Read: true}}}, startInput(t))
	ctx := context.Background()
	for _, keep := range []string{"", "  \n", "合言葉の「みかん」は必ず残して", "  前後の空白は除く \n", "/clear", "1 行目\n2 行目", "<b>&\"</b>"} {
		if err := conv.Compact(ctx, keep); err != nil {
			t.Fatalf("Compact(%q): %v", keep, err)
		}
	}
	// 普通の発言は、flywheel の文・いま見ているものがあっても、見出しを付ける。
	for _, text := range []string{"/model", "/compact", "/compact 残して"} {
		if err := conv.Send(ctx, core.ChatUtterance{Text: text, FlywheelTexts: []string{"flywheel の文"}, Viewing: &core.ChatViewing{ChallengeID: "C-1", Title: "題"}}); err != nil {
			t.Fatalf("Send(%q): %v", text, err)
		}
	}
	lines := stdinLines(t, stdinLog, 10)
	wantCompact := []string{"/compact", "/compact", "/compact 合言葉の「みかん」は必ず残して", "/compact 前後の空白は除く", "/compact /clear", "/compact 1 行目\n2 行目", "/compact <b>&\"</b>"}
	content := func(line string) string {
		m := decodeJSON(t, line)
		msg, _ := m["message"].(map[string]any)
		if m["type"] != "user" || msg["role"] != "user" || len(m) != 2 || len(msg) != 2 {
			t.Errorf("input line = %q, want only a user message", line)
		}
		s, _ := msg["content"].(string)
		return s
	}
	for i, want := range wantCompact {
		if got := content(lines[i]); got != want {
			t.Errorf("compact %d content = %q, want %q", i, got, want)
		}
	}
	for i, text := range []string{"/model", "/compact", "/compact 残して"} {
		got := content(lines[len(wantCompact)+i])
		if !strings.HasPrefix(got, dataSectionGuardNote) || !strings.Contains(got, "flywheel の文") ||
			!strings.HasSuffix(got, chatOwnerHeading+text+"\n") || strings.HasPrefix(got, "/") {
			t.Errorf("utterance %q was sent as %q, want the data sections and the heading before it", text, got)
		}
	}
}

// 圧縮は、モデルと effort を変える要求を出さず、会話の設定も動かさない（送る行は圧縮の 1 行だけ）。
func TestCompact_DoesNotTouchTheSettings(t *testing.T) {
	stdinLog := filepath.Join(t.TempDir(), "stdin.log")
	in := startInput(t)
	in.Settings = core.ChatSettings{Model: "opus", Effort: "high"}
	conv, _ := startFake(t, fakeClaudeFixture{StdinLogPath: stdinLog, Script: []fakeStep{{Read: true}, {Read: true}}}, in)
	if err := conv.Compact(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	// 設定の違う発言が次に来ると、そのときに設定を変える要求が出る（圧縮の前には出ていない）。
	if got := stdinLines(t, stdinLog, 1); len(got) != 1 || decodeJSON(t, got[0])["type"] != "user" {
		t.Errorf("stdin = %q, want only the compact line", got)
	}
}

// 実物の成功の写し: 圧縮が完了になる。途中の分（返事の文・道具）は何も出ず、実行モデルなどの値も渡さない。
func TestCompact_CompletesFromTheRealCapture(t *testing.T) {
	for _, name := range []string{"chat_compact_success.jsonl", "chat_compact_resume.jsonl"} {
		t.Run(name, func(t *testing.T) {
			rec, _ := compactRun(t, name == "chat_compact_resume.jsonl", "残して", joinLines(compactLines(t, name)), fakeStep{})
			if got, want := rec.snapshot(), []string{"started", "end done"}; !slices.Equal(got, want) {
				t.Errorf("events = %q, want %q", got, want)
			}
			e := rec.ends[0]
			wantCost := map[string]float64{"chat_compact_success.jsonl": 0.007212345, "chat_compact_resume.jsonl": 0.00093297}[name]
			if e.State != core.ChatStateDone || e.ErrorSummary != "" || e.Usage != nil || e.CostTotalUSD == nil || *e.CostTotalUSD != wantCost {
				t.Errorf("end = %+v, want done with the cost total %v and no usage", e, wantCost)
			}
		})
	}
}

// 完了の後は、普通の返事が今までどおり読める（圧縮の見分けが残らない）。
func TestCompact_ANormalReplyAfterwardsIsReadAsAReply(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: readSteps(
		joinLines(compactLines(t, "chat_compact_success.jsonl")),
		splitAfterType(t, "chat_host_two_replies.jsonl", "result")[0],
	)}, startInput(t))
	if err := conv.Compact(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	rec.waitEnds(t, 1)
	send(t, conv, "次の発言")
	rec.waitEnds(t, 2)
	got := rec.snapshot()
	want := []string{"started", "end done", "tool toolu_016ob73H8z9ZZkJbuJrVBG1e Bash echo hello", "result toolu_016ob73H8z9ZZkJbuJrVBG1e true", "speech hello", "end done"}
	if !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	if rec.ends[1].Usage == nil {
		t.Error("the reply after the compaction has no usage")
	}
}

// AC-d707be8b と完了条件 3: 完了のしるしを抜く・compact_result を成功以外にする・終わりの行を誤りにする・終わりの行の前に
// プロセスが終わる、のそれぞれで失敗になる。終わりの行が成功の形でも、完了の文にならない。
func TestCompact_FailsWithoutTheCompletionSignals(t *testing.T) {
	success := compactLines(t, "chat_compact_success.jsonl")
	for _, tc := range []struct {
		name  string
		lines []string
		step  fakeStep
		state core.ChatMessageState
		want  string // 理由
	}{
		{"no boundary line", compactDrop(success, isSubtype("system", "compact_boundary")), fakeStep{}, core.ChatStateFailed, "Compacted"},
		{"compact_result is not success", compactEdit(t, success, func(m map[string]any) bool { return m["compact_result"] != nil },
			func(m map[string]any) {
				m["compact_result"], m["compact_error"] = "failed", "要約を作れなかった"
			}), fakeStep{}, core.ChatStateFailed, "要約を作れなかった"},
		{"the result line is an error", compactEdit(t, success, isType("result"),
			func(m map[string]any) {
				m["is_error"], m["subtype"], m["result"] = true, "error_during_execution", "boom"
			}), fakeStep{}, core.ChatStateFailed, "boom"},
		{"the result line has another subtype", compactEdit(t, success, isType("result"),
			func(m map[string]any) { m["subtype"] = "error_max_turns" }), fakeStep{}, core.ChatStateFailed, "Compacted"},
		{"rate limit", compactEdit(t, success, isType("result"),
			func(m map[string]any) {
				m["is_error"], m["subtype"], m["result"] = true, "success", "You've hit your session limit · resets 3am"
			}), fakeStep{}, core.ChatStateRateLimited, "You've hit your session limit · resets 3am"},
		// 続きの起動で会話が始まらないまま、会話が無い旨だけの終わりの行が届く（実物は、会話の始まりの行も出ない）。
		{"session lost", compactEdit(t, success[len(success)-1:], isType("result"),
			func(m map[string]any) {
				m["is_error"], m["subtype"], m["errors"] = true, "error_during_execution", []string{"No conversation found with session ID: x"}
			}), fakeStep{}, core.ChatStateSessionLost, sessionLostMarker},
		{"the process ends before the result line", success[:len(success)-1], fakeStep{Exit: true}, core.ChatStateFailed, "実行エンジンが途中で終わりました（exit status 1）"},
		{"the process ends right after asking", success[:1], fakeStep{Exit: true}, core.ChatStateFailed, "実行エンジンが途中で終わりました（exit status 1）"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, _ := compactRun(t, tc.state == core.ChatStateSessionLost, "", joinLines(tc.lines), tc.step)
			e := rec.ends[0]
			if e.State != tc.state {
				t.Errorf("state = %s, want %s (events %q)", e.State, tc.state, rec.snapshot())
			}
			if e.ErrorSummary != tc.want {
				t.Errorf("reason = %q, want %q", e.ErrorSummary, tc.want)
			}
			if e.Usage != nil {
				t.Errorf("usage = %+v, want nil", e.Usage)
			}
			for _, ev := range rec.snapshot() {
				if strings.HasPrefix(ev, "speech") || strings.HasPrefix(ev, "tool") {
					t.Errorf("a compaction line leaked as %q", ev)
				}
			}
		})
	}
}

// 実物の失敗の写し（直前に圧縮済み）と、会話が空のときの写し: 終わりの行は成功の形だが、完了のしるしが無いので失敗になる。
// 失敗の文（実行エンジンが差し込む assistant の行）は返事の本文にならない。
func TestCompact_FailureFromTheRealCaptures(t *testing.T) {
	for name, reason := range map[string]string{
		"chat_compact_failed.jsonl":  "Not enough messages to compact.", // compact_error
		"chat_compact_nothing.jsonl": "Error: No messages to compact",   // 終わりの行の文（状態の行が無い）
	} {
		t.Run(name, func(t *testing.T) {
			rec, _ := compactRun(t, false, "", joinLines(compactLines(t, name)), fakeStep{})
			if got, want := rec.snapshot(), []string{"started", "end failed"}; !slices.Equal(got, want) {
				t.Errorf("events = %q, want %q", got, want)
			}
			if e := rec.ends[0]; e.State != core.ChatStateFailed || e.ErrorSummary != reason {
				t.Errorf("end = %+v, want failed with %q", e, reason)
			}
		})
	}
}

// 失敗の後も、動いているプロセスは止めず、同じプロセスで次の発言を続けられる。
func TestCompact_AReplyCanFollowAFailedCompaction(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: readSteps(
		joinLines(compactLines(t, "chat_compact_failed.jsonl")),
		splitAfterType(t, "chat_host_two_replies.jsonl", "result")[1],
	)}, startInput(t))
	if err := conv.Compact(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	rec.waitEnds(t, 1)
	send(t, conv, "続き")
	rec.waitEnds(t, 2)
	if rec.ends[0].State != core.ChatStateFailed || rec.ends[1].State != core.ChatStateDone || len(rec.exits) != 0 {
		t.Errorf("ends = %+v, exits = %+v", rec.ends, rec.exits)
	}
	if got := rec.snapshot(); !slices.Contains(got, "speech ok") {
		t.Errorf("events = %q, want the reply after the failure", got)
	}
}

// 完了条件 4: 理由は compact_error → 終わりの行の文 → <local-command-stdout> の中の順に最初に取れたもの。1,000 文字（コード
// ポイント）まで。どれも無ければ空。
func TestCompact_Reason(t *testing.T) {
	status := func(result, errText string) string {
		m := map[string]any{"type": "system", "subtype": "status", "status": nil, "compact_result": result}
		if errText != "" {
			m["compact_error"] = errText
		}
		b, _ := json.Marshal(m)
		return string(b) + "\n"
	}
	stdout := func(text string) string {
		b, _ := json.Marshal(map[string]any{"type": "user", "isReplay": true, "message": map[string]any{"role": "user", "content": "<local-command-stdout>" + text + "</local-command-stdout>"}})
		return string(b) + "\n"
	}
	result := func(text string) string { return resultLine("success", false, text, "0.1", "completed") }
	long := strings.Repeat("あ", 1500)
	for _, tc := range []struct {
		name, out, want string
	}{
		{"compact_error first", initLine + status("failed", "E1") + stdout("S1") + result("R1"), "E1"},
		{"the result line next", initLine + status("failed", "") + stdout("S1") + result("R1"), "R1"},
		{"the command output last, without the tags", initLine + stdout("  S1  ") + result(""), "S1"},
		{"none", initLine + result(""), ""},
		{"1,000 code points", initLine + status("failed", long) + result(""), strings.Repeat("あ", 1000)},
		{"exactly 1,000 are kept", initLine + status("failed", strings.Repeat("い", 1000)) + result(""), strings.Repeat("い", 1000)},
		{"the result line is cut as well", initLine + result(long), strings.Repeat("あ", 1000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, _ := compactRun(t, false, "", tc.out, fakeStep{})
			if e := rec.ends[0]; e.State != core.ChatStateFailed || e.ErrorSummary != tc.want {
				t.Errorf("end = {%s %q}, want failed with %q", e.State, e.ErrorSummary, tc.want)
			}
		})
	}
}

// 圧縮の途中でプロセスを止めると（サーバの「止める」）、理由つきの失敗の後にプロセスの終わりが届く（止めたかどうかは
// 呼び出し元が決める）。
func TestCompact_StopDuringTheCompaction(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{{Read: true, Out: joinLines(compactLines(t, "chat_compact_stopped.jsonl"))}}}, startInput(t))
	if err := conv.Compact(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if err := conv.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec.waitExit(t)
	if got, want := rec.snapshot(), []string{"end failed", "exited"}; !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	if rec.ends[0].ErrorSummary == "" {
		t.Error("no reason for the process that ended")
	}
}

// 完了条件 6（AC-ff4f2f10・AC-4fa4236e）: 普通の返事の途中に自動の要約の行が混ざっても、返事は返事として終わり、要約の文は
// 本文に入らない。圧縮の終わりにもならない。
func TestCompact_AutoCompactionInANormalReplyIsUnchanged(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{{Read: true, Out: joinLines(compactLines(t, "chat_compact_auto_in_reply.jsonl"))}}}, startInput(t))
	send(t, conv, "調べて")
	rec.waitEnds(t, 1)
	want := []string{"started", "speech 調べます。", "tool toolu_auto_1 Bash ls", "result toolu_auto_1 true", "speech a.txt があります。", "end done"}
	if got := rec.snapshot(); !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	// 自動の要約の前の値は捨て、その後の返事の値で終わる（いまのまま）。
	e := rec.ends[0]
	if e.State != core.ChatStateDone || e.ErrorSummary != "" || e.Usage == nil || e.Usage.Model != "claude-haiku-5-5" || e.Usage.InputTokens != 3 {
		t.Errorf("end = %+v usage = %+v", e, e.Usage)
	}
	for _, ev := range rec.snapshot() {
		if strings.Contains(ev, "continued from a previous conversation") || strings.Contains(ev, "要約の文") {
			t.Errorf("the summary leaked: %q", ev)
		}
	}
}

// 圧縮を頼んでいない間に、圧縮の状態の行や完了のしるしが混ざっても、返事の終わりを変えない（成功の形の終わりの行は完了のまま）。
func TestCompact_StatusLinesOutsideACompactionAreIgnored(t *testing.T) {
	out := initLine + `{"type":"system","subtype":"status","status":null,"compact_result":"failed","compact_error":"x"}` + "\n" + assistantText("返事") + resultLine("success", false, "返事", "0.5", "completed")
	conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{{Read: true, Out: out}}}, startInput(t))
	send(t, conv, "x")
	rec.waitEnds(t, 1)
	if got, want := rec.snapshot(), []string{"started", "speech 返事", "end done"}; !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
}

// 圧縮の間に届いた許可の確認は、ふだんと同じく呼び出し元へ渡す（呼び出し元が自動で断る）。
func TestCompact_APromptDuringTheCompactionIsPassedOn(t *testing.T) {
	out := controlLine(t, "r1", "Bash", `{"command":"ls"}`, false) + joinLines(compactLines(t, "chat_compact_success.jsonl"))
	rec, _ := compactRun(t, false, "", out, fakeStep{})
	if got, want := rec.snapshot(), []string{"prompt r1", "started", "end done"}; !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
}

// Codex の会話は圧縮に対応しない（何も渡さない）。
func TestCompact_CodexIsUnsupported(t *testing.T) {
	if err := (&codexChat{}).Compact(context.Background(), "残して"); !errors.Is(err, core.ErrChatCompactUnsupported) {
		t.Errorf("err = %v, want ErrChatCompactUnsupported", err)
	}
}

// 完了条件 7（AC-251bce7e・AC-e5724ee5）: 実物の形の会話のファイルを読むと、全文に /compact … が渡した文のまま 1 つ出て、札・
// コマンドの出力・要約の文は出ない。普通の発言の本文に同じ札の文字があっても消さない。
func TestReadTranscript_CompactionRows(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	dir := filepath.Join(cfg, "projects", "-ws")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join("testdata", "chat_compact_session_file.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, chatSession+".jsonl"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewLauncher().ReadTranscript(context.Background(), core.ChatTranscriptRef{SessionID: chatSession, WorkDir: "/ws"})
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		kind core.ChatTranscriptKind
		text string
	}
	want := []row{
		{core.ChatTranscriptOwner, "合言葉は「みかん」と「りんご」です。覚えてください。一言で返事して。"},
		{core.ChatTranscriptAssistant, "覚えました。（合言葉：「みかん」と「りんご」）"},
		{core.ChatTranscriptOwner, "/compact 合言葉のうち「みかん」は必ず残して"},
		{core.ChatTranscriptOwner, "合言葉のうち覚えているものを答えて。短く。"},
		{core.ChatTranscriptAssistant, "「みかん」と「りんご」です。"},
		{core.ChatTranscriptOwner, "/compact"}, // 失敗した圧縮の行（コマンドの出力は system の行）
		{core.ChatTranscriptOwner, "<local-command-stdout>Compacted </local-command-stdout> という文字を本文に書いた発言"},
	}
	var rows []row
	for _, e := range got {
		rows = append(rows, row{e.Kind, e.Text})
	}
	if !slices.Equal(rows, want) {
		t.Errorf("entries =\n%q\nwant\n%q", rows, want)
	}
	for _, e := range got {
		for _, bad := range []string{"<command-name>", "<command-message>", "<command-args>", "This session is being continued", "local-command-caveat"} {
			if strings.Contains(e.Text, bad) {
				t.Errorf("entry %q has %s", e.Text, bad)
			}
		}
	}
}

func TestCompactCommandLine(t *testing.T) {
	const pre = "<command-name>/compact</command-name>\n            <command-message>compact</command-message>\n            <command-args>"
	for _, tc := range []struct {
		name, text, keep string
		ok               bool
	}{
		{"without args", pre + "</command-args>", "", true},
		{"with args", pre + "残して</command-args>", "残して", true},
		{"multi-line args", pre + "a\nb</command-args>", "a\nb", true},
		{"other command", strings.Replace(pre, "/compact", "/clear", 1) + "</command-args>", "", false},
		{"text before the tags", "前置き" + pre + "</command-args>", "", false},
		{"the heading is kept by an utterance", "# オーナーの発言\n\n" + pre + "</command-args>\n", "", false},
		{"plain text", "/compact 残して", "", false},
	} {
		keep, ok := compactCommandLine(tc.text)
		if keep != tc.keep || ok != tc.ok {
			t.Errorf("%s: got (%q, %t), want (%q, %t)", tc.name, keep, ok, tc.keep, tc.ok)
		}
	}
	if got := strconv.Quote(chatCompactText("  x ")); got != `"/compact x"` {
		t.Errorf("chatCompactText = %s", got)
	}
}

// 標準エラーだけで利用上限を知らせてプロセスが終わった圧縮でも、理由は 1,000 文字までに切る。
func TestCompact_RateLimitOnStderrReasonIsCut(t *testing.T) {
	text := "You've hit your session limit · resets 3am" + strings.Repeat("あ", 1500)
	conv, rec := startFake(t, fakeClaudeFixture{ExitCode: 1, Script: []fakeStep{{Read: true, Stderr: text, Exit: true}}}, startInput(t))
	if err := conv.Compact(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	rec.waitEnds(t, 1)
	if e := rec.ends[0]; e.State != core.ChatStateRateLimited || len([]rune(e.ErrorSummary)) != 1000 {
		t.Errorf("end = %s, %d runes", e.State, len([]rune(e.ErrorSummary)))
	}
}

// 書けなかった圧縮は圧縮中の状態を残さず、次の普通の返事は返事として読まれる。
func TestCompact_WriteFailureLeavesNoCompactingState(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: readSteps(splitAfterType(t, "chat_host_two_replies.jsonl", "result")[1])}, startInput(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := conv.Compact(ctx, ""); err == nil {
		t.Fatal("Compact with a canceled context succeeded")
	}
	send(t, conv, "続き")
	rec.waitEnds(t, 1)
	if e := rec.ends[0]; e.State != core.ChatStateDone {
		t.Errorf("end = %+v, want done", e)
	}
}

// 完了条件 3: 圧縮の途中で止めた後、--resume で続けた普通の返事（実物の写し）が、会話の始まり・返事の本文 1 回・done の
// 終わり・写しの費用の累計のまま読める。
func TestCompact_ReplyAfterStoppedCompactionResumes(t *testing.T) {
	in := startInput(t)
	in.Resume = true
	conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{{Read: true, Out: joinLines(compactLines(t, "chat_compact_resume_after_stopped.jsonl"))}}}, in)
	send(t, conv, "覚えている合言葉を短く答えて。")
	rec.waitEnds(t, 1)
	if got, want := rec.snapshot(), []string{"started", "speech ぶどう", "end done"}; !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	e := rec.ends[0]
	if e.State != core.ChatStateDone || e.ErrorSummary != "" || e.CostTotalUSD == nil || *e.CostTotalUSD != 0.00033476999999999997 {
		t.Errorf("end = %+v, want done with the cost total 0.00033476999999999997", e)
	}
}
