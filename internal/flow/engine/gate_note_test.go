package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// lastEdgeFrom は from から出た最後の遷移が渡した値（$edge の元）を返す。
func lastEdgeFrom(t *testing.T, e *Engine, from string) map[string]string {
	t.Helper()
	var last *runstate.Transition
	for _, ev := range events(t, e) {
		if ev.Transition != nil && ev.Transition.From == from {
			last = ev.Transition
		}
	}
	if last == nil {
		t.Fatalf("no transition from %s", from)
	}
	out := map[string]string{}
	for k, v := range last.Edge {
		out[k] = string(v)
	}
	return out
}

// 遷移の note: optional（#377）: 添え書きがあれば次の段へ渡し、無ければ拒否せず空文字を渡す。前の再開の添え書きは残らない。
// 欄を書かない遷移は今と同じく --note を必須にし、同じ文言で拒否する。
func TestOptionalGateNote(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	st, e := start(t, "gate-note", map[string]any{"log": log})
	if st.Status != runstate.StatusWaiting || st.Unit(MainUnit).Gate.Gate != "ask" {
		t.Fatalf("status = %s gate = %+v", st.Status, st.Unit(MainUnit).Gate)
	}
	lines := func() []string {
		data, _ := os.ReadFile(log)
		return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	}

	// 添え書きつきの再開: 段の入力に添え書きが入る。
	mustResolve(t, e, Resolution{Input: "again", HasInput: true, Note: "address: the README is stale", HasNote: true})
	if got := lastEdgeFrom(t, e, "ask")["note"]; got != `"address: the README is stale"` {
		t.Fatalf("edge note = %s", got)
	}
	if l := lines(); l[len(l)-1] != "recorder --log "+log+" --note address: the README is stale" {
		t.Fatalf("the note did not reach the step: %q", l[len(l)-1])
	}

	// 添え書きの無い再開: 拒否されず、空文字を渡す（前の再開の添え書きは残らない）。
	st = mustResolve(t, e, Resolution{Input: "again", HasInput: true})
	if st.Status != runstate.StatusWaiting || st.Unit(MainUnit).Gate.Gate != "ask" {
		t.Fatalf("status = %s gate = %+v", st.Status, st.Unit(MainUnit).Gate)
	}
	if got := lastEdgeFrom(t, e, "ask")["note"]; got != `""` {
		t.Fatalf("edge note = %s, want the empty string", got)
	}
	if l := lines(); l[len(l)-1] != "recorder --log "+log+" --note " {
		t.Fatalf("the step did not receive the empty note: %q", l[len(l)-1])
	}

	// 欄を書かない遷移は --note を必須のまま（文言も同じ）。拒否は何も記録しない。
	before := len(events(t, e))
	_, err := resolve(t, e, Resolution{Input: "strict", HasInput: true})
	var ref *RefusedError
	if !errors.As(err, &ref) || err.Error() != "input strict passes $gate.note to the next step; give --note" {
		t.Fatalf("err = %v", err)
	}
	if n := len(events(t, e)); n != before {
		t.Fatalf("a refused resolution recorded %d events", n-before)
	}
	mustResolve(t, e, Resolution{Input: "strict", HasInput: true, Note: "strict note", HasNote: true})
	if got := lastEdgeFrom(t, e, "ask")["note"]; got != `"strict note"` {
		t.Fatalf("edge note = %s", got)
	}
}

// 遷移の with は、定数（文字列のリテラル）も次の段へ渡せる。レビュー対応は、添え書きの出どころの印（note_source）を
// 遷移の定数で受け取る（review・review-human で値が違う）。値は $gate.note と同じく $edge として段の入力に載る。
func TestTransitionPassesALiteralWithTheNote(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	_, e := start(t, "gate-note", map[string]any{"log": log})
	mustResolve(t, e, Resolution{Input: "from_human", HasInput: true, Note: "owner says: fix it", HasNote: true})
	edge := lastEdgeFrom(t, e, "ask")
	if edge["note"] != `"owner says: fix it"` || edge["note_source"] != `"human"` {
		t.Fatalf("edge = %v", edge)
	}
	data, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if got := lines[len(lines)-1]; got != "recorder --log "+log+" --note owner says: fix it --note_source human" {
		t.Fatalf("the step did not receive the source mark: %q", got)
	}
	// 添え書きの無い再開でも、定数の印は渡る（添え書きは空文字）。
	mustResolve(t, e, Resolution{Input: "from_human", HasInput: true})
	edge = lastEdgeFrom(t, e, "ask")
	if edge["note"] != `""` || edge["note_source"] != `"human"` {
		t.Fatalf("edge = %v", edge)
	}
}

// NoteDelivered は、選んだ入力の遷移が添え書きを次のステップへ渡すか（flywheel#1954）。渡す遷移は必須でも任意でも真、
// 渡さない遷移（stop）は、添え書きを断らずに受け付けるが、どこにも届かないので偽。
func TestNoteDeliveredFollowsTheTransition(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	st, e := start(t, "gate-note", map[string]any{"log": log})
	u := st.Unit(MainUnit)
	for input, want := range map[string]bool{"again": true, "strict": true, "from_human": true, "stop": false} {
		if got := e.NoteDelivered(u, input); got != want {
			t.Errorf("NoteDelivered(%s) = %v, want %v", input, got, want)
		}
	}
	// 渡さない遷移に添え書きを添えても、拒否せず受け付けて進む。
	st = mustResolve(t, e, Resolution{Input: "stop", HasInput: true, Note: "届かない文", HasNote: true})
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s, want succeeded", st.Status)
	}
}

// $gate.channel は、待ちを解決した経路（記録の gate_resolved.channel）を、添え書きの出どころとして次の段へ渡す。添え書きが無くても渡る。
func TestGateChannelPassesTheResolvingChannelAsTheNoteSource(t *testing.T) {
	for _, channel := range []string{"tty", "non-tty", runstate.ChannelOwnerHold, runstate.ChannelSupervisor} {
		t.Run(channel, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "log")
			_, e := start(t, "gate-note", map[string]any{"log": log})
			actor := "resume"
			if channel == runstate.ChannelOwnerHold || channel == runstate.ChannelSupervisor {
				actor = "approve" // この 2 つの経路は approve の役だけが使う
			}
			mustResolve(t, e, Resolution{Actor: actor, Input: "from_channel", HasInput: true, Note: "line1\n\"quoted\" 'q'", HasNote: true, Channel: channel})
			edge := lastEdgeFrom(t, e, "ask")
			if edge["note_source"] != `"`+channel+`"` || edge["note"] != `"line1\n\"quoted\" 'q'"` {
				t.Fatalf("edge = %v", edge)
			}
			mustResolve(t, e, Resolution{Actor: actor, Input: "from_channel", HasInput: true, Channel: channel})
			edge = lastEdgeFrom(t, e, "ask")
			if edge["note"] != `""` || edge["note_source"] != `"`+channel+`"` {
				t.Fatalf("edge without a note = %v", edge)
			}
		})
	}
}
