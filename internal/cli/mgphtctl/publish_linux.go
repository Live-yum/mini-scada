package mgphtctl

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishHTArchive(staging, output string) error {
	err := unix.Renameat2(unix.AT_FDCWD, staging, unix.AT_FDCWD, output, unix.RENAME_NOREPLACE)
	switch err {
	case nil:
		return nil
	case unix.ENOSYS, unix.EINVAL, unix.EOPNOTSUPP:
		// The kernel or filesystem may not implement RENAME_NOREPLACE.
		// Linking preserves no-replace behavior without exposing a partial ZIP.
		return os.Link(staging, output)
	default:
		return &os.LinkError{Op: "rename", Old: staging, New: output, Err: err}
	}
}
