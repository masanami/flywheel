package github

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

const writeIssueJSON = `{"number":7,"title":"title","body":"body <!-- marker -->","user":{"login":"me"},"assignees":[{"login":"me"}],"labels":[],"state":"open","html_url":"https://github.com/o/r/issues/7","repository_url":"https://api.github.com/repos/o/r","comments":0,"updated_at":"2026-11-30T00:00:00Z"}`

// Issue の書き込み試験も、ほかのアダプター試験と同じ暖機済みの偽 gh を使う。
// 新しく書いた実行ファイルの macOS での初回起動の遅れを、HTTP 応答の検査に持ち込まない。
func issueWriteClient(t *testing.T, scenario string) *Client {
	t.Helper()
	t.Setenv(envScenario, scenario)
	return newTestClient(t, newFakeGHDir(t))
}

func fakeGHIssueWrite(argv []string) int {
	switch {
	case slices.Equal(argv, []string{"api", "-i", "--method", "POST", "repos/o/r/issues", "-f", "title=title", "-f", "body=body <!-- marker -->", "-f", "assignees[]=me"}):
		return fakeGHStatusLineOK("HTTP/2 201 Created", writeIssueJSON)
	case slices.Equal(argv, []string{"api", "-i", "--method", "POST", "repos/o/r/issues/7/comments", "-f", "body=done"}):
		return fakeGHStatusLineOK("HTTP/2 201 Created", "{}")
	case slices.Equal(argv, []string{"api", "-i", "--method", "PATCH", "repos/o/r/issues/7", "-f", "state=closed"}):
		return fakeGHStatusLineOK("HTTP/2 200 OK", "{}")
	default:
		fmt.Fprintf(os.Stderr, "fake gh: unexpected issue write arguments %q\n", argv)
		return 1
	}
}

func fakeGHFindIssueByMarker(argv []string) int {
	if !slices.Equal(argv, []string{"api", "repos/o/r/issues?state=all&per_page=100&page=1"}) {
		return 1
	}
	fmt.Print("[" + strings.Replace(writeIssueJSON, `"state":"open"`, `"state":"closed"`, 1) + "]")
	return 0
}

func TestIssueWrite_ExplicitMethodsAndFields(t *testing.T) {
	c := issueWriteClient(t, "issue_write")
	ctx := context.Background()
	issue, err := c.CreateIssue(ctx, "o/r", "title", "body <!-- marker -->", "me")
	if err != nil || issue.ExternalKey != "o/r#7" {
		t.Fatalf("issue=%+v err=%v", issue, err)
	}
	if err = c.CommentIssue(ctx, "o/r", 7, "done"); err != nil {
		t.Fatal(err)
	}
	if err = c.CloseIssue(ctx, "o/r", 7); err != nil {
		t.Fatal(err)
	}
}

func TestIssueWrite_UncertainAndDefiniteFailures(t *testing.T) {
	for _, tc := range []struct {
		scenario  string
		uncertain bool
		status    string
	}{
		{"issue_write_422", false, "HTTP 422"},
		{"issue_write_500", true, "HTTP 500"},
		{"get_exit_nonzero_no_status_line", true, "HTTP 0"},
	} {
		c := issueWriteClient(t, tc.scenario)
		_, err := c.CreateIssue(context.Background(), "o/r", "t", "b", "me")
		if err == nil || errors.Is(err, core.ErrIssueWriteUncertain) != tc.uncertain || !strings.Contains(err.Error(), tc.status) {
			t.Fatalf("error=%v want uncertain=%v and %s", err, tc.uncertain, tc.status)
		}
	}
}

func TestIssueWrite_FindMarkerIncludesClosedIssues(t *testing.T) {
	c := issueWriteClient(t, "issue_find_marker")
	issue, err := c.FindIssueByMarker(context.Background(), "o/r", "<!-- marker -->")
	if err != nil || issue == nil || issue.State != "closed" {
		t.Fatalf("issue=%+v error=%v", issue, err)
	}
}
