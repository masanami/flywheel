package core

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Issue writes and their reconciliation are exclusive per target, including
// across CLI/server processes. The OS releases this lock on process exit. The
// file lives under the existing ignored runs directory, not in the export.
func (s *Store) tryIssueWriteLock(target string) (unlock func(), err error) {
	dir := filepath.Join(s.workspace, flywheelDirName, "runs", "issue-locks")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, target+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
