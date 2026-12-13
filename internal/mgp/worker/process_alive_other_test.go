//go:build !windows

package worker

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// processAlive 判断进程是否仍在运行（测试用）。僵尸进程（/proc/<pid>/stat
// 状态 Z）视为已退出，避免孤儿被 init 延迟回收时误报。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	if runtime.GOOS != "linux" {
		return true
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		// The kernel may reap the process between kill(0) and reading its
		// stat. ENOENT after a successful signal probe is not a live process.
		return !errors.Is(err, os.ErrNotExist)
	}
	return !linuxProcStatExited(string(stat))
}

// comm (the parenthesized process name) may contain blanks and parentheses.
// State is the first field after its *last* closing parenthesis.
func linuxProcStatExited(stat string) bool {
	end := strings.LastIndex(stat, ") ")
	if end < 0 {
		return false
	}
	fields := strings.Fields(stat[end+2:])
	return len(fields) > 0 && (fields[0] == "Z" || fields[0] == "X" || fields[0] == "x")
}
