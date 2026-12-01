package github

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestReleaseCommandErrorDistinguishesFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		result runResult
		want   string
	}{
		{"timeout", runResult{timedOut: true}, "timed out"},
		{"cancelled", runResult{ctxErr: context.Canceled}, "context canceled"},
		{"auth", runResult{stderr: []byte("HTTP 401: Bad credentials")}, "authentication or access denied"},
		{"forbidden", runResult{stderr: []byte("HTTP 403: Forbidden")}, "authentication or access denied"},
		{"rate limited", runResult{stderr: []byte("HTTP 403: API rate limit exceeded")}, "rate limit reached"},
		{"too many requests", runResult{stderr: []byte("HTTP 429: Too Many Requests")}, "rate limit reached"},
		{"missing release", runResult{stderr: []byte("release not found")}, "release not found"},
		{"missing asset", runResult{stderr: []byte("no assets match the file pattern")}, "no matching assets"},
		{"network", runResult{stderr: []byte("dial tcp: lookup github.com: no such host")}, "network or connection"},
		{"unknown", runResult{err: errors.New("exit status 1"), stderr: []byte("sensitive diagnostic")}, "exit status 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := releaseCommandError("read", tc.result).Error()
			if !strings.Contains(got, tc.want) || strings.Contains(got, "sensitive diagnostic") {
				t.Fatalf("diagnostic: %s", got)
			}
		})
	}
}
