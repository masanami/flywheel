package server

import (
	"encoding/json"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// あなた待ちの一覧の行は、承認したときの影響（main マージ）と取り込み元の Issue の番号を持つ。仕事の状態の一覧の行も Issue の番号を持つ。
func TestListMarks_NeedsHumanAndChallengesCarryImpactAndIssueNumber(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	addOp(t, ws, "release", "main へ上げる", nil)
	coretest.InsertSourceBinding(t, ws, 1, "s", "o/r#1472", "https://example.invalid/1472", "1:a", "open", "in_policy", "2026-12-01T00:00:00.000Z")
	port := approvalServer(t, ws)

	var nh struct {
		Workspaces []struct {
			NeedsHuman struct {
				Challenges []struct {
					ID          string          `json:"id"`
					Impact      json.RawMessage `json:"impact"`
					IssueNumber *int            `json:"issue_number"`
				} `json:"challenges"`
			} `json:"needs_human"`
		} `json:"workspaces"`
	}
	code, body := apiGet(t, port, "/api/v1/needs-human")
	if code != 200 || json.Unmarshal([]byte(body), &nh) != nil || len(nh.Workspaces) != 1 || len(nh.Workspaces[0].NeedsHuman.Challenges) != 1 {
		t.Fatalf("needs-human = %d %s", code, body)
	}
	row := nh.Workspaces[0].NeedsHuman.Challenges[0]
	if string(row.Impact) != `{"main_merge":true}` {
		t.Errorf("impact = %s, want main merge", row.Impact)
	}
	if row.IssueNumber == nil || *row.IssueNumber != 1472 {
		t.Errorf("issue_number = %v, want 1472", row.IssueNumber)
	}

	var list struct {
		Challenges []struct {
			IssueNumber *int `json:"issue_number"`
		} `json:"challenges"`
	}
	code, body = apiGet(t, port, "/api/v1/workspaces/w/challenges")
	if code != 200 || json.Unmarshal([]byte(body), &list) != nil || len(list.Challenges) != 1 {
		t.Fatalf("challenges = %d %s", code, body)
	}
	if n := list.Challenges[0].IssueNumber; n == nil || *n != 1472 {
		t.Errorf("list issue_number = %v, want 1472", n)
	}
}

// 値を導けない課題の行は、影響と Issue の番号を省く（空を偽の値で埋めない）。
func TestListMarks_NoValueIsOmitted(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_completion_approval")
	port := approvalServer(t, ws)
	var nh struct {
		Workspaces []struct {
			NeedsHuman struct {
				Challenges []map[string]any `json:"challenges"`
			} `json:"needs_human"`
		} `json:"workspaces"`
	}
	code, body := apiGet(t, port, "/api/v1/needs-human")
	if code != 200 || json.Unmarshal([]byte(body), &nh) != nil || len(nh.Workspaces[0].NeedsHuman.Challenges) != 1 {
		t.Fatalf("needs-human = %d %s", code, body)
	}
	row := nh.Workspaces[0].NeedsHuman.Challenges[0]
	for _, k := range []string{"impact", "issue_number"} {
		if v, ok := row[k]; ok {
			t.Errorf("%s = %v, want the key omitted", k, v)
		}
	}
}
