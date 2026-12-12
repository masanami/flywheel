package core

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"
)

// このファイルは docs/features/request-document.md §判断点の入力（core）を、実ストアで動かした判断の呼び出しの入力
// （JudgmentLaunchInput.Sections）で確かめる。試験の名前の AC-xxxx は仕様の受入基準の識別子。

const (
	rdOwnBody         = "# 通知をまとめる\n\nOWN-BODY-MARKER 決まったこと: 通知は 1 日 1 通にまとめる。\n"
	rdRequirementBody = "REQUIREMENT-BODY-MARKER 要求の記録の本文\n  2 行目\n"
	rdIssueBody       = "ISSUE-BODY-MARKER 取り込んだ Issue の本文"
)

// capturingInvoker は呼ばれた判断の入力の区画を記録する。
type capturingInvoker struct {
	inner *fakeJudgmentInvoker
	mu    sync.Mutex
	got   []JudgmentDataSection
}

func newCapturingInvoker(output []byte) *capturingInvoker {
	c := &capturingInvoker{inner: succeededInvoker(output)}
	c.inner.onInvoke = func(in JudgmentLaunchInput) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.got = in.Sections
	}
	return c
}

func (c *capturingInvoker) Available(ctx context.Context) error { return c.inner.Available(ctx) }

func (c *capturingInvoker) InvokeJudgment(ctx context.Context, in JudgmentLaunchInput) (JudgmentLaunchOutput, error) {
	return c.inner.InvokeJudgment(ctx, in)
}

func (c *capturingInvoker) sections() []JudgmentDataSection {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.got
}

// rdCase は判断点の入力へ載せる、要求の文書の 4 つの出どころ（と、無い課題）。
type rdCase struct {
	name string
	// make は課題を作り（J2 では分類まで済ませ）、課題の ID と、取り込み元の対応を持つか返す。
	make func(t *testing.T, s *Store, classify func(id string)) (id string)
	// wantBody が空でなければ、区画に本文の全文が入る。空なら本文は入らない。
	wantBody string
	// wantSection が false なら、区画を作らない。
	wantSection bool
	// wantLines は区画に含まれる文字列（種類・出どころ）。
	wantLines []string
}

func rdCases() []rdCase {
	return []rdCase{
		{
			// AC-ffe2df5a・AC-ce729e43
			name: "own", wantSection: true, wantBody: rdOwnBody, wantLines: []string{"(challenge)"},
			make: func(t *testing.T, s *Store, classify func(string)) string {
				p := writeRequestFile(t, s.Workspace(), "own.md", rdOwnBody)
				ch, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "own", Description: "DESC-OWN", RequestFile: &p})
				if err != nil {
					t.Fatal(err)
				}
				classify(ch.ID)
				return ch.ID
			},
		},
		{
			// AC-5b189bf2・AC-3d771738
			name: "requirement", wantSection: true, wantBody: rdRequirementBody, wantLines: []string{"(requirement)", "RQ-1"},
			make: func(t *testing.T, s *Store, classify func(string)) string {
				p := writeRequestFile(t, s.Workspace(), "req.md", rdRequirementBody)
				r, err := s.CreateRequirement(context.Background(), ChannelCLI, CreateRequirementInput{Title: "r", RequestFile: &p})
				if err != nil {
					t.Fatal(err)
				}
				ch, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "slice", Description: "DESC-SLICE", Requirement: &r.ID})
				if err != nil {
					t.Fatal(err)
				}
				classify(ch.ID)
				return ch.ID
			},
		},
		{
			// AC-495e50e7・AC-e77b348f: 課題自身の取り込み元の Issue の本文（解決の 4）。種類と外部キーは入り、本文は入らない。
			name: "issue", wantSection: true, wantBody: "", wantLines: []string{"(issue)", "o/r#7"},
			make: func(t *testing.T, s *Store, classify func(string)) string {
				ch, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "ingested", Description: rdIssueBody})
				if err != nil {
					t.Fatal(err)
				}
				classify(ch.ID)
				bindRequestIssueForTest(t, s, ch.ID, "o/r#7")
				return ch.ID
			},
		},
		{
			// AC-6eba5087・AC-a70e46b6
			name: "none", wantSection: false,
			make: func(t *testing.T, s *Store, classify func(string)) string {
				ch, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "plain", Description: "DESC-PLAIN"})
				if err != nil {
					t.Fatal(err)
				}
				classify(ch.ID)
				return ch.ID
			},
		},
	}
}

func bindRequestIssueForTest(t *testing.T, s *Store, id, externalKey string) {
	t.Helper()
	cid := mustChallengeInternalID(t, id)
	err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := insertSourceBinding(context.Background(), tx, time.Now(), cid, createSourceBindingInput{
			SourceID: "src", ExternalKey: externalKey, URL: "https://github.com/o/r/issues/7",
			Fingerprint: "1:abc", UpstreamState: upstreamState("open"), PolicyState: policyState("in_policy"),
		})
		return err
	})
	if err != nil {
		t.Fatalf("insertSourceBinding: %v", err)
	}
}

// requireRequestDocumentSection は、入力の区画に区画「要求の文書」が rc のとおりにあること（無いこと）を確かめる。
func requireRequestDocumentSection(t *testing.T, rc rdCase, secs []JudgmentDataSection, bodyElsewhere string) {
	t.Helper()
	sec, ok := sectionByLabel(secs, requestDocumentSectionLabel)
	if ok != rc.wantSection {
		t.Fatalf("section %q present = %v, want %v\n%s", requestDocumentSectionLabel, ok, rc.wantSection, sectionsText(secs))
	}
	if !ok {
		return
	}
	for _, w := range rc.wantLines {
		if !strings.Contains(sec.Content, w) {
			t.Errorf("section lacks %q:\n%s", w, sec.Content)
		}
	}
	if rc.wantBody != "" {
		if !strings.Contains(sec.Content, "本文:\n"+rc.wantBody) {
			t.Errorf("section lacks the full body %q:\n%s", rc.wantBody, sec.Content)
		}
		return
	}
	// 解決の 4: 本文を重ねない。本文のある場所だけを書く。
	if strings.Contains(sec.Content, rdIssueBody) {
		t.Errorf("section repeats the issue body:\n%s", sec.Content)
	}
	if !strings.Contains(sec.Content, bodyElsewhere) {
		t.Errorf("section lacks the pointer %q:\n%s", bodyElsewhere, sec.Content)
	}
}

// requestDocumentSnapshot は課題の要求の文書の本文・ハッシュ・種類。
func requestDocumentSnapshot(t *testing.T, s *Store, id string) (body, sha, kind string, present bool) {
	t.Helper()
	d, err := s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.RequestDocument == nil {
		return "", "", "", false
	}
	return d.RequestDocument.Body, d.RequestDocument.SHA256, string(d.RequestDocument.Kind), true
}

// AC-ffe2df5a・AC-5b189bf2・AC-495e50e7・AC-6eba5087・AC-5b0c75b7: 分類の判断点の入力の区画「要求の文書」。実行の前後で本文とハッシュは変わらない。
// 課題を書き換えない判定（not_mine）と、課題を分類済みへ書き換える判定（mine）の両方で確かめる。
func TestClassifyAutoJ1_RequestDocumentSection(t *testing.T) {
	t.Parallel()
	outputs := []struct {
		name       string
		raw        j1RawOutput
		wantStatus Status
	}{
		{"not_mine", j1RawOutput{Verdict: "not_mine", Reason: "r"}, StatusUnclassified},
		{"mine", j1RawOutput{Verdict: "mine", FitsOneSlice: boolPtr(true), Priority: strPtr("P1"), Reason: "r", Headline: strPtr("h"), Context: strPtr("c")}, StatusClassified},
	}
	for _, rc := range rdCases() {
		for _, out := range outputs {
			t.Run(rc.name+"/"+out.name, func(t *testing.T) {
				t.Parallel()
				s, _ := newWorkspaceStore(t)
				decl := newAgentDeclForJ1Test(t, s, "POS")
				id := rc.make(t, s, func(string) {})
				b0, h0, k0, p0 := requestDocumentSnapshot(t, s, id)

				inv := newCapturingInvoker(j1Output(t, out.raw))
				res, err := s.ClassifyAutoJ1(context.Background(), J1AutoInput{ChallengeID: &id, AgentDecl: decl, Invoker: inv, CycleID: beginJ1Cycle(t, s, 300)})
				if err != nil {
					t.Fatalf("ClassifyAutoJ1: %v", err)
				}
				// 判断点が呼ばれ、期待した結果になった（none の課題でも呼ばれたことを入力の区画で確かめる）。
				secs := inv.sections()
				if len(secs) == 0 || len(res.Items) != 1 || len(res.NotStarted) != 0 || res.Items[0].Result != RunResultSucceeded || res.Items[0].Outcome != out.name {
					t.Fatalf("J1 did not run as expected: sections=%d result=%+v", len(secs), res)
				}
				if got := showDetail(t, s, id).Status; got != out.wantStatus {
					t.Errorf("status = %s, want %s", got, out.wantStatus)
				}
				requireRequestDocumentSection(t, rc, secs, "区画「課題」の説明")
				if rc.wantSection {
					// 区画「課題」の次、区画「ポジション定義」の前に置く。
					if secs[0].Label != "課題" || secs[1].Label != requestDocumentSectionLabel {
						t.Errorf("section order = %q, %q, want 課題 then 要求の文書", secs[0].Label, secs[1].Label)
					}
				}
				b1, h1, k1, p1 := requestDocumentSnapshot(t, s, id)
				if b0 != b1 || h0 != h1 || k0 != k1 || p0 != p1 {
					t.Errorf("request document changed by J1: (%q, %s, %s, %v) -> (%q, %s, %s, %v)", b0, h0, k0, p0, b1, h1, k1, p1)
				}
			})
		}
	}
}

// AC-ce729e43・AC-3d771738・AC-e77b348f・AC-a70e46b6・AC-5b0c75b7: 計画を作る判断点の入力の区画「要求の文書」。実行の前後で本文とハッシュは変わらない。
func TestPlanAutoJ2_RequestDocumentSection(t *testing.T) {
	t.Parallel()
	for _, rc := range rdCases() {
		t.Run(rc.name, func(t *testing.T) {
			t.Parallel()
			f := newJ2Fixture(t)
			// 本文の書き出し先のワークスペースは、フィクスチャのストアのもの。
			id := rc.make(t, f.s, func(id string) {
				if _, err := f.s.ClassifyChallenge(context.Background(), ChannelCLI, id, ClassifyInput{Priority: "P2"}); err != nil {
					t.Fatalf("ClassifyChallenge: %v", err)
				}
			})
			hasSource := rc.name == "issue"
			if hasSource {
				// 上流の偽に、同じ外部キーの Issue のスレッドを置く（取り込み元の対応は make が付けた）。
				th := simpleThread(rdIssueBody)
				th.Issue.ExternalKey, th.Issue.Repo, th.Issue.Number, th.Issue.State = "o/r#7", "o", 7, "open"
				f.upstream.threads["o/r#7"] = th
			}
			b0, h0, k0, p0 := requestDocumentSnapshot(t, f.s, id)

			inv := newCapturingInvoker(j2OutputFor(hasSource, nil))
			res, err := f.s.PlanAutoJ2(context.Background(), f.input(inv, f.beginCycle(t, 300), &id))
			if err != nil {
				t.Fatalf("PlanAutoJ2: %v", err)
			}
			// 判断点が呼ばれ、計画が登録された（none の課題でも呼ばれたことを入力の区画で確かめる）。
			secs := inv.sections()
			if len(secs) == 0 || len(res.Items) != 1 || len(res.NotStarted) != 0 || res.Items[0].Result != RunResultSucceeded || res.Items[0].Outcome != "plan" {
				t.Fatalf("J2 did not run as expected: sections=%d result=%+v", len(secs), res)
			}
			requireRequestDocumentSection(t, rc, secs, "区画「"+labelUpstreamIssue+"」")
			if rc.wantSection {
				if secs[0].Label != labelChallenge || secs[1].Label != requestDocumentSectionLabel {
					t.Errorf("section order = %q, %q, want 課題 then 要求の文書", secs[0].Label, secs[1].Label)
				}
			}
			if rc.name == "issue" {
				// 本文は、取り込み元の Issue の本文の区画にある。
				up, ok := sectionByLabel(secs, labelUpstreamIssue)
				if !ok || !strings.Contains(up.Content, rdIssueBody) {
					t.Errorf("the upstream issue section lacks the body: %+v", up)
				}
			}
			b1, h1, k1, p1 := requestDocumentSnapshot(t, f.s, id)
			if b0 != b1 || h0 != h1 || k0 != k1 || p0 != p1 {
				t.Errorf("request document changed by J2: (%q, %s, %s, %v) -> (%q, %s, %s, %v)", b0, h0, k0, p0, b1, h1, k1, p1)
			}
		})
	}
}

// 解決の 3（元の Issue を出どころにする要求の記録）は、本文が区画「課題」にも取り込み元の Issue の本文の区画にも無い
// （元の課題の説明）ので、本文の全文を入れる。
func TestJudgmentRequestDocumentSection_IssueRequirementKeepsTheBody(t *testing.T) {
	t.Parallel()
	doc := &RequestDocument{Body: rdIssueBody, Kind: RequestDocumentKindIssue}
	rid, key, url := "RQ-1", "o/r#1", "https://github.com/o/r/issues/1"
	doc.RequirementID, doc.ExternalKey, doc.URL = &rid, &key, &url
	got := formatJudgmentRequestDocumentSection(doc, "ELSEWHERE")
	for _, w := range []string{"RQ-1", "o/r#1", "https://github.com/o/r/issues/1", "本文:\n" + rdIssueBody} {
		if !strings.Contains(got, w) {
			t.Errorf("section lacks %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "ELSEWHERE") {
		t.Errorf("section points elsewhere for a body it has:\n%s", got)
	}
}
