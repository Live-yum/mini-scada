package mgphtctl

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func archiveWindowsPath(path string) (*uint16, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(abs, `\\?\`) && !strings.HasPrefix(abs, `\\.\`) {
		if strings.HasPrefix(abs, `\\`) {
			abs = `\\?\UNC\` + abs[2:]
		} else {
			abs = `\\?\` + abs
		}
	}
	return windows.UTF16PtrFromString(abs)
}

func publishHTArchive(staging, output string) error {
	from, err := archiveWindowsPath(staging)
	if err != nil {
		return err
	}
	to, err := archiveWindowsPath(output)
	if err != nil {
		return err
	}
	// No REPLACE_EXISTING or COPY_ALLOWED: destination races fail, and the
	// privately staged file is on the same volume as the requested output.
	return windows.MoveFileEx(from, to, 0)
}
