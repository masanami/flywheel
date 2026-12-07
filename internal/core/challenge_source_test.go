package core

import (
	"context"
	"database/sql"
	"testing"
)

func TestDeriveChallengeSource(t *testing.T) {
	cases := []struct {
		name      string
		origin    ChallengeOrigin
		binding   bool
		reqOrigin RequirementOrigin
		want      ChallengeSource
	}{
		{"取り込み元の結び付きがあれば issue", ChallengeOriginManual, true, "", ChallengeSourceIssue},
		{"課題の出どころが ingest なら issue", ChallengeOriginIngest, false, "", ChallengeSourceIssue},
		{"要求の出どころが chat なら chat", ChallengeOriginManual, false, RequirementOriginChat, ChallengeSourceChat},
		{"フォローアップから作った課題は followup", ChallengeOriginFollowup, false, "", ChallengeSourceFollowup},
		{"対話の欄で頼み後から Issue に結び付いても chat", ChallengeOriginManual, true, RequirementOriginChat, ChallengeSourceChat},
		{"要求の出どころが issue なら issue", ChallengeOriginManual, false, RequirementOriginIssue, ChallengeSourceIssue},
		{"区切りを分けた課題は split", ChallengeOriginSplit, false, RequirementOriginIssue, ChallengeSourceSplit},
		{"改修の提案は improvement", ChallengeOriginImprovement, false, "", ChallengeSourceImprovement},
		{"何も無ければ manual", ChallengeOriginManual, false, "", ChallengeSourceManual},
	}
	for _, tc := range cases {
		if got := DeriveChallengeSource(tc.origin, tc.binding, tc.reqOrigin); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// 横断の待ちの課題の行で、出どころが課題ごとに分かれる（実ストア）。
func TestOverviewNeedsHumanChallengeSources(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	issue := mustCreateChallenge(t, s, "issue")
	chat := mustCreateChallenge(t, s, "chat")
	followup := mustCreateChallenge(t, s, "followup")
	manual := mustCreateChallenge(t, s, "manual")
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		for _, c := range []*Challenge{issue, chat, followup, manual} {
			cid, _ := parseChallengeID(c.ID)
			if _, err := tx.ExecContext(ctx, `UPDATE challenge SET status=? WHERE id=?`, string(StatusAwaitingPlanApproval), cid); err != nil {
				return err
			}
		}
		set := func(c *Challenge, origin ChallengeOrigin) error {
			cid, _ := parseChallengeID(c.ID)
			_, err := tx.ExecContext(ctx, `UPDATE challenge SET origin=? WHERE id=?`, string(origin), cid)
			return err
		}
		if err := set(issue, ChallengeOriginIngest); err != nil {
			return err
		}
		if err := set(followup, ChallengeOriginFollowup); err != nil {
			return err
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO requirement(origin,title,evidence_path,created_at) VALUES ('chat','chat','','2026-01-01')`)
		if err != nil {
			return err
		}
		rid, _ := r.LastInsertId()
		cid, _ := parseChallengeID(chat.ID)
		_, err = tx.ExecContext(ctx, `UPDATE challenge SET requirement_id=? WHERE id=?`, rid, cid)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	ov, err := s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]ChallengeSource{
		issue.ID: ChallengeSourceIssue, chat.ID: ChallengeSourceChat,
		followup.ID: ChallengeSourceFollowup, manual.ID: ChallengeSourceManual,
	}
	if len(ov.NeedsHumanChallenges) != 4 {
		t.Fatalf("needs human = %d", len(ov.NeedsHumanChallenges))
	}
	for id, w := range want {
		if ov.Sources[id] != w {
			t.Errorf("%s: source = %q, want %q", id, ov.Sources[id], w)
		}
	}
}
