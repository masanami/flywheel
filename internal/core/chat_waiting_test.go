package core

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

func TestChatWaitingConcurrentRoundTrip(t *testing.T) {
	s, _ := newWorkspaceStore(t)
	ctx := t.Context()
	items := []ChatWaitingItem{{Key: `["w","plan","C-1"]`, KindLabel: "計画の承認"}}
	type result struct {
		msg *ChatMessage
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			m, err := s.RecordChatWaiting(ctx, items, false, "claude", "w")
			results <- result{m, err}
		}()
	}
	close(start)
	var n int
	for range 2 {
		r := <-results
		must(t, r.err)
		if r.msg != nil {
			n++
		}
	}
	if n != 1 || chatMessageCount(t, s) != 1 {
		t.Fatalf("new messages = %d, want 1", n)
	}
	data := mustExport(t, s)
	dst, _ := newWorkspaceStore(t)
	_, err := dst.Import(ctx, data)
	must(t, err)
	msg, err := dst.RecordChatWaiting(ctx, items, false, "claude", "w")
	must(t, err)
	if msg != nil || !bytes.Equal(data, mustExport(t, dst)) {
		t.Fatal("import or replay changed state")
	}
}

func TestChatWaitingValidatesBeforeRemovingKeys(t *testing.T) {
	s, _ := newWorkspaceStore(t)
	ctx := t.Context()
	a := ChatWaitingItem{Key: "a", KindLabel: "既知"}
	_, err := s.RecordChatWaiting(ctx, []ChatWaitingItem{a}, false, "claude", "w")
	must(t, err)
	before := mustExport(t, s)
	b := ChatWaitingItem{Key: "b", KindLabel: "新規"}
	long := strings.Repeat("あ", 501)
	var many []ChatWaitingItem
	for range 201 {
		many = append(many, b)
	}
	for _, tc := range []struct {
		items  []ChatWaitingItem
		engine string
	}{
		{nil, "claude"}, {many, "claude"}, {[]ChatWaitingItem{b}, "invalid"},
		{[]ChatWaitingItem{{Key: " ", KindLabel: "種類"}}, "claude"},
		{[]ChatWaitingItem{b, {Key: "b", KindLabel: " "}}, "claude"},
		{[]ChatWaitingItem{{Key: long, KindLabel: "種類"}}, "claude"},
		{[]ChatWaitingItem{{Key: "b", KindLabel: long}}, "claude"},
		{[]ChatWaitingItem{{Key: "b", KindLabel: "種類", ChallengeID: &long}}, "claude"},
		{[]ChatWaitingItem{{Key: "b", KindLabel: "種類", ChallengeTitle: &long}}, "claude"},
	} {
		if m, err := s.RecordChatWaiting(ctx, tc.items, false, tc.engine, "w"); !errors.Is(err, ErrValidation) || m != nil || !bytes.Equal(before, mustExport(t, s)) {
			t.Fatalf("invalid snapshot (len %d): message %v, err %v", len(tc.items), m, err)
		}
	}
}

func TestChatWaitingInsertFailureRollsBackSessionAndDelta(t *testing.T) {
	s, dir := newWorkspaceStore(t)
	ctx := t.Context()
	_, err := s.RecordChatWaiting(ctx, []ChatWaitingItem{{Key: "old", KindLabel: "既知"}}, false, "claude", "w")
	must(t, err)
	must(t, s.CloseChat(ctx))
	coretest.Exec(t, dir, `CREATE TRIGGER reject_key BEFORE INSERT ON chat_waiting_notified
WHEN NEW.waiting_key='fail' BEGIN SELECT RAISE(ABORT,'reject key'); END`)
	before := mustExport(t, s)
	m, err := s.RecordChatWaiting(ctx, []ChatWaitingItem{{Key: "new", KindLabel: "回答"}, {Key: "fail", KindLabel: "承認"}}, false, "claude", "w")
	if err == nil || !strings.Contains(err.Error(), "reject key") || m != nil || !bytes.Equal(before, mustExport(t, s)) {
		t.Fatalf("rollback failed: message %v err %v", m, err)
	}
}
