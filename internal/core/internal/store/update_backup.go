package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// ErrUpdateActive means that an update would interrupt recorded work.
// An unfinished record is treated conservatively as active, even if stale.
var ErrUpdateActive = errors.New("workspace has unfinished work")

// InspectUpdate reads the existing schema without running migrations. The
// caller must keep Flywheel writers excluded until the update is complete.
func InspectUpdate(ctx context.Context, path string) (int, error) {
	db, err := openUpdateReadOnly(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	return inspectUpdate(ctx, db)
}

// ReadSchemaVersion は path の既存のストアのスキーマ版を、読み取り専用で開いて読む（移行しない）。
// スキーマが無ければ ErrNoSchema を返す。
func ReadSchemaVersion(ctx context.Context, path string) (int, error) {
	db, err := openUpdateReadOnly(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	return readVersion(ctx, db)
}

func readVersion(ctx context.Context, db *sql.DB) (int, error) {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, classifyErr(err)
	}
	if version < 1 {
		return 0, ErrNoSchema
	}
	return version, nil
}

func openUpdateReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", OmitHost: true, Path: abs, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func inspectUpdate(ctx context.Context, db *sql.DB) (int, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, err
	}
	if version < 1 {
		return 0, fmt.Errorf("%w: invalid workspace schema version: %d", ErrNoSchema, version)
	}
	// Each check is required for schemas containing its table. Missing tables
	// in a declared schema are errors, not evidence that a workspace is idle.
	for _, check := range []struct {
		since int
		query string
		kind  string
	}{
		{4, "SELECT EXISTS (SELECT 1 FROM cycle WHERE ended_at IS NULL)", "cycle"},
		{4, "SELECT EXISTS (SELECT 1 FROM run WHERE result IS NULL)", "run"},
		{4, "SELECT EXISTS (SELECT 1 FROM lock)", "cycle lock"},
		{19, "SELECT EXISTS (SELECT 1 FROM contract_run WHERE ended_at IS NULL)", "delegation"},
		{32, "SELECT EXISTS (SELECT 1 FROM chat_message WHERE state = 'replying')", "chat reply"},
		{41, "SELECT EXISTS (SELECT 1 FROM chat_prompt WHERE state = 'pending')", "chat prompt"},
	} {
		if version < check.since {
			continue
		}
		var active bool
		if err := tx.QueryRowContext(ctx, check.query).Scan(&active); err != nil {
			return 0, err
		}
		if active {
			return 0, fmt.Errorf("%w: %s", ErrUpdateActive, check.kind)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return version, nil
}

// BackupUpdate writes one consistent standalone SQLite image, including every
// committed WAL transaction, only when targetVersion requires migration. The
// destination must be in a newly created private backup directory. It does
// not open the store through OpenExisting (which could migrate it).
// The caller must exclude all writers throughout inspection, backup and apply.
func BackupUpdate(ctx context.Context, path, dest string, targetVersion int) (bool, error) {
	return backupImage(ctx, path, dest, targetVersion, true)
}

// BackupForMigration is BackupUpdate for the explicit migrate command: the
// same consistent VACUUM INTO image, without refusing unfinished work.
func BackupForMigration(ctx context.Context, path, dest string, targetVersion int) (bool, error) {
	return backupImage(ctx, path, dest, targetVersion, false)
}

func backupImage(ctx context.Context, path, dest string, targetVersion int, refuseActive bool) (bool, error) {
	db, err := openUpdateReadOnly(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = db.Close() }()
	var version int
	if refuseActive {
		version, err = inspectUpdate(ctx, db)
	} else {
		version, err = readVersion(ctx, db)
	}
	if err != nil {
		return false, err
	}
	if version > targetVersion {
		return false, fmt.Errorf("workspace schema %d is newer than target schema %d: %w", version, targetVersion, ErrTooNew)
	}
	if version == targetVersion {
		return false, nil
	}
	// Reserve the path exclusively; SQLite VACUUM INTO accepts an empty file.
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(dest)
		}
	}()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dest); err != nil {
		return false, fmt.Errorf("backup workspace: %w", err)
	}
	if err := VerifyUpdateImage(ctx, dest, version); err != nil {
		return false, err
	}
	f, err = os.OpenFile(dest, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(syncErr, closeErr); err != nil {
		return false, err
	}
	complete = true
	return true, nil
}

// VerifyUpdateImage checks the schema version and integrity of a standalone
// SQLite image without using any version-specific tables or columns.
func VerifyUpdateImage(ctx context.Context, dest string, version int) error {
	db, err := openUpdateReadOnly(dest)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var got int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&got); err != nil {
		return err
	}
	if got != version {
		return fmt.Errorf("backup schema version %d, want %d", got, version)
	}
	var check string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return fmt.Errorf("backup integrity check failed: %s", check)
	}
	return nil
}
