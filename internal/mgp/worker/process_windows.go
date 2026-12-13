//go:build windows

package worker

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/sys/windows"

	"mini-scada/internal/mgp/worker/jobobject"
)

// 本文件是 Windows 子进程守卫的入口（R5 唯一启动路径）：
//
//   - 主路径见 joblist_windows.go：CreateProcessW + STARTUPINFOEX/
//     PROC_THREAD_ATTRIBUTE_JOB_LIST 在创建子进程的同一次内核调用内把它加入
//     Job，随后 ResumeThread；父进程在 CreateProcess 与 Resume 之间任何时刻
//     崩溃，关闭 Job 句柄（KILL_ON_JOB_CLOSE）都会杀死仍挂起的子进程，不存在
//     Start→Assign 窗口；
//   - 旧兼容回退（CREATE_SUSPENDED → AssignProcessToJobObject → Toolhelp 线程
//     快照 ResumeThread）已彻底删除：JobList 在旧系统/权限/EDR 环境不可用
//     （属性列表初始化、JOB_LIST 属性更新、扩展 CreateProcessW、ResumeThread
//     或 Job 成员关系校验失败，以及命令形状无法被 JobList 表达）时，
//     startGuarded 默认失败关闭并返回可诊断错误，不提供任何 Assign 回退；
//   - 唯一例外由调用方（worker.Run）显式决定：仅当
//     MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS=1 时用工厂创建**全新命令**走
//     startUnguarded（无 Job、无 KILL_ON_JOB_CLOSE、无硬内存上限，也不存在
//     Assign 窗口），并写 stderr 明确告警隔离能力丢失。

// jobHandle 是 Windows Job Object 的最小接口：生产实现是 *jobobject.Job；
// 测试可注入自定义实现（统计 Close 次数、验证失败关闭不泄漏 Job 句柄）。
type jobHandle interface {
	// Handle 返回底层 Job 句柄，供 PROC_THREAD_ATTRIBUTE_JOB_LIST 原子入 Job。
	Handle() windows.Handle
	// Close 关闭 Job 句柄（KILL_ON_JOB_CLOSE 会终止作业内残留进程）。
	Close() error
}

// createJobObject 允许测试注入创建失败或自定义 Job 句柄；生产固定为
// jobobject.Create。
var createJobObject = func(memoryBytes int64) (jobHandle, error) {
	return jobobject.Create(memoryBytes)
}

// testChildSuspendedHook 仅供测试观察“子进程已原子创建/加入 Job、尚未恢复”的
// 中间态（生产为 nil）：JobList 路径在 CreateProcessW 之后、ResumeThread 之前
// 调用，用于断言挂起期间子进程已在 Job 内且没有执行任何用户代码（R5）。
var testChildSuspendedHook func(pid int)

// testChildResumeHook 仅供测试观察 ResumeThread 的先前挂起计数（生产为 nil）：
// >0 直接证明恢复前线程确实处于 CREATE_SUSPENDED 挂起态。
var testChildResumeHook func(pid int, previous uint32)

// startGuarded 启动受 Job Object 约束的子进程（Windows，R5 唯一路径）：
//
//  1. 先创建带 KILL_ON_JOB_CLOSE|PROCESS_MEMORY 的 Job；
//  2. 命令形状可被裸 CreateProcessW 忠实表达时走 JobList 原子路径：
//     CreateProcessW 同一次调用把子进程加入 Job 并保持 CREATE_SUSPENDED，
//     随后 ResumeThread。父进程在任何时刻崩溃都不会留下未入 Job 的孤儿；
//  3. 任何失败（JobList/属性列表/属性被旧系统、权限或 EDR 阻止，CreateProcessW/
//     ResumeThread/Job 成员校验失败，或命令形状不受支持）都默认失败关闭并
//     返回可诊断错误：Job 句柄在返回前关闭，已创建的子进程被 Kill+Wait 回收，
//     绝不回退旧的 Start→Assign 路径，也不把可能已启动的命令交给调用方（F-11）；
//  4. 显式无隔离降级不在这里做：只有 worker.Run 在调用方设置
//     MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS=1 时才用全新命令走 startUnguarded。
func startGuarded(newCommand func() *exec.Cmd, memoryBytes int64) (startOutcome, error) {
	job, err := createJobObject(memoryBytes)
	if err != nil {
		return startOutcome{}, fmt.Errorf("创建 Job Object（KILL_ON_JOB_CLOSE|PROCESS_MEMORY）失败: %w", err)
	}
	// job 所有权：成功时移交 startOutcome.guard；任何失败都在本函数关闭。
	command := newCommand()
	if !canLaunchWithJobList(command) {
		_ = job.Close()
		return startOutcome{}, fmt.Errorf("命令形状无法用 PROC_THREAD_ATTRIBUTE_JOB_LIST 原子创建受 Job 约束的子进程（JobList 不可用），默认失败关闭且不回退 Start→Assign")
	}
	outcome, jobListErr := startJobListed(command, job)
	if jobListErr != nil {
		_ = job.Close()
		var unavailable *jobListUnavailableError
		if errors.As(jobListErr, &unavailable) {
			return startOutcome{}, fmt.Errorf("受管环境（EDR/旧系统/权限）无法用 PROC_THREAD_ATTRIBUTE_JOB_LIST 原子创建受 Job 约束的子进程，默认失败关闭（旧 Start→Assign 兼容回退已删除）：%w", jobListErr)
		}
		return startOutcome{}, jobListErr
	}
	return outcome, nil
}

// startJobListed 用 JobList 原子路径启动一次受 Job 约束的子进程。成功返回后
// 子进程已恢复执行，guard/started 由调用方持有（Job 句柄所有权随 guard 转移）；
// 失败返回零值 startOutcome，且（若曾创建子进程）已 Kill+Wait 回收；Job 句柄
// 所有权仍归调用方，由 startGuarded 统一关闭。
func startJobListed(command *exec.Cmd, job jobHandle) (startOutcome, error) {
	child, err := launchJobListed(specFromCommand(command), job.Handle())
	if err != nil {
		return startOutcome{}, err
	}
	if testChildSuspendedHook != nil {
		testChildSuspendedHook(child.pid())
	}
	previous, err := child.resume()
	if err != nil {
		if testChildReclaimedHook != nil {
			testChildReclaimedHook(child.pid())
		}
		child.kill()
		_ = child.wait()
		return startOutcome{}, err
	}
	if testChildResumeHook != nil {
		testChildResumeHook(child.pid(), previous)
	}
	if previous == 0 {
		fmt.Fprintf(os.Stderr, "MGP worker: 子进程 %d 的 ResumeThread 先前挂起计数为 0，CREATE_SUSPENDED 可能未生效\n", child.pid())
	}
	return startOutcome{
		guard:   &windowsGuard{job: job, process: child.process},
		started: child,
	}, nil
}

// startUnguarded 仅用于显式降级（MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS=1）：
// 完全没有 Job Object，因此也没有 KILL_ON_JOB_CLOSE 孤儿清理与 PROCESS_MEMORY
// 硬内存上限；子进程直接以正常方式启动（不挂起、不 Assign），所以同样不存在
// R5 的 Start→Assign 窗口，只是隔离能力丢失。newCommand 每次都必须返回全新
// 命令；复用 startGuarded 失败前已 Start 过的命令会得到 exec: already started
// （F-11）。
func startUnguarded(newCommand func() *exec.Cmd) (startOutcome, error) {
	command := newCommand()
	if err := command.Start(); err != nil {
		return startOutcome{}, err
	}
	return startOutcome{guard: &plainGuard{process: command.Process}, command: command}, nil
}

// windowsGuard 通过关闭 Job 句柄终止作业内全部进程（含孙进程）。
type windowsGuard struct {
	job     jobHandle
	process *os.Process
}

func (g *windowsGuard) kill() {
	if g.process != nil {
		_ = g.process.Kill()
	}
	_ = g.job.Close()
}

func (g *windowsGuard) release() {
	_ = g.job.Close()
}
