package core

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ManagedInstallation is the account's common CLI/Web executable and its
// private coordination directory. Development and downloaded staging binaries
// are not automatically enrolled.
type ManagedInstallation struct {
	Executable string
	StateDir   string
}

// FindManagedInstallation recognizes the default account-wide installation,
// including legacy paths that are symlinks to that executable. Other copies
// must not write to its update state.
func FindManagedInstallation(exe string) (*ManagedInstallation, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil
	}
	canonical := filepath.Join(home, ".local", "bin", "flywheel")
	actual, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(canonical)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The account's canonical name must itself be a real file. A symbolic
	// link owned by a package manager is not an update target.
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	configured, err := filepath.EvalSymlinks(canonical)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if actual != configured {
		return nil, nil
	}
	// Coordination follows the actual executable, not XDG_CONFIG_HOME:
	// different shells/services using the same executable must share locks,
	// workspace registration and the restart endpoint.
	state := filepath.Join(filepath.Dir(filepath.Dir(configured)), "share", "flywheel", "installation")
	if err := os.MkdirAll(state, 0o700); err != nil {
		return nil, err
	}
	info, err = os.Lstat(state)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("installation state directory must be private: %s", state)
	}
	return &ManagedInstallation{Executable: configured, StateDir: state}, nil
}

// VerifyRunningBuild detects an old executable that was started just before
// replacement but only acquired a command lease after the update.
func (m *ManagedInstallation) VerifyRunningBuild() error {
	v, err := ReadVersion()
	if err != nil {
		return err
	}
	if v.Modified || !releaseCommitPattern.MatchString(v.Commit) {
		return fmt.Errorf("managed installation requires a known clean build")
	}
	return verifyReleaseIdentity(m.Executable, v.Commit, runtime.GOOS, runtime.GOARCH)
}

// RegisterWorkspace remembers stores used outside the default fleet, so an
// update can check every previously used store. It never opens a store.
func (m *ManagedInstallation) RegisterWorkspace(workspace string) error {
	return m.registerWorkspace(workspace, false)
}

// RegisterServedWorkspace records every served location even if its DB is
// temporarily missing. A DB restored or mounted later must be covered.
func (m *ManagedInstallation) RegisterServedWorkspace(workspace string) error {
	return m.registerWorkspace(workspace, true)
}

func (m *ManagedInstallation) registerWorkspace(workspace string, allowMissing bool) error {
	path, err := registeredWorkspacePath(workspace)
	if err != nil {
		return err
	}
	if !allowMissing && !storeExistsAt(path) {
		return nil
	}
	return m.registerWorkspacePath(path)
}

func registeredWorkspacePath(workspace string) (string, error) {
	path, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	// Resolve the existing ancestors as well when the workspace itself is
	// missing, so a later mount or intentional retirement uses the same key.
	for ancestor := path; ; ancestor = filepath.Dir(ancestor) {
		resolved, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			rel, err := filepath.Rel(ancestor, path)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, rel), nil
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(ancestor) == ancestor {
			return "", err
		}
	}

}

func (m *ManagedInstallation) registerWorkspacePath(path string) error {
	dir := filepath.Join(m.StateDir, "workspaces")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
	dest := filepath.Join(dir, name)
	if data, err := os.ReadFile(dest); err == nil {
		if string(data) != path {
			return fmt.Errorf("invalid workspace registry entry: %s", dest)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Create a complete entry before making it visible to other commands.
	f, err := os.CreateTemp(dir, ".workspace-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, writeErr := f.WriteString(path)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Link(f.Name(), dest); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return errors.Join(syncUpdateDir(dir), syncUpdateDir(m.StateDir))
}

// ForgetWorkspace removes only a retired workspace's registry entry, not
// the workspace or its store. The caller must exclude all managed commands
// and servers with the exclusive installation lease.
func (m *ManagedInstallation) ForgetWorkspace(workspace string) (string, error) {
	if workspace == "" {
		return "", fmt.Errorf("workspace path is required")
	}
	path, err := registeredWorkspacePath(workspace)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(m.StateDir, "workspaces")
	entry := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(path))))
	data, err := os.ReadFile(entry)
	if err != nil {
		return "", fmt.Errorf("workspace registration %s: %w", path, err)
	}
	if string(data) != path {
		return "", fmt.Errorf("invalid workspace registry entry: %s", entry)
	}
	if err := os.Remove(entry); err != nil {
		return "", err
	}
	return path, syncUpdateDir(dir)
}

// UpdateWorkspaces combines the default fleet with previously registered
// workspaces and an optional explicitly selected workspace. A missing or
// invalid registered store is not silently ignored during an update.
func (m *ManagedInstallation) UpdateWorkspaces(explicit string) ([]FleetWorkspace, error) {
	var result []FleetWorkspace
	fleet, err := DefaultFleetPath()
	if err != nil {
		return nil, err
	}
	ws, err := LoadFleetDeclaration(fleet)
	if err != nil && !errors.Is(err, ErrConfigNotFound) {
		return nil, err
	}
	result = append(result, ws...)
	dir := filepath.Join(m.StateDir, "workspaces")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".workspace-") {
			continue
		}
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("invalid workspace registry entry: %s", e.Name())
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		path := string(data)
		if !filepath.IsAbs(path) || e.Name() != fmt.Sprintf("%x", sha256.Sum256(data)) {
			return nil, fmt.Errorf("invalid workspace registry entry: %s", e.Name())
		}
		result = append(result, FleetWorkspace{Name: FleetNameFromPath(path), Path: path})
	}
	if explicit == "" {
		explicit = os.Getenv(WorkspaceEnvVar)
	}
	if explicit != "" {
		path, err := ResolveWorkspaceDir(explicit)
		if err != nil {
			return nil, err
		}
		result = append(result, FleetWorkspace{Name: FleetNameFromPath(path), Path: path})
	}
	return result, nil
}
