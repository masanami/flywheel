package core

import "time"

// lockStaleThreshold は排他の heartbeat が回収の時間を過ぎたと見る閾値（ReadCycleStatus・RequestCycleStop と同じ値）。
func (s *Store) lockStaleThreshold() time.Duration {
	if s.lockStaleAfter > 0 {
		return s.lockStaleAfter
	}
	return defaultLockStaleAfter
}
