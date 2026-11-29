package core

import (
	"os"
	"regexp"
	"strings"
)

// Only challenge fields are used for public writes; evidence files, logs and
// environment contents are never copied. Remove local paths and common token
// formats if they were already present in challenge text.
var issuePrivatePath = regexp.MustCompile(`(?:/Users/|/home/|/private/|/tmp/|/var/folders/|[A-Za-z]:\\)[^\s<>"'` + "`" + `]+`)
var issueToken = regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9_]{16,}|github_pat_[A-Za-z0-9_]{16,}|sk-[A-Za-z0-9_-]{16,}|AKIA[A-Z0-9]{16})`)
var issueCredential = regexp.MustCompile(`(?i)(?:password|api[_-]?key|access[_-]?token|secret)\s*[:=]\s*[^\s,;<>]+`)

func (s *Store) publicIssueText(value string) string {
	if s.workspace != "" {
		value = strings.ReplaceAll(value, s.workspace, "[workspace]")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		value = strings.ReplaceAll(value, home, "[home]")
	}
	value = issuePrivatePath.ReplaceAllString(value, "[local path]")
	value = issueToken.ReplaceAllString(value, "[redacted]")
	return issueCredential.ReplaceAllString(value, "[redacted credential]")
}
