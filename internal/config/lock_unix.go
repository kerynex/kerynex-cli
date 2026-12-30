//go:build !windows

package config

import (
	"os"

	"golang.org/x/sys/unix"
)

func tryLock(file *os.File, shared bool) error {
	mode := unix.LOCK_EX
	if shared {
		mode = unix.LOCK_SH
	}
	return unix.Flock(int(file.Fd()), mode|unix.LOCK_NB)
}
