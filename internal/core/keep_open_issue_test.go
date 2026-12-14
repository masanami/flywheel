package core

// このファイルは、範囲が一部だけの課題（challenge.source_issue_scope が 'partial'）の、フローの開始へ入力 keep_open_issue を渡す
// 規則（docs/features/partial-source-issue-scope.md の節「core がフローへ渡す入力」「取り込み元の Issue と対応しない課題」
// 「足す前に書き出したワークスペースの定義」）を、実ストア・偽の契約のコマンドで確かめる。

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
)

// setScopeForTest は課題の source_issue_scope の列を書く（nil は NULL）。
func setScopeForTest(t *testing.T, s *Store, challengeID string, scope *string) {
	t.Helper()
	cid := mustChallengeInternalID(t, challengeID)
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		return setChallengeSourceIssueScope(context.Background(), tx, cid, scope)
	}); err != nil {
		t.Fatalf("set source_issue_scope: %v", err)
	}
}

// keepOpenIssueInputs はコマンドの `--input keep_open_issue=` の値の並び。
func keepOpenIssueInputs(cmd []string) []string {
	var out []string
	for i, a := range cmd {
		if v, ok := strings.CutPrefix(a, "keep_open_issue="); ok && i > 0 && cmd[i-1] == "--input" {
			out = append(out, v)
		}
	}
	return out
}

// keepOpenCase は、課題の取り込み元の対応（key。空は対応なし）と source_issue_scope（nil は NULL）の組と、渡すべき番号（空は渡さない）。
type keepOpenCase struct {
	name  string
	key   string
	scope *string
	want  string
}

// 渡さない 3 場面（whole・NULL／取り込み元の対応なし／取り込み元が別のリポジトリ）。
var keepOpenNotPassedCases = []keepOpenCase{
	{name: "whole", key: "o/r#1419", scope: strPtr(SourceIssueScopeWhole)},
	{name: "NULL", key: "o/r#1419"},
	{name: "取り込み元の対応が無い", scope: strPtr(SourceIssueScopePartial)},
	{name: "取り込み元が別のリポジトリ", key: "o/ledger#1419", scope: strPtr(SourceIssueScopePartial)},
}

func wantKeepOpen(t *testing.T, cmd []string, want string) {
	t.Helper()
	got := keepOpenIssueInputs(cmd)
	if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || got[0] != want) {
		t.Errorf("start = %q: keep_open_issue = %v, want %q", cmd, got, want)
	}
}

// AC-9abe5640: 'partial' で、取り込み元の Issue が PR を作るリポジトリのものなら、統合先を使わない 1 タスクの課題のタスクの開始に
// keep_open_issue が入る（issue の入力は取り込み元の番号のまま）。
// AC-1978e576・AC-fa2ecc3a・AC-ed8c0763: 'whole'・NULL・取り込み元の対応が無い・別のリポジトリのときは入らない。
func TestFlowLaunch_SingleTaskWithoutIntegrationKeepOpenIssue(t *testing.T) {
	t.Parallel()
	cases := append([]keepOpenCase{{name: "partial", key: "o/r#1419", scope: strPtr(SourceIssueScopePartial), want: "1419"}}, keepOpenNotPassedCases...)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFlowContractFixture(t, "")
			if c.key != "" {
				bindIssueForTest(t, f.s, f.cid, c.key)
			}
			setScopeForTest(t, f.s, f.cid, c.scope)
			if _, err := f.start(t); err != nil {
				t.Fatalf("start: %v", err)
			}
			if len(f.client.starts) != 1 {
				t.Fatalf("starts = %v, want one", f.client.starts)
			}
			cmd := f.client.starts[0]
			if !containsPair(cmd, "--input", "uses_integration=false") {
				t.Fatalf("start = %q, want a start without integration", cmd)
			}
			wantKeepOpen(t, cmd, c.want)
			if c.want != "" && !containsPair(cmd, "--input", "issue="+c.want) {
				t.Errorf("start = %q, want the issue input to stay %s", cmd, c.want)
			}
		})
	}
}

// AC-51a1a9a5（統合先を使う課題のタスクの開始のすべて）・AC-90b42162（反映の依頼の開始）: 'partial' で取り込み元の Issue が
// PR を作るリポジトリのものなら、2 タスクの課題のタスクの開始 2 件と反映の依頼の開始のすべてに keep_open_issue が入る。
// AC-1978e576・AC-fa2ecc3a・AC-ed8c0763: 渡さない場面では、どの開始にも入らない。
func TestFlowLaunch_IntegrationChallengeKeepOpenIssue(t *testing.T) {
	t.Parallel()
	cases := append([]keepOpenCase{{name: "partial", key: "o/r#1419", scope: strPtr(SourceIssueScopePartial), want: "1419"}}, keepOpenNotPassedCases...)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			shim := &flowShimClient{setup: func(f *contractFixture, id string) {
				if c.key != "" {
					bindIssueForTest(t, f.s, id, c.key)
				}
				setScopeForTest(t, f.s, id, c.scope)
			}}
			_, _, _, res, _ := runIntegrationCycleWith(t, []string{"met"}, shim)
			tickets, reflects := 0, 0
			for _, cmd := range shim.raw {
				if cmd[len(cmd)-1] == "merge-to-default" {
					reflects++
				} else {
					tickets++
				}
				wantKeepOpen(t, cmd, c.want)
			}
			if tickets != 2 || reflects != 1 {
				t.Fatalf("starts = %q, want 2 tickets and 1 reflect (end_reason %q)", shim.raw, res.Cycle.EndReason)
			}
		})
	}
}

// AC-90b42162: 反映の段（release）が始める反映の依頼も、'partial' で統合先を使う課題なら keep_open_issue を渡す。
// 'whole'・NULL では渡さず、統合先を使わない課題の反映の依頼（challenge_issue も渡さない）にも渡さない。
func TestReflect_ReleaseStageKeepOpenIssue(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		integ bool
		scope *string
		want  string
	}{
		{name: "partial・統合先を使う", integ: true, scope: strPtr(SourceIssueScopePartial), want: "1419"},
		{name: "whole・統合先を使う", integ: true, scope: strPtr(SourceIssueScopeWhole)},
		{name: "NULL・統合先を使う", integ: true},
		{name: "partial・統合先を使わない", scope: strPtr(SourceIssueScopePartial)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newReflFixture(t)
			f.s.SetFlowExecutable(flowTestExe)
			conn, err := parseConnectorsDeclaration([]byte(strings.Replace(flowOneRepoConnectorsJSON(""), `"clone", "paths": ["slot1"]`, `"worktree", "base": "wt", "count": 2`, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if err := conn.validate(); err != nil {
				t.Fatal(err)
			}
			f.conn = conn
			bindIssueForTest(t, f.s, formatChallengeID(f.cid), "o/r#1419")
			setScopeForTest(t, f.s, formatChallengeID(f.cid), c.scope)
			if c.integ {
				if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
					_, err := tx.Exec(`UPDATE challenge SET uses_integration = 1, integration_ref = 'integration/c-1' WHERE id = ?`, f.cid)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			f.started(t)
			if len(f.client.starts) != 1 {
				t.Fatalf("starts = %v, want one reflect", f.client.starts)
			}
			wantKeepOpen(t, f.client.starts[0], c.want)
		})
	}
}

// 値は、開始のコマンドを組み立てる時点の課題の列から読む（計画の作り直しの後は、新しい計画の値）。
// 1 回目の開始が失敗して委譲し直すまでの間に列が変わると、2 回目の開始のコマンドは新しい値に従う。
func TestFlowLaunch_KeepOpenIssueFollowsTheColumnAtStartTime(t *testing.T) {
	t.Parallel()
	f := newFlowContractFixture(t, "")
	bindIssueForTest(t, f.s, f.cid, "o/r#1419")
	setScopeForTest(t, f.s, f.cid, strPtr(SourceIssueScopePartial))
	f.client.startOut = failedContract()
	if _, err := f.start(t); err != nil {
		t.Fatalf("first start: %v", err)
	}
	f.answerOption(t, "redelegate", "もう一度")
	setScopeForTest(t, f.s, f.cid, strPtr(SourceIssueScopeWhole))
	f.client.startOut = contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.RunID = "ext-2" })
	if _, err := f.start(t); err != nil {
		t.Fatalf("second start: %v", err)
	}
	if len(f.client.starts) != 2 {
		t.Fatalf("starts = %q, want two", f.client.starts)
	}
	wantKeepOpen(t, f.client.starts[0], "1419")
	wantKeepOpen(t, f.client.starts[1], "")
}

// AC-bd660d5a: keep_open_issue の宣言が無い定義で flow start が契約の failed を返したとき（偽の契約の接続）、core は、
// ほかの理由で開始が failed を返したときと同じ記録を作る（同じ種類の保留・同じ選択肢・接続ツールの要約を含む問いの本文）。
func TestFlowLaunch_KeepOpenIssueStartFailedIsRecordedLikeAnyOtherStartFailure(t *testing.T) {
	t.Parallel()
	const undeclared = "定義 ticket が入力 keep_open_issue を宣言していない。定義に keep_open_issue を足す"
	const other = "品質ゲートが通らない"
	type recorded struct {
		stop, status string
		options      []string
		question     string
		cmd          []string
	}
	run := func(t *testing.T, scope *string, summary string) recorded {
		f := newFlowContractFixture(t, "")
		bindIssueForTest(t, f.s, f.cid, "o/r#1419")
		setScopeForTest(t, f.s, f.cid, scope)
		f.client.startOut = contractOut(ContractStateFailed, nil, func(st *ContractStatus) { st.Summary = summary })
		if _, err := f.start(t); err != nil {
			t.Fatalf("start: %v", err)
		}
		d := f.detail(t, f.cid)
		if len(d.Holds) != 1 || !d.Holds[0].Open() {
			t.Fatalf("holds = %+v, want one open hold", d.Holds)
		}
		var ids []string
		for _, o := range d.Holds[0].Options {
			ids = append(ids, o.ID)
		}
		return recorded{stop: lastHoldStopOf(t, f.s), status: string(d.Status), options: ids, question: d.Holds[0].Question, cmd: f.client.starts[0]}
	}
	partial := run(t, strPtr(SourceIssueScopePartial), undeclared)
	baseline := run(t, strPtr(SourceIssueScopeWhole), other)
	wantKeepOpen(t, partial.cmd, "1419")
	wantKeepOpen(t, baseline.cmd, "")
	if partial.stop != baseline.stop || partial.status != baseline.status || !slices.Equal(partial.options, baseline.options) {
		t.Errorf("record = %+v, want the same kind of hold as %+v", partial, baseline)
	}
	if !strings.Contains(partial.question, undeclared) {
		t.Errorf("question = %q, want it to quote the connector summary", partial.question)
	}
	if strings.ReplaceAll(partial.question, undeclared, "{summary}") != strings.ReplaceAll(baseline.question, other, "{summary}") {
		t.Errorf("question = %q, want the same body as %q apart from the summary", partial.question, baseline.question)
	}
}
