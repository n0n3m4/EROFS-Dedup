package main

import (
	"os"
	"syscall"
	"unsafe"
)

var procLockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

// lockFile takes a non-blocking lock on f (exclusive or shared), released
// when f is closed. Unlike flock it is mandatory: others can't write the
// locked range, which covers the whole file.
func lockFile(f *os.File, excl bool) error {
	const failImmediately, exclusive = 1, 2
	flags := uint32(failImmediately)
	if excl {
		flags |= exclusive
	}
	var ol syscall.Overlapped
	r, _, err := procLockFileEx.Call(f.Fd(), uintptr(flags), 0, 0xFFFFFFFF, 0xFFFFFFFF, uintptr(unsafe.Pointer(&ol)))
	if r == 0 {
		return err
	}
	return nil
}
