package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// InstalledUpdate records the original executable and database snapshots
// before the atomic replacement. The record itself is written before apply,
// so it remains usable if the updating process exits unexpectedly.
type InstalledUpdate struct {
	BackupDir      string                  `json:"backup_dir"`
	Executable     string                  `json:"executable"`
	PreviousBinary string                  `json:"previous_binary"`
	PreviousCommit string                  `json:"previous_commit"`
	TargetCommit   string                  `json:"target_commit"`
	TargetSchema   int                     `json:"target_schema"`
	TargetTag      string                  `json:"target_tag"`
	Workspaces     []UpdateWorkspaceBackup `json:"workspaces"`
}

// PreparedInstalledUpdate holds a verified candidate in a private staging
// directory on the installed binary's filesystem. It does not modify any
// workspace or stop the running server.
type PreparedInstalledUpdate struct {
	stage, candidate, executable string
	release                      ReleaseInfo
	current                      VersionInfo
	target                       int
	old                          os.FileInfo
}

// Close removes the private staging directory after apply or cancellation.
func (p *PreparedInstalledUpdate) Close() error {
	return os.RemoveAll(p.stage)
}

// PrepareInstalledUpdate fetches and verifies the candidate before asking the
// running server to pause, avoiding downtime for failed downloads.
func PrepareInstalledUpdate(ctx context.Context, source ReleaseDownloader, release ReleaseInfo, executable string, current VersionInfo) (*PreparedInstalledUpdate, error) {
	if err := release.Validate(""); err != nil {
		return nil, err
	}
	if current.Modified || !releaseCommitPattern.MatchString(current.Commit) {
		return nil, fmt.Errorf("installed executable does not have a known clean build")
	}
	executable, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, err
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return nil, err
	}
	old, err := os.Stat(executable)
	if err != nil {
		return nil, err
	}
	if !old.Mode().IsRegular() {
		return nil, fmt.Errorf("installed executable is not a regular file")
	}
	if err := verifyReleaseIdentity(executable, current.Commit, runtime.GOOS, runtime.GOARCH); err != nil {
		return nil, fmt.Errorf("installed executable identity: %w", err)
	}

	// Stage in the executable's directory, not a generic temp directory:
	// rename across different devices would not be atomic.
	stage, err := os.MkdirTemp(filepath.Dir(executable), ".flywheel-update-")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(stage)
		}
	}()
	candidate, err := StageReleaseBinary(ctx, source, release, runtime.GOOS, runtime.GOARCH, stage)
	if err != nil {
		return nil, err
	}
	target, err := readCandidateVersion(ctx, candidate, release.Commit, current.Time)
	if err != nil {
		return nil, err
	}
	if target < current.SchemaVersion {
		return nil, fmt.Errorf("refusing older schema: %d -> %d", current.SchemaVersion, target)
	}

	prepared := &PreparedInstalledUpdate{stage: stage, candidate: candidate, executable: executable,
		release: release, current: current, target: target, old: old}
	keep = true
	return prepared, nil
}

// ApplyPreparedUpdate applies a verified release to a quiescent installation.
// The caller must have excluded all legacy/non-cooperating writers and
// supplied every workspace in the installation. The live databases are migrated here, after the replacement, by the new
// executable's explicit migrate operation under the same exclusive lease. The backup record is retained for recovery.
func (l *InstallationLease) ApplyPreparedUpdate(ctx context.Context, p *PreparedInstalledUpdate, workspaces []FleetWorkspace) (record *InstalledUpdate, err error) {
	if l == nil || l.file == nil || !l.exclusive || filepath.Base(l.file.Name()) != "installation.lock" {
		return nil, fmt.Errorf("update requires an exclusive installation lease")
	}
	if p == nil {
		return nil, fmt.Errorf("no verified update candidate")
	}
	stateDir := filepath.Dir(l.file.Name())
	executable, candidate, stage := p.executable, p.candidate, p.stage
	current, release, target, old := p.current, p.release, p.target, p.old
	check, err := os.Lstat(executable)
	if err != nil || !os.SameFile(old, check) || old.Size() != check.Size() || !old.ModTime().Equal(check.ModTime()) {
		return nil, fmt.Errorf("installed executable changed while preparing update")
	}

	root := filepath.Join(stateDir, "updates")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	backupDir, err := os.MkdirTemp(root, "update-"+release.Tag+"-")
	if err != nil {
		return nil, err
	}
	applied := false
	defer func() {
		if !applied {
			if cleanupErr := os.RemoveAll(backupDir); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("remove incomplete update backup: %w", cleanupErr))
			}
		}
	}()
	record = &InstalledUpdate{
		BackupDir: backupDir, Executable: executable, PreviousBinary: filepath.Join(backupDir, "flywheel"),
		PreviousCommit: current.Commit, TargetCommit: release.Commit, TargetTag: release.Tag, TargetSchema: target,
	}
	record.Workspaces, err = PrepareUpdateWorkspaces(ctx, workspaces, current.SchemaVersion, target, backupDir)
	if err != nil {
		return nil, err
	}
	// Test every required migration against a disposable copy of the backup
	// before publishing the new executable. The live stores are unchanged.
	for _, ws := range record.Workspaces {
		if ws.Backup == "" {
			continue
		}
		if err := validateCandidateMigration(ctx, candidate, ws.Backup, target, stage); err != nil {
			return nil, fmt.Errorf("workspace %s migration rehearsal: %w", ws.Database, err)
		}
	}
	if err := copyUpdateFile(executable, record.PreviousBinary, old.Mode().Perm()); err != nil {
		return nil, err
	}
	if err := verifyReleaseIdentity(record.PreviousBinary, current.Commit, runtime.GOOS, runtime.GOARCH); err != nil {
		return nil, fmt.Errorf("verify previous executable: %w", err)
	}
	if err := writeUpdateRecord(record); err != nil {
		return nil, err
	}
	if err := syncUpdateDir(stateDir); err != nil {
		return nil, err
	}
	if err := syncUpdateDir(root); err != nil {
		return nil, err
	}
	if err := syncUpdateDir(backupDir); err != nil {
		return nil, err
	}
	// Detect external changes to the installed path during staging.
	check, err = os.Lstat(executable)
	if err != nil || !os.SameFile(old, check) || old.Size() != check.Size() || !old.ModTime().Equal(check.ModTime()) {
		return nil, fmt.Errorf("installed executable changed during update")
	}
	if err := os.Chmod(candidate, old.Mode().Perm()); err != nil {
		return nil, err
	}
	if err := syncUpdateFile(candidate); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.Rename(candidate, executable); err != nil {
		return nil, fmt.Errorf("replace installed executable: %w", err)
	}
	applied = true
	// Once rename has succeeded, report the record even if durability could
	// not be confirmed; the caller must not report that nothing changed.
	durabilityErr := syncUpdateDir(filepath.Dir(executable))
	// Migrate every store with the new executable's explicit operation under
	// the exclusive lease. A failure leaves the backup record for recovery.
	if err := migrateUpdatedWorkspaces(ctx, executable, record.Workspaces); err != nil {
		return record, errors.Join(fmt.Errorf("binary replaced but store migration failed: %w", err), durabilityErr)
	}
	if durabilityErr != nil {
		return record, fmt.Errorf("binary replaced but could not confirm durability: %w", durabilityErr)
	}
	return record, nil
}

// ApplyInstalledUpdate combines preparation and apply for an already
// quiescent installation.
func (l *InstallationLease) ApplyInstalledUpdate(ctx context.Context, source ReleaseDownloader, release ReleaseInfo, executable string, current VersionInfo, workspaces []FleetWorkspace) (*InstalledUpdate, error) {
	if l == nil || l.file == nil || !l.exclusive || filepath.Base(l.file.Name()) != "installation.lock" {
		return nil, fmt.Errorf("update requires an exclusive installation lease")
	}
	p, err := PrepareInstalledUpdate(ctx, source, release, executable, current)
	if err != nil {
		return nil, err
	}
	defer func() { _ = p.Close() }()
	return l.ApplyPreparedUpdate(ctx, p, workspaces)
}

// The download-only command never executes a candidate. In apply, after
// checksum, module, OS, CPU and commit verification, version --json is the
// initial pre-apply execution and it runs outside any workspace. Required
// migrations are subsequently rehearsed on private DB copies.
func readCandidateVersion(ctx context.Context, candidate, commit, currentTime string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, candidate, "version", "--json")
	cmd.Dir = filepath.Dir(candidate)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + cmd.Dir}
	raw, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("read candidate version: %w", err)
	}
	var version struct {
		Commit        string `json:"commit"`
		Modified      bool   `json:"modified"`
		SchemaVersion int    `json:"schema_version"`
		Time          string `json:"time"`
	}
	if err := json.Unmarshal(raw, &version); err != nil {
		return 0, fmt.Errorf("read candidate version: %w", err)
	}
	if version.Commit != commit || version.Modified || version.SchemaVersion < 1 {
		return 0, fmt.Errorf("candidate reports unexpected version")
	}
	currentStamp, err := time.Parse(time.RFC3339, currentTime)
	if err != nil {
		return 0, fmt.Errorf("cannot order current build: %w", err)
	}
	targetStamp, err := time.Parse(time.RFC3339, version.Time)
	if err != nil {
		return 0, fmt.Errorf("cannot order candidate build: %w", err)
	}
	if targetStamp.Before(currentStamp) {
		return 0, fmt.Errorf("refusing an older build; use the recovery procedure for rollback")
	}
	return version.SchemaVersion, nil
}

func validateCandidateMigration(ctx context.Context, candidate, backup string, target int, stage string) error {
	dir, err := os.MkdirTemp(stage, "migration-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := storeDBPath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := copyUpdateFile(backup, path, 0o600); err != nil {
		return err
	}
	// The candidate's explicit migration operation migrates the copy through
	// its actual store implementation (opening a store never migrates it).
	if err := runCandidateMigration(ctx, candidate, dir, dir); err != nil {
		return fmt.Errorf("candidate cannot migrate the copy: %w", err)
	}
	return store.VerifyUpdateImage(ctx, path, target)
}

// UpdateMigrationLeaseEnv tells the migrate command that the updating process
// already holds the exclusive installation lease on its behalf, so it must not
// try to take a command lease of its own.
const UpdateMigrationLeaseEnv = "FLYWHEEL_UPDATE_MIGRATION_LEASE"

// runCandidateMigration runs `migrate --workspace workspace` with the given
// executable, the only way an update migrates a store.
func runCandidateMigration(ctx context.Context, executable, workspace, home string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "migrate", "--workspace", workspace)
	cmd.Dir = home
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, UpdateMigrationLeaseEnv + "=1"}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// migrateUpdatedWorkspaces migrates every store that needed it with the newly
// installed executable, while the exclusive installation lease is still held,
// so no restarted server or later CLI migrates outside the exclusion.
func migrateUpdatedWorkspaces(ctx context.Context, executable string, workspaces []UpdateWorkspaceBackup) error {
	for _, ws := range workspaces {
		if ws.Backup == "" {
			continue // already at the target schema
		}
		if ws.Workspace == "" {
			return fmt.Errorf("workspace %s: cannot determine the workspace directory to migrate", ws.Database)
		}
		if err := runCandidateMigration(ctx, executable, ws.Workspace, filepath.Dir(executable)); err != nil {
			return fmt.Errorf("workspace %s migration: %w", ws.Database, err)
		}
	}
	return nil
}

func copyUpdateFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Sync(), out.Close())
}

func writeUpdateRecord(record *InstalledUpdate) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(record.BackupDir, "update.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(data, '\n'))
	return errors.Join(writeErr, f.Sync(), f.Close())
}

func syncUpdateFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func syncUpdateDir(path string) error {
	return syncUpdateFile(path)
}
