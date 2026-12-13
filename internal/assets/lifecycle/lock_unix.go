//go:build !windows

package lifecycle

import (
	"errors"
	"os"
	"syscall"
)

// lockFile takes a non-blocking exclusive flock. The lock is tied to the open
// file description, so it is released by the kernel when the descriptor is
// closed or the process dies.
func lockFile(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func unlockFile(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}

// isLockBusy reports whether err means another descriptor already holds the
// lock (as opposed to a real I/O error).
func isLockBusy(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}
