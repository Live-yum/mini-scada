//go:build !windows

package worker

import (
	"os/exec"
	"syscall"
)

// unixGuard 用进程组管理子进程树：开始前 Setpgid，取消/超时对 -pid 发
// SIGKILL 终止整个进程组（子进程再派生的孙进程也在同组）。
type unixGuard struct {
	pid int
}

func (g *unixGuard) kill() {
	_ = syscall.Kill(-g.pid, syscall.SIGKILL)
}

func (g *unixGuard) release() {
	// 正常退出时不主动杀进程组，避免 pgid 复用时误伤无关进程；取消/超时
	// 路径已由 kill 回收进程组。
}

// startUnguarded 在 Unix 降级路径仍使用进程组，保证 guard.kill 对 -pid 发
// SIGKILL 时能覆盖子进程树；只是没有 Windows 的硬内存限制。
// newCommand 每次都必须返回全新命令（与 Windows 契约一致）：调用方不得复用
// startGuarded 失败前已创建/启动的命令。该路径没有 Windows 的挂起/Job
// 附加流程，Start 成功即子进程已在运行。
func startUnguarded(newCommand func() *exec.Cmd) (startOutcome, error) {
	command := newCommand()
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		return startOutcome{}, err
	}
	return startOutcome{guard: &unixGuard{pid: command.Process.Pid}, command: command}, nil
}
