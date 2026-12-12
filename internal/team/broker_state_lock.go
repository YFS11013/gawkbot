package team

// Office single-instance lock.
//
// One office (one state file) must be served by exactly one broker process.
// Two brokers on the same state file lose updates silently: the state write
// sequence guard is process-local (broker_persistence.go), so a stale
// instance can overwrite newer state — observed 2026-12-11 when a weekly
// scheduler job vanished after overlapping manual restarts. The lock is a
// sidecar file (<statePath>.lock), NOT the state file itself: state saves
// replace the file via rename, and a held handle on it would make every
// save fail on Windows. Different offices lock different sidecars and run
// concurrently; the lock only fences duplicates of the same office.
//
// Acquired at the top of Broker.Start (never in NewBrokerAt, which tests
// use freely) and released by Stop. RestartBrokerListener reuses the same
// process's hold and does not re-acquire.

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// errOfficeAlreadyRunning marks lock contention so callers (watchdog
// resume paths, launcher) can tell a duplicate instance from a real error.
var errOfficeAlreadyRunning = errors.New("office already running")

// acquireStateLock takes the non-blocking exclusive lock for this broker's
// office. It is a no-op when already held by this broker.
func (b *Broker) acquireStateLock() error {
	b.stateLockMu.Lock()
	held := b.stateLockFile != nil
	b.stateLockMu.Unlock()
	if held {
		return nil
	}
	if b.statePath == "" {
		return nil
	}
	lockPath := b.statePath + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return fmt.Errorf("office lock: mkdir: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("office lock: open %s: %w", lockPath, err)
	}
	if err := stateLockExclusive(f); err != nil {
		_ = f.Close()
		if errors.Is(err, errOfficeAlreadyRunning) {
			return fmt.Errorf("%w: state lock held at %s; another broker for this office is already running", errOfficeAlreadyRunning, lockPath)
		}
		return fmt.Errorf("office lock: lock %s: %w", lockPath, err)
	}
	// Best-effort diagnostics: who holds it (helps the next postmortem).
	// Truncate first so restarts do not accumulate stale pid lines.
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "pid=%d\n", os.Getpid())
	b.stateLockMu.Lock()
	b.stateLockFile = f
	b.stateLockMu.Unlock()
	log.Printf("broker: office lock acquired (%s, pid %d)", lockPath, os.Getpid())
	return nil
}

// releaseStateLock drops the office lock. Safe to call repeatedly and on a
// broker that never acquired it.
func (b *Broker) releaseStateLock() {
	b.stateLockMu.Lock()
	f := b.stateLockFile
	b.stateLockFile = nil
	b.stateLockMu.Unlock()
	if f == nil {
		return
	}
	_ = stateUnlockFile(f)
	_ = f.Close()
}
