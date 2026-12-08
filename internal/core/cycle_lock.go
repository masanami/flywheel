package core

// このファイルは、サイクルの排他の名前と、順番を決める名前付きの排他（backup・base_sync）を持つ
// （docs/features/core-redesign.md §側ごとの排他と、側ごとの周の記録）。どれも lock 表の行で持つ。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	// cycleLockName は側を分けない排他の名前。分ける前の版のプロセスと、段を分けずに通す周（側の指定なし）が持つ。
	// 生きていれば、どの側も始めない。
	cycleLockName      = "cycle"
	cyclePlanLockName  = "cycle_plan"
	cycleExecLockName  = "cycle_exec"
	cycleRetroLockName = "cycle_retro"

	// backupLockName・baseSyncLockName は、両側が同じ時に通らないようにする処理（書き出し・手元のクローンの同期）の排他。
	backupLockName   = "backup"
	baseSyncLockName = "base_sync"
)

// namedLockReleaseAttempts は、順番を決める排他を放すのをストアの混雑で繰り返す回数（間に待ちを置く）。
const namedLockReleaseAttempts = 5

// defaultNamedLockPoll は、順番を決める排他が空くのを待つときに読み直す間隔。
const defaultNamedLockPoll = 200 * time.Millisecond

// allCycleLockNames は周の排他の名前の全部。走っているサイクルを 1 つ選ぶときは、この順（分けない・実行の側・計画の側・振り返りの側）に見る。
var allCycleLockNames = []string{cycleLockName, cycleExecLockName, cyclePlanLockName, cycleRetroLockName}

// cycleLockNamesBlocking は、側 side の周の開始を断る排他の名前を返す。側を分けない周は、どの排他があっても始めない。
func cycleLockNamesBlocking(side CycleSide) []string {
	switch side {
	case CycleSidePlan:
		return []string{cycleLockName, cyclePlanLockName}
	case CycleSideExec:
		return []string{cycleLockName, cycleExecLockName}
	case CycleSideRetro:
		return []string{cycleLockName, cycleRetroLockName}
	}
	return allCycleLockNames
}

// cycleLockNameFor は側 side の周が取る排他の名前を返す。
func cycleLockNameFor(side CycleSide) string {
	switch side {
	case CycleSidePlan:
		return cyclePlanLockName
	case CycleSideExec:
		return cycleExecLockName
	case CycleSideRetro:
		return cycleRetroLockName
	}
	return cycleLockName
}

// loadCycleLocks は names の排他のうち行があるものを、names の順に返す。
func loadCycleLocks(ctx context.Context, tx *sql.Tx, names []string) ([]*lockRow, error) {
	var out []*lockRow
	for _, name := range names {
		l, err := loadLockByName(ctx, tx, name)
		if err != nil {
			return nil, err
		}
		if l != nil {
			out = append(out, l)
		}
	}
	return out, nil
}

// liveLocks は locks のうち、heartbeat が回収の時間以内のもの。
func liveLocks(locks []*lockRow, now time.Time, threshold time.Duration) []*lockRow {
	var out []*lockRow
	for _, l := range locks {
		if now.Sub(l.HeartbeatAt) <= threshold {
			out = append(out, l)
		}
	}
	return out
}

// lockReclaimable は排他を回収してよいか（heartbeat が回収の時間より古く、かつ保持者のプロセスが生きていない）。
func (s *Store) lockReclaimable(l *lockRow, now time.Time) bool {
	return now.Sub(l.HeartbeatAt) > s.lockStaleThreshold() && !isRunProcessAlive(l.Host, l.PID)
}

// acquireNamedLock は名前付きの排他 name を周 cycleID の名で取り、放す関数を返す。生きている保持者がいる間は待つ
// （上限なし。保持者が止まっていれば回収して取る）。待つ間も、周 cycleID の周の排他の heartbeat を更新する
// （周が中断されて ctx と別の context で待つときを含む）。ctx が取り消されたら、そのエラーを返す。
//
// 排他の heartbeat は更新しない（回収には保持者のプロセスが生きていないことも要るので、長く持っても奪われない）。
func (s *Store) acquireNamedLock(ctx context.Context, name, cycleID string) (release func(), err error) {
	holder, ok := parseCycleID(cycleID)
	if !ok {
		return nil, ErrValidation
	}
	poll := s.namedLockPoll
	if poll <= 0 {
		poll = defaultNamedLockPoll
	}
	var stopHeartbeat func()
	defer func() {
		if stopHeartbeat != nil {
			stopHeartbeat()
		}
	}()
	for {
		acquired, err := s.tryNamedLock(ctx, name, holder)
		if err != nil && ctx.Err() != nil {
			// 待ちの途中で ctx が切れると、database/sql がトランザクションを先に巻き戻し、
			// 「transaction has already been committed or rolled back」が返ることがある。呼び手には ctx の誤りを返す。
			return nil, ctx.Err()
		}
		if err != nil && !errors.Is(err, ErrStoreBusy) {
			return nil, err
		}
		if acquired {
			return func() {
				// 放せないと、同じプロセスのもう片方の側が待ち続けるので、ストアが混んでいれば繰り返す。
				// それでも放せなかった行は、この周を終えるとき（releaseTurnLocksIfHolder）に放す。
				for i := 0; i < namedLockReleaseAttempts; i++ {
					if err := s.releaseNamedLock(context.WithoutCancel(ctx), name, cycleID); !errors.Is(err, ErrStoreBusy) {
						return
					}
					time.Sleep(poll)
				}
			}, nil
		}
		if stopHeartbeat == nil {
			stopHeartbeat = s.KeepCycleLock(context.WithoutCancel(ctx), cycleID)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}

// tryNamedLock は排他 name が空いているか回収できるときに取る。生きている保持者がいれば false（何も書かない）。
func (s *Store) tryNamedLock(ctx context.Context, name string, holder int64) (bool, error) {
	now := s.currentTime()
	held := false
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		l, err := loadLockByName(ctx, tx, name)
		held = err == nil && l != nil && !s.lockReclaimable(l, now)
		return err
	}); err != nil {
		return false, classifyReadWriteErr(err)
	}
	if held {
		return false, nil
	}
	host, err := os.Hostname()
	if err != nil {
		return false, fmt.Errorf("core: lock %s: hostname: %w", name, err)
	}
	acquired := false
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		acquired = false
		l, err := loadLockByName(ctx, tx, name)
		if err != nil {
			return err
		}
		if l != nil {
			if !s.lockReclaimable(l, now) {
				return nil
			}
			if err := deleteLock(ctx, tx, name); err != nil {
				return err
			}
		}
		if _, err := insertLock(ctx, tx, insertLockInput{
			Name: name, Holder: holder, PID: int64(os.Getpid()), Host: host, AcquiredAt: now, HeartbeatAt: now,
		}); err != nil {
			return err
		}
		acquired = true
		return nil
	})
	if err != nil {
		return false, classifyReadWriteErr(err)
	}
	return acquired, nil
}

// releaseTurnLocksIfHolder は、順番を決める排他のうち、保持者が周 cycleID のものを解放する（周を終えるとき）。
func releaseTurnLocksIfHolder(ctx context.Context, tx *sql.Tx, cycleID string) error {
	locks, err := loadCycleLocks(ctx, tx, []string{backupLockName, baseSyncLockName})
	if err != nil {
		return err
	}
	for _, l := range locks {
		if l.Holder != cycleID {
			continue
		}
		if err := deleteLock(ctx, tx, l.Name); err != nil {
			return err
		}
	}
	return nil
}

// releaseNamedLock は排他 name の保持者が周 cycleID であれば解放する。
func (s *Store) releaseNamedLock(ctx context.Context, name, cycleID string) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		l, err := loadLockByName(ctx, tx, name)
		if err != nil || l == nil || l.Holder != cycleID {
			return err
		}
		return deleteLock(ctx, tx, name)
	})
	return classifyReadWriteErr(err)
}
