package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
)

const flywheelReleaseRepo = "github.com/masanami/flywheel"

// ReadRelease queries the fixed Flywheel repository, not the current workspace.
func (c *Client) ReadRelease(ctx context.Context, tag string) (core.ReleaseInfo, error) {
	args := []string{"release", "view"}
	if tag != "" {
		if !core.ValidReleaseTag(tag) {
			return core.ReleaseInfo{}, fmt.Errorf("invalid release tag")
		}
		args = append(args, tag)
	}
	args = append(args, "--repo", flywheelReleaseRepo, "--json", "tagName,targetCommitish,isDraft,isPrerelease")
	res := c.run(ctx, args...)
	if res.err != nil || res.ctxErr != nil || res.timedOut {
		return core.ReleaseInfo{}, releaseCommandError("read Flywheel release", res)
	}
	var raw struct {
		Tag        string `json:"tagName"`
		Commit     string `json:"targetCommitish"`
		Draft      *bool  `json:"isDraft"`
		Prerelease *bool  `json:"isPrerelease"`
	}
	if err := json.Unmarshal(res.stdout, &raw); err != nil {
		return core.ReleaseInfo{}, fmt.Errorf("decode Flywheel release: %w", err)
	}
	if raw.Draft == nil || raw.Prerelease == nil {
		return core.ReleaseInfo{}, fmt.Errorf("missing Flywheel release state")
	}
	info := core.ReleaseInfo{Tag: raw.Tag, Commit: raw.Commit, Draft: *raw.Draft, Prerelease: *raw.Prerelease}
	return info, info.Validate(tag)
}

// DownloadRelease retrieves one platform binary and its matching digest.
func (c *Client) DownloadRelease(ctx context.Context, tag, asset, dir string) error {
	if !core.ValidReleaseTag(tag) {
		return fmt.Errorf("invalid release tag")
	}
	res := c.run(ctx, "release", "download", tag, "--repo", flywheelReleaseRepo, "--pattern", asset, "--pattern", asset+".sha256", "--dir", dir)
	if res.err != nil || res.ctxErr != nil || res.timedOut {
		return releaseCommandError("download Flywheel release assets", res)
	}
	return nil
}

// Classify gh diagnostics without echoing potentially sensitive debug output.
func releaseCommandError(operation string, res runResult) error {
	if res.timedOut {
		return fmt.Errorf("%s: GitHub request timed out", operation)
	}
	if res.ctxErr != nil {
		return fmt.Errorf("%s: %w", operation, res.ctxErr)
	}
	diagnostic := strings.ToLower(string(res.stderr))
	switch {
	case containsReleaseDiagnostic(diagnostic, "rate limit", "http 429", "too many requests"):
		return fmt.Errorf("%s: GitHub rate limit reached; retry later", operation)
	case containsReleaseDiagnostic(diagnostic, "http 401", "http 403", "bad credentials", "authentication", "gh auth login", "not logged", "requires authentication", "resource not accessible"):
		return fmt.Errorf("%s: GitHub authentication or access denied; check gh auth status", operation)
	case containsReleaseDiagnostic(diagnostic, "http 404", "release not found", "no releases", "could not resolve to a release"):
		return fmt.Errorf("%s: release not found or inaccessible; check version and repository access", operation)
	case containsReleaseDiagnostic(diagnostic, "no assets match", "no release assets", "no asset"):
		return fmt.Errorf("%s: release has no matching assets for this platform", operation)
	case containsReleaseDiagnostic(diagnostic, "network", "dial tcp", "could not resolve host", "lookup ", "connection", "timeout", "timed out", "tls"):
		return fmt.Errorf("%s: GitHub network or connection failure", operation)
	default:
		return fmt.Errorf("%s: gh failed; check GitHub CLI diagnostics: %w", operation, res.err)
	}
}

func containsReleaseDiagnostic(text string, candidates ...string) bool {
	for _, candidate := range candidates {
		if strings.Contains(text, candidate) {
			return true
		}
	}
	return false
}
