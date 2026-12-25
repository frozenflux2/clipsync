//go:build darwin || linux

package main

import (
	"errors"

	"golang.org/x/sys/unix"
)

// freeSpace returns how many bytes can be written to the disk dir is on.
func freeSpace(dir string) (int64, bool) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}

func isDiskFull(err error) bool { return errors.Is(err, unix.EDQUOT) }
