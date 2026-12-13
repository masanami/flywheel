package core

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// #1484: 題名＋本文のハッシュを持たない移行前からの対応は、既読の更新日時が観測と違う（読んだ後に更新があった）間、
// 題名・本文が変わったかを判別できないので、確認用の通知に格下げせず判断待ちに残す。

const legacyURL = "https://github.com/o/r/issues/1"

func legacyBinding(t *testing.T, s *Store, updatedAt, readUpdatedAt string) string {
	t.Helper()
	ch := mustCreateChallenge(t, s, "legacy")
	in := validBindingInput("o/r#1")
	in.UpstreamUpdatedAt = updatedAt
	in.ReadUpstreamUpdatedAt = readUpdatedAt
	if _, err := createSourceBindingForTest(s, ch.ID, time.Now(), in); err != nil {
		t.Fatal(err)
	}
	return ch.ID
}

func loadBindingForTest(t *testing.T, s *Store, id string) *sourceBinding {
	t.Helper()
	var sb *sourceBinding
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		var err error
		sb, err = loadSourceBindingByChallengeID(context.Background(), tx, mustParseChallengeID(t, id))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return sb
}

func discrepancyOf(t *testing.T, s *Store, id string) *Discrepancy {
	t.Helper()
	ov, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return findDiscrepancy(ov.Discrepancies, id)
}

func TestIngest_LegacyUnreadUpdate_FirstObservationStaysAwaitingJudgment(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	// 観測の更新日時（09:00）が既読（08:00）より新しい: 読んだ後に更新がある（題名・本文の変化かは不明）。
	id := legacyBinding(t, s, "2026-09-25T09:00:00Z", "2026-09-25T08:00:00Z")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {observedIssue("o/r#1", legacyURL, "題名", "本文", "carol", nil, nil, 0, "2026-09-25T09:00:00Z")},
	}}
	ingestObserved(t, s, up, src)

	sb := loadBindingForTest(t, s, id)
	if sb.ContentFingerprint == "" {
		t.Errorf("観測のハッシュは埋まる: %+v", sb)
	}
	if sb.ReadContentFingerprint != "" {
		t.Errorf("既読の更新日時が観測と違うので、既読のハッシュは埋めない: %q", sb.ReadContentFingerprint)
	}
	d := discrepancyOf(t, s, id)
	if d == nil || d.NotificationOnly() {
		t.Fatalf("読んだ後の更新がある移行前の対応 = %+v, want 判断待ち（通知に格下げしない）", d)
	}
	// 既読にすれば、既読のハッシュが埋まり、食い違いは消える。
	if _, err := s.MarkRead(context.Background(), ChannelCLI, id); err != nil {
		t.Fatal(err)
	}
	if sb := loadBindingForTest(t, s, id); sb.ReadContentFingerprint != sb.ContentFingerprint || sb.ContentFingerprint == "" {
		t.Errorf("既読にすると既読のハッシュが観測と同じ: %+v", sb)
	}
	if d := discrepancyOf(t, s, id); d != nil {
		t.Errorf("既読の後の食い違い = %+v, want なし", d)
	}
	// 既読の後の更新日時だけの変化は、通知になる。
	up.issues["o/r"][0] = observedIssue("o/r#1", legacyURL, "題名", "本文", "carol", nil, nil, 0, "2026-09-26T09:00:00Z")
	ingestObserved(t, s, up, src)
	if d := discrepancyOf(t, s, id); d == nil || !d.NotificationOnly() {
		t.Errorf("既読の後の更新日時だけの変化 = %+v, want 通知", d)
	}
}

func TestIngest_LegacyFirstObservationWithContentChangeInSameIngestIsNotMissed(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	// 既読と観測の更新日時は同じ（読み終えている）。この取り込みで更新日時と題名が一緒に変わる。
	id := legacyBinding(t, s, "2026-09-25T08:00:00Z", "2026-09-25T08:00:00Z")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {observedIssue("o/r#1", legacyURL, "題名を変えた", "本文", "carol", nil, nil, 0, "2026-09-26T08:00:00Z")},
	}}
	ingestObserved(t, s, up, src)
	if sb := loadBindingForTest(t, s, id); sb.ReadContentFingerprint != "" {
		t.Errorf("同じ取り込みで更新日時が動いたので、既読のハッシュは埋めない: %q", sb.ReadContentFingerprint)
	}
	if d := discrepancyOf(t, s, id); d == nil || d.NotificationOnly() {
		t.Fatalf("同じ取り込みで題名が変わった移行前の対応 = %+v, want 判断待ち", d)
	}
}

func TestIngest_LegacyFirstObservationFillsReadFingerprintOnlyWhenReadIsCurrent(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	id := legacyBinding(t, s, "2026-09-25T08:00:00Z", "2026-09-25T08:00:00Z")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {observedIssue("o/r#1", legacyURL, "題名", "本文", "carol", nil, nil, 0, "2026-09-25T08:00:00Z")},
	}}
	ingestObserved(t, s, up, src)
	sb := loadBindingForTest(t, s, id)
	if sb.ContentFingerprint == "" || sb.ReadContentFingerprint != sb.ContentFingerprint {
		t.Errorf("読み終えている対応は、両方のハッシュを埋める: %+v", sb)
	}
	if d := discrepancyOf(t, s, id); d != nil {
		t.Errorf("食い違い = %+v, want なし", d)
	}
}

func TestIngest_LegacyFirstObservationDoesNotOverwriteReadFingerprintSetByJ2(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	src := excludeOthersSource("s", []string{"o/r"}, []string{"masanami"})
	id := legacyBinding(t, s, "2026-09-25T08:00:00Z", "2026-09-25T08:00:00Z")
	// J2 の既読付け（取得した値のハッシュを既読に書く）の後、観測のハッシュはまだ無い。
	oldFP := ContentFingerprint("古い題名", "本文")
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE source_binding SET read_content_fingerprint = ? WHERE challenge_id = ?`, oldFP, mustParseChallengeID(t, id))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// 初めての観測で、題名が J2 の読んだ時点から変わっている（更新日時は同じでも埋め直さない）。
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{
		"o/r": {observedIssue("o/r#1", legacyURL, "新しい題名", "本文", "carol", nil, nil, 0, "2026-09-25T08:00:00Z")},
	}}
	ingestObserved(t, s, up, src)
	sb := loadBindingForTest(t, s, id)
	if sb.ReadContentFingerprint != oldFP {
		t.Errorf("J2 が付けた既読のハッシュを上書きしない: got %q, want %q", sb.ReadContentFingerprint, oldFP)
	}
	d := discrepancyOf(t, s, id)
	if d == nil || !kindsEqual(d.Kinds, []DiscrepancyKind{DiscrepancyKindUpstreamContentChanged}) {
		t.Errorf("J2 の既読の後に題名が変わった = %+v, want upstream_content_changed", d)
	}
}

// 単独では判断待ちに数えない理由（更新日時だけの変化・依存の循環）の組み合わせは、判断待ちに数えない。
func TestDiscrepancy_NotificationOnlyWithDependencyCycleCombination(t *testing.T) {
	t.Parallel()
	if !(Discrepancy{Kinds: []DiscrepancyKind{DiscrepancyKindUpstreamUpdated, DiscrepancyKindDependencyCycle}}).NotificationOnly() {
		t.Errorf("upstream_updated と dependency_cycle の組み合わせは通知だけ")
	}
	if (Discrepancy{Kinds: []DiscrepancyKind{DiscrepancyKindDependencyCycle}}).NotificationOnly() {
		t.Errorf("dependency_cycle だけは通知ではない（cycle_only で数えない）")
	}
	if (Discrepancy{Kinds: []DiscrepancyKind{DiscrepancyKindUpstreamCommented, DiscrepancyKindDependencyCycle}}).NotificationOnly() {
		t.Errorf("新しいコメントと循環の組み合わせは判断待ち")
	}
	// 判断待ちにしない要素は、課題の review_discrepancy に数えない（card.go の判定と同じ正本）。
	d := Discrepancy{ChallengeID: "C-1", Kinds: []DiscrepancyKind{DiscrepancyKindUpstreamUpdated, DiscrepancyKindDependencyCycle}}
	if d.CycleOnly() || !d.NotificationOnly() {
		t.Errorf("循環つきの通知 = cycle_only %v notification_only %v", d.CycleOnly(), d.NotificationOnly())
	}
}
