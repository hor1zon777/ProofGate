//go:build !windows

package platform

import (
	"golang.org/x/sys/unix"
	"time"
)

func privateDirectory(dir string) error { return unix.Chmod(dir, 0700) }

func diskFree(directory string) (uint64, error) {
	var s unix.Statfs_t
	e := unix.Statfs(directory, &s)
	return uint64(s.Bavail) * uint64(s.Bsize), e
}
func processCPU() (time.Duration, error) {
	var v unix.Rusage
	e := unix.Getrusage(unix.RUSAGE_SELF, &v)
	return time.Duration(v.Utime.Nano() + v.Stime.Nano()), e
}
