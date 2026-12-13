//go:build windows

package worker

// 本文件验证 JobList 原子启动器（launchJobListed）本身：
//   - 真实 helper 以 CREATE_SUSPENDED 创建后：进程仍挂起、未执行任何用户代码，
//     且在同一时刻已经在父进程的 Job 内（IsProcessInJob=true），ResumeThread 后
//     才开始执行；
//   - 父进程崩溃模拟：在子进程仍挂起时关闭父进程持有的（唯一）Job 句柄，
//     KILL_ON_JOB_CLOSE 必须立刻杀死这个"从未执行、从未 Assign"的挂起子进程，
//     证明 CreateProcess→Assign 窗口已消除；
//   - 带空格的 exe 路径经 ComposeCommandLine 正确转义后可正常启动；
//   - InitializeProcThreadAttributeList/UpdateProcThreadAttribute/扩展
//     CreateProcessW/IsProcessInJob/无效 Job 句柄的失败语义（JobList 不可用或
//     普通启动失败一律默认失败关闭，不回退旧 Start→Assign 路径），以及失败
//     路径回收子进程、关闭句柄。

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"mini-scada/internal/mgp/worker/jobobject"
)

// jobListSpec 从 helper 命令提取 JobList 启动参数。
func jobListSpec(t *testing.T, marker string) processSpec {
	t.Helper()
	command := helperCommand(t, marker)
	if !canLaunchWithJobList(command) {
		t.Fatalf("helper 命令形状应支持 JobList 原子路径: %+v", command)
	}
	return specFromCommand(command)
}

// TestLaunchJobListedSuspendedInJobThenResume 验证 JobList 原子创建的正常路径：
// 创建后子进程挂起且已在 Job 内、未执行用户代码；ResumeThread 先前挂起计数为 1，
// 恢复后才写下标记文件。
func TestLaunchJobListedSuspendedInJobThenResume(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "joblist-launch.marker")
	job, err := jobobject.Create(int64(1024) << 20)
	if err != nil {
		t.Fatalf("创建 Job 失败: %v", err)
	}
	defer job.Close()

	child, err := launchJobListed(jobListSpec(t, marker), job.Handle())
	if err != nil {
		t.Fatalf("launchJobListed 失败: %v", err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			child.kill()
			_ = child.wait()
		}
	})
	pid := child.pid()
	if pid <= 0 || !processAlive(pid) {
		t.Fatalf("子进程应处于挂起运行态: pid=%d", pid)
	}
	if markerExists(marker) {
		t.Fatal("CREATE_SUSPENDED 挂起期间子进程不应执行任何用户代码（标记文件已出现）")
	}
	if !processInJob(t, pid, job.Handle()) {
		t.Fatal("子进程创建后不在 Job 内：PROC_THREAD_ATTRIBUTE_JOB_LIST 未生效")
	}
	previous, err := child.resume()
	if err != nil {
		t.Fatalf("ResumeThread 失败: %v", err)
	}
	if previous == 0 {
		t.Fatal("ResumeThread 先前挂起计数应为 1，CREATE_SUSPENDED 未生效")
	}
	waitForMarker(t, marker)
	child.kill()
	if waitErr := child.wait(); waitErr == nil {
		t.Fatal("kill 后 Wait 应返回非零退出错误")
	}
	stopped = true
	waitProcessGone(t, pid)
}

// TestLaunchJobListedCloseJobKillsSuspendedChild 模拟"父进程在 CreateProcess 与
// 后续任何操作之间崩溃"：子进程仍处于 CREATE_SUSPENDED 挂起态、从未执行用户代码，
// 此时关闭父进程持有的唯一 Job 句柄（等价于父进程崩溃时内核关闭句柄），
// KILL_ON_JOB_CLOSE 必须杀死它，不留下孤儿进程（R5 彻底关闭）。
func TestLaunchJobListedCloseJobKillsSuspendedChild(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "joblist-parent-crash.marker")
	job, err := jobobject.Create(int64(1024) << 20)
	if err != nil {
		t.Fatalf("创建 Job 失败: %v", err)
	}
	child, err := launchJobListed(jobListSpec(t, marker), job.Handle())
	if err != nil {
		_ = job.Close()
		t.Fatalf("launchJobListed 失败: %v", err)
	}
	pid := child.pid()
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			child.kill()
			_ = child.wait()
		}
	})
	if markerExists(marker) {
		t.Fatal("挂起期间子进程不应执行任何用户代码")
	}
	if !processInJob(t, pid, job.Handle()) {
		t.Fatal("子进程创建后不在 Job 内")
	}
	// 模拟父进程崩溃：最后一个 Job 句柄被关闭，KILL_ON_JOB_CLOSE 立即生效。
	if err := job.Close(); err != nil {
		t.Fatalf("关闭父 Job 句柄失败: %v", err)
	}
	waitProcessGone(t, pid)
	// KILL_ON_JOB_CLOSE 终止的退出码不保证非 0（内核可能报 0），因此死亡判定
	// 用 processAlive + marker；这里只要求 wait 及时返回并释放句柄。
	_ = child.wait()
	stopped = true
	if processAlive(pid) {
		t.Fatalf("Job 关闭后挂起子进程 %d 仍存活", pid)
	}
	if markerExists(marker) {
		t.Fatal("被 Job 杀死的挂起子进程不应执行任何用户代码（标记文件出现）")
	}
}

// TestLaunchJobListedRejectsInvalidJob 验证无效 Job 句柄按参数错误失败。
func TestLaunchJobListedRejectsInvalidJob(t *testing.T) {
	if _, err := launchJobListed(jobListSpec(t, ""), 0); err == nil {
		t.Fatal("Job 句柄为 0 时应失败")
	}
}

// TestLaunchJobListedQuotesExecutablePathWithSpaces 把测试可执行文件复制到含空格
// 的目录后经 JobList 路径启动，验证 windows.ComposeCommandLine 的 Windows 命令行
// 转义（exe 路径必须加引号），并确认 env 块与命令行一起正确传递。
func TestLaunchJobListedQuotesExecutablePathWithSpaces(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("定位测试可执行文件失败: %v", err)
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		t.Fatalf("读取测试可执行文件失败: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "worker dir with spaces")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("创建含空格目录失败: %v", err)
	}
	copied := filepath.Join(dir, "worker helper.exe")
	if err := os.WriteFile(copied, binary, 0o700); err != nil {
		t.Fatalf("复制测试可执行文件失败: %v", err)
	}
	marker := filepath.Join(dir, "with spaces.marker")
	job, err := jobobject.Create(int64(1024) << 20)
	if err != nil {
		t.Fatalf("创建 Job 失败: %v", err)
	}
	defer job.Close()
	spec := processSpec{
		path: copied,
		args: []string{copied, "-test.run=TestWorkerHelperProcess"},
		env: append(os.Environ(),
			"MGP_WORKER_TEST_HELPER=1",
			"MGP_WORKER_TEST_GRANDCHILD=0",
			"MGP_WORKER_TEST_MARKER="+marker,
		),
		stdout: io.Discard,
		stderr: io.Discard,
	}
	child, err := launchJobListed(spec, job.Handle())
	if err != nil {
		t.Fatalf("含空格路径经 JobList 启动失败: %v", err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			child.kill()
			_ = child.wait()
		}
	})
	if _, err := child.resume(); err != nil {
		t.Fatalf("ResumeThread 失败: %v", err)
	}
	waitForMarker(t, marker)
	child.kill()
	_ = child.wait()
	stopped = true
}

// TestLaunchJobListedFailureInjection 验证 JobList 启动器的故障语义（EDR/旧系统
// 等价注入）：属性列表初始化、JOB_LIST 属性更新、扩展 CreateProcessW、
// IsProcessInJob 成员校验任一失败/被拒绝时，返回“JobList 不可用”或普通启动
// 错误（startGuarded 据此默认失败关闭，不回退旧 Assign 路径）；失败路径不残留
// 子进程与 Job 句柄（Job 仍由调用方关闭）。
func TestLaunchJobListedFailureInjection(t *testing.T) {
	newJob := func(t *testing.T) *jobobject.Job {
		t.Helper()
		job, err := jobobject.Create(int64(1024) << 20)
		if err != nil {
			t.Fatalf("创建 Job 失败: %v", err)
		}
		t.Cleanup(func() { _ = job.Close() })
		return job
	}

	t.Run("InitializeProcThreadAttributeList 被拒绝", func(t *testing.T) {
		job := newJob(t)
		installInitializeAttributeListFailure(t, errors.New("模拟旧系统/EDR 阻止 InitializeProcThreadAttributeList"))
		_, err := launchJobListed(jobListSpec(t, ""), job.Handle())
		var unavailable *jobListUnavailableError
		if !errors.As(err, &unavailable) {
			t.Fatalf("属性列表初始化失败应归类为 JobList 不可用（默认失败关闭），实际: %v", err)
		}
		if !strings.Contains(err.Error(), "InitializeProcThreadAttributeList") {
			t.Fatalf("错误应点名 InitializeProcThreadAttributeList，实际: %v", err)
		}
	})

	t.Run("UpdateProcThreadAttribute(JOB_LIST) 被拒绝", func(t *testing.T) {
		job := newJob(t)
		installJobListAttributeFailure(t, errors.New("模拟 EDR/旧系统阻止 PROC_THREAD_ATTRIBUTE_JOB_LIST"))
		_, err := launchJobListed(jobListSpec(t, ""), job.Handle())
		var unavailable *jobListUnavailableError
		if !errors.As(err, &unavailable) {
			t.Fatalf("JOB_LIST 属性被阻止应归类为 JobList 不可用（默认失败关闭），实际: %v", err)
		}
		if !strings.Contains(err.Error(), "PROC_THREAD_ATTRIBUTE_JOB_LIST") {
			t.Fatalf("错误应点名 PROC_THREAD_ATTRIBUTE_JOB_LIST，实际: %v", err)
		}
	})

	t.Run("CreateProcessW 被拒绝（ACCESS_DENIED）", func(t *testing.T) {
		job := newJob(t)
		installCreateProcessFailure(t, windows.ERROR_ACCESS_DENIED)
		_, err := launchJobListed(jobListSpec(t, ""), job.Handle())
		var unavailable *jobListUnavailableError
		if !errors.As(err, &unavailable) {
			t.Fatalf("ACCESS_DENIED 应归类为 JobList 不可用（默认失败关闭），实际: %v", err)
		}
	})

	t.Run("CreateProcessW 普通失败", func(t *testing.T) {
		job := newJob(t)
		installCreateProcessFailure(t, errors.New("模拟 CreateProcessW 失败"))
		_, err := launchJobListed(jobListSpec(t, ""), job.Handle())
		var unavailable *jobListUnavailableError
		if err == nil || errors.As(err, &unavailable) {
			t.Fatalf("普通 CreateProcessW 失败应直接失败关闭（非 JobList 不可用），实际: %v", err)
		}
		if !strings.Contains(err.Error(), "CreateProcessW") {
			t.Fatalf("CreateProcessW 失败错误应包含 API 名称，实际: %v", err)
		}
	})

	t.Run("IsProcessInJob 调用被拒绝", func(t *testing.T) {
		job := newJob(t)
		reclaimed := installReclaimedHook(t)
		installProcessInJobError(t, errors.New("模拟 EDR 拒绝 IsProcessInJob"))
		_, err := launchJobListed(jobListSpec(t, ""), job.Handle())
		var unavailable *jobListUnavailableError
		if !errors.As(err, &unavailable) {
			t.Fatalf("IsProcessInJob 失败应归类为 JobList 不可用（默认失败关闭），实际: %v", err)
		}
		if !strings.Contains(err.Error(), "IsProcessInJob") {
			t.Fatalf("错误应点名 IsProcessInJob，实际: %v", err)
		}
		if len(*reclaimed) != 1 || (*reclaimed)[0] <= 0 {
			t.Fatalf("Job 成员校验失败应回收挂起子进程，实际: %v", *reclaimed)
		}
		waitProcessGone(t, (*reclaimed)[0])
	})

	t.Run("IsProcessInJob 返回不在 Job 内", func(t *testing.T) {
		job := newJob(t)
		reclaimed := installReclaimedHook(t)
		installProcessNotInJob(t)
		_, err := launchJobListed(jobListSpec(t, ""), job.Handle())
		var unavailable *jobListUnavailableError
		if !errors.As(err, &unavailable) || !strings.Contains(err.Error(), "不在 Job 内") {
			t.Fatalf("Job 成员校验返回 false 应归类为 JobList 不可用（默认失败关闭），实际: %v", err)
		}
		if len(*reclaimed) != 1 || (*reclaimed)[0] <= 0 {
			t.Fatalf("应回收到 1 个挂起子进程，实际: %v", *reclaimed)
		}
		waitProcessGone(t, (*reclaimed)[0])
	})

	// 失败注入恢复后 Job 仍然有效：正常启动应成功（证明失败路径没有破坏 Job）。
	marker := filepath.Join(t.TempDir(), "after-injection.marker")
	job, err := jobobject.Create(int64(1024) << 20)
	if err != nil {
		t.Fatalf("创建 Job 失败: %v", err)
	}
	defer job.Close()
	child, err := launchJobListed(jobListSpec(t, marker), job.Handle())
	if err != nil {
		t.Fatalf("注入恢复后应能正常启动: %v", err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			child.kill()
			_ = child.wait()
		}
	})
	if _, err := child.resume(); err != nil {
		t.Fatalf("ResumeThread 失败: %v", err)
	}
	waitForMarker(t, marker)
	child.kill()
	_ = child.wait()
	stopped = true
}

// TestJobListedChildWaitReturnsExitError 验证 wait 对非零退出码返回错误（与
// exec.Cmd.Wait 语义一致），且输出管道被 drain 后正常返回。
func TestJobListedChildWaitReturnsExitError(t *testing.T) {
	job, err := jobobject.Create(int64(1024) << 20)
	if err != nil {
		t.Fatalf("创建 Job 失败: %v", err)
	}
	defer job.Close()
	spec := jobListSpec(t, "")
	child, err := launchJobListed(spec, job.Handle())
	if err != nil {
		t.Fatalf("launchJobListed 失败: %v", err)
	}
	if _, err := child.resume(); err != nil {
		t.Fatalf("ResumeThread 失败: %v", err)
	}
	// helper 正常会睡 30s；直接 kill 模拟非零退出并验证 wait 返回错误。
	time.Sleep(20 * time.Millisecond)
	child.kill()
	if err := child.wait(); err == nil {
		t.Fatal("被终止的子进程 Wait 应返回非零退出错误")
	}
}
