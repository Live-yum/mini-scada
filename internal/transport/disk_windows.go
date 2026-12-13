//go:build windows

package transport

import "golang.org/x/sys/windows"

func diskSpace(dir string) (available, total uint64, err error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	err = windows.GetDiskFreeSpaceEx(p, &available, &total, nil)
	return
}
