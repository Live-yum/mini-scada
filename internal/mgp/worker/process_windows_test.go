//go:build windows

package worker

// 本文件是 R5（父进程崩溃窗口）与 EDR 等价故障注入矩阵的 Windows 回归测试。
// R5 的 Windows 启动路径现在只有 JobList 原子创建（CreateProcessW 内入 Job）：
//
//  1. 正常路径：子进程创建后已加入 Job 且处于 CREATE_SUSPENDED 挂起态（标记
//     文件不存在），ResumeThread 先前挂起计数为 1，恢复后才执行；
//  2. 默认失败关闭：旧 CREATE_SUSPENDED→AssignProcessToJobObject→线程快照
//     回退已删除。属性列表初始化、JOB_LIST 属性更新、扩展 CreateProcessW、
//     ResumeThread、IsProcessInJob 成员校验、OpenProcess 任一失败/被拒绝，
//     以及命令形状无法被 JobList 表达时，startGuarded 返回可诊断错误、零
//     startOutcome、Job 句柄恰好关闭一次、已创建子进程被回收且无残留；
//  3. 显式降级：仅 MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS=1 时 worker.Run 用
//     工厂创建的全新命令无 Job 启动成功（无硬限制），stderr 明确告警隔离
//     能力丢失；未设置时转换失败并提示受管环境/兼容性与显式降级开关。
//
// 注入点：createJobObject、initializeProcThreadAttributeList、
// updateJobListAttribute、createProcessW、findChildProcess、resumeCreatedThread、
// checkProcessInJob、testChildSuspendedHook、testChildResumeHook、
// testChildReclaimedHook。生产实现固定为真实 Win32 调用，测试只替换注入点。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"mini-scada/internal/mgp"
	"mini-scada/internal/mgp/worker/jobobject"
)

// countingJob 包装真实 Job（证明 Job 创建成功）：Close 幂等并计数，用于断言
// 失败关闭路径恰好释放一次 Job 句柄（不泄漏）、成功路径随 guard 释放一次。
type countingJob struct {
	*jobobject.Job
	closeCalls int
	closed     bool
}

func (j *countingJob) Close() error {
	if j.closed {
		return nil
	}
	j.closed = true
	j.closeCalls++
	return j.Job.Close()
}

// jobFactoryRecorder 记录 createJobObject 每次创建的 Job：默认失败关闭可能经历
// “startGuarded 失败 → Run 显式降级”两次尝试，需要分别断言每个 Job 句柄恰好
// 关闭一次。
type jobFactoryRecorder struct {
	jobs []*countingJob
}

// current 返回最近创建的 Job（供挂起中间态校验 Job 成员关系）。
func (r *jobFactoryRecorder) current() *countingJob {
	if len(r.jobs) == 0 {
		return nil
	}
	return r.jobs[len(r.jobs)-1]
}

// totalCloseCalls 返回所有创建过的 Job 的 Close 次数之和。
func (r *jobFactoryRecorder) totalCloseCalls() int {
	total := 0
	for _, job := range r.jobs {
		total += job.closeCalls
	}
	return total
}

// installCountingJob 注入“Job 创建成功、可统计 Close”的假 Job 工厂。
func installCountingJob(t *testing.T) *jobFactoryRecorder {
	t.Helper()
	original := createJobObject
	t.Cleanup(func() { createJobObject = original })
	recorder := &jobFactoryRecorder{}
	createJobObject = func(memoryBytes int64) (jobHandle, error) {
		job, err := jobobject.Create(memoryBytes)
		if err != nil {
			return nil, err
		}
		wrapped := &countingJob{Job: job}
		recorder.jobs = append(recorder.jobs, wrapped)
		return wrapped, nil
	}
	return recorder
}

// installInitializeAttributeListFailure 注入旧系统/EDR 阻止
// InitializeProcThreadAttributeList（x/sys 的 NewProcThreadAttributeList）。
func installInitializeAttributeListFailure(t *testing.T, cause error) {
	t.Helper()
	original := initializeProcThreadAttributeList
	initializeProcThreadAttributeList = func(uint32) (*windows.ProcThreadAttributeListContainer, error) {
		return nil, cause
	}
	t.Cleanup(func() { initializeProcThreadAttributeList = original })
}

// installJobListAttributeFailure 注入 EDR/旧系统阻止
// UpdateProcThreadAttribute(PROC_THREAD_ATTRIBUTE_JOB_LIST)。
func installJobListAttributeFailure(t *testing.T, cause error) {
	t.Helper()
	original := updateJobListAttribute
	updateJobListAttribute = func(*windows.ProcThreadAttributeListContainer, windows.Handle) error {
		return cause
	}
	t.Cleanup(func() { updateJobListAttribute = original })
}

// installCreateProcessFailure 注入 CreateProcessW 失败。
func installCreateProcessFailure(t *testing.T, cause error) {
	t.Helper()
	original := createProcessW
	createProcessW = func(application, commandLine, environment, currentDirectory *uint16, creationFlags uint32, startupInfo *windows.StartupInfo) (*windows.ProcessInformation, error) {
		return nil, cause
	}
	t.Cleanup(func() { createProcessW = original })
}

// installFindChildProcessFailure 注入 os.FindProcess（内部 OpenProcess）失败，
// 模拟安全软件阻止打开刚创建的子进程。
func installFindChildProcessFailure(t *testing.T, cause error) {
	t.Helper()
	original := findChildProcess
	findChildProcess = func(int) (*os.Process, error) { return nil, cause }
	t.Cleanup(func() { findChildProcess = original })
}

// installCreatedThreadResumeFailure 注入 JobList 原子路径的 ResumeThread 失败。
func installCreatedThreadResumeFailure(t *testing.T, cause error) {
	t.Helper()
	original := resumeCreatedThread
	resumeCreatedThread = func(windows.Handle) (uint32, error) { return 0, cause }
	t.Cleanup(func() { resumeCreatedThread = original })
}

// installProcessInJobError 注入 IsProcessInJob 调用失败（EDR 拒绝校验）。
func installProcessInJobError(t *testing.T, cause error) {
	t.Helper()
	original := checkProcessInJob
	checkProcessInJob = func(windows.Handle, windows.Handle) (bool, error) { return false, cause }
	t.Cleanup(func() { checkProcessInJob = original })
}

// installProcessNotInJob 注入 IsProcessInJob 返回 false（属性未生效/被安全软件
// 吞掉），验证默认失败关闭。
func installProcessNotInJob(t *testing.T) {
	t.Helper()
	original := checkProcessInJob
	checkProcessInJob = func(windows.Handle, windows.Handle) (bool, error) { return false, nil }
	t.Cleanup(func() { checkProcessInJob = original })
}

// installReclaimedHook 记录失败路径中被回收的子进程号。
func installReclaimedHook(t *testing.T) *[]int {
	t.Helper()
	original := testChildReclaimedHook
	pids := &[]int{}
	testChildReclaimedHook = func(pid int) { *pids = append(*pids, pid) }
	t.Cleanup(func() { testChildReclaimedHook = original })
	return pids
}

// installSuspendedHook 观察“子进程已创建/已加入 Job、尚未恢复”的中间态。
func installSuspendedHook(t *testing.T, observe func(pid int)) {
	t.Helper()
	original := testChildSuspendedHook
	testChildSuspendedHook = observe
	t.Cleanup(func() { testChildSuspendedHook = original })
}

type resumeEvent struct {
	pid      int
	previous uint32
}

// installResumeHook 记录每个被恢复线程的 pid 与 ResumeThread 先前挂起计数。
func installResumeHook(t *testing.T) *[]resumeEvent {
	t.Helper()
	original := testChildResumeHook
	events := &[]resumeEvent{}
	testChildResumeHook = func(pid int, previous uint32) {
		*events = append(*events, resumeEvent{pid: pid, previous: previous})
	}
	t.Cleanup(func() { testChildResumeHook = original })
	return events
}

// helperCommand 返回“启动后先写 marker（可选）再长时间睡眠”的 helper 命令。
func helperCommand(t *testing.T, marker string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("定位测试可执行文件失败: %v", err)
	}
	command := exec.Command(executable, "-test.run=TestWorkerHelperProcess")
	env := append(os.Environ(), "MGP_WORKER_TEST_HELPER=1", "MGP_WORKER_TEST_GRANDCHILD=0")
	if marker != "" {
		env = append(env, "MGP_WORKER_TEST_MARKER="+marker)
	}
	command.Env = env
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	return command
}

// helperFactory 返回每次调用都构造全新 helper 命令的工厂（F-11 降级要求）。
func helperFactory(t *testing.T, marker string) func() *exec.Cmd {
	return func() *exec.Cmd { return helperCommand(t, marker) }
}

func markerExists(marker string) bool {
	_, err := os.Stat(marker)
	return err == nil
}

// waitForMarker 等待 helper 子进程开始执行并写下标记文件（ResumeThread 生效）。
func waitForMarker(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !markerExists(marker) {
		if time.Now().After(deadline) {
			t.Fatal("ResumeThread 后未观察到 helper 子进程执行（标记文件未出现）")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("失败路径的子进程 %d 仍在运行（残留进程）", pid)
	}
}

// processInJob 通过 pid 打开进程（PROCESS_QUERY_LIMITED_INFORMATION）判断其是否
// 属于指定 Job；用于在“挂起、尚未 Resume”时断言 JobList 原子入 Job 已生效。
func processInJob(t *testing.T, pid int, job windows.Handle) bool {
	t.Helper()
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatalf("OpenProcess(%d) 失败: %v", pid, err)
	}
	defer windows.CloseHandle(process)
	inJob, err := isProcessInJob(process, job)
	if err != nil {
		t.Fatalf("IsProcessInJob(%d) 失败: %v", pid, err)
	}
	return inJob
}

// cleanupOnTestEnd 注册并在需要时执行“kill 子进程树 → wait → release guard”，
// 防止断言失败时残留 30s 睡眠的 helper 子进程。返回的 cleanup 可重复调用。
func cleanupOnTestEnd(t *testing.T, outcome startOutcome) func() {
	t.Helper()
	cleaned := false
	cleanup := func() {
		if cleaned {
			return
		}
		cleaned = true
		if outcome.guard != nil {
			outcome.guard.kill()
		}
		_ = outcome.wait()
		if outcome.guard != nil {
			outcome.guard.release()
		}
	}
	t.Cleanup(cleanup)
	return cleanup
}

// captureStderr 把 os.Stderr 重定向到内存缓冲，返回读取函数（可重复调用：
// 归还 os.Stderr、关闭写端、等复制 goroutine 结束并返回已捕获文本）。
func captureStderr(t *testing.T) func() string {
	t.Helper()
	original := os.Stderr
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建 stderr 管道失败: %v", err)
	}
	os.Stderr = writeEnd
	var buffer bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buffer, readEnd)
		close(done)
	}()
	restore := func() string {
		os.Stderr = original
		_ = writeEnd.Close()
		<-done
		_ = readEnd.Close()
		return buffer.String()
	}
	t.Cleanup(func() { _ = restore() })
	return restore
}

// TestStartGuardedJobListAtomicMembership 是 R5 主路径回归：默认走 JobList，
// 子进程在 CreateProcessW 内已加入 Job（挂起期间 IsProcessInJob 为 true），
// 挂起期间未执行任何用户代码（标记文件不存在），ResumeThread 先前计数为 1，
// 恢复后开始执行。
func TestStartGuardedJobListAtomicMembership(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "joblist-atomic.marker")
	recorder := installCountingJob(t)
	var (
		suspendedPID    int
		markerAtSuspend bool
		inJobAtSuspend  bool
	)
	installSuspendedHook(t, func(pid int) {
		suspendedPID = pid
		markerAtSuspend = markerExists(marker)
		inJobAtSuspend = processInJob(t, pid, recorder.current().Handle())
	})
	events := installResumeHook(t)

	outcome, err := startGuarded(helperFactory(t, marker), int64(256)<<20)
	if err != nil {
		t.Fatalf("JobList 原子路径应成功: %v", err)
	}
	cleanup := cleanupOnTestEnd(t, outcome)
	pid := outcome.pid()
	if pid <= 0 || outcome.guard == nil || outcome.started == nil {
		t.Fatalf("成功时应返回 guard 与 started 子进程：%+v", outcome)
	}
	if suspendedPID != pid {
		t.Fatalf("挂起观察到的 pid %d 与命令 pid %d 不一致", suspendedPID, pid)
	}
	if !inJobAtSuspend {
		t.Fatal("子进程创建时不在 Job 内：JobList 原子入 Job 未生效")
	}
	if markerAtSuspend {
		t.Fatal("CreateProcess 后、Resume 前子进程已执行（标记文件已存在），CREATE_SUSPENDED 未生效")
	}
	sawSuspended := false
	for _, event := range *events {
		if event.pid == pid && event.previous > 0 {
			sawSuspended = true
		}
	}
	if !sawSuspended {
		t.Fatalf("未观察到 CREATE_SUSPENDED 挂起态（ResumeThread 先前计数应为 1）：%+v", *events)
	}
	waitForMarker(t, marker)
	if !processAlive(pid) {
		t.Fatal("ResumeThread 后子进程应处于运行态")
	}
	cleanup()
	if recorder.totalCloseCalls() != 1 {
		t.Fatalf("Job 句柄应恰好关闭 1 次，实际 %d 次", recorder.totalCloseCalls())
	}
}

// TestStartGuardedUnsupportedShapeFailsClosed 验证命令形状无法被 JobList 忠实
// 表达时不再回退 os/exec 兼容路径，而是默认失败关闭（Job 句柄仍被关闭）。
func TestStartGuardedUnsupportedShapeFailsClosed(t *testing.T) {
	recorder := installCountingJob(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("定位测试可执行文件失败: %v", err)
	}
	factory := func() *exec.Cmd {
		command := exec.Command(executable, "-test.run=TestWorkerHelperProcess")
		command.Path = "worker.exe" // 相对路径：JobList 无法忠实复现
		return command
	}
	outcome, err := startGuarded(factory, int64(256)<<20)
	if err == nil || !strings.Contains(err.Error(), "PROC_THREAD_ATTRIBUTE_JOB_LIST") {
		t.Fatalf("不受 JobList 支持的命令形状应默认失败关闭并点名 JobList，实际: %v", err)
	}
	if outcome.guard != nil || outcome.command != nil || outcome.started != nil {
		t.Fatalf("失败时不得返回 guard/命令/已启动子进程：%+v", outcome)
	}
	if len(recorder.jobs) != 1 || recorder.totalCloseCalls() != 1 {
		t.Fatalf("失败关闭应关闭创建的唯一 Job 句柄，实际 jobs=%d closeCalls=%d", len(recorder.jobs), recorder.totalCloseCalls())
	}
}

// edrFailureCase 描述一个 EDR 等价故障注入点及其默认失败关闭期望。
type edrFailureCase struct {
	name        string
	api         string // 错误必须点名的 API/诊断关键词
	install     func(t *testing.T)
	reclaimed   int  // 失败关闭必须回收的已创建子进程数
	unavailable bool // 错误是否应归入受管环境（JobList/隔离不可用）
}

// edrFailureCases 是 EDR 等价故障注入矩阵：覆盖属性列表初始化、JOB_LIST 属性
// 更新、扩展 CreateProcessW（被拒绝/普通失败）、ResumeThread、Job 成员校验
// （调用失败/返回 false）、OpenProcess 被安全软件阻止。
func edrFailureCases() []edrFailureCase {
	return []edrFailureCase{
		{
			name: "InitializeProcThreadAttributeList 被拒绝",
			api:  "InitializeProcThreadAttributeList",
			install: func(t *testing.T) {
				installInitializeAttributeListFailure(t, errors.New("模拟 EDR/旧系统阻止 InitializeProcThreadAttributeList"))
			},
			unavailable: true,
		},
		{
			name: "UpdateProcThreadAttribute(JOB_LIST) 被拒绝",
			api:  "UpdateProcThreadAttribute",
			install: func(t *testing.T) {
				installJobListAttributeFailure(t, errors.New("模拟 EDR/旧系统阻止 PROC_THREAD_ATTRIBUTE_JOB_LIST"))
			},
			unavailable: true,
		},
		{
			name: "CreateProcessW 被拒绝（ACCESS_DENIED）",
			api:  "CreateProcessW",
			install: func(t *testing.T) {
				installCreateProcessFailure(t, windows.ERROR_ACCESS_DENIED)
			},
			unavailable: true,
		},
		{
			name: "CreateProcessW 普通失败",
			api:  "CreateProcessW",
			install: func(t *testing.T) {
				installCreateProcessFailure(t, errors.New("模拟 CreateProcessW 失败"))
			},
		},
		{
			name: "ResumeThread 失败",
			api:  "ResumeThread",
			install: func(t *testing.T) {
				installCreatedThreadResumeFailure(t, errors.New("模拟 EDR 拒绝 ResumeThread"))
			},
			reclaimed: 1,
		},
		{
			name: "IsProcessInJob 调用被拒绝",
			api:  "IsProcessInJob",
			install: func(t *testing.T) {
				installProcessInJobError(t, errors.New("模拟 EDR 拒绝 IsProcessInJob"))
			},
			reclaimed:   1,
			unavailable: true,
		},
		{
			name: "IsProcessInJob 返回不在 Job 内",
			api:  "不在 Job 内",
			install: func(t *testing.T) {
				installProcessNotInJob(t)
			},
			reclaimed:   1,
			unavailable: true,
		},
		{
			name: "OpenProcess 被安全软件阻止",
			api:  "OpenProcess",
			install: func(t *testing.T) {
				installFindChildProcessFailure(t, errors.New("模拟 EDR 阻止 OpenProcess"))
			},
			reclaimed: 1,
		},
	}
}

// TestStartGuardedEDRFailureMatrixFailsClosed 验证 EDR 等价故障注入矩阵下
// startGuarded 默认失败关闭（旧 Start→Assign 回退路径已删除）：错误可诊断、
// 零 startOutcome、Job 句柄恰好关闭一次、已创建子进程全部回收且无残留、子进程
// 从未执行用户代码、不出现任何“回退到 CREATE_SUSPENDED+Assign”的行为或告警。
func TestStartGuardedEDRFailureMatrixFailsClosed(t *testing.T) {
	for _, tc := range edrFailureCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			recorder := installCountingJob(t)
			tc.install(t)
			reclaimed := installReclaimedHook(t)
			marker := filepath.Join(t.TempDir(), "edr-matrix.marker")
			stderrText := captureStderr(t)

			outcome, err := startGuarded(helperFactory(t, marker), int64(256)<<20)
			if err == nil {
				t.Fatal("JobList/隔离不可用时默认必须失败关闭，实际启动成功")
			}
			if !strings.Contains(err.Error(), tc.api) {
				t.Fatalf("错误应点名 %s，实际: %v", tc.api, err)
			}
			if tc.unavailable && !strings.Contains(err.Error(), "受管环境") {
				t.Fatalf("JobList 不可用错误应提示受管环境/兼容性，实际: %v", err)
			}
			if !tc.unavailable && !strings.Contains(err.Error(), "失败") {
				t.Fatalf("失败关闭错误应可诊断，实际: %v", err)
			}
			if outcome.guard != nil || outcome.command != nil || outcome.started != nil {
				t.Fatalf("失败时不得返回 guard/命令/已启动子进程：%+v", outcome)
			}
			if len(*reclaimed) != tc.reclaimed {
				t.Fatalf("失败关闭应回收 %d 个子进程，实际: %v", tc.reclaimed, *reclaimed)
			}
			for _, pid := range *reclaimed {
				if pid <= 0 {
					t.Fatalf("回收的子进程 pid 无效: %v", *reclaimed)
				}
				waitProcessGone(t, pid)
			}
			if markerExists(marker) {
				t.Fatal("失败关闭路径的子进程不应执行任何用户代码（标记文件出现）")
			}
			if recorder.totalCloseCalls() != 1 || len(recorder.jobs) != 1 {
				t.Fatalf("失败关闭应恰好关闭创建的 Job 句柄 1 次，实际 jobs=%d closeCalls=%d", len(recorder.jobs), recorder.totalCloseCalls())
			}
			if output := stderrText(); strings.Contains(output, "回退") || strings.Contains(output, "CREATE_SUSPENDED+AssignProcessToJobObject") {
				t.Fatalf("不得再出现旧 Start→Assign 回退行为/告警，stderr: %q", output)
			}
		})
	}
}

// TestRunWorkerEDRFailureMatrixFailsClosedThenExplicitDegrade 验证 EDR 等价故障
// 注入矩阵在生产入口（worker.Run）的行为：默认失败关闭并提示受管环境/兼容性
// 与显式降级开关；显式 MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS=1 时用全新命令完成
// 无 Job 的无隔离降级（转换成功、无硬限制），stderr 明确标注隔离能力丢失。
func TestRunWorkerEDRFailureMatrixFailsClosedThenExplicitDegrade(t *testing.T) {
	for _, tc := range edrFailureCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			recorder := installCountingJob(t)
			tc.install(t)

			_, err := Run(context.Background(), fixtureData(t), mgp.ModeEditable, t.TempDir())
			if err == nil {
				t.Fatal("默认应在 JobList/隔离不可用时失败关闭，实际转换成功")
			}
			if !strings.Contains(err.Error(), "失败关闭") {
				t.Fatalf("默认错误应明示失败关闭，实际: %v", err)
			}
			if !strings.Contains(err.Error(), envAllowNoLimits) {
				t.Fatalf("默认错误应提示显式降级开关，实际: %v", err)
			}
			if !strings.Contains(err.Error(), tc.api) {
				t.Fatalf("默认错误应可诊断（点名 %s），实际: %v", tc.api, err)
			}
			if tc.unavailable && !strings.Contains(err.Error(), "受管环境") {
				t.Fatalf("JobList 不可用应在错误中提示受管环境，实际: %v", err)
			}
			if strings.Contains(err.Error(), "already started") {
				t.Fatalf("失败关闭路径不应复用已 Start 的命令: %v", err)
			}
			if recorder.totalCloseCalls() != 1 {
				t.Fatalf("失败关闭应恰好关闭 Job 句柄 1 次，实际 %d", recorder.totalCloseCalls())
			}

			// 显式降级：无 Job 隔离，但必须用工厂创建的全新命令成功完成转换。
			t.Setenv(envAllowNoLimits, "1")
			stderrText := captureStderr(t)
			result, err := Run(context.Background(), fixtureData(t), mgp.ModeEditable, t.TempDir())
			if err != nil {
				if strings.Contains(err.Error(), "already started") {
					t.Fatalf("F-11 回归：降级路径复用了已 Start 的 exec.Cmd: %v", err)
				}
				t.Fatalf("显式降级应完成无 Job 转换，实际: %v", err)
			}
			if len(result.PreviewPNG) == 0 || len(result.EditableHT) == 0 {
				t.Fatal("显式降级路径输出不完整")
			}
			output := stderrText()
			for _, want := range []string{"隔离能力丢失", "不存在旧 R5 窗口", envAllowNoLimits} {
				if !strings.Contains(output, want) {
					t.Fatalf("显式降级 stderr 应包含 %q，实际: %q", want, output)
				}
			}
			// 第二次 startGuarded 尝试仍失败并关闭它创建的 Job；降级本身不建 Job。
			if len(recorder.jobs) != 2 || recorder.totalCloseCalls() != 2 {
				t.Fatalf("降级尝试中的失败路径也应关闭 Job 句柄，实际 jobs=%d closeCalls=%d", len(recorder.jobs), recorder.totalCloseCalls())
			}
		})
	}
}

// TestRunWorkerUsesJobListAtomicPath 是生产链路端到端证明：生产转换必须经过
// JobList 原子创建（观察到“已入 Job、尚未 Resume”的挂起中间态），结束后 Job
// 句柄恰好关闭一次。
func TestRunWorkerUsesJobListAtomicPath(t *testing.T) {
	t.Setenv(envAllowNoLimits, "0")
	t.Setenv(envMemoryMB, "1024")
	recorder := installCountingJob(t)
	var (
		suspendedPID   int
		inJobAtSuspend bool
	)
	installSuspendedHook(t, func(pid int) {
		suspendedPID = pid
		job := recorder.current().Handle()
		inJobAtSuspend = processInJob(t, pid, job)
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil)
		const flags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
		if err != nil || limits.BasicLimitInformation.LimitFlags&flags != flags || limits.ProcessMemoryLimit != 1024<<20 {
			t.Errorf("Windows kernel did not confirm the configured memory and cleanup limits: %v", err)
		}
	})
	events := installResumeHook(t)

	result, err := Run(context.Background(), fixtureData(t), mgp.ModeEditable, t.TempDir())
	if err != nil {
		t.Fatalf("生产转换应走 JobList 原子路径成功，实际: %v", err)
	}
	if len(result.PreviewPNG) == 0 || len(result.EditableHT) == 0 {
		t.Fatal("JobList 原子路径输出不完整")
	}
	if suspendedPID <= 0 {
		t.Fatal("生产转换未经过 JobList 原子创建（未观察到挂起中间态）")
	}
	if !inJobAtSuspend {
		t.Fatal("生产转换的子进程 Resume 前不在 Job 内：JobList 原子入 Job 未生效")
	}
	sawSuspended := false
	for _, event := range *events {
		if event.pid == suspendedPID && event.previous > 0 {
			sawSuspended = true
		}
	}
	if !sawSuspended {
		t.Fatalf("生产转换未观察到 CREATE_SUSPENDED 挂起态：%+v", *events)
	}
	if recorder.totalCloseCalls() != 1 {
		t.Fatalf("生产转换结束后 Job 句柄应恰好关闭 1 次，实际 %d", recorder.totalCloseCalls())
	}
}

// TestRunWorkerFailsWhenHardLimitsUnavailable 验证“无法设置硬限制”时的行为：
// 默认返回可诊断错误（失败关闭，不静默降级）；只有显式设置
// MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS=1 才降级为无 Job 隔离/无硬限制并写
// stderr 明确标注隔离能力丢失。
func TestRunWorkerFailsWhenHardLimitsUnavailable(t *testing.T) {
	original := createJobObject
	createJobObject = func(int64) (jobHandle, error) {
		return nil, errors.New("模拟 Job Object 创建失败")
	}
	t.Cleanup(func() { createJobObject = original })
	_, err := Run(context.Background(), fixtureData(t), mgp.ModeEditable, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "无法建立资源限制") {
		t.Fatalf("默认应在无法设置硬限制时明确报错，实际: %v", err)
	}
	if !strings.Contains(err.Error(), "失败关闭") {
		t.Fatalf("默认错误应明示失败关闭，实际: %v", err)
	}
	if !strings.Contains(err.Error(), envAllowNoLimits) {
		t.Fatalf("错误应提示显式降级开关，实际: %v", err)
	}

	t.Setenv(envAllowNoLimits, "1")
	stderrText := captureStderr(t)
	result, err := Run(context.Background(), fixtureData(t), mgp.ModeEditable, t.TempDir())
	if err != nil {
		t.Fatalf("显式降级后应能完成转换: %v", err)
	}
	if len(result.PreviewPNG) == 0 || len(result.EditableHT) == 0 {
		t.Fatal("降级路径输出不完整")
	}
	if output := stderrText(); !strings.Contains(output, "隔离能力丢失") {
		t.Fatalf("显式降级 stderr 应标注隔离能力丢失，实际: %q", output)
	}
}

// TestCanLaunchWithJobListRejectsUnsupported 验证 JobList 启动器只接管它能忠实
// 复现的命令形状；高级 SysProcAttr/ExtraFiles/非文件 stdin/相对路径一律返回
// false（startGuarded 据此默认失败关闭，不回退旧 Assign 路径），避免静默改变
// 语义。
func TestCanLaunchWithJobListRejectsUnsupported(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("定位测试可执行文件失败: %v", err)
	}
	valid := func() *exec.Cmd { return exec.Command(executable, "-test.run=TestWorkerHelperProcess") }
	if !canLaunchWithJobList(valid()) {
		t.Fatal("生产 worker 命令形状应支持 JobList 原子路径")
	}

	if canLaunchWithJobList(nil) {
		t.Fatal("nil 命令不应支持 JobList 路径")
	}
	relative := valid()
	relative.Path = "worker.exe"
	if canLaunchWithJobList(relative) {
		t.Fatal("相对路径应视为不可用（默认失败关闭）")
	}
	extra := valid()
	extra.ExtraFiles = []*os.File{os.Stdout}
	if canLaunchWithJobList(extra) {
		t.Fatal("ExtraFiles 应视为不可用")
	}
	nonFileStdin := valid()
	nonFileStdin.Stdin = strings.NewReader("")
	if canLaunchWithJobList(nonFileStdin) {
		t.Fatal("非 *os.File 的 stdin 应视为不可用")
	}
	noInherit := valid()
	noInherit.SysProcAttr = &windows.SysProcAttr{NoInheritHandles: true}
	if canLaunchWithJobList(noInherit) {
		t.Fatal("NoInheritHandles 应视为不可用")
	}
	flagsOnly := valid()
	flagsOnly.SysProcAttr = &windows.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if !canLaunchWithJobList(flagsOnly) {
		t.Fatal("仅设置 CreationFlags 的命令应支持 JobList 路径（含 CREATE_SUSPENDED）")
	}
}

// TestBuildEnvironmentBlock 验证 CREATE_UNICODE_ENVIRONMENT 环境块编码：每个
// 变量以 NUL 结尾、整块双 NUL 结尾；nil 表示继承父环境；内嵌 NUL 报错。
func TestBuildEnvironmentBlock(t *testing.T) {
	if block, err := buildEnvironmentBlock(nil); err != nil || block != nil {
		t.Fatalf("nil 环境应返回 nil（继承父进程）: block=%v err=%v", block, err)
	}
	block, err := buildEnvironmentBlock([]string{"A=1", "B=2"})
	if err != nil {
		t.Fatalf("构建环境块失败: %v", err)
	}
	want := []uint16{'A', '=', '1', 0, 'B', '=', '2', 0, 0}
	if len(block) != len(want) {
		t.Fatalf("环境块长度不符: got %d want %d", len(block), len(want))
	}
	for i := range want {
		if block[i] != want[i] {
			t.Fatalf("环境块第 %d 项不符: got %v want %v", i, block, want)
		}
	}
	if _, err := buildEnvironmentBlock([]string{"BAD=with\x00nul"}); err == nil {
		t.Fatal("含内嵌 NUL 的环境变量应报错")
	}
}

// TestClassifyCreateProcessFailure 验证 CreateProcessW 失败分类：权限/参数类
// 错误归为 JobList 不可用（startGuarded 附加受管环境诊断后默认失败关闭），
// 其余按普通失败关闭。
func TestClassifyCreateProcessFailure(t *testing.T) {
	var unavailable *jobListUnavailableError
	if err := classifyCreateProcessFailure(windows.ERROR_ACCESS_DENIED); !errors.As(err, &unavailable) {
		t.Fatalf("ACCESS_DENIED 应归类为 JobList 不可用: %v", err)
	}
	if err := classifyCreateProcessFailure(windows.ERROR_INVALID_PARAMETER); !errors.As(err, &unavailable) {
		t.Fatalf("INVALID_PARAMETER 应归类为 JobList 不可用: %v", err)
	}
	for _, fatal := range []error{
		windows.ERROR_FILE_NOT_FOUND,
		fmt.Errorf("包装: %w", windows.ERROR_MOD_NOT_FOUND),
		errors.New("普通失败"),
	} {
		if err := classifyCreateProcessFailure(fatal); errors.As(err, &unavailable) {
			t.Fatalf("普通启动失败不应归类为 JobList 不可用: %v", err)
		}
	}
}
