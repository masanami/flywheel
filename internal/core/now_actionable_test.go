package core

import (
	"context"
	"testing"
	"time"
)

// 「いま進められること」の整理（#1484）: 更新日時だけの変化と、題名・本文の変化・コメントを区別する。

func TestContentFingerprint_TitleAndBodyChangesDifferWhitespaceDoesNot(t *testing.T) {
	t.Parallel()
	base := ContentFingerprint("題名", "本文\n2行目")
	if got := ContentFingerprint("題名 ", "本文  \r\n2行目\n"); got != base {
		t.Errorf("末尾の空白・改行コードだけの違い: %q, want %q", got, base)
	}
	if ContentFingerprint("別の題名", "本文\n2行目") == base {
		t.Errorf("題名の変化がハッシュに出ない")
	}
	if ContentFingerprint("題名", "本文を変えた") == base {
		t.Errorf("本文の変化がハッシュに出ない")
	}
}

func TestUnreadKinds_UpdatedAtOnlyIsNotificationNotContentOrComment(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                   string
		comments, readComments int
		updated, readUpdated   string
		content, readContent   string
		want                   []DiscrepancyKind
	}{
		{"更新日時だけ", 1, 1, "b", "a", "c1:x", "c1:x", []DiscrepancyKind{DiscrepancyKindUpstreamUpdated}},
		{"題名・本文が変わった", 1, 1, "b", "a", "c1:y", "c1:x", []DiscrepancyKind{DiscrepancyKindUpstreamContentChanged}},
		{"新しいコメント", 2, 1, "b", "a", "c1:x", "c1:x", []DiscrepancyKind{DiscrepancyKindUpstreamCommented}},
		{"コメントと本文の両方", 2, 1, "b", "a", "c1:y", "c1:x", []DiscrepancyKind{DiscrepancyKindUpstreamCommented, DiscrepancyKindUpstreamContentChanged}},
		{"ハッシュが未観測なら更新日時だけとして扱う", 1, 1, "b", "a", "", "", []DiscrepancyKind{DiscrepancyKindUpstreamUpdated}},
		{"何も変わらない", 1, 1, "a", "a", "c1:x", "c1:x", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := unreadKinds(tc.comments, tc.readComments, tc.updated, tc.readUpdated, tc.content, tc.readContent)
			if !kindsEqual(got, tc.want) {
				t.Errorf("unreadKinds = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDiscrepancy_NotificationOnlyIsJustUpstreamUpdated(t *testing.T) {
	t.Parallel()
	if !(Discrepancy{Kinds: []DiscrepancyKind{DiscrepancyKindUpstreamUpdated}}).NotificationOnly() {
		t.Errorf("upstream_updated だけは通知")
	}
	for _, k := range []DiscrepancyKind{DiscrepancyKindUpstreamContentChanged, DiscrepancyKindUpstreamCommented, DiscrepancyKindUpstreamClosed, DiscrepancyKindMergedUnapproved} {
		if (Discrepancy{Kinds: []DiscrepancyKind{DiscrepancyKindUpstreamUpdated, k}}).NotificationOnly() {
			t.Errorf("%s を含む要素は通知だけではない", k)
		}
	}
	if (Discrepancy{}).NotificationOnly() {
		t.Errorf("種類の無い要素は通知ではない")
	}
}

func ingestObserved(t *testing.T, s *Store, up *fakeUpstream, src SourceEntry) {
	t.Helper()
	runIngestForTest(t, s, []SourceEntry{src}, up)
}

func TestIngest_ContentChange_TitleOnlyIsContentChangedAndUpdatedAtOnlyIsNotification(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	const url = "https://github.com/o/r/issues/1"
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {observedIssue("o/r#1", url, "題名", "本文", "carol", nil, nil, 0, "2026-09-25T08:00:00Z")},
	}}
	created := findIngestItem(runIngestForTest(t, s, []SourceEntry{src}, up), "o/r#1")
	if created == nil || created.Result != IngestOutcomeCreated {
		t.Fatalf("first ingest = %+v, want created", created)
	}
	ctx := context.Background()
	disc := func() *Discrepancy {
		ov, err := s.GetOverviewFor(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		return findDiscrepancy(ov.Discrepancies, created.ChallengeID)
	}
	if d := disc(); d != nil {
		t.Fatalf("作成直後に食い違い = %+v、want なし", d)
	}

	// 更新日時だけが変わる: 通知（upstream_updated だけ）。
	up.issues["o/r"][0] = observedIssue("o/r#1", url, "題名", "本文", "carol", nil, nil, 0, "2026-09-26T08:00:00Z")
	ingestObserved(t, s, up, src)
	d := disc()
	if d == nil || !kindsEqual(d.Kinds, []DiscrepancyKind{DiscrepancyKindUpstreamUpdated}) || !d.NotificationOnly() {
		t.Fatalf("更新日時だけの変化 = %+v, want upstream_updated だけ（通知）", d)
	}
	// 題名だけが変わる（本文のハッシュは同じ）: 題名・本文の変化。
	up.issues["o/r"][0] = observedIssue("o/r#1", url, "新しい題名", "本文", "carol", nil, nil, 0, "2026-09-27T08:00:00Z")
	ingestObserved(t, s, up, src)
	d = disc()
	if d == nil || !kindsEqual(d.Kinds, []DiscrepancyKind{DiscrepancyKindUpstreamContentChanged}) || d.NotificationOnly() {
		t.Fatalf("題名の変化 = %+v, want upstream_content_changed だけ", d)
	}

	// 既読にすると消える。
	if _, err := s.MarkRead(ctx, ChannelCLI, created.ChallengeID); err != nil {
		t.Fatal(err)
	}
	if d := disc(); d != nil {
		t.Fatalf("mark-read の後に食い違い = %+v, want なし", d)
	}
	// 既読の後の、更新日時だけの変化は再び通知になる。
	up.issues["o/r"][0] = observedIssue("o/r#1", url, "新しい題名", "本文", "carol", nil, nil, 0, "2026-09-28T08:00:00Z")
	ingestObserved(t, s, up, src)
	if d := disc(); d == nil || !d.NotificationOnly() {
		t.Fatalf("既読の後の更新日時だけの変化 = %+v, want 通知", d)
	}
}

func TestIngest_LegacyBindingWithoutContentFingerprint_FirstObservationIsNotAChange(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	const url = "https://github.com/o/r/issues/1"
	ch := mustCreateChallenge(t, s, "legacy")
	in := validBindingInput("o/r#1")
	in.UpstreamUpdatedAt = "2026-09-25T08:00:00Z"
	in.ReadUpstreamUpdatedAt = "2026-09-25T08:00:00Z"
	// ContentFingerprint を持たない既存の対応（0053 より前に作られたもの）。
	if _, err := createSourceBindingForTest(s, ch.ID, time.Now(), in); err != nil {
		t.Fatal(err)
	}
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {observedIssue("o/r#1", url, "題名", "本文", "carol", nil, nil, 0, "2026-09-25T08:00:00Z")},
	}}
	ingestObserved(t, s, up, src)
	ov, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := findDiscrepancy(ov.Discrepancies, ch.ID); d != nil {
		t.Fatalf("初めてハッシュを観測した対応 = %+v, want 食い違いなし", d)
	}
	// 次に題名が変われば、題名・本文の変化として出る。
	up.issues["o/r"][0] = observedIssue("o/r#1", url, "題名を変えた", "本文", "carol", nil, nil, 0, "2026-09-26T08:00:00Z")
	ingestObserved(t, s, up, src)
	ov, err = s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	d := findDiscrepancy(ov.Discrepancies, ch.ID)
	if d == nil || !kindsEqual(d.Kinds, []DiscrepancyKind{DiscrepancyKindUpstreamContentChanged}) {
		t.Fatalf("題名の変化 = %+v, want upstream_content_changed", d)
	}
}

func TestOverview_PendingRelease_ApprovableOnlyWhenCompletionIsReadyAndNotMergedUnapproved(t *testing.T) {
	t.Parallel()
	f := newHeadFixture(t) // 課題は完了確認待ち。relA・relB は承認待ちの release
	ctx := context.Background()
	find := func(ops []IrreversibleOperation, id string) IrreversibleOperation {
		for _, o := range ops {
			if o.ID == id {
				return o
			}
		}
		t.Fatalf("operation %s がない", id)
		return IrreversibleOperation{}
	}
	ov, err := f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if o := find(ov.NeedsHumanOperations, f.relA.ID); !o.Approvable() || o.ApprovalBlockedReason != "" {
		t.Errorf("完了確認待ちの release = %+v, want 承認できる", o)
	}

	// 完了確認の前（検証中）に戻すと、承認できない。
	cid := mustParseChallengeID(t, f.c.ID)
	setChallengeStatus(t, f.s, cid, StatusVerifying)
	ov, err = f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if o := find(ov.NeedsHumanOperations, f.relA.ID); o.Approvable() || o.ApprovalBlockedReason != ApprovalBlockedBeforeCompletion {
		t.Errorf("検証中の release = %+v, want before_completion", o)
	}
	// 完了した課題の、保留した release は承認できる（完了確認で本番反映を保留した後に承認する）。
	setChallengeStatus(t, f.s, cid, StatusDone)
	ov, err = f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if o := find(ov.NeedsHumanOperations, f.relA.ID); !o.Approvable() {
		t.Errorf("完了した課題の release = %+v, want 承認できる", o)
	}
	setChallengeStatus(t, f.s, cid, StatusAwaitingCompletionApproval)

	// 承認なしで反映された後の承認待ちは、承認し直せない。
	f.revokeAsMergedUnapproved(t, f.relA)
	ov, err = f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	o := find(ov.NeedsHumanOperations, f.relA.ID)
	if o.Approvable() || o.ApprovalBlockedReason != ApprovalBlockedMergedUnapproved {
		t.Errorf("merged_unapproved の release = %+v, want merged_unapproved", o)
	}
	// 同じ判定が承認の事前確認でも拒否される（承認の条件は変えていない）。
	_, err = f.s.PrepareOperationApproval(ctx, f.relA.ID)
	assertReapprovalForbidden(t, err)
	// 承認できない操作は、課題の「承認する」操作（approve_operation）に数えない。
	cs, err := f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	card := deriveCard(*f.c, cs, nil, nil, time.Now(), time.Minute)
	hasApprove := false
	for _, a := range card.NextHumanActions {
		hasApprove = hasApprove || a == CardActionApproveOperation
	}
	if !hasApprove {
		t.Errorf("承認できる release が残るので approve_operation が出る: %v", card.NextHumanActions)
	}
	f.revokeAsMergedUnapproved(t, f.relB)
	cs, err = f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	card = deriveCard(*f.c, cs, nil, nil, time.Now(), time.Minute)
	for _, a := range card.NextHumanActions {
		if a == CardActionApproveOperation {
			t.Errorf("承認できる操作が無いのに approve_operation が出る: %v", card.NextHumanActions)
		}
	}
	if o2 := find(ov.NeedsHumanOperations, f.relB.ID); !o2.Approvable() {
		t.Errorf("もう一方の release = %+v, want 承認できる", o2)
	}
}
