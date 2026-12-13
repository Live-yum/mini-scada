//go:build windows

// Package jobobject 给 MGP 转换子进程设置 Windows Job Object：
// LimitFlags 同时启用 KILL_ON_JOB_CLOSE 与 PROCESS_MEMORY。
//
// Job Object 必须由**父进程**创建（见 internal/mgp/worker），子进程只能通过
// CreateProcessW 的 PROC_THREAD_ATTRIBUTE_JOB_LIST 在创建的同一次内核调用内
// 原子入 Job（不存在“先运行、后 Assign”的窗口）：
//   - KILL_ON_JOB_CLOSE：父进程正常退出、崩溃或被强杀时句柄关闭，内核杀死
//     作业内全部进程（含子进程再派生的孙进程），不会留下孤儿；
//   - PROCESS_MEMORY：作业内进程的硬内存上限，超过即终止，比子进程自建的
//     Job（无 KILL_ON_JOB_CLOSE）更可靠；
//   - 子进程自建 Job 只能限制自己，且失败时无法上抛给父进程，已被移除；
//   - 旧的 CreateProcess→AssignProcessToJobObject 兼容路径与 Assign Process
//     方法已删除：JobList 不可用时默认失败关闭，避免误用产生旧 R5 窗口。
package jobobject

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Job 是父进程持有的 Job Object 句柄。
type Job struct {
	handle windows.Handle
}

// Create 创建带 KILL_ON_JOB_CLOSE|PROCESS_MEMORY 的 Job Object。
func Create(memoryBytes int64) (*Job, error) {
	handle, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	if memoryBytes > 0 {
		info.ProcessMemoryLimit = uintptr(memoryBytes)
	}
	if _, err := windows.SetInformationJobObject(handle, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	return &Job{handle: handle}, nil
}

// Handle 返回底层 Job Object 句柄，供 CreateProcessW 的
// PROC_THREAD_ATTRIBUTE_JOB_LIST 在创建子进程时原子指定作业（R5）。
// 句柄仍由 Job 拥有，调用方不得 CloseHandle；Job.Close 后返回 0。
func (j *Job) Handle() windows.Handle {
	if j == nil {
		return 0
	}
	return j.handle
}

// Close 关闭 Job 句柄。由于设置了 KILL_ON_JOB_CLOSE，关闭句柄会终止作业内
// 仍存活的进程（取消/超时后的残留清理与父进程崩溃后的兜底都依赖此语义）。
func (j *Job) Close() error {
	if j == nil || j.handle == 0 || j.handle == windows.InvalidHandle {
		return nil
	}
	err := windows.CloseHandle(j.handle)
	j.handle = 0
	return err
}
