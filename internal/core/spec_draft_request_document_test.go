package core

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// このファイルは docs/features/request-document.md の「下書きづくりの入力」を実ストアで確かめる:
// 文面のファイルの節「## 要求の文書」と、始める前のハッシュ・終わった後の照合（試験の名前の AC-xxxx は仕様の受入基準の識別子）。

const (
	sdrBody       = "# 要求\n\nログを JSON で出す。\n決まっていないこと: 保存先。\n\n\n末尾の空行も本文の一部。\n\n"
	sdrChangedDoc = "オーナーの知らない間に変わった本文"
)

// sdrRun は、要求の文書を持つ（かもしれない）課題で下書きづくりを始めた足場。始める時点の文面のファイルとハッシュのファイルを持つ。
type sdrRun struct {
	*sfFixture
	brief, before string
}

// sdrStart は mk が作った分類済の課題で下書きづくりを 1 回始め、下書きのファイルを置いた足場を返す（記録は running）。
func sdrStart(t *testing.T, mk func(t *testing.T, f *sdsFixture) string) *sdrRun {
	t.Helper()
	f := &sfFixture{sdsFixture: newSDSFixture(t)}
	f.repoDir = filepath.Join(f.s.workspace, f.conn.Repos[len(f.conn.Repos)-1].Slots.Base)
	f.git.changedPaths = map[string][]string{f.repoDir: nil}
	f.id = mk(t, f.sdsFixture)
	f.recordFor(t, f.id, SpecDraft{})
	f.cid = mustChallengeID(t, f.id)
	f.draft = specDraftPathFor(f.cid)
	r := &sdrRun{sfFixture: f}
	f.client.onStart = func(in ContractLaunchInput) {
		r.brief = sdsRead(t, sdsArg(in.Command, "brief_file="))
		r.before = sdsRead(t, filepath.Join(in.RunDir, requestDocumentBeforeFileName))
	}
	f.delegate(t, 100)
	f.requireRecord(t, f.id, SpecDraftStateRunning, 1)
	writeWorkspaceFile(t, f.s.workspace, f.draft, sfDraftDoc)
	return r
}

// sdrOwnDocument は、自身の要求の文書（種類 challenge）を持つ分類済の課題を作る。
func sdrOwnDocument(t *testing.T, f *sdsFixture) string {
	t.Helper()
	p := writeRequestFile(t, f.s.workspace, "own.md", sdrBody)
	ch, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "own", Description: "DESC-own", RequestFile: &p})
	if err != nil {
		t.Fatal(err)
	}
	return sdrClassify(t, f, ch.ID)
}

// sdrRequirementDocument は、要求の記録の要求の文書（種類 requirement）を読む分類済の課題を作る。
func sdrRequirementDocument(t *testing.T, f *sdsFixture) string {
	t.Helper()
	p := writeRequestFile(t, f.s.workspace, "req.md", sdrBody)
	req, err := f.s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "要求", RequestFile: &p})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "slice", Description: "DESC-slice", Requirement: &req.ID})
	if err != nil {
		t.Fatal(err)
	}
	return sdrClassify(t, f, ch.ID)
}

// sdrIngested は、取り込み元の Issue を自身の説明にする（種類 issue。解決の 4）分類済の課題を作る。
func sdrIngested(t *testing.T, f *sdsFixture) string {
	t.Helper()
	ch, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "ingested", Description: "DESC-ingested"})
	if err != nil {
		t.Fatal(err)
	}
	id := sdrClassify(t, f, ch.ID)
	(&j2Fixture{s: f.s, upstream: f.upstream}).bind(t, &Challenge{ID: id}, 7, simpleThread("上流の本文"))
	return id
}

// sdrNone は、要求の文書を持たない分類済の課題を作る。
func sdrNone(t *testing.T, f *sdsFixture) string {
	t.Helper()
	return f.classified(t, "none")
}

func sdrClassify(t *testing.T, f *sdsFixture, id string) string {
	t.Helper()
	if _, err := f.s.ClassifyChallenge(context.Background(), ChannelCLI, id, ClassifyInput{Priority: "P1"}); err != nil {
		t.Fatal(err)
	}
	return id
}

// exec はストアへ直に書く（要求の文書が下書きづくりの最中に変わった状況を作る）。
func (f *sdsFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	})
}

// requestActivities は課題の作業ログ request_document_changed の before・after の組を返す。
func (r *sdrRun) requestActivities(t *testing.T) []map[string]any {
	t.Helper()
	return seActivities(t, r.s, r.id, string(ActivityActionRequestDocumentChanged))
}

// AC-3e51838e・AC-c43ae7d7: 自身の要求の文書を持つ課題の文面のファイルに、節「## 要求の文書」が「## 説明」より前にあり、本文の全文が入る。
func TestSpecBrief_OwnRequestDocumentComesBeforeTheDescription(t *testing.T) {
	t.Parallel()
	r := sdrStart(t, sdrOwnDocument)
	want := "\n## 要求の文書\n種類: challenge（課題自身の要求の文書）\n\n" + sdrBody + "\n"
	if !strings.Contains(r.brief, want) {
		t.Fatalf("brief has no full request document section:\n%s", r.brief)
	}
	doc, desc := strings.Index(r.brief, "\n## 要求の文書\n"), strings.Index(r.brief, "\n## 説明\n")
	if doc < 0 || desc < 0 || doc >= desc || strings.Count(r.brief, "\n## 要求の文書\n") != 1 {
		t.Fatalf("section order: 要求の文書 at %d, 説明 at %d\n%s", doc, desc, r.brief)
	}
	if !strings.Contains(r.brief, "\n## 説明\nDESC-own\n") {
		t.Errorf("the description is kept for a challenge with its own document:\n%s", r.brief)
	}
}

// AC-3e51838e: 要求の記録の要求の文書でも、種類と出どころが 1 行目に入り、本文の全文が入る。
func TestSpecBrief_RequirementRequestDocument(t *testing.T) {
	t.Parallel()
	r := sdrStart(t, sdrRequirementDocument)
	want := "\n## 要求の文書\n種類: requirement（要求の記録 RQ-1 の要求の文書）\n\n" + sdrBody + "\n"
	if !strings.Contains(r.brief, want) || !strings.Contains(r.brief, "\n## 説明\nDESC-slice\n") {
		t.Fatalf("brief =\n%s", r.brief)
	}
	if r.before != "requirement "+sha256Hex(sdrBody)+"\n" {
		t.Errorf("%s = %q", requestDocumentBeforeFileName, r.before)
	}
}

// AC-032ccb98: 取り込んだ課題自身の Issue の本文を要求の文書にする課題は、節「## 要求の文書」に Issue の本文が入り、節「## 説明」は無い。
func TestSpecBrief_IngestedIssueBodyIsTheRequestDocumentWithoutDescription(t *testing.T) {
	t.Parallel()
	r := sdrStart(t, sdrIngested)
	if !strings.Contains(r.brief, "\n## 要求の文書\n種類: issue（取り込んだ Issue の本文 o/r#7 ") || !strings.Contains(r.brief, "）\n\nDESC-ingested\n") {
		t.Fatalf("brief =\n%s", r.brief)
	}
	if strings.Contains(r.brief, "## 説明") {
		t.Errorf("the brief has the description section:\n%s", r.brief)
	}
	if !strings.Contains(r.brief, "\n## 取り込み元\n") {
		t.Errorf("the other sections are kept:\n%s", r.brief)
	}
	// 種類 issue も、始める前のハッシュは記録する（照合の対象にしないだけ）。
	if r.before != "issue "+sha256Hex("DESC-ingested")+"\n" {
		t.Errorf("%s = %q", requestDocumentBeforeFileName, r.before)
	}
}

// 要求の記録を経た種類 issue（解決の 3）は、課題の説明が要求の文書の本文と別の文なので、「## 説明」を書く。
func TestFormatSpecBrief_IssueThroughARequirementKeepsTheDescription(t *testing.T) {
	t.Parallel()
	rid, key, url := "RQ-3", "o/r#1", "https://github.com/o/r/issues/1"
	doc := &RequestDocument{Kind: RequestDocumentKindIssue, Body: "元の Issue の本文", RequirementID: &rid, ExternalKey: &key, URL: &url}
	got := formatSpecBrief("題", "区切りの説明", nil, SpecDraft{}, doc)
	want := "# 題\n\n## 要求の文書\n種類: issue（要求の記録 RQ-3 の元の Issue の本文 o/r#1 https://github.com/o/r/issues/1）\n\n元の Issue の本文\n\n## 説明\n区切りの説明\n"
	if got != want {
		t.Fatalf("brief =\n%s\nwant\n%s", got, want)
	}
}

// AC-12bd5342: 要求の文書が無い課題の文面のファイルに、節「## 要求の文書」は無く、ほかの節はいまと同じ。
func TestSpecBrief_WithoutARequestDocumentIsUnchanged(t *testing.T) {
	t.Parallel()
	r := sdrStart(t, sdrNone)
	want := "# none\n\n## 説明\nDESC-none\n\n## 回す理由\n" + needsSpecReason + "\n"
	if r.brief != want {
		t.Fatalf("brief =\n%s\nwant\n%s", r.brief, want)
	}
	if strings.Contains(r.brief, "要求の文書") {
		t.Errorf("brief mentions the request document:\n%s", r.brief)
	}
	if r.before != requestDocumentNone+"\n" {
		t.Errorf("%s = %q", requestDocumentBeforeFileName, r.before)
	}
}

// 始める前のハッシュは、文面のファイルに入れた本文のハッシュ（課題の詳細の sha256 と同じ値）。
func TestSpecDraftStart_RecordsTheFingerprintBeforeTheRun(t *testing.T) {
	t.Parallel()
	r := sdrStart(t, sdrOwnDocument)
	d := r.detail(t, r.id)
	if d.RequestDocument == nil || r.before != "challenge "+d.RequestDocument.SHA256+"\n" || d.RequestDocument.SHA256 != sha256Hex(sdrBody) {
		t.Fatalf("%s = %q, request_document = %+v", requestDocumentBeforeFileName, r.before, d.RequestDocument)
	}
}

// AC-2ea6b9c5: 始める前とハッシュが同じなら、いまと同じ扱い（成功・問い・失敗）になる。
func TestFinishSpecDraft_UnchangedRequestDocumentKeepsTheHandling(t *testing.T) {
	t.Parallel()
	t.Run("成功", func(t *testing.T) {
		t.Parallel()
		r := sdrStart(t, sdrOwnDocument)
		r.finish(t, sfOut(ContractStateSucceeded, "[]"))
		r.requireRecord(t, r.id, SpecDraftStateDone, 1)
		if got := r.requestActivities(t); len(got) != 0 {
			t.Fatalf("request_document_changed = %v", got)
		}
	})
	t.Run("問い", func(t *testing.T) {
		t.Parallel()
		r := sdrStart(t, sdrOwnDocument)
		r.finish(t, sfOut(ContractStateSucceeded, sfValid(1)))
		sd := r.detail(t, r.id).SpecDraft
		if sd.State != SpecDraftStateAwaitingOwner || sd.HoldReason == nil || *sd.HoldReason != SpecDraftHoldQuestion {
			t.Fatalf("spec_draft = %+v", sd)
		}
		if got := r.requestActivities(t); len(got) != 0 {
			t.Fatalf("request_document_changed = %v", got)
		}
	})
	t.Run("失敗", func(t *testing.T) {
		t.Parallel()
		r := sdrStart(t, sdrOwnDocument)
		r.finish(t, sfOut(ContractStateFailed, ""))
		if q := r.failed(t); strings.Contains(q, "要求の文書") {
			t.Fatalf("question = %q", q)
		}
		if got := r.requestActivities(t); len(got) != 0 {
			t.Fatalf("request_document_changed = %v", got)
		}
	})
}

// AC-601b2833: 実行中に要求の文書（種類 challenge・requirement）が変わると、その実行は失敗（保留 spec_failed）になり、
// 作業ログ request_document_changed が残る。成功の終わりでも、問いが残る終わりでも同じ。元には戻さない。
func TestFinishSpecDraft_ChangedRequestDocumentFailsTheRun(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mk     func(*testing.T, *sdsFixture) string
		kind   string
		change func(t *testing.T, r *sdrRun)
		out    ContractLaunchOutput
	}{
		"challenge": {sdrOwnDocument, "challenge", func(t *testing.T, r *sdrRun) {
			r.exec(t, `UPDATE request_document SET body = ?, fingerprint = ? WHERE challenge_id = ?`, sdrChangedDoc, sha256Hex(sdrChangedDoc), r.cid)
		}, sfOut(ContractStateSucceeded, "[]")},
		"challenge で問いが残る終わり": {sdrOwnDocument, "challenge", func(t *testing.T, r *sdrRun) {
			r.exec(t, `UPDATE request_document SET body = ?, fingerprint = ? WHERE challenge_id = ?`, sdrChangedDoc, sha256Hex(sdrChangedDoc), r.cid)
		}, sfOut(ContractStateSucceeded, sfValid(1))},
		"challenge で本文だけが変わる（保存したハッシュの欄は同じ）": {sdrOwnDocument, "challenge", func(t *testing.T, r *sdrRun) {
			r.exec(t, `UPDATE request_document SET body = ? WHERE challenge_id = ?`, sdrChangedDoc, r.cid)
		}, sfOut(ContractStateSucceeded, "[]")},
		"requirement": {sdrRequirementDocument, "requirement", func(t *testing.T, r *sdrRun) {
			r.exec(t, `UPDATE request_document SET body = ?, fingerprint = ? WHERE requirement_id IS NOT NULL`, sdrChangedDoc, sha256Hex(sdrChangedDoc))
		}, sfOut(ContractStateSucceeded, "[]")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := sdrStart(t, tc.mk)
			beforeSHA := sha256Hex(sdrBody)
			tc.change(t, r)
			r.finish(t, tc.out)
			q := r.failed(t)
			if !strings.Contains(q, "要求の文書が変わりました") || !strings.Contains(q, beforeSHA) || !strings.Contains(q, sha256Hex(sdrChangedDoc)) {
				t.Fatalf("question = %q", q)
			}
			if d := r.detail(t, r.id); d.SpecDraft.State == SpecDraftStateDone || d.SpecPath != nil {
				t.Fatalf("spec_draft = %+v spec_path = %v", d.SpecDraft, d.SpecPath)
			}
			acts := r.requestActivities(t)
			if len(acts) != 1 || acts[0]["kind"] != tc.kind || acts[0]["sha256"] != sha256Hex(sdrChangedDoc) {
				t.Fatalf("request_document_changed = %v", acts)
			}
			// 元に戻さない。
			if got := r.detail(t, r.id).RequestDocument; got == nil || got.Body != sdrChangedDoc {
				t.Fatalf("request_document = %+v, want the changed body kept", got)
			}
		})
	}
}

// 始める前のハッシュを読めないときは、変わったかを確かめられないので失敗にし、作業ログを残す。
func TestFinishSpecDraft_UnreadableRequestDocumentFingerprintFailsTheRun(t *testing.T) {
	t.Parallel()
	for name, breakIt := range map[string]func(t *testing.T, path string){
		"ファイルが無い": func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		},
		"形が違う": func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("challenge not-a-fingerprint\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := sdrStart(t, sdrOwnDocument)
			m, err := filepath.Glob(filepath.Join(r.s.workspace, ".flywheel", "runs", "*", requestDocumentBeforeFileName))
			if err != nil || len(m) != 1 {
				t.Fatalf("%s = %v %v", requestDocumentBeforeFileName, m, err)
			}
			breakIt(t, m[0])
			r.finish(t, sfOut(ContractStateSucceeded, "[]"))
			if q := r.failed(t); !strings.Contains(q, "要求の文書が変わっていないかを確かめられませんでした") {
				t.Fatalf("question = %q", q)
			}
			acts := r.requestActivities(t)
			if len(acts) != 1 || acts[0]["error"] == nil {
				t.Fatalf("request_document_changed = %v", acts)
			}
		})
	}
}

// AC-67e4bf92: 実行中に取り込みで課題の説明（種類 issue の要求の文書）が変わっても、request_document_changed は残らず、いまと同じ扱いになる。
func TestFinishSpecDraft_IngestionChangingTheIssueDocumentIsNotAChange(t *testing.T) {
	t.Parallel()
	r := sdrStart(t, sdrIngested)
	r.exec(t, `UPDATE challenge SET description = ? WHERE id = ?`, "上流で直した本文", r.cid)
	if got := r.detail(t, r.id).RequestDocument; got == nil || got.Kind != RequestDocumentKindIssue || got.Body != "上流で直した本文" {
		t.Fatalf("request_document = %+v", got)
	}
	r.finish(t, sfOut(ContractStateSucceeded, "[]"))
	r.requireRecord(t, r.id, SpecDraftStateDone, 1)
	if got := r.requestActivities(t); len(got) != 0 {
		t.Fatalf("request_document_changed = %v", got)
	}
}

// 要求の文書が無い課題は、いまと同じ扱いのまま（ハッシュの照合で失敗にしない）。
func TestFinishSpecDraft_WithoutARequestDocumentIsNotChecked(t *testing.T) {
	t.Parallel()
	r := sdrStart(t, sdrNone)
	r.finish(t, sfOut(ContractStateSucceeded, "[]"))
	r.requireRecord(t, r.id, SpecDraftStateDone, 1)
	if got := r.requestActivities(t); len(got) != 0 {
		t.Fatalf("request_document_changed = %v", got)
	}
}
