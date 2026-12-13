//go:build !windows && !linux

package worker

import (
	"os/exec"
	"syscall"
)

// startGuarded 用进程组（Setpgid）管理子进程树；非 Linux 平台没有
// SysProcAttr.Pdeathsig，父进程崩溃后的子进程孤儿清理依赖进程组 kill 与
// 上层服务管理（生产 Linux 建议同时用 systemd/cgroup 守护）。
//
// 成功时返回 guard 与已启动命令；失败时返回零值 startOutcome（调用方必须用
// newCommand 重新创建，不得复用任何已创建的命令）。该平台没有 Windows 的
// CREATE_SUSPENDED/Job 附加流程，Start 成功即子进程已在运行。
func startGuarded(newCommand func() *exec.Cmd, memoryBytes int64) (startOutcome, error) {
	command := newCommand()
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		return startOutcome{}, err
	}
	return startOutcome{guard: &unixGuard{pid: command.Process.Pid}, command: command}, nil
}
