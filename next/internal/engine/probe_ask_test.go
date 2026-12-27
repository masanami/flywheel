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
	v.evidence = []domain.Evidence{pick, {ID: "E-2", RefsKey: pick.RefsKey, RunID: v.run.ID, Kind: domain.EvidenceProbe, Revision: v.run.Revision, Delegation: 1, About: pick.ID, Probes: pick.Probes, Verdict: domain.Unknown, Summary: refusedSummary, Detail: why}}
	if got := strings.Join(v.unproven(), "\n"); !strings.Contains(got, strings.ReplaceAll(why, "\n", "\n    ")) {
		t.Errorf("未確認のこと = %s", got)
	}
}
