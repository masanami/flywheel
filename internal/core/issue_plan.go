package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Approved destinations are selected from the intersection of the two declarations.
func issueDestination(conn *ConnectorsDeclaration, sources []SourceEntry, name string) string {
	if conn == nil || name == "" {
		return ""
	}
	for _, r := range conn.Repos {
		if r.Name != name && !strings.EqualFold(r.Remote, name) {
			continue
		}
		if _, _, ok := findDeclaredSource(sources, r.Remote); ok {
			return r.Remote
		}
	}
	return ""
}

func planIssueRepo(ctx context.Context, tc *transitionCtx, v *j2ValidatedOutput) (string, error) {
	if v.issueConn == nil || len(v.issueSources) == 0 {
		return "", nil
	}
	binding, err := loadSourceBindingByChallengeID(ctx, tc.tx, tc.id)
	if err != nil || binding != nil {
		return "", err
	}
	var key, proposal sql.NullString
	err = tc.tx.QueryRowContext(ctx, `SELECT r.external_key, ss.proposal FROM challenge c JOIN requirement r ON r.id=c.requirement_id LEFT JOIN slice_split ss ON ss.requirement_id=r.id WHERE c.id=?`, tc.id).Scan(&key, &proposal)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	choose := func(name string) string { return issueDestination(v.issueConn, v.issueSources, name) }
	if proposal.Valid {
		var p sliceSplitProposal
		if err := json.Unmarshal([]byte(proposal.String), &p); err != nil {
			return "", err
		}
		for _, sl := range p.Slices {
			if sl.ChallengeID == formatChallengeID(tc.id) {
				if repo := choose(sl.Repo); repo != "" {
					return repo, nil
				}
				break
			}
		}
	}
	if repo, _, ok := strings.Cut(key.String, "#"); ok {
		if repo = choose(repo); repo != "" {
			return repo, nil
		}
	}
	// Main changed repository: most planned tasks, with plan order breaking ties.
	counts := map[string]int{}
	for _, task := range v.Tasks {
		if repo := choose(task.Repo); repo != "" {
			counts[repo]++
		}
	}
	best := ""
	for _, task := range v.Tasks {
		if repo := choose(task.Repo); counts[repo] > counts[best] {
			best = repo
		}
	}
	return best, nil
}
