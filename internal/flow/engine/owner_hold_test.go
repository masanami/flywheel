package engine

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// オーナーの保留への回答（経路 owner-hold）は、人が決める関門を approve の役で解け、記録は端末（tty）と偽らない。
func TestOwnerHoldResolvesAHumanGateAndIsRecordedAsItsOwnChannel(t *testing.T) {
	dir := t.TempDir()
	st, e := start(t, "gates", map[string]any{"json": fmt.Sprintf(`{"outcome":%q}`, "human"), "log": filepath.Join(dir, "log"), "state": filepath.Join(dir, "state")})
	if st.Status != runstate.StatusWaiting {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	if !e.NoteRequired(st.Unit(MainUnit), "follow") {
		t.Fatal("follow passes $gate.note, so the note is required")
	}
	st = mustResolve(t, e, Resolution{Input: "follow", HasInput: true, Note: "owner note", HasNote: true, Actor: "approve", User: "owner", Channel: runstate.ChannelOwnerHold})
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	r := st.Unit(MainUnit).Gates[0].Resolution
	if r.Actor != "approve" || r.Channel != runstate.ChannelOwnerHold || r.Note != "owner note" {
		t.Fatalf("resolution = %+v", r)
	}
	// 記録は読み直せる（畳み込みが経路を受け付ける）。
	if _, _, err := e.Run.Load(); err != nil {
		t.Fatal(err)
	}
}

// SV の答え（経路 supervisor）も、人が決める関門を approve の役で解け、記録は端末と偽らない。resume の役では解けず、畳み込みも approve 以外の役を断る。
func TestSupervisorChannelResolvesAHumanGateOnlyAsApprove(t *testing.T) {
	dir := t.TempDir()
	st, e := start(t, "gates", map[string]any{"json": fmt.Sprintf(`{"outcome":%q}`, "human"), "log": filepath.Join(dir, "log"), "state": filepath.Join(dir, "state")})
	if st.Status != runstate.StatusWaiting {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	if _, err := e.CheckResolution(st, Resolution{Input: "follow", HasInput: true, Note: "x", HasNote: true, Actor: "resume", Channel: runstate.ChannelSupervisor}); err == nil {
		t.Error("resume must not resolve a human gate over the supervisor channel")
	}
	st = mustResolve(t, e, Resolution{Input: "follow", HasInput: true, Note: "supervisor note", HasNote: true, Actor: "approve", User: "supervisor_action:7", Channel: runstate.ChannelSupervisor})
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	r := st.Unit(MainUnit).Gates[0].Resolution
	if r.Actor != "approve" || r.Channel != runstate.ChannelSupervisor || r.Note != "supervisor note" || r.User != "supervisor_action:7" {
		t.Fatalf("resolution = %+v", r)
	}
	if _, _, err := e.Run.Load(); err != nil {
		t.Fatal(err)
	}
}
