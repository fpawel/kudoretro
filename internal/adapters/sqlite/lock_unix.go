//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package sqlite

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

var (
	errDatabaseLockBusy = errors.New("database lock is held")
)

func lockDatabaseFile(file *os.File) error {
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return errDatabaseLockBusy
		}
		return fmt.Errorf("flock database lock: %w", err)
	}
	return nil
}

func unlockDatabaseFile(file *os.File) error {
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN); err != nil {
		return fmt.Errorf("unlock database lock: %w", err)
	}
	return nil
}
