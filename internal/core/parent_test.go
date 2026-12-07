package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
)

// docs/features/ui-relation-graph.md §親子（core）。

// parentRows は challenge_parent の行を 子 → 親 の写しで返す。
func parentRows(t *testing.T, s *Store) map[int64]int64 {
	t.Helper()
	out := map[int64]int64{}
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT challenge_id, parent_id FROM challenge_parent ORDER BY challenge_id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c, p int64
			if err := rows.Scan(&c, &p); err != nil {
				return err
			}
			out[c] = p
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("read parents: %v", err)
	}
	return out
}

func lastParentActivity(t *testing.T, s *Store, id string) Activity {
	t.Helper()
	acts := depActivities(t, s, id)
	if len(acts) == 0 {
		t.Fatalf("no activities for %s", id)
	}
	return acts[len(acts)-1]
}

// 取り込みが親子を付ける・付け替える・外すとき、作業ログの前後の値に親の課題の ID が入る。
func TestIngest_ParentActivitiesRecordBeforeAndAfter(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{"o/r": {subIssue("o/r#1", ""), subIssue("o/r#2", ""), subIssue("o/r#3", "o/r#1")}}}
	runIngestForTest(t, s, parentTestSource("o/r"), up)
	type parentRef struct {
		ParentID string `json:"parent_id"`
	}
	decode := func(raw json.RawMessage) parentRef {
		t.Helper()
		var r parentRef
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		return r
	}
	last := lastParentActivity(t, s, "C-3")
	if last.Entity != "challenge" || last.Action != ActivityActionParentSet || decode(last.After).ParentID != "C-1" {
		t.Fatalf("set activity = %+v", last)
	}

	up.issues["o/r"] = []UpstreamIssue{subIssue("o/r#1", ""), subIssue("o/r#2", ""), subIssue("o/r#3", "o/r#2")}
	runIngestForTest(t, s, parentTestSource("o/r"), up)
	last = lastParentActivity(t, s, "C-3")
	if last.Action != ActivityActionParentSet || decode(last.Before).ParentID != "C-1" || decode(last.After).ParentID != "C-2" {
		t.Fatalf("reparent activity = %+v (before %s, after %s)", last, last.Before, last.After)
	}

	up.issues["o/r"] = []UpstreamIssue{subIssue("o/r#1", ""), subIssue("o/r#2", ""), subIssue("o/r#3", "")}
	runIngestForTest(t, s, parentTestSource("o/r"), up)
	last = lastParentActivity(t, s, "C-3")
	if last.Action != ActivityActionParentClear || decode(last.Before).ParentID != "C-2" {
		t.Fatalf("clear activity = %+v (before %s)", last, last.Before)
	}
}

// 自分自身を親に持つ Issue は、親を付けずに取り込みを続ける。
func TestIngest_SelfParentIsNotRecorded(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{"o/r": {subIssue("o/r#1", "o/r#1"), subIssue("o/r#2", "o/r#1")}}}
	runIngestForTest(t, s, parentTestSource("o/r"), up)
	if got := parentRows(t, s); !reflect.DeepEqual(got, map[int64]int64{2: 1}) {
		t.Errorf("parents = %v, want only C-2 under C-1", got)
	}
}

// 親子は表示にだけ使い、完了した課題にも付け替えできる（状態機械・依存の評価に使わない）。
func TestIngest_ReparentsADoneChallenge(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{"o/r": {subIssue("o/r#1", ""), subIssue("o/r#2", "")}}}
	runIngestForTest(t, s, parentTestSource("o/r"), up)
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET status = 'done' WHERE id = 2`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	up.issues["o/r"] = []UpstreamIssue{subIssue("o/r#1", ""), subIssue("o/r#2", "o/r#1")}
	runIngestForTest(t, s, parentTestSource("o/r"), up)
	if got := parentRows(t, s); !reflect.DeepEqual(got, map[int64]int64{2: 1}) {
		t.Errorf("parents = %v, want C-2 under C-1 although C-2 is done", got)
	}
}

// 親子は書き出しと再構築で保たれる（ui-relation-graph.md 受入基準）。
func TestParent_SurvivesExportAndImport(t *testing.T) {
	t.Parallel()
	src := newStoreForTest(t)
	fixedActor(t, "alice")
	ctx := context.Background()
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{"o/r": {subIssue("o/r#1", ""), subIssue("o/r#2", "o/r#1"), subIssue("o/r#3", "o/r#2")}}}
	runIngestForTest(t, src, parentTestSource("o/r"), up)
	data, _, err := src.Export(ctx)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	dst, _ := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if got := parentRows(t, dst); !reflect.DeepEqual(got, map[int64]int64{2: 1, 3: 2}) {
		t.Errorf("parents after import = %v", got)
	}
}
