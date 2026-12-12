//go:build windows

package team

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// stateLockExclusive takes a non-blocking exclusive byte-range lock.
// Mirrors internal/workspaces/flock_windows.go; kept local to avoid a
// team -> workspaces dependency for one small helper.
func stateLockExclusive(f *os.File) error {
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return errOfficeAlreadyRunning
	}
	return err
}

func stateUnlockFile(f *os.File) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}
