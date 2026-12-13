//go:build linux

package transport

import "golang.org/x/sys/unix"

func diskSpace(dir string) (available, total uint64, err error) {
	var s unix.Statfs_t
	err = unix.Statfs(dir, &s)
	if err != nil {
		return 0, 0, err
	}
	return s.Bavail * uint64(s.Bsize), s.Blocks * uint64(s.Bsize), nil
}
