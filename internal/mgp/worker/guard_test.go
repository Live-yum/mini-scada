package worker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mini-scada/internal/mgp"
)

// 本文件验证进程守卫：取消/超时必须终止整棵子进程树（不留下孤儿），
// 并且 Run 在取消/超时后立即返回、子进程被回收。

// TestWorkerHelperProcess 是守卫测试用的子进程：可选先派生一个"孙进程"，
// 打印其 pid 后长时间睡眠，等待父进程取消/kill。
//
// MGP_WORKER_TEST_MARKER 非空时，子进程在开始执行后第一时间写标记文件：R5 测试
// 用它证明"CREATE_SUSPENDED 挂起期间子进程没有执行任何用户代码"（标记不存在），
// 以及"ResumeThread 后确实开始执行"（标记出现）。
func TestWorkerHelperProcess(t *testing.T) {
	if os.Getenv("MGP_WORKER_TEST_HELPER") != "1" {
		t.Skip("非 helper 子进程")
	}
	if marker := os.Getenv("MGP_WORKER_TEST_MARKER"); marker != "" {
		if err := os.WriteFile(marker, []byte("started"), 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "写 helper 标记失败: %v\n", err)
			os.Exit(1)
		}
	}
	if os.Getenv("MGP_WORKER_TEST_GRANDCHILD") == "1" {
		grandchild := exec.Command(os.Args[0], "-test.run=TestWorkerHelperProcess")
		grandchild.Env = append(os.Environ(), "MGP_WORKER_TEST_HELPER=1", "MGP_WORKER_TEST_GRANDCHILD=0")
		grandchild.Stdout = io.Discard
		grandchild.Stderr = io.Discard
		if err := grandchild.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "启动孙进程失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("GRANDCHILD_PID=%d\n", grandchild.Process.Pid)
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func helperChildCommand(t *testing.T) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("定位测试可执行文件失败: %v", err)
	}
	command := exec.Command(executable, "-test.run=TestWorkerHelperProcess")
	command.Env = append(os.Environ(), "MGP_WORKER_TEST_HELPER=1", "MGP_WORKER_TEST_GRANDCHILD=1")
	command.Stderr = io.Discard
	return command
}

// waitForGrandchildPID 从 helper 子进程 stdout 读取孙进程 pid。
func waitForGrandchildPID(t *testing.T, stdout io.Reader) int {
	t.Helper()
	result := make(chan int, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "GRANDCHILD_PID=") {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimPrefix(line, "GRANDCHILD_PID="))
			if err != nil {
				continue
			}
			result <- pid
			return
		}
		close(result)
	}()
	select {
	case pid, ok := <-result:
		if !ok || pid <= 0 {
			t.Fatal("未从 helper 子进程读到孙进程 pid")
		}
		return pid
	case <-time.After(20 * time.Second):
		t.Fatal("等待 helper 子进程孙 pid 超时")
		return 0
	}
}

// A single negative observation can race with process teardown. Two immediate
// probes used to leave the entire polling loop on a negative and fail on a
// subsequent positive, even though the original deadline had barely started.
// Require two consecutive negative observations one polling interval apart.
// Any observed live process resets that streak. Never extend the deadline.
func confirmedExit(alive func() bool, now func() time.Time, sleep func(time.Duration), timeout time.Duration) bool {
	deadline := now().Add(timeout)
	absent := false
	for {
		if alive() {
			absent = false
		} else if absent {
			return true
		} else {
			absent = true
		}
		left := deadline.Sub(now())
		if left <= 0 {
			return false
		}
		sleep(min(left, 50*time.Millisecond))
	}
}

func TestConfirmedExitRequiresConsecutiveEvidence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reads   []bool
		pass    bool
		elapsed time.Duration
	}{
		{"exited", []bool{false, false}, true, 50 * time.Millisecond},
		{"teardown transition", []bool{false, true, false, false}, true, 150 * time.Millisecond},
		{"still running", []bool{true}, false, 200 * time.Millisecond},
		{"one false at deadline", []bool{true, true, true, true, false}, false, 200 * time.Millisecond},
		{"unstable", []bool{false, true, false, true, false}, false, 200 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var elapsed time.Duration
			i := 0
			live := func() bool { v := tc.reads[min(i, len(tc.reads)-1)]; i++; return v }
			now := func() time.Time { return time.Unix(0, 0).Add(elapsed) }
			sleep := func(d time.Duration) { elapsed += d }
			if got := confirmedExit(live, now, sleep, 200*time.Millisecond); got != tc.pass || elapsed != tc.elapsed {
				t.Fatalf("passed=%v elapsed=%v; want %v/%v", got, elapsed, tc.pass, tc.elapsed)
			}
		})
	}
}

// TestGuardedProcessKillsWholeTreeOnCancel 验证取消时 kill 进程树：直接子进程
// 被回收，孙进程（取消方）也被 Job Object/进程组一并杀死。
func TestGuardedProcessKillsWholeTreeOnCancel(t *testing.T) {
	command := helperChildCommand(t)
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatalf("获取 stdout 管道失败: %v", err)
	}
	outcome, err := startGuarded(func() *exec.Cmd { return command }, int64(1024)<<20)
	if err != nil {
		t.Fatalf("startGuarded 失败: %v", err)
	}
	guard := outcome.guard
	pid := waitForGrandchildPID(t, stdout)
	started := time.Now()
	guard.kill()
	_ = outcome.wait() // 子进程被 kill，Wait 返回错误是预期的
	guard.release()
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("kill 后回收子进程耗时异常: %v", elapsed)
	}
	if !confirmedExit(func() bool { return processAlive(pid) }, time.Now, time.Sleep, 10*time.Second) {
		t.Fatalf("取消后孙进程 %d 仍在运行（残留孤儿）", pid)
	}
}

// TestRunWorkerCancelKillsChild 验证 Run 在 ctx 取消后立即返回
// context.Canceled，且子进程已被回收（无残留）。
func TestRunWorkerCancelKillsChild(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pid int
	testChildStartedHook = func(value int) {
		pid = value
		cancel()
	}
	t.Cleanup(func() { testChildStartedHook = nil })
	started := time.Now()
	root := t.TempDir()
	_, err := Run(ctx, fixtureData(t), mgp.ModeEditable, root)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后应返回 context.Canceled，实际: %v", err)
	}
	if pid == 0 {
		t.Fatal("未观察到派生的转换子进程")
	}
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("取消后返回过慢: %v", elapsed)
	}
	if processAlive(pid) {
		t.Fatalf("取消后转换子进程 %d 仍在运行（残留进程）", pid)
	}
	entries, readErr := os.ReadDir(root)
	if readErr != nil || len(entries) != 0 {
		t.Fatalf("cancelled worker did not remove private files: %d entries, error: %v", len(entries), readErr)
	}
}

// TestRunWorkerTimeoutKillsChild 验证父进程硬超时兜底：子进程卡住时被 kill
// 并回收，Run 返回超时错误。
func TestRunWorkerTimeoutKillsChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer cancel()
	var pid int
	testChildStartedHook = func(value int) { pid = value }
	t.Cleanup(func() { testChildStartedHook = nil })
	started := time.Now()
	_, err := Run(ctx, fixtureData(t), mgp.ModeEditable, t.TempDir())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时应返回 context.DeadlineExceeded，实际: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("超时后返回过慢: %v", elapsed)
	}
	if pid != 0 && processAlive(pid) {
		t.Fatalf("超时后转换子进程 %d 仍在运行（残留进程）", pid)
	}
}

// TestStartGuardedFailureReturnsNoCommand 验证 startGuarded 的失败契约：
// 启动失败时不向调用方交还可能已经创建/Start 过的命令（返回 nil guard/nil
// command），调用方只能通过工厂重新创建全新命令再走显式降级启动。Windows 上
// 缺失可执行文件走 JobList 路径的 CreateProcessW 失败（默认失败关闭，不回退
// 旧 Assign 路径）；EDR 等价故障注入矩阵见 process_windows_test.go 与
// joblist_windows_test.go。
func TestStartGuardedFailureReturnsNoCommand(t *testing.T) {
	missing := func() *exec.Cmd {
		return exec.Command(filepath.Join(t.TempDir(), "mini-scada-mgp-missing-worker.exe"))
	}
	outcome, err := startGuarded(missing, int64(64)<<20)
	if err == nil {
		t.Fatal("不存在的可执行文件应启动失败")
	}
	if outcome.guard != nil || outcome.command != nil {
		t.Fatalf("失败时不得返回已创建/已启动的命令：guard=%v command=%v", outcome.guard, outcome.command)
	}

	// 失败后工厂仍能创建全新命令；能成功降级启动即证明没有复用旧 Cmd
	// （复用会得到 exec: already started）。
	newCommand := func() *exec.Cmd {
		child := exec.Command(os.Args[0], "-test.run=TestWorkerHelperProcess")
		child.Env = append(os.Environ(), "MGP_WORKER_TEST_HELPER=1", "MGP_WORKER_TEST_GRANDCHILD=0")
		child.Stdout = io.Discard
		child.Stderr = io.Discard
		return child
	}
	fallback, err := startUnguarded(newCommand)
	if err != nil {
		t.Fatalf("失败后应能用全新命令降级启动: %v", err)
	}
	fallback.guard.kill()
	_ = fallback.wait()
	fallback.guard.release()
}
