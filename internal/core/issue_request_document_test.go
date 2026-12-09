package core

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// このファイルは docs/features/request-document.md の「要求の文書から Issue を作る」を、
// 実ストアと Issue の書き込みの代役（issueWriterFake）で確かめる（AC-xxxx は仕様の受入基準の識別子）。

// attachChallengeRequestDocument は課題 cid に自身の要求の文書（解決の 1）を持たせる。
func attachChallengeRequestDocument(t *testing.T, f *delegateFixture, cid int64, body string) {
	t.Helper()
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		return insertRequestDocument(t.Context(), tx, time.Now().UTC(), cid, 0, &requestDocumentBody{body: body, fingerprint: requestDocumentFingerprint(body)})
	})
}

// AC-ffe83544: 自身の要求の文書を持つ課題の Issue の本文は、要求の文書の本文で始まり、「## 達成条件」と照合の印が続く。
func TestIssueRequestDocument_BodyStartsWithTheChallengeRequestDocument(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	doc := "# 通知をまとめる\n\n決まったこと: 1 日 1 通にまとめる。\n"
	attachChallengeRequestDocument(t, f, cid, doc)
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("create: %q calls=%d", reason, w.creates)
	}
	if !strings.HasPrefix(w.issue.Body, doc+"\n\n## 達成条件\n\nDC-new challenge") {
		t.Errorf("body does not start with the request document + done criteria:\n%s", w.issue.Body)
	}
	if strings.Contains(w.issue.Body, "DESC-new challenge") {
		t.Errorf("challenge description must be replaced by the request document:\n%s", w.issue.Body)
	}
	row := readIssueMarker(t, f, cid)
	if !strings.HasSuffix(w.issue.Body, "\n\n"+row) {
		t.Errorf("body does not end with the marker %q:\n%s", row, w.issue.Body)
	}
	// 作った後も、要求の文書は課題に残り変わらない（正本はワークスペース）。
	d, err := f.s.GetChallenge(t.Context(), formatChallengeID(cid))
	if err != nil {
		t.Fatal(err)
	}
	if d.RequestDocument == nil || d.RequestDocument.Body != doc || d.RequestDocument.Kind != RequestDocumentKindChallenge {
		t.Errorf("RequestDocument = %+v", d.RequestDocument)
	}
}

// AC-12cd6b0e: 要求の文書の中のワークスペースの絶対のパスは [workspace] に置き換わる（トークンも残さない）。
func TestIssueRequestDocument_WorkspacePathIsReplaced(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	ws := f.s.workspace
	token := "ghp_" + strings.Repeat("a", 20)
	attachChallengeRequestDocument(t, f, cid, "設計は "+ws+"/docs/design.md に置く。\ntoken="+token+"\n")
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("create: %q calls=%d", reason, w.creates)
	}
	if strings.Contains(w.issue.Body, ws) || strings.Contains(w.issue.Body, token) {
		t.Errorf("private text leaked into the Issue body:\n%s", w.issue.Body)
	}
	if !strings.Contains(w.issue.Body, "設計は [workspace]/docs/design.md に置く。") {
		t.Errorf("workspace path was not replaced by [workspace]:\n%s", w.issue.Body)
	}
}

// AC-b099ebde: 要求の記録の要求の文書を読む課題（kind が requirement）の Issue の本文は、いまと同じく課題の説明で始まる。
func TestIssueRequestDocument_RequirementKindStartsWithTheChallengeDescription(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	reqFile := writeRequestFile(t, f.s.workspace, "r.md", "要求の記録の本文（区切りの範囲ではない）")
	r, err := f.s.CreateRequirement(t.Context(), ChannelCLI, CreateRequirementInput{Title: "req", RequestFile: &reqFile})
	if err != nil {
		t.Fatal(err)
	}
	rid, _ := parseRequirementID(r.ID)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET requirement_id=? WHERE id=?`, rid, cid)
		return err
	})
	d, err := f.s.GetChallenge(t.Context(), formatChallengeID(cid))
	if err != nil {
		t.Fatal(err)
	}
	if d.RequestDocument == nil || d.RequestDocument.Kind != RequestDocumentKindRequirement {
		t.Fatalf("precondition: RequestDocument = %+v, want kind requirement", d.RequestDocument)
	}
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("create: %q calls=%d", reason, w.creates)
	}
	if !strings.HasPrefix(w.issue.Body, "DESC-new challenge\n\n## 達成条件\n\nDC-new challenge") {
		t.Errorf("body must start with the challenge description:\n%s", w.issue.Body)
	}
	if strings.Contains(w.issue.Body, "要求の記録の本文") {
		t.Errorf("the requirement's request document must not be the Issue body:\n%s", w.issue.Body)
	}
}

// 要求の文書が無い課題の本文は、いまのまま（課題の説明＋達成条件＋照合の印）。
func TestIssueRequestDocument_WithoutDocumentKeepsTheCurrentBody(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("create: %q calls=%d", reason, w.creates)
	}
	want := "DESC-new challenge\n\n## 達成条件\n\nDC-new challenge\n\n" + readIssueMarker(t, f, cid)
	if w.issue.Body != want {
		t.Errorf("body = %q, want %q", w.issue.Body, want)
	}
}

// approvePlanDestinationLikeJ2 は計画の承認で課題の Issue の作成先を決める道（J2 の計画の写像が呼ぶ planIssueRepo）を、
// ワークスペースの sources.json の有無のまま通し、決まった作成先を task_plan.issue_repo へ書く（写像と同じ書き方）。
// 決まった作成先（無ければ空）を返す。
func approvePlanDestinationLikeJ2(t *testing.T, f *delegateFixture, cid int64) string {
	t.Helper()
	v := &j2ValidatedOutput{issueConn: f.conn, Tasks: []j2Task{{Repo: "main-repo"}}}
	if sources, err := LoadSourcesDeclaration(f.s.workspace); err == nil {
		v.issueSources = sources.Sources
	}
	var repo string
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		var err error
		if repo, err = planIssueRepo(t.Context(), &transitionCtx{tx: tx, id: cid}, v); err != nil {
			return err
		}
		if repo == "" {
			return nil
		}
		_, err = tx.Exec(`UPDATE task_plan SET issue_repo=? WHERE challenge_id=?`, repo, cid)
		return err
	})
	return repo
}

func issueRows(t *testing.T, f *delegateFixture, cid int64) int {
	t.Helper()
	var rows int
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM challenge_issue WHERE challenge_id=?`, cid).Scan(&rows)
	})
	return rows
}

// AC-fca9011f: 取り込み元の宣言（sources.json）が無いワークスペースで、自身の要求の文書を持つ課題は、
// 計画の承認で作成先が決まらず、課題の Issue を作らずに最初の委譲へ進む。
// 対照: 宣言があれば同じ課題で作成先が決まり、Issue を作ってから委譲へ進む。
func TestIssueRequestDocument_NoSourceDeclarationSkipsTheIssueAndDelegates(t *testing.T) {
	setup := func(t *testing.T, withDeclaration bool) (*delegateFixture, *issueWriterFake, DelegateInput, int64) {
		t.Helper()
		f := newDelegateFixture(t)
		id := f.newInProgress(t, "no source", "", planSpec(nil))
		cid, _ := parseChallengeID(id)
		attachChallengeRequestDocument(t, f, cid, "要求の文書の本文")
		if withDeclaration {
			decl := `{"version":1,"sources":[{"id":"gh","type":"github-issue","repos":["o/r"],"self_assignees":["alice"]}]}`
			if err := os.WriteFile(filepath.Join(f.s.workspace, ".flywheel", "sources.json"), []byte(decl), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		w := &issueWriterFake{fakeUpstreamThreads: newFakeUpstreamThreads()}
		in := f.input(f.cycle(t, 300), &id)
		in.Upstream = w
		return f, w, in, cid
	}

	t.Run("宣言が無い", func(t *testing.T) {
		f, w, in, cid := setup(t, false)
		if _, err := os.Stat(filepath.Join(f.s.workspace, ".flywheel", "sources.json")); !os.IsNotExist(err) {
			t.Fatalf("precondition: sources.json must not exist: %v", err)
		}
		if repo := approvePlanDestinationLikeJ2(t, f, cid); repo != "" {
			t.Fatalf("destination = %q, want none without a sources declaration", repo)
		}
		res, err := f.s.RunDelegation(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.NotStarted) != 0 || len(f.deleg.launched()) != 1 {
			t.Fatalf("not started=%+v delegations=%d, want a delegation without waiting for an Issue", res.NotStarted, len(f.deleg.launched()))
		}
		if w.creates != 0 || w.posts != 0 || issueRows(t, f, cid) != 0 {
			t.Errorf("GitHub writes: creates=%d posts=%d rows=%d, want none", w.creates, w.posts, issueRows(t, f, cid))
		}
	})

	t.Run("宣言がある（対照）", func(t *testing.T) {
		f, w, in, cid := setup(t, true)
		if repo := approvePlanDestinationLikeJ2(t, f, cid); repo != "o/r" {
			t.Fatalf("destination = %q, want o/r with a sources declaration", repo)
		}
		if _, err := f.s.RunDelegation(t.Context(), in); err != nil {
			t.Fatal(err)
		}
		if w.creates != 1 || len(f.deleg.launched()) != 1 {
			t.Fatalf("creates=%d delegations=%d, want the Issue created, then one delegation", w.creates, len(f.deleg.launched()))
		}
		if !strings.HasPrefix(w.issue.Body, "要求の文書の本文\n\n## 達成条件\n\n") {
			t.Errorf("body = %q", w.issue.Body)
		}
	})
}

// 組み立てた本文が GitHub の上限（65,536 文字）を超えるときは、送る前に確定の失敗として止める（GitHub へ書かず、再試行を数える）。
// 要求の文書は上限いっぱい（60,000 文字）、達成条件は上限が無い。
func TestIssueRequestDocument_TooLongBodyFailsBeforeAnyWrite(t *testing.T) {
	f, w, in, cid := lifecycleFixture(t)
	attachChallengeRequestDocument(t, f, cid, strings.Repeat("あ", RequestDocumentMaxRunes))
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET done_criteria=? WHERE id=?`, strings.Repeat("い", 6000), cid)
		return err
	})
	reason := ensureIssue(t, f, in, cid)
	if !strings.Contains(reason, "65536") || w.creates != 0 {
		t.Fatalf("reason=%q creates=%d, want a definite failure naming the limit and no GitHub write", reason, w.creates)
	}
	var state string
	var failures int
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT create_state,create_failures FROM challenge_issue WHERE challenge_id=?`, cid).Scan(&state, &failures)
	})
	if state != "pending" || failures != 1 {
		t.Errorf("state=%q failures=%d, want pending/1", state, failures)
	}
	// 上限に収まれば作れる（同じ課題で達成条件を縮める）。
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET done_criteria='短い' WHERE id=?`, cid)
		return err
	})
	if reason := ensureIssue(t, f, in, cid); reason != "" || w.creates != 1 {
		t.Fatalf("after shortening: %q creates=%d", reason, w.creates)
	}
}

func readIssueMarker(t *testing.T, f *delegateFixture, cid int64) string {
	t.Helper()
	var marker string
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT marker FROM challenge_issue WHERE challenge_id=?`, cid).Scan(&marker)
	})
	return marker
}
