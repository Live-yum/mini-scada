//go:build windows

package worker

import "golang.org/x/sys/windows"

// stillActiveExitCode 是 Win32 STILL_ACTIVE（STATUS_PENDING=259）：
// GetExitCodeProcess 对仍在运行（含 CREATE_SUSPENDED 挂起）的进程返回该值。
const stillActiveExitCode = 259

// processAlive 判断进程是否仍在运行（测试用）。挂起态的子进程也算"仍在运行"，
// 与 R5 失败路径断言（挂起子进程必须被 Kill+Wait 回收）口径一致。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == stillActiveExitCode
}
