package core

// このファイルは、1 つのベンチマークの実行を回すプロセスを 1 つにする排他と、回し始められなかった実行の扱いを持つ。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// benchmarkRunnerLockFile は評価の場所の排他のファイル。中身は、回し始めたプロセスの PID。
const benchmarkRunnerLockFile = "runner.lock"

// lockBenchmarkRunner は実行 runID を回す排他（flock）を取る。ほかが持っていれば ErrValidation。排他はプロセスが
// 終われば（落ちても）OS が外す。announce は、このプロセスが回し始めたことを PID で残す。
func (s *Store) lockBenchmarkRunner(runID int64) (announce func() error, unlock func(), err error) {
	path := filepath.Join(s.benchmarkPlace(runID), benchmarkRunnerLockFile)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open %s: %w", ErrStoreError, path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil, fmt.Errorf("%w: benchmark run %s is already being run by another process", ErrValidation, formatBenchmarkRunID(runID))
		}
		return nil, nil, fmt.Errorf("%w: lock %s: %w", ErrStoreError, path, err)
	}
	// 前の回すプロセスの PID を残さない。
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%w: clear %s: %w", ErrStoreError, path, err)
	}
	announce = func() error {
		if _, err := f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0); err != nil {
			return fmt.Errorf("%w: write %s: %w", ErrStoreError, path, err)
		}
		return nil
	}
	return announce, func() { _ = f.Close() }, nil
}

// BenchmarkRunnerPID は実行 id を回し始めたと名乗ったプロセスの PID を返す。まだ無ければ 0。
func (s *Store) BenchmarkRunnerPID(id string) int {
	place, err := s.BenchmarkWorkspace(id)
	if err != nil {
		return 0
	}
	data, err := os.ReadFile(filepath.Join(place, benchmarkRunnerLockFile))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

// AbandonBenchmarkRun は、回すプロセスを起動できなかった実行を、すぐに「中断」と読めるようにする（heartbeat を最も古くする）。
// 枠が空くので、回収の時間を待たずに次を始められる。呼ぶのは、回すプロセスがいないと分かっているときだけ。
func (s *Store) AbandonBenchmarkRun(ctx context.Context, id string) error {
	runID, ok := parseBenchmarkRunID(id)
	if !ok {
		return fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE benchmark_run SET heartbeat_at = ? WHERE id = ? AND state IN (?, ?)`,
			formatTimestamp(time.Unix(0, 0).UTC()), runID, string(BenchmarkStateRunning), string(BenchmarkStateWaitingCycle))
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	return nil
}
