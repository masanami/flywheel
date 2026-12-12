package assets_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// システムの ticket 系の、統合ブランチへ入れる道: 確かめるステップ（merge-review・llm）と、入れるステップ
// （merge・pull-request の land）に分かれる。

func TestTicketFlowsLandIntoTheIntegrationBranchByAMachineStep(t *testing.T) {
	for _, id := range ticketFlows {
		t.Run(id, func(t *testing.T) {
			wf := parseEmbedded(t, id)
			for _, s := range wf.Steps {
				if s.AllowPRMergeSet {
					t.Errorf("step %s writes allow_pr_merge", s.ID)
				}
			}
			m := wf.Step("merge")
			if m == nil || m.Kind != "pull-request" || m.Action != workflow.PRActionLand {
				t.Fatalf("merge = %+v, want pull-request land", m)
			}
			with := map[string]string{}
			for _, b := range m.With {
				if b.Value.Ref != nil {
					with[b.Name] = b.Value.Ref.Raw
				} else if v, ok := b.Value.Literal.(bool); ok && v {
					with[b.Name] = "true"
				}
			}
			for k, v := range map[string]string{"pr": "$steps.publish.pr_number", "base": "$steps.resolve.base",
				"approved_ref": "$steps.merge-review.reviewed_head", "forbid_default_base": "true"} {
				if with[k] != v {
					t.Errorf("merge with %s = %q, want %q", k, with[k], v)
				}
			}
			assertTransitions(t, wf, "merge", map[string]string{
				"landed": "step:cleanup", "behind": "step:merge-sync",
				"mismatch": "gate:review-human detail=$steps.merge.detail", "blocked": "gate:review-human detail=$steps.merge.detail",
				"closed": "fail:pr_closed", "merged_other": "fail:merged_unapproved",
				"base_changed": "fail:pr_base_changed", "not_confirmed": "fail:merge_not_confirmed",
			})

			r := wf.Step("merge-review")
			if r == nil || r.Kind != "llm" {
				t.Fatalf("merge-review = %+v, want an llm step", r)
			}
			prompt, engine := "prompts/ticket-merge-review.md", "claude"
			if strings.Contains(id, "codex") {
				prompt, engine = "prompts/codex-ticket-merge-review.md", "codex"
			}
			if r.Prompt != prompt || r.Provider() != engine || r.Output != "schemas/merge-review-result.json" {
				t.Errorf("merge-review prompt %s engine %s output %s", r.Prompt, r.Provider(), r.Output)
			}
			if r.Model != "main" || r.Effort != "main" {
				t.Errorf("merge-review model %q effort %q, want main", r.Model, r.Effort)
			}
			if got := bindingText(r.With); got != "pr=$steps.publish.pr_number,base=$steps.resolve.base" {
				t.Errorf("merge-review with = %s", got)
			}
			assertTransitions(t, wf, "merge-review", map[string]string{
				"approve": "step:merge", "blocked": "gate:review-human detail=$steps.merge-review.summary",
			})
			assertTransitions(t, wf, "merge-route", map[string]string{"integration": "step:merge-review", "default": "step:human-merge"})

			// レビュー待ちからの道は ready → merge-route のまま。入れ終えるかレビュー待ちへ戻るまで、runner が落ちたら失敗で終える。
			ready := wf.Step("review").OnFor("ready")
			if ready == nil || ready.Target != "merge-route" || ready.Interrupted != "interrupted_after_land" {
				t.Errorf("review.ready = %+v, want goto merge-route with interrupted_after_land", ready)
			}
		})
	}
}

// merge-sync 系は land-sync 系と同じ action・指示文・上限で、expect_head だけ merge の先頭を受ける。
func TestMergeSyncStepsMirrorTheLandSyncSteps(t *testing.T) {
	for _, id := range ticketFlows {
		t.Run(id, func(t *testing.T) {
			wf := parseEmbedded(t, id)
			sync, resolve, push := wf.Step("merge-sync"), wf.Step("merge-sync-resolve"), wf.Step("merge-push")
			if sync == nil || resolve == nil || push == nil {
				t.Fatal("merge-sync, merge-sync-resolve or merge-push is missing")
			}
			for _, p := range [][2]*workflow.Step{{sync, wf.Step("land-sync")}, {push, wf.Step("land-push")}} {
				if p[0].Kind != p[1].Kind || p[0].Action != p[1].Action {
					t.Errorf("%s is %s %s, %s is %s %s", p[0].ID, p[0].Kind, p[0].Action, p[1].ID, p[1].Kind, p[1].Action)
				}
			}
			if got := bindingText(sync.With); got != "base=$steps.resolve.base,expect_head=$steps.merge.head_sha" {
				t.Errorf("merge-sync with = %s", got)
			}
			l := wf.Step("land-sync-resolve")
			if resolve.Prompt != l.Prompt || resolve.Provider() != l.Provider() || resolve.Model != l.Model || resolve.Effort != l.Effort ||
				resolve.Output != l.Output || resolve.BudgetUSD != l.BudgetUSD || resolve.Timeout != l.Timeout {
				t.Errorf("merge-sync-resolve = %+v differs from land-sync-resolve = %+v", resolve, l)
			}
			conflict := sync.OnFor("conflict")
			if conflict == nil || conflict.Target != "merge-sync-resolve" || conflict.Limit != "sync_resolve" {
				t.Errorf("merge-sync.conflict = %+v, want merge-sync-resolve limited by sync_resolve", conflict)
			}
			for _, l := range wf.Limits {
				if strings.HasPrefix(l.Name, "merge") {
					t.Errorf("a new limit %s was added", l.Name)
				}
			}
			assertTransitions(t, wf, "merge-sync", map[string]string{
				"current": "step:merge-push", "synced": "step:merge-push", "unresolved": "fail:sync_conflict",
				"not_merge_only": "fail:sync_not_merge_only", "diverged": "fail:branch_diverged", "head_moved": "fail:local_head_mismatch",
				"unavailable": "gate:review detail=$steps.merge-sync.detail",
			})
			assertTransitions(t, wf, "merge-sync-resolve", map[string]string{"resolved": "step:merge-sync", "failure": "fail:sync_conflict"})
			assertTransitions(t, wf, "merge-push", map[string]string{
				"pushed": "gate:review detail=$steps.merge-push.detail", "unchanged": "gate:review detail=$steps.merge-push.detail",
				"rejected": "fail:push_rejected", "unavailable": "fail:push_failed",
			})
		})
	}
}

func assertTransitions(t *testing.T, wf *workflow.Workflow, step string, want map[string]string) {
	t.Helper()
	s := wf.Step(step)
	if s == nil {
		t.Errorf("%s has no step %s", wf.ID, step)
		return
	}
	for outcome, w := range want {
		tr := s.OnFor(outcome)
		if tr == nil {
			t.Errorf("%s: %s has no transition for %s", wf.ID, step, outcome)
			continue
		}
		var got string
		switch tr.Kind {
		case workflow.TStep, workflow.TGoto:
			got = "step:" + tr.Target
		case workflow.TGate:
			got = "gate:" + tr.Target
		case workflow.TFail:
			got = "fail:" + tr.Reason
		}
		if tr.Detail != nil {
			got += " detail=" + tr.Detail.Raw
		}
		if got != w {
			t.Errorf("%s: %s.%s = %q, want %q", wf.ID, step, outcome, got, w)
		}
	}
}

// 前に始めた実行の写しが使う指示文と出力の型は残し、システムの定義からは指さない。
func TestPreviousMergeMaterialsRemainButNoDefinitionPointsAtThem(t *testing.T) {
	old := []string{"prompts/ticket-merge.md", "prompts/codex-ticket-merge.md", "schemas/merge-result.json"}
	for _, p := range old {
		if _, err := fs.Stat(assets.FS, "workflows/"+p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
	for _, id := range ticketFlows {
		for _, s := range parseEmbedded(t, id).Steps {
			for _, p := range old {
				if s.Prompt == p || s.Output == p {
					t.Errorf("%s.%s points at %s", id, s.ID, p)
				}
			}
		}
	}
}

// merge-review の指示文が受け持つ確かめ。キーは仕様の「統合ブランチへ入れる確かめの一覧」の番号、値はその確かめを
// 指示している語（版ごと）。
func TestMergeReviewPromptsCarryTheirChecks(t *testing.T) {
	claude := map[string][]string{
		"3 CI":                   {"`ci_failed`"},
		"5 changes requested":    {"`changes_requested`"},
		"6 merge blocked":        {"`merge_blocked`"},
		"7 external review wait": {"外部のレビューの投稿を待つ", "60 秒間隔・最大 10 回"},
		"8 commented bodies":     {"`commented_bodies`", "重大な指摘"},
		"9 requirements":         {"PR 本文と紐づく Issue の要件", "保留の指示・未対応の依頼"},
		"10 code review": {"claude-harness:code-reviewer", "`risk.touches_sensitive`", "要件・セキュリティ・テストの 3 つの観点",
			"claude-harness:finding-verifier"},
		"11 merge risk":   {"Phase 3.5", "claude-harness-run merge-risk", "PR にコメント", "区分は `outcome` を変えない"},
		"12 human needed": {"人の判断が要る", "ブロッカーが残る"},
		"14 head": {"何よりも先に", "`headRefOid`（PR の先頭のコミット）を控える", "この値を `reviewed_head` に入れる",
			"確かめの途中や後で読み直した値に差し替えない"},
	}
	codex := map[string][]string{
		"3 CI":                   {"gh pr checks", "失敗・取り消し"},
		"5 changes requested":    {"`CHANGES_REQUESTED`"},
		"6 merge blocked":        {"`mergeStateStatus`", "`BLOCKED`"},
		"7 external review wait": {"外部のレビューの投稿を待つ", "60 秒間隔・最大 10 回"},
		"8 commented bodies":     {"`COMMENTED`", "重大な指摘"},
		"9 requirements":         {"PR 本文と紐づく Issue の要件", "保留の指示・未対応の依頼"},
		"12 human needed":        {"人の判断が要る", "ブロッカーが残る"},
		"14 head": {"最初に `gh pr view", "`headRefOid`（PR の先頭のコミット）を控える", "この値を `reviewed_head` に入れる",
			"確かめの途中や後で読み直した値に差し替えない"},
	}
	for name, items := range map[string]map[string][]string{"ticket-merge-review.md": claude, "codex-ticket-merge-review.md": codex} {
		p := readPrompt(t, name)
		for item, words := range items {
			for _, w := range words {
				if !strings.Contains(p, w) {
					t.Errorf("%s: check %s: %q is missing", name, item, w)
				}
			}
		}
		// 入れない。確かめた先頭と、型の outcome を返す。
		for _, w := range []string{"マージしない", "`reviewed_head`", "`approve`", "`blocked`", "rebase・コミット・push をしない", "既定ブランチ"} {
			if !strings.Contains(p, w) {
				t.Errorf("%s: %q is missing", name, w)
			}
		}
	}
	if p := readPrompt(t, "ticket-merge-review.md"); !strings.Contains(p, "Phase 0-1 から Phase 3.5 まで") || !strings.Contains(p, "Phase 4（マージ）は行わない") {
		t.Error("ticket-merge-review.md must run /pr-merge from Phase 0-1 to Phase 3.5 and not Phase 4")
	}
}
