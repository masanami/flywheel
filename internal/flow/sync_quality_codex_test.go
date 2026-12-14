package flow

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// 取り込みの後の品質ゲート（sync_quality_test.go）を、Codex を主にした 4 本（ticket-codex・ticket-codex-claude-review・
// ticket-light-codex・ticket-light-codex-claude-review）でも実行して確かめる。ticket（land-sync）・ticket-light（merge-sync）は sync_quality_test.go。

type codexSyncCase struct {
	flow       string // 起動に渡す名前（Codex を主にすると、組み込みの impl・impl-heavy が Codex の版へ読まれる）
	want       string // 実際に動く定義
	light      bool
	peerClaude bool // 別系統のレビュー（peer-review。claude）がある
}

var codexSyncCases = []codexSyncCase{
	{flow: "ticket-codex", want: "ticket-codex"},
	{flow: "ticket-codex-claude-review", want: "ticket-codex-claude-review", peerClaude: true},
	{flow: "ticket-light-codex", want: "ticket-light-codex", light: true},
	{flow: "ticket-light-codex-claude-review", want: "ticket-light-codex-claude-review", light: true, peerClaude: true},
}

// reviewCalls は、レビュー待ちまでの Codex の起動の数。重い版は 分析・実装・レビュー・懐疑確認・コミット、軽い版は 実装・レビュー・コミット。
func (tc codexSyncCase) reviewCalls() int {
	if tc.light {
		return 3
	}
	return 5
}

// peerReview は、別系統のレビュー（peer-review）の clean の応答。軽い版の出力の型は自己レビューのもの（懐疑確認の欄が無い）。
func (tc codexSyncCase) peerReview() string {
	if tc.light {
		return claudeStructured(ticketReview("clean", ""), 0.5)
	}
	return claudeStructured(ticketVerifiedReview("clean", ""), 0.5)
}

// toReview は、組み込みの定義をレビュー待ちまで進める応答を並べて起動し、レビュー待ちになった実行の識別を返す。
func (tc codexSyncCase) toReview(c *codexTicketFixture) string {
	c.f.t.Helper()
	if tc.light {
		c.f.branch = "feature/task-12-light"
		c.respond(1, implementPass)
		c.respond(2, ticketReview("clean", ""))
		c.respond(3, ticketCommitPass())
	} else {
		c.analyze("no")
		c.respond(3, ticketReview("clean", ""))
		c.respond(4, ticketVerifiedReview("clean", ""))
		c.respond(5, ticketCommitPass())
	}
	if tc.peerClaude {
		c.f.respond(1, tc.peerReview())
	}
	id := c.start(tc.flow)
	d := c.waitReview(id)
	if d.Flow == nil || *d.Flow != tc.want {
		c.f.t.Fatalf("flow = %v, want %s", d.Flow, tc.want)
	}
	return id
}

// resolveClash は、衝突を直す Codex の起動（n 回目）が、衝突を直してマージのコミットを作るようにする。
func (c *codexTicketFixture) resolveClash(n int) {
	c.f.t.Helper()
	c.respond(n, map[string]any{"outcome": "resolved", "summary": "ok"})
	writeFile(c.f.t, filepath.Join(c.dir, fmt.Sprint(n)+".run"), "echo both > clash.txt && git add clash.txt && git commit -q --no-edit\n", 0o600)
}

// 衝突を直した後の取り込みのコミットで品質ゲートが落ち、直しが失敗で返ったら、実行は失敗で終わり、
// 取り込みのコミットは PR のブランチへ push されない。
func TestCodexTicketsLandSyncConflictThenQualityFailureDoesNotPushTheSyncCommit(t *testing.T) {
	t.Parallel()
	for _, tc := range codexSyncCases {
		t.Run(tc.want, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.f.installSwitchableQualityRunner()
			id := tc.toReview(c)
			head := c.f.clashWithMain(id)
			n := tc.reviewCalls()
			c.resolveClash(n + 1)
			c.respond(n+2, map[string]any{"outcome": "failure", "summary": "直せなかった", "deviation_report": ""})
			c.f.ghFile("quality-fail", "")
			c.f.landByResume(id, head)
			c.f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
			c.f.waitRunnerExit(id)
			if d := waitEnd(c.f, id); d.State != "failed" {
				c.f.dumpRun(id)
				t.Fatalf("state = %s (%s), want failed", d.State, d.Summary)
			}
			joined := strings.Join(c.f.lightEvents(id).all, " ")
			for _, want := range []string{"land-sync:conflict→land-sync-resolve", "land-sync:synced→quality", "quality:fail→quality-failed", "quality-failed:fix→fix"} {
				if !strings.Contains(joined, want) {
					t.Errorf("transitions lack %q: %s", want, joined)
				}
			}
			for _, not := range []string{"land-push", "publish:updated"} {
				if strings.Contains(joined, not) {
					t.Errorf("%s ran after the sync although the quality gate failed: %s", not, joined)
				}
			}
			if got := c.f.originHead(); got != head {
				t.Errorf("the PR branch is at %s, want the unchanged head %s (the sync commit must not be pushed)", got, head)
			}
			if m := c.f.merges(); m != 0 {
				t.Errorf("gh pr merge was called %d times, want 0", m)
			}
		})
	}
}

// 品質ゲートが落ちて直しに進み、直した後に品質ゲートを通った先頭だけが push されてレビュー待ちへ戻る。
// 品質ゲートの記録のコミットは、PR の先頭と一致する。
func TestCodexTicketsLandSyncConflictThenQualityFailureIsFixedAndOnlyThePassingHeadIsPushed(t *testing.T) {
	t.Parallel()
	for _, tc := range codexSyncCases {
		t.Run(tc.want, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.f.installSwitchableQualityRunner()
			id := tc.toReview(c)
			head := c.f.clashWithMain(id)
			n := tc.reviewCalls()
			c.resolveClash(n + 1)
			c.respond(n+2, ticketFixPass())
			writeFile(t, filepath.Join(c.dir, fmt.Sprint(n+2)+".run"), "echo formatted > formatted.txt && git add formatted.txt && git commit -q -m 'style: format'\n", 0o600)
			// 直した後は、もう一度 レビュー（重い版は懐疑確認も）→ コミット。
			c.respond(n+3, ticketReview("clean", ""))
			if tc.light {
				c.respond(n+4, ticketCommitPass())
			} else {
				c.respond(n+4, ticketVerifiedReview("clean", ""))
				c.respond(n+5, ticketCommitPass())
			}
			if tc.peerClaude {
				c.f.respond(2, tc.peerReview())
			}
			c.f.ghFile("quality-fail", "")
			c.f.ghFile("quality-fail-once", "")
			c.f.landByResume(id, head)
			c.f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
			c.waitReview(id)

			joined := strings.Join(c.f.lightEvents(id).all, " ")
			for _, want := range []string{"land-sync:synced→quality", "quality:fail→quality-failed", "quality-failed:fix→fix", "quality:pass→publish", "publish:updated→ci", "linux-ci:not_needed→sync-ci"} {
				if !strings.Contains(joined, want) {
					t.Errorf("transitions lack %q: %s", want, joined)
				}
			}
			if strings.Contains(joined, "land-push") {
				t.Errorf("land-push ran: %s", joined)
			}
			pushed := c.f.originHead()
			if pushed == head {
				t.Fatal("the fixed sync commit was not pushed")
			}
			if got := c.f.lastQualitySHA(id); got != pushed {
				t.Errorf("quality_gate.commit_sha = %s, want the PR head %s", got, pushed)
			}
			git(t, c.f.origin, "merge-base", "--is-ancestor", head, pushed)
			if got := git(t, c.f.origin, "show", pushed+":formatted.txt"); strings.TrimSpace(got) != "formatted" {
				t.Errorf("the pushed head lacks the fix commit: %q", got)
			}
		})
	}
}
