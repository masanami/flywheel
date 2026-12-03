package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// ErrUpdateInUse reports a competing command or update. A caller must not
// interrupt a process in order to acquire this lock.
var ErrUpdateInUse = errors.New("flywheel installation is in use")

// InstallationLease keeps the installation stable for a command (shared) or
// an update (exclusive). The lock file must have a stable path independent of
// the binary inode, which is replaced on update. It is never unlinked.
type InstallationLease struct {
	file      *os.File
	exclusive bool
	// inheritedUpdate is set when the lease is the updating process's
	// exclusive lease passed to its migrate child (AdoptUpdateLease).
	inheritedUpdate bool
	// gitignorePass is set on an inherited update lease when the update starts
	// migrate only to add the missing .gitignore lines (UpdateGitignorePassEnv).
	gitignorePass bool
}

// HeldByUpdate reports whether this lease is an updating process's exclusive
// lease inherited by the migrate it started. The update keeps its own backups
// under the installation's update record, so that migrate takes none.
func (l *InstallationLease) HeldByUpdate() bool {
	return l != nil && l.inheritedUpdate
}

// AcquireInstallationLease acquires a non-blocking lock in a private,
// existing installation state directory.
func AcquireInstallationLease(stateDir string, exclusive bool) (*InstallationLease, error) {
	return acquireInstallationLease(stateDir, "installation.lock", exclusive)
}

// AcquireUpdateIntent serializes update attempts and prevents a competing
// server from starting during the handoff. Ordinary CLI commands use the
// shared installation lease, so admitted tasks can start their own children.
func (m *ManagedInstallation) AcquireUpdateIntent() (*InstallationLease, error) {
	return acquireInstallationLease(m.StateDir, "update-intent.lock", true)
}

// WaitUpdateIntent waits until the updater releases its serialization lock.
// Used only after the updater disconnects without sending a restart request.
func (m *ManagedInstallation) WaitUpdateIntent(ctx context.Context) error {
	for {
		l, err := acquireInstallationLease(m.StateDir, "update-intent.lock", false)
		if err == nil {
			return l.Close()
		}
		if !errors.Is(err, ErrUpdateInUse) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// AcquireServerControlLease reserves the single managed Web server endpoint.
func (m *ManagedInstallation) AcquireServerControlLease() (*InstallationLease, error) {
	return acquireInstallationLease(m.StateDir, "server.lock", true)
}

// ServerHandoffFD preserves the existing server lock's open file description
// across exec, so no competing server can take ownership during restart.
func (l *InstallationLease) ServerHandoffFD() (int, error) {
	if l == nil || l.file == nil || !l.exclusive || filepath.Base(l.file.Name()) != "server.lock" {
		return -1, fmt.Errorf("server handoff requires the server lease")
	}
	fd := l.file.Fd()
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_SETFD, 0); errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

// AdoptServerControlLease validates and takes ownership of an inherited lock
// from the original server process after exec. It must be the stable lock file.
func (m *ManagedInstallation) AdoptServerControlLease(fd int) (*InstallationLease, error) {
	if fd < 3 {
		return nil, fmt.Errorf("invalid inherited server lease")
	}
	path := filepath.Join(m.StateDir, "server.lock")
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		return nil, fmt.Errorf("invalid inherited server lease")
	}
	syscall.CloseOnExec(fd)
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	want, err := os.Lstat(path)
	if err != nil || !want.Mode().IsRegular() || !os.SameFile(info, want) {
		_ = f.Close()
		return nil, fmt.Errorf("inherited server lease does not match installation")
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &InstallationLease{file: f, exclusive: true}, nil
}

// UpdateLeaseFDEnv names the inherited file descriptor of the updating
// process's exclusive installation lease. The update passes it to the
// migrate command it starts, so the child migrates under that same lease
// (the same open file description) instead of competing with it.
const UpdateLeaseFDEnv = "FLYWHEEL_UPDATE_LEASE_FD"

// UpdateGitignorePassEnv, set to "1" together with UpdateLeaseFDEnv, tells the
// migrate child that every store migration of the update has succeeded and
// that this run only adds the missing .flywheel/.gitignore lines. A migrate
// that migrates for an update never touches .gitignore, so a rolled-back
// update leaves no added lines behind.
const UpdateGitignorePassEnv = "FLYWHEEL_UPDATE_GITIGNORE_PASS"

// MarkUpdateGitignorePass marks an inherited update lease (HeldByUpdate) as
// the .gitignore pass of UpdateGitignorePassEnv. It does nothing otherwise.
func (l *InstallationLease) MarkUpdateGitignorePass() {
	if l.HeldByUpdate() {
		l.gitignorePass = true
	}
}

// updateLeaseChildFD is the descriptor number the lease has in the child
// (exec.Cmd.ExtraFiles[0]).
const updateLeaseChildFD = 3

// AdoptUpdateLease validates an inherited exclusive installation lease. The
// descriptor must refer to this installation's stable lock file and must hold
// (or be able to take) the exclusive lock without waiting: a descriptor that
// does not own the update's lock fails while the update holds it.
func (m *ManagedInstallation) AdoptUpdateLease(raw string) (*InstallationLease, error) {
	fd, err := strconv.Atoi(raw)
	if err != nil || fd < 3 {
		return nil, fmt.Errorf("invalid inherited update lease")
	}
	path := filepath.Join(m.StateDir, "installation.lock")
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		return nil, fmt.Errorf("invalid inherited update lease")
	}
	syscall.CloseOnExec(fd)
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	want, err := os.Lstat(path)
	if err != nil || !want.Mode().IsRegular() || !os.SameFile(info, want) {
		_ = f.Close()
		return nil, fmt.Errorf("inherited update lease does not match installation")
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrUpdateInUse
		}
		return nil, err
	}
	return &InstallationLease{file: f, exclusive: true, inheritedUpdate: true}, nil
}

// AcquireCommandLease checks admission and keeps the binary stable for the
// lifetime of the command. Existing commands retain their shared lease.
func (m *ManagedInstallation) AcquireCommandLease() (*InstallationLease, error) {
	l, err := AcquireInstallationLease(m.StateDir, false)
	if err != nil {
		return nil, err
	}
	// Source/development installs can still run commands, but are not
	// eligible for self-update unless a clean release identity is present.
	if stampRevision != "" && stampModified == "false" {
		if err := m.VerifyRunningBuild(); err != nil {
			_ = l.Close()
			return nil, err
		}
	}
	return l, nil
}

// AcquireRestartCommandLease waits for an exclusive lease to be released
// after a crashed updater or a competing attempt. The caller must already
// own the inherited, validated server control lease.
func (m *ManagedInstallation) AcquireRestartCommandLease(ctx context.Context) (*InstallationLease, error) {
	for {
		lease, err := m.AcquireCommandLease()
		if !errors.Is(err, ErrUpdateInUse) {
			return lease, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// AcquireServeCommandLease also checks the update intent before starting a
// new server. An exec handoff from the original server does not use this gate.
func (m *ManagedInstallation) AcquireServeCommandLease() (*InstallationLease, error) {
	intent, err := acquireInstallationLease(m.StateDir, "update-intent.lock", false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = intent.Close() }()
	return m.AcquireCommandLease()
}

func acquireInstallationLease(stateDir, name string, exclusive bool) (*InstallationLease, error) {
	f, err := os.OpenFile(filepath.Join(stateDir, name), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("inspect installation lock: %w", err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("installation lock is not a regular file")
	}
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrUpdateInUse
		}
		return nil, err
	}
	return &InstallationLease{file: f, exclusive: exclusive}, nil
}

// Close releases the lock. The file remains for future commands.
func (l *InstallationLease) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	return f.Close()
}
