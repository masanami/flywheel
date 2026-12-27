package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 追加検証の用意に失敗し、同じ確認で受入テストの不合格も取り込んだとき、用意の判断の陰で、差し戻しの上限の判断が消えない。
func TestKitFailureKeepsReworkLimit(t *testing.T) {
	for _, role := range []string{domain.RolePick, domain.RoleKit} {
		for limit := range 2 { // 自動で直せる回数。使い切ったところから始める
			t.Run(fmt.Sprintf("%s-%d", role, limit), func(t *testing.T) {
				b := newBench(t, false, domain.Settings{})
				r := b.view().run
				r.Rework, r.Round, r.Submitted, r.Stage = limit, limit, limit+1, stageVerify
				check(t, b.Store.Write(func(tx *store.Tx) error {
					m := domain.Method{Version: "v", Rework: limit, Verify: domain.VerifyBySV}
					if err := store.Insert(tx, &m); err != nil {
						return err
					}
					r.MethodVersion = m.Version
					pick := domain.Evidence{Kind: domain.EvidencePick, Revision: r.Base, Verdict: domain.Chosen, Probes: []domain.Probe{{ID: "V1", Aim: "性質"}}}
					all := []*domain.Evidence{{Kind: domain.EvidenceBefore, Revision: r.Base, Suite: r.Suite.Hash, Verdict: domain.Fail}, {Kind: domain.EvidenceAfter, Revision: r.Revision, Suite: r.Suite.Hash, Verdict: domain.Fail}}
					if role == domain.RoleKit {
						all = append(all, &pick)
					}
					for _, ev := range all {
						ev.RunID, ev.Delegation, ev.RefsKey = r.ID, 1, domain.RefsKey(r.Refs)
						if err := store.Insert(tx, ev); err != nil {
							return err
						}
					}
					a := domain.Attempt{RunID: r.ID, Role: role, Try: 1, Status: domain.AttemptFailed, ErrorKind: "timeout", Error: "制限時間を超えたため止めました"}
					if role == domain.RoleKit {
						a.About = pick.ID
					}
					if err := store.Insert(tx, &a); err != nil {
						return err
					}
					return store.Update(tx, &r)
				}))
				next := func(want string) *domain.Decision {
					t.Helper()
					check(t, b.develop(context.Background(), b.view()))
					q := b.view().ask()
					if q == nil || q.Kind != domain.AskStuck || q.Role != want {
						t.Fatalf("判断 = %+v、%s について尋ねるはず", q, want)
					}
					return q
				}
				q := next(role)
				if got := b.view().run; got.Rework != limit || got.Round != limit {
					t.Fatalf("用意の判断を待つ間に、差し戻しが進んだ: %+v", got)
				}
				_, err := (&work.Service{Store: b.Store}).Do(work.Action{Action: "answer", ID: q.ID, Answer: "approve"})
				check(t, err)
				q = next(domain.RoleDevelop)
				if !slices.ContainsFunc(q.Options, func(o domain.Option) bool { return o.ID == "retest" }) || !strings.Contains(q.Why, fmt.Sprintf("%d 回直しても", limit)) {
					t.Errorf("上限の判断 = %s %+v", q.Why, q.Options)
				}
			})
		}
	}
}

// 断った理由は、要約ではなく詳細に残る。未確認のこととして示すときも省かない。
func TestUnprovenShowsRefusal(t *testing.T) {
	b := newBench(t, false, domain.Settings{})
	v := b.view()
	pick := domain.Evidence{ID: "E-1", RunID: v.run.ID, Kind: domain.EvidencePick, Revision: v.run.Base, Delegation: 1, Probes: []domain.Probe{{ID: "V1", Aim: "性質", Command: []string{"true"}, Proof: "済"}}}
	v.method.Verify = domain.VerifyBySV
	why := strings.Repeat("長い理由。", 100) + "\n終わり"
	pick.RefsKey = domain.RefsKey(v.run.Refs)
	v.evidence = []domain.Evidence{pick, {ID: "E-2", RefsKey: pick.RefsKey, RunID: v.run.ID, Kind: domain.EvidenceProbe, Revision: v.run.Revision, Delegation: 1, About: pick.ID, Probes: pick.Probes, Verdict: domain.Unknown, Summary: "検査を始められませんでした", Detail: why}}
	if got := strings.Join(v.unproven(), "\n"); !strings.Contains(got, strings.ReplaceAll(why, "\n", "\n    ")) {
		t.Errorf("未確認のこと = %s", got)
	}
}

// もう一度任せるのは、尋ねた担当の処理だけ。受入テストの作り直しや、ほかの担当の失敗の数え方は、答える前のまま。
func TestProbeRetryKeepsOtherLimits(t *testing.T) {
	for _, d := range []domain.Decision{{Kind: domain.AskStuck, Role: domain.RolePick}, {Kind: domain.AskStuck, Role: domain.RoleKit}, {Kind: domain.AskStuck, Role: domain.RoleProbe},
		{Kind: domain.AskStuck, Role: domain.RoleAccept}} {
		t.Run(d.Role, func(t *testing.T) {
			b := newBench(t, false, domain.Settings{})
			r := b.view().run
			before := map[string]int{domain.RoleAccept: 1, domain.RoleKit: 1}
			r.Submitted, r.SuiteRound, r.Suite.Round, r.Floor = 1, 2, 2, before
			roles := []string{domain.RoleDevelop, domain.RoleAccept, domain.RolePick, domain.RoleKit, domain.RoleProbe}
			check(t, b.Store.Write(func(tx *store.Tx) error {
				for _, role := range roles {
					if err := store.Insert(tx, &domain.Attempt{RunID: r.ID, Role: role, Try: 3, Status: domain.AttemptFailed, ErrorKind: "timeout"}); err != nil {
						return err
					}
				}
				if err := store.Insert(tx, &domain.Evidence{Kind: domain.EvidenceBefore, RunID: r.ID, Revision: r.Base, Delegation: 1, Suite: r.Suite.Hash, RefsKey: domain.RefsKey(r.Refs), Verdict: domain.Unknown}); err != nil {
					return err
				}
				d.RequestID, d.IssueID, d.RunID, d.Delegation, d.Options = r.RequestID, r.IssueID, r.ID, 1, []domain.Option{{ID: "approve"}, {ID: "reject"}}
				if _, err := work.Ask(tx, d); err != nil {
					return err
				}
				return store.Update(tx, &r)
			}))
			_, err := (&work.Service{Store: b.Store}).Do(work.Action{Action: "answer", ID: b.view().ask().ID, Answer: "approve"})
			check(t, err)
			own := d.Role == domain.RoleAccept // ほかの担当の行き詰まりは、これまでどおり全部を数え直す
			got := b.view().run.Floor
			for _, role := range roles {
				want := before[role]
				if own || role == d.Role {
					want = 3
				}
				if got[role] != want {
					t.Errorf("%s の数え始め = %d、%d のはず", role, got[role], want)
				}
			}
			check(t, b.redoSuite(b.view(), "動かない"))
			if q := b.view().ask(); (q == nil) != own || q != nil && q.Role != domain.RoleAccept {
				t.Errorf("受入テストの作り直しの上限 = %+v", q)
			}
		})
	}
}

// 追加検証の指摘を利用者が決めても、決めたのはその指摘だけなので、どの上限も数え直さない。
func TestFindingAnswerKeepsLimits(t *testing.T) {
	b := newBench(t, false, domain.Settings{})
	r := b.view().run
	r.Submitted, r.Rework, r.ReworkFloor, r.SuiteRound, r.Floor = 1, 2, 1, 2, map[string]int{domain.RoleAccept: 1}
	check(t, b.Store.Write(func(tx *store.Tx) error {
		if err := store.Insert(tx, &domain.Attempt{RunID: r.ID, Role: domain.RoleAccept, Try: 3, Status: domain.AttemptFailed}); err != nil {
			return err
		}
		f := domain.Finding{ID: "F1", Title: "追加検証が不合格", Probe: "V1", State: domain.Unknown}
		review := domain.Evidence{Kind: domain.EvidenceReview, RunID: r.ID, Revision: r.Revision, Delegation: 1, Verdict: domain.Found, Findings: []domain.Finding{f}}
		if err := store.Insert(tx, &review); err != nil {
			return err
		}
		j := domain.Evidence{Kind: domain.EvidenceJudge, RunID: r.ID, Revision: r.Revision, Delegation: 1, About: review.ID, Calls: []domain.Call{{ID: f.ID}}}
		if err := store.Insert(tx, &j); err != nil {
			return err
		}
		if _, err := work.Ask(tx, domain.Decision{Kind: domain.AskFinding, RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Revision: r.Revision, Delegation: 1, Evidence: j.ID, Finding: f.ID,
			Options: []domain.Option{{ID: "approve", Label: "今回直す"}, {ID: "later", Label: "後で直す"}}}); err != nil {
			return err
		}
		return store.Update(tx, &r)
	}))
	_, err := (&work.Service{Store: b.Store}).Do(work.Action{Action: "answer", ID: b.view().ask().ID, Answer: "later"})
	check(t, err)
	if got := b.view().run; got.ReworkFloor != 1 || got.Floor["suite"] != 0 || got.Floor[domain.RoleAccept] != 1 {
		t.Errorf("数え始め = %d %v", got.ReworkFloor, got.Floor)
	}
}
