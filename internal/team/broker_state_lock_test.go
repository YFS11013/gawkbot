package team

import (
	"errors"
	"path/filepath"
	"testing"
)

// TestStateLockExcludesSecondBrokerForSameOffice pins the single-instance
// fence: two brokers bound to the same state file must not both hold the
// office lock, and the lock must free up on release so a restarted broker
// (the watchdog path) can take over.
func TestStateLockExcludesSecondBrokerForSameOffice(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "broker-state.json")
	b1 := newTestBrokerAt(t, statePath)
	b2 := newTestBrokerAt(t, statePath)

	if err := b1.acquireStateLock(); err != nil {
		t.Fatalf("first acquire must succeed: %v", err)
	}
	// Same broker re-acquiring is an idempotent no-op (Start may be retried
	// after a partial failure; RestartBrokerListener never re-acquires).
	if err := b1.acquireStateLock(); err != nil {
		t.Fatalf("same-broker re-acquire must be a no-op: %v", err)
	}
	if err := b2.acquireStateLock(); !errors.Is(err, errOfficeAlreadyRunning) {
		t.Fatalf("second broker acquire err = %v, want errOfficeAlreadyRunning", err)
	}

	b1.releaseStateLock()
	if err := b2.acquireStateLock(); err != nil {
		t.Fatalf("acquire after release must succeed: %v", err)
	}
	b2.releaseStateLock()
	// Double release must not panic or corrupt state.
	b2.releaseStateLock()
}

// newTestBrokerAt builds a broker on an explicit state path without the
// team-room seeding newTestBroker applies.
func newTestBrokerAt(t *testing.T, statePath string) *Broker {
	t.Helper()
	b := NewBrokerAt(statePath)
	t.Cleanup(b.Stop)
	return b
}
