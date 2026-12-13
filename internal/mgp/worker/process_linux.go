//go:build linux

package worker

import (
	"os/exec"
	"syscall"
)

// startGuarded 用进程组（Setpgid）管理子进程树，并设置 Pdeathsig=SIGKILL：
// 父进程异常退出时内核杀死其直接子进程，避免 MGP 转换进程成为孤儿。
// 取消/超时由 guard.kill 对 -pid 发 SIGKILL，终止整个进程组。
//
// 成功时返回 guard 与已启动命令；失败时返回零值 startOutcome（调用方必须用
// newCommand 重新创建，不得复用任何已创建的命令）。Unix 没有 Windows 的
// CREATE_SUSPENDED/Job 附加流程，Start 成功即子进程已在运行。
func startGuarded(newCommand func() *exec.Cmd, memoryBytes int64) (startOutcome, error) {
	command := newCommand()
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := command.Start(); err != nil {
		return startOutcome{}, err
	}
	return startOutcome{guard: &unixGuard{pid: command.Process.Pid}, command: command}, nil
}
