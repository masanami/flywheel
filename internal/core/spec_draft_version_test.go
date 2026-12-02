package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testVersionBase = "docs/features/version.md"

func sfVersionFixture(t *testing.T) (*sfFixture, string, string) {
	t.Helper()
	base := testVersionBase
	f := &sfFixture{sdsFixture: newSDSFixture(t)}
	f.repoDir = filepath.Join(f.s.workspace, f.conn.Repos[len(f.conn.Repos)-1].Slots.Base)
	f.id = f.record(t, "versions", SpecDraft{BasePath: &base})
	f.cid = mustChallengeID(t, f.id)
	f.draft = specDraftPathFor(f.cid)
	writeWorkspaceFile(t, f.repoDir, base, "# 元の文書\n")
	f.agent.PrimaryEngine = "codex"
	f.delegate(t, 100)
	f.requireRecord(t, f.id, SpecDraftStateRunning, 1)
	writeWorkspaceFile(t, f.s.workspace, f.draft, sfDraftDoc)
	b, err := specContentSHA256(f.repoDir, base)
	if err != nil {
		t.Fatal(err)
	}
	d, err := specContentSHA256(f.s.workspace, f.draft)
	if err != nil {
		t.Fatal(err)
	}
	return f, b, d
}

func versionFacts(base, draft string) func(*ContractStatus) {
	return func(st *ContractStatus) {
		flow := specDraftCodexFlowName
		st.Flow = &flow
		st.Facts[specBaseSHA256Fact] = base
		st.Facts[specDraftSHA256Fact] = draft
	}
}

func TestCodexSpecDraftFinishRejectsStaleVersion(t *testing.T) {
	for _, target := range []string{"base", "base before provider", "draft", "missing version"} {
		t.Run(target, func(t *testing.T) {
			f, base, draft := sfVersionFixture(t)
			switch target {
			case "base", "base before provider":
				writeWorkspaceFile(t, f.repoDir, testVersionBase, "# 元の文書\n\n## 新しい節\n")
				if target == "base before provider" {
					// The detached runtime could observe the new source
					// before its first step; core pinned the earlier one.
					var err error
					base, err = specContentSHA256(f.repoDir, testVersionBase)
					if err != nil {
						t.Fatal(err)
					}
				}
			case "draft":
				writeWorkspaceFile(t, f.s.workspace, f.draft, sfDraftDoc+"\n追加編集")
			}
			d := f.finish(t, sfOut(ContractStateSucceeded, "[]", func(st *ContractStatus) {
				versionFacts(base, draft)(st)
				if target == "missing version" {
					delete(st.Facts, specDraftSHA256Fact)
				}
			}))
			question := f.failed(t)
			if d.SpecPath != nil || (!strings.Contains(question, "版") && !strings.Contains(question, "変わりました")) {
				t.Fatalf("spec path=%v, question=%q", d.SpecPath, question)
			}
		})
	}
}

func TestCodexSpecDraftPlanPinsOriginalVersion(t *testing.T) {
	f, base, draft := sfVersionFixture(t)
	d := f.finish(t, sfOut(ContractStateSucceeded, "[]", versionFacts(base, draft)))
	f.requireRecord(t, f.id, SpecDraftStateDone, 1)
	j := newJ2Fixture(t)
	j.s, j.conn = f.s, f.conn
	j.agent = newAgentDeclForJ1Test(t, f.s, "担当範囲")
	in := J2AutoInput{AgentDecl: j.agent, Upstream: j.upstream, ConnDecl: j.conn}
	// Explicit ordinary draft edits after the runtime has completed are
	// allowed; the owner is not asked to preserve the model's exact bytes.
	writeWorkspaceFile(t, f.s.workspace, f.draft, sfDraftDoc+"\nオーナーの補足")
	prepared, ns, err := f.s.prepareJ2(context.Background(), d.Challenge, in)
	if err != nil || ns != nil || prepared == nil || prepared.Criteria == nil || prepared.Criteria.BaseSHA256 != base {
		t.Fatalf("prepare=%+v, not started=%+v, error=%v", prepared, ns, err)
	}
	writeWorkspaceFile(t, f.repoDir, testVersionBase, "# 元の文書\n\n## 新しい節\n")
	prepared, ns, err = f.s.prepareJ2(context.Background(), d.Challenge, in)
	if err != nil || prepared != nil || ns == nil || ns.Reason != NotStartedSpecUnreadable {
		t.Fatalf("prepare=%+v, not started=%+v, error=%v", prepared, ns, err)
	}
}

func TestCodexSpecDraftDelegateRejectsChangedBase(t *testing.T) {
	f := newDelegateFixture(t)
	repo, _ := f.conn.findConnectorRepo("main-repo")
	if repo == nil {
		t.Fatal("missing fixture repository")
	}
	root := filepath.Join(f.s.workspace, repo.Slots.Base)
	writeWorkspaceFile(t, root, sdBase, "original")
	sum, err := specContentSHA256(root, sdBase)
	if err != nil {
		t.Fatal(err)
	}
	list := sdCriteria(true, sdBase)
	list.BaseSHA256 = sum
	id := sdNew(t, f, "changed original", list, repo.Name, "impl", "a")
	writeWorkspaceFile(t, root, sdBase, "changed original")
	res, err := f.run(t, idPtr(id))
	if err != nil {
		t.Fatal(err)
	}
	sdRequireDraftChanged(t, f, res, id)
}

func TestCodexSpecDraftRetryChecksThePreviousBaseButAllowsDraftEdits(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "owner draft edit", true: "original changed"}[changed], func(t *testing.T) {
			f, base, draft := sfVersionFixture(t)
			f.finish(t, sfOut(ContractStateSucceeded, sfValid(1), versionFacts(base, draft)))
			f.requireRecord(t, f.id, SpecDraftStateAwaitingOwner, 1)
			writeWorkspaceFile(t, f.s.workspace, f.draft, sfDraftDoc+"\n手直し")
			if changed {
				writeWorkspaceFile(t, f.repoDir, testVersionBase, "changed original")
			}
			// The ordinary retry / answer transition closes the hold,
			// returns to classified and makes the next attempt pending.
			f.write(t, func(ctx context.Context, tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, `UPDATE hold SET closed_at = ? WHERE challenge_id = ?`, formatTimestamp(time.Now()), f.cid); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE challenge SET status = 'classified' WHERE id = ?`, f.cid); err != nil {
					return err
				}
				return updateSpecDraft(ctx, tx, f.cid, specDraftUpdate{State: SpecDraftStatePending, Attempts: 1}, time.Now())
			})
			f.delegate(t, 100)
			if changed {
				f.requireSpecFailed(t, f.id, 2)
				if len(f.client.starts) != 1 {
					t.Fatalf("launched from stale original: %d", len(f.client.starts))
				}
			} else {
				f.requireRecord(t, f.id, SpecDraftStateRunning, 2)
				if len(f.client.starts) != 2 {
					t.Fatalf("owner-edited draft not retried: %d", len(f.client.starts))
				}
			}
		})
	}
}

// The owner's explicit approval accepts the current original as the new
// baseline, not any future version of the original.
func TestCodexSpecDraftOwnerProceedPinsCurrentBase(t *testing.T) {
	f, base, draft := sfVersionFixture(t)
	writeWorkspaceFile(t, f.repoDir, testVersionBase, "owner's corrected original")
	f.finish(t, sfOut(ContractStateSucceeded, "[]", versionFacts(base, draft)))
	f.failed(t)
	writeWorkspaceFile(t, f.s.workspace, f.draft, sfDraftDoc+"\nオーナーが新しい元文書に合わせて修正")
	want, err := specContentSHA256(f.repoDir, testVersionBase)
	if err != nil {
		t.Fatal(err)
	}
	approved, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: f.id, ExpectedVersion: f.detail(t, f.id).Version, Option: specDraftOptionProceed, Conn: f.conn,
	}, verifiedAttestationForTest(t, f.id))
	if err != nil {
		t.Fatal(err)
	}
	f.requireRecord(t, f.id, SpecDraftStateDone, 1)
	j := newJ2Fixture(t)
	j.s, j.conn = f.s, f.conn
	in := J2AutoInput{AgentDecl: newAgentDeclForJ1Test(t, f.s, "担当範囲"), Upstream: j.upstream, ConnDecl: j.conn}
	prepared, ns, err := f.s.prepareJ2(context.Background(), *approved, in)
	if err != nil || ns != nil || prepared == nil || prepared.Criteria == nil || prepared.Criteria.BaseSHA256 != want {
		t.Fatalf("owner-approved baseline not pinned: prepare=%+v, not started=%+v, error=%v", prepared, ns, err)
	}
	writeWorkspaceFile(t, f.repoDir, testVersionBase, "owner's corrected original\nnew section after approval")
	prepared, ns, err = f.s.prepareJ2(context.Background(), *approved, in)
	if err != nil || prepared != nil || ns == nil || ns.Reason != NotStartedSpecUnreadable {
		t.Fatalf("changed base accepted: prepare=%+v, not started=%+v, error=%v", prepared, ns, err)
	}
}

func TestCodexSpecDraftOwnerProceedRequiresReadableBase(t *testing.T) {
	f, base, draft := sfVersionFixture(t)
	f.finish(t, sfOut(ContractStateSucceeded, sfValid(1), versionFacts(base, draft)))
	f.requireRecord(t, f.id, SpecDraftStateAwaitingOwner, 1)
	if err := os.Remove(filepath.Join(f.repoDir, testVersionBase)); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: f.id, ExpectedVersion: f.detail(t, f.id).Version, Option: specDraftOptionProceed, Conn: f.conn,
	}, verifiedAttestationForTest(t, f.id))
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("proceed must refuse missing original: %v", err)
	}
	f.requireRecord(t, f.id, SpecDraftStateAwaitingOwner, 1)
	if got := f.detail(t, f.id); got.Status != StatusAwaitingHuman || got.SpecPath != nil {
		t.Fatalf("failed approval changed challenge: %+v", got)
	}
}

func TestCodexSpecDraftOwnerProceedLaunchFailureUsesConfiguredProvider(t *testing.T) {
	f, base, _ := sfVersionFixture(t)
	// Simulate a contract failure that happened before its actual flow
	// could be reported. The configured Codex provider still needs a baseline.
	f.finish(t, sfOut(ContractStateFailed, ""))
	f.failed(t)
	_, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: f.id, ExpectedVersion: f.detail(t, f.id).Version, Option: specDraftOptionProceed, Conn: f.conn, Agent: f.agent,
	}, verifiedAttestationForTest(t, f.id))
	if err != nil {
		t.Fatal(err)
	}
	logs := saLogs(t, f.s, f.id, ActivityActionSpecDraftDone)
	if len(logs) != 1 || logs[0][specBaseSHA256Fact] != base {
		t.Fatalf("missing owner baseline from Codex launch failure: %+v", logs)
	}
}

func TestCodexSpecDraftOwnerProceedKeepsKnownClaudeContract(t *testing.T) {
	// An old Claude run may have produced an existing-document draft
	// without a runtime baseline. Changing the workspace provider must
	// not reinterpret that recorded flow as a Codex run.
	basePath := testVersionBase
	f := sfStart(t, SpecDraft{BasePath: &basePath})
	f.finish(t, sfOut(ContractStateSucceeded, sfValid(1), func(st *ContractStatus) {
		flow := "spec-draft"
		st.Flow = &flow
	}))
	f.requireRecord(t, f.id, SpecDraftStateAwaitingOwner, 1)
	f.agent.PrimaryEngine = "codex"
	_, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: f.id, ExpectedVersion: f.detail(t, f.id).Version, Option: specDraftOptionProceed, Conn: f.conn, Agent: f.agent,
	}, verifiedAttestationForTest(t, f.id))
	if err != nil {
		t.Fatal(err)
	}
	f.requireRecord(t, f.id, SpecDraftStateDone, 1)
	logs := saLogs(t, f.s, f.id, ActivityActionSpecDraftDone)
	if len(logs) != 1 || logs[0][specBaseSHA256Fact] != nil {
		t.Fatalf("Claude contract changed: %+v", logs)
	}
}
