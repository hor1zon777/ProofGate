//go:build !windows

package platform

import (
	"golang.org/x/sys/unix"
	"os"
	"time"
)

func privateDirectory(dir string) error { return unix.Chmod(dir, 0700) }

func restricted(path string) bool {
	var st unix.Stat_t
	return unix.Lstat(path, &st) == nil && st.Mode&0077 == 0 && int(st.Uid) == os.Geteuid()
}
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
