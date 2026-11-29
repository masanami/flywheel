package core

import (
	"context"
	"errors"
)

// ErrIssueWriteUncertain means the remote write might have succeeded. Reconcile
// by the durable marker before attempting another non-idempotent write.
var ErrIssueWriteUncertain = errors.New("issue write result is uncertain")

// IssueWriter is deliberately separate from read-only issue sources. Only the
// core lifecycle processor decides when and where to write.
type IssueWriter interface {
	UpstreamIssueSource
	GetIssueThread(ctx context.Context, repo string, number int) (UpstreamIssueThread, error)
	FindIssueByMarker(ctx context.Context, repo, marker string) (*UpstreamIssue, error)
	CreateIssue(ctx context.Context, repo, title, body, assignee string) (UpstreamIssue, error)
	CommentIssue(ctx context.Context, repo string, number int, body string) error
	CloseIssue(ctx context.Context, repo string, number int) error
}
