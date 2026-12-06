//go:build unix

package main

import (
	"os"
	"syscall"
)

// lockFile takes a non-blocking advisory lock on f (exclusive or shared).
func lockFile(f *os.File, excl bool) error {
	how := syscall.LOCK_SH
	if excl {
		how = syscall.LOCK_EX
	}
	return syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
}
