//go:build windows

package worker

// 本文件补 F-09 测试缺口：JobList 原子启动器在 stdout/stderr 匿名管道创建或
// DuplicateHandle 复制可继承句柄失败时，必须 fail-closed（返回可诊断错误、
// 绝不调用 CreateProcessW 启动半初始化子进程），并且不泄漏管道/复制句柄、
// 不泄漏 io.Copy goroutine。
//
// 这些失败在真实环境（句柄耗尽、EMFILE、EDR 拦截 DuplicateHandle）难以稳定
// 构造，因此通过 joblist_windows.go 的注入点覆盖：
//   - newChildOutputPipe（默认 os.Pipe）；
//   - duplicateChildHandle（默认 duplicateInheritableHandle）。
// 测试只替换注入点，并在 t.Cleanup 中恢复生产实现；不改变生产失败语义。
//
// 覆盖的失败点（按 launchJobListed 的准备顺序）：
//  1. stdout 管道创建失败（尚未复制任何句柄）；
//  2. stderr 管道创建失败（stdout 管道已建立，必须 abort 回收其读端与复制
//     goroutine）；
//  3. stdout 管道写端句柄复制失败；
//  4. stderr 管道写端句柄复制失败（stdout stream 已建立，必须 abort）；
//  5. stdin NUL 句柄复制失败（stdout/stderr stream 已建立，必须全部 abort）；
//  6. 显式 *os.File stdout 句柄复制失败（不创建管道的分支）；
//  7. startGuarded 端到端：管道创建失败时返回零值 startOutcome、恰好关闭一次
//     Job 句柄、不创建子进程；
//  8. worker.Run 端到端：默认（未显式降级）失败关闭，错误同时说明失败关闭与
//     具体失败点，不启动子进程。

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"mini-scada/internal/mgp/worker/jobobject"
)

// failureSchedule 决定第 call 次（从 1 开始）注入调用是否失败，使同一注入点
// 可以表达“每次都失败”或“每 N 次失败（先成功建立前一个 stream）”。
type failureSchedule func(call int32) bool

// alwaysFail 让注入点每次调用都失败。
func alwaysFail(int32) bool { return true }

// everyNth 让注入点每第 n 次调用失败（用于“stdout 成功、stderr 失败”等）。
func everyNth(n int32) failureSchedule {
	return func(call int32) bool { return call%n == 0 }
}

// installChildOutputPipeFailure 注入 newChildOutputPipe 失败。
func installChildOutputPipeFailure(t *testing.T, fail failureSchedule, cause error) *atomic.Int32 {
	t.Helper()
	original := newChildOutputPipe
	t.Cleanup(func() { newChildOutputPipe = original })
	var calls atomic.Int32
	newChildOutputPipe = func() (*os.File, *os.File, error) {
		if fail(calls.Add(1)) {
			return nil, nil, cause
		}
		return original()
	}
	return &calls
}

// installDuplicateChildHandleFailure 注入 duplicateChildHandle 失败。
func installDuplicateChildHandleFailure(t *testing.T, fail failureSchedule, cause error) *atomic.Int32 {
	t.Helper()
	original := duplicateChildHandle
	t.Cleanup(func() { duplicateChildHandle = original })
	var calls atomic.Int32
	duplicateChildHandle = func(handle windows.Handle) (windows.Handle, error) {
		if fail(calls.Add(1)) {
			return 0, cause
		}
		return original(handle)
	}
	return &calls
}

// installCreateProcessCounter 记录 CreateProcessW 调用次数；管道/句柄准备失败
// 必须发生在创建子进程之前，因此该计数必须为 0（没有半初始化子进程）。
func installCreateProcessCounter(t *testing.T) *atomic.Int32 {
	t.Helper()
	original := createProcessW
	t.Cleanup(func() { createProcessW = original })
	var calls atomic.Int32
	createProcessW = func(application, commandLine, environment, currentDirectory *uint16, creationFlags uint32, startupInfo *windows.StartupInfo) (*windows.ProcessInformation, error) {
		calls.Add(1)
		return nil, errors.New("测试注入：管道/句柄准备失败时不应调用 CreateProcessW")
	}
	return &calls
}

// getProcessHandleCountProc 对应 kernel32!GetProcessHandleCount（x/sys v0.28.0
// 未导出）：失败路径若泄漏管道/复制句柄，句柄数会随失败次数持续增长。
var getProcessHandleCountProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")

func processHandleCount(t *testing.T) uint32 {
	t.Helper()
	var count uint32
	ok, _, err := getProcessHandleCountProc.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		t.Fatalf("GetProcessHandleCount 调用失败: %v", err)
	}
	return count
}

// waitGoroutinesSettle 等待失败路径产生的 goroutine 退出（io.Copy goroutine
// 应在 abort 关闭管道读端后结束）。
func waitGoroutinesSettle(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > want && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > want {
		t.Fatalf("失败路径泄漏 goroutine：基线 %d，之后 %d", want, got)
	}
}

const pipeFailureIterations = 5

// assertFailClosedNoLeak 反复触发同一注入失败，断言每次 launch 都 fail-closed：
//   - 返回的错误包含期望的失败点文本；
//   - CreateProcessW 从未被调用（没有子进程，也无需回收）；
//   - 进程句柄数、goroutine 数不随失败次数增长（管道读端、写端副本、复制
//     goroutine 全部被 abort 回收）。
//
// 先预热一次：让 Win32/DLL/测试运行时完成惰性初始化，使句柄计数基线稳定；
// 随后连续失败 pipeFailureIterations 次并比较基线。
func assertFailClosedNoLeak(t *testing.T, spy *atomic.Int32, wantErr string, launch func() error) {
	t.Helper()
	// 预热 3 次：Go 运行时/Win32 管道与文件句柄路径会在最初几次调用中惰性建立
	// 少量内部句柄（例如运行时轮询/事件句柄）；先让它们稳定，再取句柄基线，
	// 避免把一次性惰性初始化误判为泄漏。预热仍逐次断言失败语义与零子进程。
	const warmupIterations = 3
	for i := 0; i < warmupIterations; i++ {
		if err := launch(); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("预热第 %d 次注入未按预期失败关闭: %v（期望错误包含 %q）", i+1, err, wantErr)
		}
		if got := spy.Load(); got != 0 {
			t.Fatalf("管道/句柄准备失败时不应调用 CreateProcessW，实际调用 %d 次", got)
		}
	}
	baselineHandles := processHandleCount(t)
	baselineGoroutines := runtime.NumGoroutine()
	for i := 0; i < pipeFailureIterations; i++ {
		err := launch()
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("第 %d 次失败注入未按预期失败关闭: %v（期望错误包含 %q）", i+warmupIterations+1, err, wantErr)
		}
	}
	if got := spy.Load(); got != 0 {
		t.Fatalf("失败注入迭代期间 CreateProcessW 被调用 %d 次", got)
	}
	// 每次失败若泄漏管道读端/写端副本（约 3 个句柄），5 次迭代会增长约 15，
	// 远大于允许的 3（只容忍极少量一次性惰性句柄）。
	if after := processHandleCount(t); after > baselineHandles+3 {
		t.Fatalf("失败路径泄漏句柄：基线 %d，%d 次失败后 %d", baselineHandles, pipeFailureIterations, after)
	}
	waitGoroutinesSettle(t, baselineGoroutines+2)
}

// newPipeFailureJob 创建一个真实 Job 供失败注入使用（launchJobListed 只读取其
// 句柄，失败路径不改变 Job 所有权）。
func newPipeFailureJob(t *testing.T) *jobobject.Job {
	t.Helper()
	job, err := jobobject.Create(int64(1024) << 20)
	if err != nil {
		t.Fatalf("创建 Job 失败: %v", err)
	}
	t.Cleanup(func() { _ = job.Close() })
	return job
}

// TestLaunchJobListedOutputPipeFailureFailsClosed 覆盖 stdout/stderr 管道创建
// 失败：失败关闭、不创建子进程、不泄漏句柄/goroutine。stderr 用例特别验证
// 已建立的 stdout stream 被 abort（否则每轮泄漏 3 个句柄与 1 个 goroutine）。
func TestLaunchJobListedOutputPipeFailureFailsClosed(t *testing.T) {
	t.Run("stdout 管道创建失败", func(t *testing.T) {
		job := newPipeFailureJob(t)
		spy := installCreateProcessCounter(t)
		installChildOutputPipeFailure(t, alwaysFail, errors.New("模拟句柄耗尽：stdout 管道创建失败"))
		spec := jobListSpec(t, "")
		assertFailClosedNoLeak(t, spy, "创建子进程输出管道失败", func() error {
			_, err := launchJobListed(spec, job.Handle())
			return err
		})
	})
	t.Run("stderr 管道创建失败（stdout 管道已建立）", func(t *testing.T) {
		job := newPipeFailureJob(t)
		spy := installCreateProcessCounter(t)
		installChildOutputPipeFailure(t, everyNth(2), errors.New("模拟句柄耗尽：stderr 管道创建失败"))
		spec := jobListSpec(t, "")
		assertFailClosedNoLeak(t, spy, "创建子进程输出管道失败", func() error {
			_, err := launchJobListed(spec, job.Handle())
			return err
		})
	})
}

// TestLaunchJobListedHandleDuplicateFailureFailsClosed 覆盖 DuplicateHandle
// 复制可继承句柄失败的全部准备点：stdout 写端、stderr 写端（stdout 已建立）、
// stdin NUL（stdout/stderr 已建立）、显式 *os.File stdout（不建管道分支）。
func TestLaunchJobListedHandleDuplicateFailureFailsClosed(t *testing.T) {
	t.Run("stdout 管道写端句柄复制失败", func(t *testing.T) {
		job := newPipeFailureJob(t)
		spy := installCreateProcessCounter(t)
		installDuplicateChildHandleFailure(t, alwaysFail, errors.New("模拟 DuplicateHandle：stdout 写端复制失败"))
		spec := jobListSpec(t, "")
		assertFailClosedNoLeak(t, spy, "复制子进程输出管道句柄失败", func() error {
			_, err := launchJobListed(spec, job.Handle())
			return err
		})
	})
	t.Run("stderr 管道写端句柄复制失败（stdout 已建立）", func(t *testing.T) {
		job := newPipeFailureJob(t)
		spy := installCreateProcessCounter(t)
		installDuplicateChildHandleFailure(t, everyNth(2), errors.New("模拟 DuplicateHandle：stderr 写端复制失败"))
		spec := jobListSpec(t, "")
		assertFailClosedNoLeak(t, spy, "复制子进程输出管道句柄失败", func() error {
			_, err := launchJobListed(spec, job.Handle())
			return err
		})
	})
	t.Run("stdin NUL 句柄复制失败（stdout/stderr 已建立）", func(t *testing.T) {
		job := newPipeFailureJob(t)
		spy := installCreateProcessCounter(t)
		installDuplicateChildHandleFailure(t, everyNth(3), errors.New("模拟 DuplicateHandle：stdin NUL 复制失败"))
		spec := jobListSpec(t, "")
		assertFailClosedNoLeak(t, spy, "模拟 DuplicateHandle：stdin NUL 复制失败", func() error {
			_, err := launchJobListed(spec, job.Handle())
			return err
		})
	})
	t.Run("显式文件 stdout 句柄复制失败", func(t *testing.T) {
		job := newPipeFailureJob(t)
		spy := installCreateProcessCounter(t)
		installDuplicateChildHandleFailure(t, alwaysFail, errors.New("模拟 DuplicateHandle：文件 stdout 复制失败"))
		file, err := os.CreateTemp(t.TempDir(), "stdout-*.log")
		if err != nil {
			t.Fatalf("创建显式 stdout 文件失败: %v", err)
		}
		t.Cleanup(func() { _ = file.Close() })
		spec := jobListSpec(t, "")
		spec.stdout = file
		assertFailClosedNoLeak(t, spy, "复制子进程标准输出句柄失败", func() error {
			_, err := launchJobListed(spec, job.Handle())
			return err
		})
	})
}

// TestStartGuardedPipeFailureFailsClosed 验证 startGuarded 端到端：管道创建失败
// 时返回零值 startOutcome（guard/command/started 全 nil，调用方没有可等待的
// 子进程）、恰好关闭一次 Job 句柄、且从未调用 CreateProcessW。
func TestStartGuardedPipeFailureFailsClosed(t *testing.T) {
	jobs := installCountingJob(t)
	spy := installCreateProcessCounter(t)
	installChildOutputPipeFailure(t, alwaysFail, errors.New("模拟 stdout 管道创建失败"))
	outcome, err := startGuarded(helperFactory(t, ""), int64(64)<<20)
	if err == nil {
		t.Fatal("管道创建失败时 startGuarded 应失败关闭")
	}
	if !strings.Contains(err.Error(), "创建子进程输出管道失败") {
		t.Fatalf("错误应点名具体失败点，实际: %v", err)
	}
	if outcome.guard != nil || outcome.command != nil || outcome.started != nil || outcome.pid() != 0 {
		t.Fatalf("失败关闭应返回零值 startOutcome，实际: %+v（pid=%d）", outcome, outcome.pid())
	}
	if got := spy.Load(); got != 0 {
		t.Fatalf("管道创建失败时不应创建子进程，CreateProcessW 调用 %d 次", got)
	}
	if got := jobs.totalCloseCalls(); got != 1 {
		t.Fatalf("失败关闭应恰好关闭一次 Job 句柄（不泄漏），实际 %d 次", got)
	}
}

// TestRunPipeFailureFailsClosed 验证 worker.Run 端到端：默认未设置
// MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS 时，管道创建失败必须失败关闭并向上
// 报告具体原因，不得静默降级或启动子进程。
func TestRunPipeFailureFailsClosed(t *testing.T) {
	t.Setenv(envAllowNoLimits, "")
	spy := installCreateProcessCounter(t)
	installChildOutputPipeFailure(t, alwaysFail, errors.New("模拟 stdout 管道创建失败"))
	_, err := Run(context.Background(), []byte("fake-mgp-input"), "editable", "")
	if err == nil {
		t.Fatal("管道创建失败时 Run 应失败关闭")
	}
	if !strings.Contains(err.Error(), "失败关闭") || !strings.Contains(err.Error(), "创建子进程输出管道失败") {
		t.Fatalf("Run 错误应同时说明失败关闭与具体失败点，实际: %v", err)
	}
	if got := spy.Load(); got != 0 {
		t.Fatalf("管道创建失败时不应创建子进程，CreateProcessW 调用 %d 次", got)
	}
}
