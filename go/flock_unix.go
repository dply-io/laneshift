//go:build unix

package laneshift

import (
	"os"
	"syscall"
)

// flock is PHP's flock: what FileSessionHandler takes around session files. Closing the file releases it.
func flock(f *os.File, exclusive bool) error {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	return syscall.Flock(int(f.Fd()), how)
}
