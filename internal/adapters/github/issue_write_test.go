package github

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

func issueWriteClient(t *testing.T, script string) *Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	// 時間切れを試す口ではないので、上限は負荷（-race・並列）に左右されない本番の既定値にする。
	return &Client{ghPath: path, timeout: defaultTimeout}
}

const writeIssueJSON = `{"number":7,"title":"title","body":"body <!-- marker -->","user":{"login":"me"},"assignees":[{"login":"me"}],"labels":[],"state":"open","html_url":"https://github.com/o/r/issues/7","repository_url":"https://api.github.com/repos/o/r","comments":0,"updated_at":"2026-11-30T00:00:00Z"}`

func TestIssueWrite_ExplicitMethodsAndFields(t *testing.T) {
	c := issueWriteClient(t, `case "$4:$5" in
 POST:repos/o/r/issues)
 [ "$6" = '-f' ]; [ "$7" = 'title=title' ]; [ "$8" = '-f' ]; [ "$9" = 'body=body <!-- marker -->' ]; [ "${10}" = '-f' ]; [ "${11}" = 'assignees[]=me' ]
 printf 'HTTP/2 201 Created\n\n%s\n' '`+writeIssueJSON+`';;
 POST:repos/o/r/issues/7/comments) [ "$6" = '-f' ]; [ "$7" = 'body=done' ]; printf 'HTTP/2 201 Created\n\n{}\n';;
 PATCH:repos/o/r/issues/7) [ "$6" = '-f' ]; [ "$7" = 'state=closed' ]; printf 'HTTP/2 200 OK\n\n{}\n';;
 *) exit 1;;
 esac
 `)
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
		script    string
		uncertain bool
	}{{`printf 'HTTP/2 422 Unprocessable Entity\n\n{}\n'; exit 1`, false}, {`printf 'HTTP/2 500 Server Error\n\n{}\n'; exit 1`, true}, {`exit 1`, true}} {
		c := issueWriteClient(t, tc.script)
		_, err := c.CreateIssue(context.Background(), "o/r", "t", "b", "me")
		if err == nil || errors.Is(err, core.ErrIssueWriteUncertain) != tc.uncertain {
			t.Fatalf("error=%v want uncertain=%v", err, tc.uncertain)
		}
	}
}
func TestIssueWrite_FindMarkerIncludesClosedIssues(t *testing.T) {
	c := issueWriteClient(t, `[ "$1" = api ]; [ "$2" = 'repos/o/r/issues?state=all&per_page=100&page=1' ]; printf '%s\n' '[`+strings.Replace(writeIssueJSON, `"state":"open"`, `"state":"closed"`, 1)+`]'`)
	issue, err := c.FindIssueByMarker(context.Background(), "o/r", "<!-- marker -->")
	if err != nil || issue == nil || issue.State != "closed" {
		t.Fatalf("issue=%+v error=%v", issue, err)
	}
}
