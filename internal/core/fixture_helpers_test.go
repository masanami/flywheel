package core

import (
	"context"
	"testing"
)

// 課題・作業ログの小さなテスト支援（もとはフォローアップの試験に置いていたもの。flywheel#1669 で移した）。

func newFollowupStore(t *testing.T) *Store {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	return s
}

func fuChallenge(t *testing.T, s *Store, title string) *Challenge {
	t.Helper()
	c, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: title})
	if err != nil {
		t.Fatalf("CreateChallenge: %v", err)
	}
	return c
}

func fuActs(t *testing.T, s *Store, entity, action string) []Activity {
	t.Helper()
	acts, err := s.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []Activity
	for _, a := range acts {
		if a.Entity == entity && a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

func fuAtt(t *testing.T, target string) Attestation { return verifiedAttestationForTest(t, target) }
