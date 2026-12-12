//go:build darwin || linux

package team

import (
	"errors"
	"os"
	"syscall"
)

// stateLockExclusive takes a non-blocking exclusive advisory lock.
func stateLockExclusive(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errOfficeAlreadyRunning
	}
	return err
}

func stateUnlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
