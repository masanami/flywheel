package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

// このファイルは docs/features/request-document.md の S1 のうち、要求の文書の記録・作る口・解決の順・書き出しを、
// 実ストアで確かめる（試験の名前の AC-xxxx は仕様の受入基準の識別子）。

func writeRequestFile(t *testing.T, ws, name, body string) string {
	t.Helper()
	p := filepath.Join(ws, ".flywheel", "request-inbox", name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func createWithRequestFile(t *testing.T, s *Store, title, path string) *ChallengeDetail {
	t.Helper()
	return createAndShow(t, s, CreateInput{Title: title, RequestFile: &path})
}

// AC-d7f7d67f・AC-c788bfd9: 本文はファイルの中身と一致し、kind は challenge、sha256 は本文の UTF-8 のバイト列の SHA-256 の 16 進（64 桁）。
func TestRequestDocument_CreateFromFile_BodyKindAndSHA256(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	body := "# 通知をまとめる\n\n日本語の本文 🎉\n  末尾の空白  \n"
	p := writeRequestFile(t, ws, "a.md", body)
	d := createWithRequestFile(t, s, "t", p)
	doc := d.RequestDocument
	if doc == nil {
		t.Fatal("RequestDocument = nil")
	}
	if doc.Body != body || doc.Kind != RequestDocumentKindChallenge {
		t.Errorf("body = %q, kind = %q", doc.Body, doc.Kind)
	}
	if len(doc.SHA256) != 64 || doc.SHA256 != sha256Hex(body) {
		t.Errorf("sha256 = %q, want %q", doc.SHA256, sha256Hex(body))
	}
	if doc.CreatedAt == nil || doc.RequirementID != nil || doc.ExternalKey != nil || doc.URL != nil {
		t.Errorf("unexpected fields: %+v", doc)
	}
}

// パスはワークスペースからの相対でもよい。
func TestRequestDocument_RelativePathIsResolvedFromTheWorkspace(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	writeRequestFile(t, ws, "rel.md", "相対のパス")
	rel := filepath.Join(".flywheel", "request-inbox", "rel.md")
	d := createWithRequestFile(t, s, "t", rel)
	if d.RequestDocument == nil || d.RequestDocument.Body != "相対のパス" {
		t.Errorf("RequestDocument = %+v", d.RequestDocument)
	}
}

// AC-c73708e8: 作った後にファイルを書き換えても消しても、本文は作った時のまま。
func TestRequestDocument_SurvivesRewritingOrDeletingTheFile(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	p := writeRequestFile(t, ws, "a.md", "最初の本文")
	d := createWithRequestFile(t, s, "t", p)
	if err := os.WriteFile(p, []byte("書き換えた"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := showDetail(t, s, d.ID).RequestDocument; got == nil || got.Body != "最初の本文" {
		t.Errorf("after rewrite: %+v", got)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if got := showDetail(t, s, d.ID).RequestDocument; got == nil || got.Body != "最初の本文" || got.SHA256 != sha256Hex("最初の本文") {
		t.Errorf("after delete: %+v", got)
	}
}

// AC-c5d1430c: 読めない・通常のファイルでない・空・空白だけ・UTF-8 でない・NUL を含むファイルは validation_failed で、課題は作られない。
func TestRequestDocument_InvalidFilesAreRejectedAndCreateNothing(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	dir := filepath.Join(ws, ".flywheel", "request-inbox")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"missing":   filepath.Join(dir, "no-such.md"),
		"directory": dir,
		"empty":     writeRequestFile(t, ws, "empty.md", ""),
		"blank":     writeRequestFile(t, ws, "blank.md", " \n\t　\n"),
		"bad-utf8":  writeRequestFile(t, ws, "bad.md", "abc\xff\xfe"),
		"nul":       writeRequestFile(t, ws, "nul.md", "abc\x00def"),
		"blank-arg": "",
	}
	for name, path := range cases {
		path := path
		_, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: name, RequestFile: &path})
		if !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
		req := path
		if _, err := s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: name, RequestFile: &req}); !errors.Is(err, ErrValidation) {
			t.Errorf("%s (requirement): err = %v, want ErrValidation", name, err)
		}
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM challenge`); n != 0 {
		t.Errorf("challenges = %d, want 0", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM requirement`); n != 0 {
		t.Errorf("requirements = %d, want 0", n)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM request_document`); n != 0 {
		t.Errorf("request documents = %d, want 0", n)
	}
}

// AC-21e0310e: 60,000 文字（コードポイント）までは作られ、60,001 文字は validation_failed（日本語は 1 文字 3 バイトなので、バイト数ではなく文字数で数える）。
func TestRequestDocument_LengthLimitIsCountedInCodePoints(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	ok := strings.Repeat("あ", RequestDocumentMaxRunes)
	d := createWithRequestFile(t, s, "ok", writeRequestFile(t, ws, "ok.md", ok))
	if d.RequestDocument == nil || d.RequestDocument.Body != ok {
		t.Fatal("60,000 characters were not accepted")
	}
	p := writeRequestFile(t, ws, "long.md", ok+"あ")
	if _, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "long", RequestFile: &p}); !errors.Is(err, ErrValidation) {
		t.Errorf("60,001 characters: err = %v, want ErrValidation", err)
	}
	// バイト列の上限（4 バイト × 60,000 文字）を超えるファイルも同じ。
	big := writeRequestFile(t, ws, "big.md", strings.Repeat("a", RequestDocumentMaxRunes*4+1))
	if _, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "big", RequestFile: &big}); !errors.Is(err, ErrValidation) {
		t.Errorf("oversized file: err = %v, want ErrValidation", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM challenge`); n != 1 {
		t.Errorf("challenges = %d, want 1", n)
	}
}

// AC-970600e0: --request-file と --requirement の同時指定は validation_failed で、課題は作られない。
func TestRequestDocument_RequestFileWithRequirementIsRejected(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	r := createRequirement(t, s, "要求")
	p := writeRequestFile(t, ws, "a.md", "本文")
	_, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "t", RequestFile: &p, Requirement: &r.ID})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM challenge`); n != 0 {
		t.Errorf("challenges = %d, want 0", n)
	}
}

// AC-be5687ce: 課題を作る作業ログの細目に、要求の文書のハッシュが入る（要求の記録を作る作業ログも同じ）。
func TestRequestDocument_CreateActivityCarriesTheFingerprint(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	p := writeRequestFile(t, ws, "a.md", "ハッシュの本文")
	d := createWithRequestFile(t, s, "t", p)
	rp := writeRequestFile(t, ws, "r.md", "要求の本文")
	rr, err := s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "r", RequestFile: &rp})
	if err != nil {
		t.Fatal(err)
	}
	acts, err := s.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, a := range acts {
		if a.Action != "create" {
			continue
		}
		var after map[string]any
		if err := json.Unmarshal(a.After, &after); err != nil {
			t.Fatal(err)
		}
		switch a.EntityID {
		case d.ID:
			found["challenge"] = after["request_document_sha256"] == sha256Hex("ハッシュの本文")
		case rr.ID:
			found["requirement"] = after["request_document_sha256"] == sha256Hex("要求の本文")
		}
	}
	if !found["challenge"] || !found["requirement"] {
		t.Errorf("fingerprint in create details: %v", found)
	}
}

// AC-e9bdf5a3・AC-61acf770: 要求の記録の要求の文書を、その記録を指す課題が読む（kind は requirement、requirement_id は記録の ID）。has_request_document は持つときだけ真。
func TestRequestDocument_RequirementDocumentIsReadByItsChallenges(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	p := writeRequestFile(t, ws, "r.md", "要求の本文")
	withDoc, err := s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "with", RequestFile: &p})
	if err != nil {
		t.Fatal(err)
	}
	without := createRequirement(t, s, "without")

	d := createAndShow(t, s, CreateInput{Title: "slice", Requirement: &withDoc.ID})
	doc := d.RequestDocument
	if doc == nil || doc.Kind != RequestDocumentKindRequirement || doc.Body != "要求の本文" || doc.RequirementID == nil || *doc.RequirementID != withDoc.ID {
		t.Fatalf("RequestDocument = %+v", doc)
	}
	if doc.SHA256 != sha256Hex("要求の本文") || doc.CreatedAt == nil {
		t.Errorf("sha256/created_at: %+v", doc)
	}
	if !d.Requirement.HasRequestDocument {
		t.Error("has_request_document = false, want true")
	}
	// AC-47659578: 要求の文書を持たない要求の記録（出どころ chat など）を指す課題は null。
	n := createAndShow(t, s, CreateInput{Title: "slice2", Requirement: &without.ID})
	if n.RequestDocument != nil || n.Requirement.HasRequestDocument {
		t.Errorf("RequestDocument = %+v, has = %v, want nil/false", n.RequestDocument, n.Requirement.HasRequestDocument)
	}
}

// AC-47659578: 出どころ chat（対話の欄の印つきで作った）の、要求の文書を持たない要求の記録を指す課題の request_document は null。
func TestRequestDocument_ChatOriginRequirementWithoutDocumentIsNull(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	f := newChatFix(t, s)
	r, err := s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "chat", Chat: f.sessionMark()})
	if err != nil {
		t.Fatal(err)
	}
	if r.Origin != RequirementOriginChat {
		t.Fatalf("origin = %q, want chat", r.Origin)
	}
	d := createAndShow(t, s, CreateInput{Title: "slice", Requirement: &r.ID})
	if d.Requirement == nil || d.Requirement.Origin != RequirementOriginChat || d.Requirement.HasRequestDocument {
		t.Errorf("requirement = %+v", d.Requirement)
	}
	if d.RequestDocument != nil {
		t.Errorf("RequestDocument = %+v, want nil", d.RequestDocument)
	}
}

// AC-f6e2fc35: --description だけで作った課題は null。
func TestRequestDocument_DescriptionOnlyChallengeHasNone(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	d := createAndShow(t, s, CreateInput{Title: "t", Description: "短い説明"})
	if d.RequestDocument != nil {
		t.Errorf("RequestDocument = %+v, want nil", d.RequestDocument)
	}
}

// AC-0cdeedaf: 課題を完了にしても取り下げにしても（実際の完了の承認と取り下げの操作を通す）、要求の文書は変わらず読める。
func TestRequestDocument_RemainsAfterDoneOrWithdrawn(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	d1 := createWithRequestFile(t, s, "a", writeRequestFile(t, s.Workspace(), "a.md", "本文A"))
	d2 := createWithRequestFile(t, s, "b", writeRequestFile(t, s.Workspace(), "b.md", "本文B"))
	setStatusForSettle(t, s, d1.ID, StatusAwaitingCompletionApproval)
	scComplete(t, s, d1.ID)
	scWithdraw(t, s, d2.ID)
	for id, want := range map[string]string{d1.ID: "本文A", d2.ID: "本文B"} {
		if got := showDetail(t, s, id).RequestDocument; got == nil || got.Body != want || got.SHA256 != sha256Hex(want) {
			t.Errorf("%s: %+v, want body %q", id, got, want)
		}
	}
}

// AC-fc73f430: 要求の記録が解決し、調べた証跡が消された後も、その記録を指す課題は要求の文書を読める。
func TestRequestDocument_RemainsAfterRequirementIsResolvedAndEvidenceDeleted(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	c := &settleCase{f: f}
	p := writeRequestFile(t, f.s.workspace, "r.md", "要求の本文")
	req, err := f.s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "要求", RequestFile: &p})
	if err != nil {
		t.Fatal(err)
	}
	c.req, c.evidence = req, filepath.Join(f.s.workspace, req.EvidencePath)
	ch, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "slice", Requirement: &req.ID})
	if err != nil {
		t.Fatal(err)
	}
	setStatusForSettle(t, f.s, ch.ID, StatusDone)
	writeEvidenceFile(t, c.evidence)

	c.cycle(t)

	if _, err := os.Lstat(c.evidence); !os.IsNotExist(err) {
		t.Fatalf("the evidence remains (err = %v)", err)
	}
	if !resolvedAt(t, f.s) {
		t.Fatal("the requirement is not resolved")
	}
	got := showDetail(t, f.s, ch.ID).RequestDocument
	if got == nil || got.Body != "要求の本文" || got.Kind != RequestDocumentKindRequirement {
		t.Errorf("RequestDocument = %+v", got)
	}
	if !showDetail(t, f.s, ch.ID).Requirement.HasRequestDocument {
		t.Error("has_request_document = false after resolution")
	}
}

func ingestOne(t *testing.T, s *Store, up *fakeUpstream) (SourceEntry, string) {
	t.Helper()
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	item := findIngestItem(runIngestForTest(t, s, []SourceEntry{src}, up), "o/r#1")
	if item == nil || item.Result != IngestOutcomeCreated {
		t.Fatalf("ingest = %+v, want created", item)
	}
	return src, item.ChallengeID
}

// AC-bb1b5972・AC-b575ffb4: 取り込んだ課題は、課題の説明を kind issue の要求の文書として読み、上流の本文の変更が取り込みで課題の説明を変えると、要求の文書の本文も変わる。
func TestRequestDocument_IngestedChallengeReadsTheDescriptionAndFollowsUpstream(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {issueFixture("o/r#1", "https://github.com/o/r/issues/1", "t1", "最初の Issue の本文", "carol", nil, nil)},
	}}
	src, id := ingestOne(t, s, up)

	doc := showDetail(t, s, id).RequestDocument
	if doc == nil || doc.Kind != RequestDocumentKindIssue || doc.Body != "最初の Issue の本文" {
		t.Fatalf("RequestDocument = %+v", doc)
	}
	if doc.ExternalKey == nil || *doc.ExternalKey != "o/r#1" || doc.URL == nil || *doc.URL != "https://github.com/o/r/issues/1" {
		t.Errorf("external_key/url = %v / %v", doc.ExternalKey, doc.URL)
	}
	if doc.CreatedAt != nil || doc.RequirementID != nil || doc.SHA256 != sha256Hex("最初の Issue の本文") {
		t.Errorf("created_at/requirement_id/sha256: %+v", doc)
	}

	up.issues["o/r"][0] = issueFixture("o/r#1", "https://github.com/o/r/issues/1", "t1", "上流で直した本文", "carol", nil, nil)
	if item := findIngestItem(runIngestForTest(t, s, []SourceEntry{src}, up), "o/r#1"); item == nil || item.Result != IngestOutcomeUpdated {
		t.Fatalf("second ingest = %+v, want updated", item)
	}
	if got := showDetail(t, s, id).RequestDocument; got == nil || got.Body != "上流で直した本文" || got.SHA256 != sha256Hex("上流で直した本文") {
		t.Errorf("after upstream change: %+v", got)
	}
}

// AC-2bb8f244: 元の Issue を出どころにする要求の記録を指す課題は、その記録の元の課題の説明を kind issue で読み、requirement_id を持つ。
func TestRequestDocument_ChallengeOfAnIssueRequirementReadsTheOriginChallengeDescription(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {issueFixture("o/r#1", "https://github.com/o/r/issues/1", "t1", "元の Issue の本文", "carol", nil, nil)},
	}}
	_, origin := ingestOne(t, s, up)
	oid := mustParseChallengeID(t, origin)
	writeForTest(t, s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO requirement (origin, title, external_key, url, origin_challenge_id, evidence_path, created_at)
			VALUES ('issue', '要求', 'o/r#1', 'https://github.com/o/r/issues/1', ?, '.flywheel/requirements/RQ-1.md', '2026-12-09T00:00:00.000Z')`, oid)
		return err
	})
	rid := "RQ-1"
	d := createAndShow(t, s, CreateInput{Title: "slice", Requirement: &rid})
	doc := d.RequestDocument
	if doc == nil || doc.Kind != RequestDocumentKindIssue || doc.Body != "元の Issue の本文" || doc.RequirementID == nil || *doc.RequirementID != "RQ-1" {
		t.Fatalf("RequestDocument = %+v", doc)
	}
	if doc.ExternalKey == nil || *doc.ExternalKey != "o/r#1" || doc.URL == nil {
		t.Errorf("external_key/url = %v / %v", doc.ExternalKey, doc.URL)
	}
	if d.Requirement.HasRequestDocument {
		t.Error("has_request_document = true for an Issue-origin requirement without its own document")
	}
}

// bindFlywheelIssue は課題 id を、flywheel が作った課題の Issue（challenge_issue が done）に紐づける。
func bindFlywheelIssue(t *testing.T, s *Store, id, externalKey string) {
	t.Helper()
	cid := mustParseChallengeID(t, id)
	writeForTest(t, s, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, created_at, updated_at)
			 VALUES (?, 's', '` + externalKey + `', 'https://github.com/o/r/issues/9', '` + Fingerprint("old body") + `', 'open', 'in_policy', '2026-12-09T00:00:00.000Z', '2026-12-09T00:00:00.000Z')`,
			`INSERT INTO challenge_issue (challenge_id, plan_version, repo, marker, external_key, create_state) VALUES (?, 1, 'o/r', 'm-` + id + `', '` + externalKey + `', 'done')`,
		} {
			if _, err := tx.Exec(q, cid); err != nil {
				return err
			}
		}
		return nil
	})
}

// AC-19fef1e4: flywheel が作った課題の Issue に紐づいた、自身の要求の文書を持たない課題は null。
func TestRequestDocument_FlywheelCreatedIssueWithoutOwnDocumentIsNull(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	d := createAndShow(t, s, CreateInput{Title: "t", Description: "説明"})
	bindFlywheelIssue(t, s, d.ID, "o/r#9")
	if got := showDetail(t, s, d.ID).RequestDocument; got != nil {
		t.Errorf("RequestDocument = %+v, want nil", got)
	}
}

// AC-1fdc3583: 自身の要求の文書を持ち、flywheel が作った課題の Issue に紐づいた課題は、その Issue の本文が上流で変わって取り込まれても、作った時の本文のまま。
func TestRequestDocument_OwnDocumentIsKeptWhenTheFlywheelIssueChangesUpstream(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	p := writeRequestFile(t, s.Workspace(), "a.md", "作った時の本文")
	d := createWithRequestFile(t, s, "t", p)
	bindFlywheelIssue(t, s, d.ID, "o/r#9")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {issueFixture("o/r#9", "https://github.com/o/r/issues/9", "t", "GitHub で直した本文", "carol", nil, nil)},
	}}
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	item := findIngestItem(runIngestForTest(t, s, []SourceEntry{src}, up), "o/r#9")
	if item == nil || item.Result != IngestOutcomeUpdated {
		t.Fatalf("ingest = %+v, want updated", item)
	}
	got := showDetail(t, s, d.ID)
	if got.Description != "GitHub で直した本文" {
		t.Fatalf("description = %q: the ingest did not change it", got.Description)
	}
	if got.RequestDocument == nil || got.RequestDocument.Kind != RequestDocumentKindChallenge || got.RequestDocument.Body != "作った時の本文" {
		t.Errorf("RequestDocument = %+v", got.RequestDocument)
	}
}

// 解決の 4: flywheel が作った課題の Issue かは、いま付いている取り込み元の対応の external_key が challenge_issue のものと同じかで決める。
// flywheel が作った Issue を外して別の Issue を付け直した課題は、付け直した Issue の本文（課題の説明）を読む。
// flywheel が作った Issue が別の課題へ付け直されたときも、その課題はそれを要求の文書にしない（null）。
func TestRequestDocument_FlywheelCreatedIssueIsJudgedByTheBoundExternalKey(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	rebound := createAndShow(t, s, CreateInput{Title: "rebound", Description: "オーナーの Issue の本文"})
	bindFlywheelIssue(t, s, rebound.ID, "o/r#9")
	cid := mustParseChallengeID(t, rebound.ID)
	writeForTest(t, s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE source_binding SET external_key = 'o/r#10', url = 'https://github.com/o/r/issues/10' WHERE challenge_id = ?`, cid)
		return err
	})
	got := showDetail(t, s, rebound.ID).RequestDocument
	if got == nil || got.Kind != RequestDocumentKindIssue || got.Body != "オーナーの Issue の本文" || got.ExternalKey == nil || *got.ExternalKey != "o/r#10" {
		t.Errorf("rebound to the owner's Issue: %+v, want kind issue o/r#10", got)
	}

	// flywheel が作った Issue（o/r#20）を別の課題 other が持つ形: challenge_issue は元の課題 origin に残り、other は同じ Issue に付く。
	origin := createAndShow(t, s, CreateInput{Title: "origin", Description: "flywheel が組み立てた本文"})
	bindFlywheelIssue(t, s, origin.ID, "o/r#20")
	other := createAndShow(t, s, CreateInput{Title: "other", Description: "付け直した先の説明"})
	oid := mustParseChallengeID(t, other.ID)
	writeForTest(t, s, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM source_binding WHERE challenge_id = ?`, mustParseChallengeID(t, origin.ID)); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, created_at, updated_at)
			VALUES (?, 's', 'o/r#20', 'https://github.com/o/r/issues/20', 'fp', 'open', 'in_policy', '2026-12-09T00:00:00.000Z', '2026-12-09T00:00:00.000Z')`, oid)
		return err
	})
	if got := showDetail(t, s, origin.ID).RequestDocument; got != nil {
		t.Errorf("origin without a binding: %+v, want nil", got)
	}
	if got := showDetail(t, s, other.ID).RequestDocument; got != nil {
		t.Errorf("other bound to the Issue flywheel created: %+v, want nil", got)
	}
}

// 解決の順: 課題自身の要求の文書が、取り込み元の対応より優先される。
func TestRequestDocument_OwnDocumentWinsOverSourceBinding(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	d := createWithRequestFile(t, s, "t", writeRequestFile(t, ws, "a.md", "自身の本文"))
	cid := mustParseChallengeID(t, d.ID)
	writeForTest(t, s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, created_at, updated_at)
			VALUES (?, 's', 'o/r#3', 'https://github.com/o/r/issues/3', 'fp', 'open', 'in_policy', '2026-12-09T00:00:00.000Z', '2026-12-09T00:00:00.000Z')`, cid)
		return err
	})
	if got := showDetail(t, s, d.ID).RequestDocument; got == nil || got.Kind != RequestDocumentKindChallenge || got.Body != "自身の本文" {
		t.Errorf("RequestDocument = %+v", got)
	}
}

// AC-2ec5a799: 版 65 のストアを開くと版 66 へ移行され、移行の前からある課題の要求の文書は、解決の 3・4 に当たらないものでは null（当たるものは種類 issue）。
func TestRequestDocument_MigratingAVersion65StoreKeepsExistingChallengesWithoutDocuments(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, flywheelDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	all, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	var upTo65 []store.Migration
	for _, m := range all {
		if m.Version <= 65 {
			upTo65 = append(upTo65, m)
		}
	}
	legacy, err := store.Open(storeDBPath(dir), upTo65)
	if err != nil {
		t.Fatal(err)
	}
	const ts = "2026-12-01T00:00:00.000Z"
	if err := legacy.Write(context.Background(), func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO challenge (id, title, description, status, reporter, created_at, updated_at) VALUES (1, '説明だけ', '短い説明', 'unclassified', 'a', '` + ts + `', '` + ts + `')`,
			`INSERT INTO challenge (id, title, description, status, reporter, created_at, updated_at) VALUES (2, '取り込み', 'Issue の本文', 'unclassified', 'a', '` + ts + `', '` + ts + `')`,
			`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, created_at, updated_at)
			 VALUES (2, 's', 'o/r#2', 'https://github.com/o/r/issues/2', 'fp', 'open', 'in_policy', '` + ts + `', '` + ts + `')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateWorkspace(context.Background(), dir); err != nil {
		t.Fatalf("MigrateWorkspace: %v", err)
	}
	s, err := OpenWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if v, err := s.SchemaVersion(context.Background()); err != nil || v < 66 {
		t.Fatalf("schema version = %d, %v, want >= 66", v, err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM request_document`); n != 0 {
		t.Errorf("request documents = %d, want 0", n)
	}
	if got := showDetail(t, s, "C-1").RequestDocument; got != nil {
		t.Errorf("C-1: %+v, want nil", got)
	}
	if got := showDetail(t, s, "C-2").RequestDocument; got == nil || got.Kind != RequestDocumentKindIssue || got.Body != "Issue の本文" {
		t.Errorf("C-2: %+v, want kind issue", got)
	}
}

// 表は課題か要求の記録のどちらか 1 つだけを指し、1 つの指す先に 1 件だけ持てる。
func TestRequestDocument_TableRejectsAmbiguousOrDuplicateOwners(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	d := createWithRequestFile(t, s, "t", writeRequestFile(t, ws, "a.md", "本文"))
	r := createRequirement(t, s, "r")
	cid := mustParseChallengeID(t, d.ID)
	fp := strings.Repeat("a", 64)
	exec := func(q string, args ...any) error {
		return s.db.Write(context.Background(), func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err })
	}
	if err := exec(`INSERT INTO request_document (challenge_id, requirement_id, body, fingerprint, created_at) VALUES (?, 1, 'x', ?, 't')`, cid, fp); err == nil {
		t.Error("a row pointing to both a challenge and a requirement was accepted")
	}
	if err := exec(`INSERT INTO request_document (body, fingerprint, created_at) VALUES ('x', ?, 't')`, fp); err == nil {
		t.Error("a row pointing to nothing was accepted")
	}
	if err := exec(`INSERT INTO request_document (challenge_id, body, fingerprint, created_at) VALUES (?, 'x', ?, 't')`, cid, fp); err == nil {
		t.Error("a second document for the same challenge was accepted")
	}
	_ = r
}

// AC-1120df90: 要求の文書を持つ課題と要求の記録を書き出して別のストアへ読み込むと、本文・sha256・kind が同じ。
func TestRequestDocument_ExportImportRoundTrip(t *testing.T) {
	t.Parallel()
	src, ws := newWorkspaceStore(t)
	d := createWithRequestFile(t, src, "t", writeRequestFile(t, ws, "a.md", "課題の本文"))
	rp := writeRequestFile(t, ws, "r.md", "要求の本文")
	req, err := src.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "r", RequestFile: &rp})
	if err != nil {
		t.Fatal(err)
	}
	slice := createAndShow(t, src, CreateInput{Title: "slice", Requirement: &req.ID})

	data, _, err := src.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := newWorkspaceStore(t)
	if _, err := dst.Import(context.Background(), data); err != nil {
		t.Fatalf("Import: %v", err)
	}
	for id, want := range map[string]*RequestDocument{d.ID: d.RequestDocument, slice.ID: slice.RequestDocument} {
		got := showDetail(t, dst, id).RequestDocument
		if got == nil || got.Body != want.Body || got.SHA256 != want.SHA256 || got.Kind != want.Kind || !got.CreatedAt.Equal(*want.CreatedAt) {
			t.Errorf("%s: got %+v, want %+v", id, got, want)
		}
	}
	if !showDetail(t, dst, slice.ID).Requirement.HasRequestDocument {
		t.Error("has_request_document lost in the import")
	}
}

// 版 65 の書き出し（表 request_document が無い）は、要求の文書を持たない状態として読み込める。
func TestRequestDocument_ImportOfAVersion65ExportHasNoDocuments(t *testing.T) {
	t.Parallel()
	src, _ := newWorkspaceStore(t)
	createAndShow(t, src, CreateInput{Title: "t", Description: "説明"})
	data, _, err := src.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["schema_version"] = 65
	delete(doc["tables"].(map[string]any), "request_document")
	legacy, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := newWorkspaceStore(t)
	version, err := dst.Import(context.Background(), legacy)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if version != 65 {
		t.Errorf("version = %d, want 65", version)
	}
	d := showDetail(t, dst, "C-1")
	if d.Title != "t" || d.RequestDocument != nil {
		t.Errorf("C-1 = %q / %+v", d.Title, d.RequestDocument)
	}
	if n := countRows(t, dst, `SELECT COUNT(*) FROM request_document`); n != 0 {
		t.Errorf("request documents = %d, want 0", n)
	}
	// 版 64 以前の書き出しは、これまでどおり読み込まない。
	doc["schema_version"] = 64
	older, _ := json.Marshal(doc)
	other, _ := newWorkspaceStore(t)
	if _, err := other.Import(context.Background(), older); !errors.Is(err, ErrValidation) {
		t.Errorf("version 64 import: err = %v, want ErrValidation", err)
	}
}

// 要求の文書を持つ課題の writes は coretest の全表の充填と同じ形で書き出せる（表は export の全表の一覧に入る）。
func TestRequestDocument_FilledStoreExportsTheTable(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	coretest.FillAllTables(t, ws)
	data, _, err := s.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Tables map[string][]map[string]any `json:"tables"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Tables["request_document"]) != 2 {
		t.Errorf("request_document rows = %d, want 2", len(doc.Tables["request_document"]))
	}
}
