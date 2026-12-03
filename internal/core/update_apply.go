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
	"strings"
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
	// GitignoreAdded lists the .flywheel/.gitignore lines the new executable
	// added after every migration succeeded (only workspaces that got lines).
	GitignoreAdded []GitignoreUpdate `json:"-"`
	// Warnings are failures after the update succeeded that did not undo it.
	Warnings []string `json:"-"`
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
	// the exclusive lease. If any store fails, every store this update touched
	// and the previous executable are restored from the backup record.
	if err := l.migrateOrRollback(ctx, record, true); err != nil {
		var rolledBack *UpdateRolledBackError
		if errors.As(err, &rolledBack) {
			// Nothing changed: the caller restarts the server on the old build.
			return nil, errors.Join(err, durabilityErr)
		}
		return record, errors.Join(err, durabilityErr)
	}
	record.GitignoreAdded, record.Warnings = l.addGitignoreLinesWithNewBinary(ctx, record)
	if durabilityErr != nil {
		return record, fmt.Errorf("binary replaced but could not confirm durability: %w", durabilityErr)
	}
	return record, nil
}

// MigrateOldStores repairs a same-build installation: every store older than
// the running build's schema (for example a store whose migration failed
// after an earlier replacement, or one added to the fleet later) is backed up
// and migrated under the exclusive lease with the installed executable. On any
// failure every store it migrated is restored. It returns nil, nil when no
// store needs migrating.
func (l *InstallationLease) MigrateOldStores(ctx context.Context, executable string, current VersionInfo, workspaces []FleetWorkspace) (record *InstalledUpdate, err error) {
	if l == nil || l.file == nil || !l.exclusive || filepath.Base(l.file.Name()) != "installation.lock" {
		return nil, fmt.Errorf("store migration requires an exclusive installation lease")
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, err
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return nil, err
	}
	found, err := inspectUpdateWorkspaces(ctx, workspaces, current.SchemaVersion)
	if err != nil {
		return nil, err
	}
	old := false
	for _, ws := range found {
		old = old || ws.SchemaVersion < current.SchemaVersion
	}
	if !old {
		return nil, nil
	}
	root := filepath.Join(filepath.Dir(l.file.Name()), "updates")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	backupDir, err := os.MkdirTemp(root, "migrate-")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			err = errors.Join(err, os.RemoveAll(backupDir))
		}
	}()
	record = &InstalledUpdate{BackupDir: backupDir, Executable: executable,
		PreviousCommit: current.Commit, TargetCommit: current.Commit, TargetSchema: current.SchemaVersion}
	record.Workspaces, err = PrepareUpdateWorkspaces(ctx, workspaces, current.SchemaVersion, current.SchemaVersion, backupDir)
	if err != nil {
		return nil, err
	}
	if err := writeUpdateRecord(record); err != nil {
		return nil, err
	}
	if err := errors.Join(syncUpdateDir(root), syncUpdateDir(backupDir)); err != nil {
		return nil, err
	}
	keep = true
	if err := l.migrateOrRollback(ctx, record, false); err != nil {
		var rolledBack *UpdateRolledBackError
		if errors.As(err, &rolledBack) {
			return nil, err
		}
		return record, err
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
	if err := runUpdateMigration(ctx, candidate, dir, dir, nil); err != nil {
		return fmt.Errorf("candidate cannot migrate the copy: %w", err)
	}
	if err := store.VerifyUpdateImage(ctx, path, target); err != nil {
		return err
	}
	// Exporting reads every table through the candidate, so a migrated image
	// the candidate cannot read is rejected before the replacement.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, candidate, "export", "--workspace", dir, "--out", filepath.Join(dir, "export.json"))
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("candidate cannot export the migrated copy: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// runUpdateMigration runs `migrate --workspace workspace` with the given
// executable, the only way an update migrates a store. A non-nil lease is
// passed to the child as an inherited descriptor so that it migrates under
// the update's exclusive lease instead of competing with it. A variable so
// that tests can make a chosen workspace fail.
var runUpdateMigration = func(ctx context.Context, executable, workspace, home string, lease *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "migrate", "--workspace", workspace)
	cmd.Dir = workspace
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home}
	if lease != nil {
		cmd.ExtraFiles = []*os.File{lease}
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%d", UpdateLeaseFDEnv, updateLeaseChildFD))
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// UpdateRolledBackError reports that at least one store failed to migrate and
// that every store the operation migrated (and, for a release update, the
// executable) was restored to its state before the operation.
type UpdateRolledBackError struct {
	BackupDir string
	Failures  []string
}

func (e *UpdateRolledBackError) Error() string {
	return fmt.Sprintf("store migration failed; restored every migrated store and, for a release update, the previous executable (backup record: %s): %s",
		e.BackupDir, strings.Join(e.Failures, "; "))
}

// migrateOrRollback migrates every backed-up store of the record with the
// record's executable while this exclusive lease is held. If any migration
// fails, it restores every store it attempted from the backups taken under the
// same lease and, when restoreBinary is set, the previous executable. If the
// restoration itself fails it returns the manual recovery procedure.
func (l *InstallationLease) migrateOrRollback(ctx context.Context, record *InstalledUpdate, restoreBinary bool) error {
	home, _ := os.UserHomeDir()
	var failures []string
	var attempted []UpdateWorkspaceBackup
	for _, ws := range record.Workspaces {
		if ws.Backup == "" {
			continue // already at the target schema
		}
		if ws.Workspace == "" {
			failures = append(failures, fmt.Sprintf("%s: cannot determine the workspace directory to migrate", ws.Database))
			continue
		}
		attempted = append(attempted, ws)
		if err := runUpdateMigration(ctx, record.Executable, ws.Workspace, home, l.file); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", ws.Workspace, err))
		}
	}
	if len(failures) == 0 {
		return nil
	}
	var restoreErrs []error
	for _, ws := range attempted {
		if err := restoreUpdateStore(ctx, ws); err != nil {
			restoreErrs = append(restoreErrs, fmt.Errorf("%s: %w", ws.Database, err))
		}
	}
	if restoreBinary {
		if err := restoreUpdateExecutable(record); err != nil {
			restoreErrs = append(restoreErrs, fmt.Errorf("executable: %w", err))
		}
	}
	if len(restoreErrs) == 0 {
		return &UpdateRolledBackError{BackupDir: record.BackupDir, Failures: failures}
	}
	return fmt.Errorf("store migration failed (%s) and the rollback failed: %w\n%s",
		strings.Join(failures, "; "), errors.Join(restoreErrs...), manualRecovery(record, restoreBinary))
}

// addGitignoreLinesWithNewBinary runs the new executable's explicit migrate
// as the .gitignore pass (UpdateGitignorePassEnv) on every workspace,
// including those whose store needed no migration, so that each gets the
// .gitignore lines the new build knows (this process is still the old build).
// It runs only after every migration succeeded; the migrations themselves never
// touch .gitignore, so a rolled-back update leaves no lines behind. Failures do
// not undo the update; they are returned as warnings.
func (l *InstallationLease) addGitignoreLinesWithNewBinary(ctx context.Context, record *InstalledUpdate) ([]GitignoreUpdate, []string) {
	home, _ := os.UserHomeDir()
	var added []GitignoreUpdate
	var warnings []string
	for _, ws := range record.Workspaces {
		if ws.Workspace == "" {
			continue
		}
		lines, err := runUpdateGitignore(ctx, record.Executable, ws.Workspace, home, l.file)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: could not add the missing .gitignore lines: %v", ws.Workspace, err))
			continue
		}
		if len(lines) > 0 {
			added = append(added, GitignoreUpdate{Workspace: ws.Workspace, Added: lines})
		}
	}
	return added, warnings
}

// runUpdateGitignore runs `migrate --workspace workspace --json` with the
// given executable under the inherited lease as the .gitignore pass and returns
// the lines it added (gitignore_added). A variable so that tests can stub it.
var runUpdateGitignore = func(ctx context.Context, executable, workspace, home string, lease *os.File) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "migrate", "--workspace", workspace, "--json")
	cmd.Dir = workspace
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, UpdateGitignorePassEnv + "=1"}
	if lease != nil {
		cmd.ExtraFiles = []*os.File{lease}
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%d", UpdateLeaseFDEnv, updateLeaseChildFD))
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, bytes.TrimSpace(append(out, stderr.Bytes()...)))
	}
	var res struct {
		GitignoreAdded []string `json:"gitignore_added"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, fmt.Errorf("read the migrate output: %w", err)
	}
	return res.GitignoreAdded, nil
}

// manualRecovery describes how to restore by hand while Flywheel is stopped.
func manualRecovery(record *InstalledUpdate, restoreBinary bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Manual recovery (stop every Flywheel process first; the record is %s):\n", filepath.Join(record.BackupDir, "update.json"))
	if restoreBinary && record.PreviousBinary != "" {
		fmt.Fprintf(&b, "  cp %q %q\n", record.PreviousBinary, record.Executable)
	}
	for _, ws := range record.Workspaces {
		if ws.Backup == "" {
			continue
		}
		fmt.Fprintf(&b, "  rm -f %q %q %q && cp %q %q\n", ws.Database+"-wal", ws.Database+"-shm", ws.Database+"-journal", ws.Backup, ws.Database)
	}
	return b.String()
}

// restoreUpdateStore writes the backup image back into the live database
// file. The backup was taken under the same exclusive lease and nothing else
// wrote the store since, so the -wal, -shm and -journal files of the migrated
// database (if any remain) only describe the migration and are removed first;
// a stale WAL must never be applied to the restored image. The existing file is
// truncated and rewritten in place (not replaced by a rename) so its device,
// inode and permissions stay the same: a stopped server records the inode of
// the database it served and refuses to restart if it changed. Rewriting in
// place is not atomic: if this fails or the process dies part way, the store is
// unusable until the backup is copied back by hand (manualRecovery, which the
// failed rollback prints; the backup and update.json stay in the record).
func restoreUpdateStore(ctx context.Context, ws UpdateWorkspaceBackup) error {
	// Open both files before touching anything, so a missing backup or an
	// unwritable database leaves the migrated store and its -wal/-journal intact.
	in, err := os.Open(ws.Backup)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(ws.Database, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(ws.Database + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.Join(err, out.Close())
		}
	}
	if err := out.Truncate(0); err != nil {
		return errors.Join(err, out.Close())
	}
	_, copyErr := io.Copy(out, in)
	if err := errors.Join(copyErr, out.Sync(), out.Close()); err != nil {
		return err
	}
	if err := syncUpdateDir(filepath.Dir(ws.Database)); err != nil {
		return err
	}
	// The image is already back; a cancelled ctx must not turn a successful
	// rollback into a reported failure.
	return store.VerifyUpdateImage(context.WithoutCancel(ctx), ws.Database, ws.SchemaVersion)
}

// restoreUpdateExecutable atomically puts the retained previous executable
// back at the installed path.
func restoreUpdateExecutable(record *InstalledUpdate) error {
	if record.PreviousBinary == "" {
		return fmt.Errorf("no previous executable recorded")
	}
	info, err := os.Stat(record.PreviousBinary)
	if err != nil {
		return err
	}
	dir := filepath.Dir(record.Executable)
	name, err := reserveTempName(dir, ".flywheel-rollback-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(name) }()
	if err := copyUpdateFile(record.PreviousBinary, name, info.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Rename(name, record.Executable); err != nil {
		return err
	}
	return syncUpdateDir(dir)
}

// reserveTempName returns an unused name in dir for copyUpdateFile (which
// creates its destination exclusively).
func reserveTempName(dir, pattern string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := errors.Join(f.Close(), os.Remove(name)); err != nil {
		return "", err
	}
	return name, nil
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
