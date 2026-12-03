package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// ErrUpdateWorkspaceActive indicates unfinished recorded work.
var ErrUpdateWorkspaceActive = store.ErrUpdateActive

// UpdateWorkspaceBackup identifies the pre-update state and, when migration is
// necessary, the SQLite image that can restore it. The backup contains the DB
// only, not the workspace's repositories, settings, or other files.
type UpdateWorkspaceBackup struct {
	// Workspace is the workspace directory whose store is Database; the
	// explicit migration operation addresses the store through it.
	Workspace     string `json:"workspace,omitempty"`
	Database      string `json:"database"`
	SchemaVersion int    `json:"schema_version"`
	Backup        string `json:"backup,omitempty"`
}

// PrepareUpdateWorkspaces validates the full workspace set before making any
// backups. It never migrates a store. It must be called while all writers are
// excluded, and that exclusion must continue until the update is complete.
func PrepareUpdateWorkspaces(ctx context.Context, workspaces []FleetWorkspace, currentSchema, targetSchema int, backupDir string) ([]UpdateWorkspaceBackup, error) {
	if currentSchema < 1 || targetSchema < currentSchema {
		return nil, fmt.Errorf("unsupported update schema direction: %d -> %d", currentSchema, targetSchema)
	}
	result, err := inspectUpdateWorkspaces(ctx, workspaces, currentSchema)
	if err != nil {
		return nil, err
	}
	for i := range result {
		entry := &result[i]
		if entry.SchemaVersion == targetSchema {
			continue
		}
		dest := filepath.Join(backupDir, fmt.Sprintf("workspace-%d.db", i+1))
		made, err := store.BackupUpdate(ctx, entry.Database, dest, targetSchema)
		if err != nil {
			return nil, fmt.Errorf("workspace %s: %w", entry.Database, err)
		}
		if !made {
			return nil, fmt.Errorf("workspace changed during update: %s", entry.Database)
		}
		entry.Backup = dest
	}
	return result, nil
}

// CheckUpdateWorkspaces performs the maintenance preflight without backups
// or migrations. The caller must prevent new work until the definitive check
// under the exclusive update lease.
func CheckUpdateWorkspaces(ctx context.Context, workspaces []FleetWorkspace, currentSchema int) error {
	_, err := inspectUpdateWorkspaces(ctx, workspaces, currentSchema)
	return err
}

func inspectUpdateWorkspaces(ctx context.Context, workspaces []FleetWorkspace, currentSchema int) ([]UpdateWorkspaceBackup, error) {
	result := make([]UpdateWorkspaceBackup, 0, len(workspaces))
	seen := map[string]bool{}
	for _, ws := range workspaces {
		path, err := filepath.EvalSymlinks(storeDBPath(ws.Path))
		if err != nil {
			return nil, fmt.Errorf("workspace %s: %w (if permanently retired, remove it from the fleet and use update --forget-workspace %q after stopping Flywheel)", ws.Name, err, ws.Path)
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		fi, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("workspace %s: database is not a regular file", ws.Name)
		}
		version, err := store.InspectUpdate(ctx, path)
		if err != nil {
			return nil, fmt.Errorf("workspace %s: %w", ws.Name, err)
		}
		if version > currentSchema {
			return nil, fmt.Errorf("workspace %s: schema %d cannot be safely inspected by this version (schema %d)", ws.Name, version, currentSchema)
		}
		result = append(result, UpdateWorkspaceBackup{Workspace: ws.Path, Database: path, SchemaVersion: version})
	}
	return result, nil
}

// FrozenUpdateWorkspace identifies what the running Web server was actually
// serving before an update. A changed fleet declaration must not silently
// introduce an unprotected store during the update restart.
type FrozenUpdateWorkspace struct {
	Workspace FleetWorkspace
	Database  string
	Device    string
	Inode     string
}

// FreezeUpdateFleet snapshots the actual served locations and DB identity
// before the update. No store is opened or changed.
func FreezeUpdateFleet(workspaces []FleetWorkspace) ([]FrozenUpdateWorkspace, error) {
	result := make([]FrozenUpdateWorkspace, 0, len(workspaces))
	for _, ws := range workspaces {
		path, err := filepath.EvalSymlinks(ws.Path)
		if err != nil {
			return nil, err
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		db, err := filepath.EvalSymlinks(storeDBPath(path))
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(db)
		if err != nil {
			return nil, err
		}
		stat, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("cannot identify served database: %s", db)
		}
		result = append(result, FrozenUpdateWorkspace{
			Workspace: FleetWorkspace{Name: ws.Name, Path: path}, Database: db,
			Device: fmt.Sprint(stat.Dev), Inode: fmt.Sprint(stat.Ino),
		})
	}
	return result, nil
}

// RestoreUpdateFleet checks the exact locations and file identities before
// a restarted server may open or migrate any store.
func RestoreUpdateFleet(frozen []FrozenUpdateWorkspace) ([]FleetWorkspace, error) {
	workspaces := make([]FleetWorkspace, 0, len(frozen))
	for _, ws := range frozen {
		workspaces = append(workspaces, ws.Workspace)
	}
	current, err := FreezeUpdateFleet(workspaces)
	if err != nil {
		return nil, err
	}
	for i := range frozen {
		if current[i] != frozen[i] {
			return nil, fmt.Errorf("served database changed during update: %s", frozen[i].Database)
		}
	}
	return workspaces, nil
}

// HasOldUpdateWorkspaces reports, read-only, whether any of the workspaces
// has a store older than currentSchema (a same-build update then migrates
// it). It fails like the update preflight for unfinished work or a missing
// or too-new store.
func HasOldUpdateWorkspaces(ctx context.Context, workspaces []FleetWorkspace, currentSchema int) (bool, error) {
	found, err := inspectUpdateWorkspaces(ctx, workspaces, currentSchema)
	if err != nil {
		return false, err
	}
	for _, ws := range found {
		if ws.SchemaVersion < currentSchema {
			return true, nil
		}
	}
	return false, nil
}
