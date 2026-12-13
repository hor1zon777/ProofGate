//go:build !windows

package platform

import "golang.org/x/sys/unix"

func privateDirectory(dir string) error { return unix.Chmod(dir, 0700) }

func diskFree(directory string) (uint64, error) {
	var s unix.Statfs_t
	e := unix.Statfs(directory, &s)
	return uint64(s.Bavail) * uint64(s.Bsize), e
}
