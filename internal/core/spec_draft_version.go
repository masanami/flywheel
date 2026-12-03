package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SpecDraftCodexFlowName は Codex を使う場合の下書きづくりのフローの名前。internal/flow の SpecDraftCodexFlow と同じ値にする。
const SpecDraftCodexFlowName = "spec-draft-codex"

const (
	specDraftCodexFlowName = SpecDraftCodexFlowName
	specBaseSHA256Fact     = "spec_base_sha256"
	specDraftSHA256Fact    = "spec_draft_sha256"
	specBaseBeforeFileName = "spec-base-before.sha256"
)

func specContentSHA256(workspace, path string) (string, error) {
	data, err := readSpecFile(workspace, path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func specBaseSHA256(workspace string, conn *ConnectorsDeclaration, repoName, basePath string) (string, error) {
	if conn == nil {
		return "", errors.New("仕様の元のリポジトリを確かめられません")
	}
	repo, _ := conn.findConnectorRepo(repoName)
	if repo == nil {
		return "", errors.New("仕様の元のリポジトリを確かめられません")
	}
	actual, err := specContentSHA256(filepath.Join(workspace, repo.Slots.Base), basePath)
	if err != nil {
		return "", fmt.Errorf("元の仕様書の版を読めません: %w", err)
	}
	return actual, nil
}

// specBaseVersion compares the actual contents, not the Git status of the
// clone. A clean fast-forward can change the file just as a local edit can.
func specBaseVersion(workspace string, conn *ConnectorsDeclaration, repoName, basePath, expected string) error {
	actual, err := specBaseSHA256(workspace, conn, repoName, basePath)
	if err != nil {
		return err
	}
	if actual != expected {
		return errors.New("元の仕様書が下書きづくりの開始時から変わりました。最新の仕様書と下書きを確認してください")
	}
	return nil
}

func (s *Store) checkCodexSpecDraftVersion(in ContractPollInput, end *specDraftEnd) error {
	if end.flow != specDraftCodexFlowName {
		return nil
	}
	base, hasBase := end.facts[specBaseSHA256Fact]
	draft, hasDraft := end.facts[specDraftSHA256Fact]
	if !hasBase || !hasDraft || draft == "" || (end.draft.BasePath != nil) != (base != "") {
		return errors.New("下書きづくりの Codex 実行が確かめた文書の版がありません")
	}
	if end.draft.BasePath != nil {
		// Core starts the detached runtime asynchronously. Keep the
		// original before launch as well, so a change before its first
		// step cannot silently reset the baseline of an existing draft.
		before, err := os.ReadFile(filepath.Join(runDirPath(s.workspace, formatRunID(end.run.StartRunID)), specBaseBeforeFileName))
		if err == nil && string(before) != base {
			return errors.New("元の仕様書が下書きづくりの起動前から変わりました")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("起動前の仕様書の版を読めません: %w", err)
		}
		if err := specBaseVersion(s.workspace, in.ConnDecl, end.draft.Repo, *end.draft.BasePath, base); err != nil {
			return err
		}
	}
	actual, err := specContentSHA256(s.workspace, end.draft.Path)
	if err != nil {
		return fmt.Errorf("下書きの版を読めません: %w", err)
	}
	if actual != draft {
		return errors.New("下書きが Codex の批評後に変わりました。最新の下書きを確認してください")
	}
	return nil
}

// ownerSpecDraftBaseVersion records the CURRENT original on explicit proceed.
// This permits the owner to reconcile an outdated draft without disabling
// the later version checks. An old Claude draft still follows its original
// contract. When the start failed before the flow could be recorded, use
// the workspace's configured provider.
func (s *Store) ownerSpecDraftBaseVersion(ctx context.Context, tx *sql.Tx, cid int64, d *SpecDraft, req AnswerRequest) (string, error) {
	if d.BasePath == nil {
		return "", nil
	}
	var flow string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(flow, '') FROM contract_run WHERE challenge_id = ? AND kind = 'spec' ORDER BY id DESC LIMIT 1`, cid).Scan(&flow)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if flow == "" {
		agent := req.Agent
		if agent == nil {
			agent, _ = LoadAgentDeclaration(s.workspace)
		}
		if agent == nil || agent.PrimaryEngine != "codex" {
			return "", nil
		}
	} else if flow != specDraftCodexFlowName {
		return "", nil
	}
	conn := req.Conn
	if conn == nil {
		conn, err = LoadConnectorsDeclaration(s.workspace)
		if err != nil {
			return "", fmt.Errorf("%w: 仕様の元のリポジトリを確かめられません: %s", ErrValidation, err.Error())
		}
	}
	base, err := specBaseSHA256(s.workspace, conn, d.Repo, *d.BasePath)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrValidation, err.Error())
	}
	return base, nil
}

// The latest spec-draft completion activity identifies the original version
// accepted by the runtime or the owner. Old Claude and manual drafts may not
// have a recorded digest.
func loadCompletedDraftBaseVersion(ctx context.Context, tx *sql.Tx, cid int64, path, basePath *string) (string, error) {
	if path == nil || basePath == nil {
		return "", nil
	}
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT after FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action = ? ORDER BY id DESC LIMIT 1",
		cid, ActivityActionSpecDraftDone).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var info struct {
		BaseSHA256 string `json:"spec_base_sha256"`
		Path       string `json:"spec_path"`
		BasePath   string `json:"spec_base_path"`
	}
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		return "", err
	}
	// Explicit owner changes of the source or draft location are not
	// bound to an earlier automatic drafting operation.
	if info.Path != *path || info.BasePath != *basePath {
		return "", nil
	}
	return info.BaseSHA256, nil
}

// Check a continued drafting attempt against the version of the original
// document which the preceding Codex run actually worked from. A new draft
// (no file) may start afresh, and the owner may still explicitly proceed
// with a draft they have repaired.
func (s *Store) previousDraftBaseVersion(ctx context.Context, sc *specDraftStartContext) (string, error) {
	if sc.draft.Attempts == 0 || sc.draft.BasePath == nil || !s.specDraftFileExists(sc.draft.Path) {
		return "", nil
	}

	var prev string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT start_run_id, COALESCE(flow, ''), COALESCE(facts, '') FROM contract_run WHERE challenge_id = (SELECT challenge_id FROM run WHERE id = ?) AND kind = 'spec' ORDER BY id DESC LIMIT ?", sc.runID, sc.draft.Attempts)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var raw, flow string
			var startRunID int64
			if err := rows.Scan(&startRunID, &flow, &raw); err != nil {
				return err
			}
			if flow != specDraftCodexFlowName {
				break
			}
			// Prefer the core's pre-launch version. A failed run could
			// have observed a changed source before its first step.
			before, err := os.ReadFile(filepath.Join(runDirPath(s.workspace, formatRunID(startRunID)), specBaseBeforeFileName))
			if err == nil && len(before) != 0 {
				prev = string(before)
				break
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if raw == "" {
				continue
			}
			var facts map[string]string
			if err := json.Unmarshal([]byte(raw), &facts); err != nil {
				return err
			}
			if prev = facts[specBaseSHA256Fact]; prev != "" {
				break
			}
		}
		return rows.Err()
	})
	return prev, err
}
