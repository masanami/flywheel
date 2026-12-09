package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
)

var _ core.IssueWriter = (*Client)(nil)

// FindIssueByMarker includes closed issues, so an interrupted create cannot
// silently create a replacement for an issue closed by the owner.
func (c *Client) FindIssueByMarker(ctx context.Context, repo, marker string) (*core.UpstreamIssue, error) {
	var found *core.UpstreamIssue
	for page := 1; ; page++ {
		res := c.run(ctx, "api", fmt.Sprintf("repos/%s/issues?state=all&per_page=%d&page=%d", repo, perPage, page))
		if res.err != nil {
			return nil, fmt.Errorf("list issues for reconciliation: %w", res.err)
		}
		var raw []json.RawMessage
		if err := json.Unmarshal(res.stdout, &raw); err != nil {
			return nil, err
		}
		for _, r := range raw {
			pr, err := isPullRequestElement(r)
			if err != nil {
				return nil, err
			}
			if pr {
				continue
			}
			issue, err := normalizeIssue(r)
			if err != nil {
				return nil, err
			}
			if !strings.EqualFold(repo, issue.Repo) {
				return nil, repoMismatchError(repo, issue.Repo)
			}
			if strings.Contains(issue.Body, marker) {
				if found != nil {
					return nil, fmt.Errorf("multiple issues contain the creation marker")
				}
				found = &issue
			}
		}
		if len(raw) < perPage {
			return found, nil
		}
	}
}

// A transport failure or ambiguous HTTP response is not a definite rejection.
// The caller must reconcile before issuing another non-idempotent request.
//
// The request body goes to gh on standard input (`--input -`), not as `-f key=value`
// arguments: Linux caps one command-line argument at 128 KiB, and an Issue body
// built from a long Japanese request document is larger than that.
func (c *Client) writeIssue(ctx context.Context, method, endpoint string, payload map[string]any) ([]byte, error) {
	input, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("GitHub Issue write: encode request: %w", err)
	}
	res := c.runWithInput(ctx, input, "api", "-i", "--method", method, "-H", "Content-Type: application/json", "--input", "-", endpoint)
	status, body, err := splitHTTPResponse(res.stdout)
	if err != nil || res.timedOut || res.ctxErr != nil || status >= 500 || status == 408 || status == 429 || status < 200 || (status >= 200 && status < 300 && res.err != nil) {
		return nil, fmt.Errorf("GitHub Issue write: %w (HTTP %d)", core.ErrIssueWriteUncertain, status)
	}
	if status >= 300 {
		return nil, fmt.Errorf("GitHub Issue write rejected: HTTP %d", status)
	}
	return body, nil
}

// CreateIssue creates an Issue with a single assignee and no labels.
func (c *Client) CreateIssue(ctx context.Context, repo, title, body, assignee string) (core.UpstreamIssue, error) {
	raw, err := c.writeIssue(ctx, "POST", "repos/"+repo+"/issues", map[string]any{"title": title, "body": body, "assignees": []string{assignee}})
	if err != nil {
		return core.UpstreamIssue{}, err
	}
	issue, err := normalizeIssue(raw)
	if err != nil || !strings.EqualFold(repo, issue.Repo) {
		return core.UpstreamIssue{}, fmt.Errorf("invalid create response: %w", core.ErrIssueWriteUncertain)
	}
	return issue, nil
}

// CommentIssue adds the completion comment selected by core.
func (c *Client) CommentIssue(ctx context.Context, repo string, number int, body string) error {
	_, err := c.writeIssue(ctx, "POST", getIssueURL(repo, number)+"/comments", map[string]any{"body": body})
	return err
}

// CloseIssue sets the Issue state to closed; repeating the PATCH is safe.
func (c *Client) CloseIssue(ctx context.Context, repo string, number int) error {
	_, err := c.writeIssue(ctx, "PATCH", getIssueURL(repo, number), map[string]any{"state": "closed"})
	return err
}
