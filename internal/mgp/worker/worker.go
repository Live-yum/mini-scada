// Package worker 把一次 MGP 转换放到同一个可执行文件的受限子进程中执行，
// 避免异常图纸拖垮采集服务，同时不引入 Docker、Python 或其他运行时依赖。
//
// 协议（仅通过环境变量，避免影响 server 命令行参数）：
//
//	MINISCADA_MGP_WORKER=1        子进程标记
//	MINISCADA_MGP_WORKER_INPUT    输入 MGP 文件
//	MINISCADA_MGP_WORKER_OUTPUT   输出目录（父进程创建，子进程写入）
//	MINISCADA_MGP_WORKER_MODE     editable/appearance/hybrid
//	MINISCADA_MGP_WORKER_TIMEOUT_MS 子进程内部软超时（默认 180000；父进程同时用
//	                              同一值 + 宽限期做硬超时并 kill 进程组）
//	MINISCADA_MGP_WORKER_MEMORY_MB  子进程内存上限（默认 1024；Windows 由父进程
//	                              Job Object 硬限制，其他平台为 Go 软限制）
//	MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS=1
//	                              显式允许在 Windows Job 隔离/硬限制不可用时
//	                              降级为无 Job 隔离、无硬限制运行（默认直接
//	                              报错，绝不静默降级）
//
// 资源限制由**父进程**统一设置，而不是子进程自建：
//   - Windows：父进程创建 Job Object，LimitFlags 同时启用
//     KILL_ON_JOB_CLOSE（父进程崩溃/退出时句柄关闭，内核杀死作业内全部进程，
//     不再产生孤儿）与 PROCESS_MEMORY（硬内存上限）。
//     R5：唯一启动路径是 CreateProcessW + STARTUPINFOEX +
//     PROC_THREAD_ATTRIBUTE_JOB_LIST 在创建子进程的同一次内核调用内原子把它
//     加入 Job（CREATE_SUSPENDED），随后 ResumeThread 主线程；父进程在创建与
//     恢复之间任何时刻崩溃，关闭 Job 句柄（KILL_ON_JOB_CLOSE）都会杀死仍挂起
//     的子进程，不存在 Start→Assign 窗口。旧 CREATE_SUSPENDED→
//     AssignProcessToJobObject→线程快照回退已删除：JobList 在旧系统/权限/EDR
//     环境不可用（属性列表初始化、属性更新、CreateProcessW、ResumeThread、
//     Job 成员校验失败或命令形状不支持）时默认失败关闭并返回可诊断错误；
//     只有显式设置 MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS=1 才由 Run 用工厂创建
//     的全新命令降级为无 Job 隔离、无硬限制启动（无 KILL_ON_JOB_CLOSE 与
//     PROCESS_MEMORY，stderr 明确告警隔离能力丢失；直接启动，不存在 Assign
//     窗口）。
//   - Unix：SysProcAttr 使用 Setpgid（取消/超时 kill 整个进程组）与
//     Pdeathsig=SIGKILL（Linux 下父进程异常退出时子进程被内核杀死）。
//   - 子进程只设置 debug.SetMemoryLimit 软限制；直接以 MINISCADA_MGP_WORKER=1
//     运行时没有父 Job Object，仅有软限制（测试/兼容路径）。
package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"time"

	"mini-scada/internal/mgp"
)

const (
	envWorker        = "MINISCADA_MGP_WORKER"
	envInput         = "MINISCADA_MGP_WORKER_INPUT"
	envOutput        = "MINISCADA_MGP_WORKER_OUTPUT"
	envMode          = "MINISCADA_MGP_WORKER_MODE"
	envTimeoutMS     = "MINISCADA_MGP_WORKER_TIMEOUT_MS"
	envMemoryMB      = "MINISCADA_MGP_WORKER_MEMORY_MB"
	envAllowNoLimits = "MINISCADA_MGP_WORKER_ALLOW_NO_LIMITS"

	defaultTimeoutMS = 180_000
	defaultMemoryMB  = 1024
	minMemoryMB      = 64
	maxMemoryMB      = 32_768
	maxTimeoutMS     = 3_600_000

	// workerKillGrace 是父进程硬超时相对子进程软超时的宽限期：让子进程先
	// 按自己的 context 超时退出并返回 exit 3，父进程只在真正卡死时 kill
	// 进程组。
	workerKillGrace = 5 * time.Second

	maxInputBytes = 50 << 20
	maxFileBytes  = 64 << 20
	maxTotalBytes = 96 << 20
)

// processGuard 是平台相关的子进程资源守卫：kill 立即终止子进程树
// （Windows 关闭 Job 句柄 + 杀进程；Unix SIGKILL 进程组），release 释放
// 句柄/清理残留。
type processGuard interface {
	kill()
	release()
}

// plainGuard 是无平台限制时的兜底守卫：只能杀直接子进程。
type plainGuard struct {
	process *os.Process
}

func (g *plainGuard) kill() {
	if g != nil && g.process != nil {
		_ = g.process.Kill()
	}
}

func (g *plainGuard) release() {}

// childProcess 是 Windows JobList 原子路径返回的已启动子进程。os/exec.Cmd
// 无法表达"CreateProcess 时原子入 Job + 保留主线程句柄"，该路径用自有抽象；
// Unix 与 Windows 显式无隔离降级仍用 startOutcome.command。
type childProcess interface {
	// pid 返回子进程号。
	pid() int
	// wait 等待子进程退出并排空输出采集，语义对齐 exec.Cmd.Wait。
	wait() error
}

// startOutcome 是 startGuarded/startUnguarded 的启动结果：成功时子进程已在
// 运行（command 或 started 非 nil），由调用方 wait 回收并在结束时 release
// guard；失败时返回零值（guard/command/started 均为 nil），调用方不得复用任何
// 已创建/已启动的命令，只能用工厂重新创建全新命令。
type startOutcome struct {
	guard   processGuard
	command *exec.Cmd
	started childProcess
}

// pid 返回已启动子进程的进程号（未启动返回 0）。
func (o startOutcome) pid() int {
	switch {
	case o.started != nil:
		return o.started.pid()
	case o.command != nil && o.command.Process != nil:
		return o.command.Process.Pid
	default:
		return 0
	}
}

// wait 等待子进程退出并回收其输出/句柄（语义对齐 exec.Cmd.Wait）。
func (o startOutcome) wait() error {
	switch {
	case o.started != nil:
		return o.started.wait()
	case o.command != nil:
		return o.command.Wait()
	default:
		return errors.New("worker: 启动结果为空，无子进程可等待")
	}
}

// workerLimits 是父进程解析并显式传给子进程的资源限制。
type workerLimits struct {
	timeoutMS     int
	memoryMB      int
	memoryBytes   int64
	allowNoLimits bool
}

// limitsFromEnv 读取并校验 MINISCADA_MGP_WORKER_TIMEOUT_MS/MEMORY_MB。
// 非法值回退默认值并写 stderr 记录（与 status.Detect 的报告保持一致）。
func limitsFromEnv() workerLimits {
	limits := workerLimits{
		timeoutMS:     defaultTimeoutMS,
		memoryMB:      defaultMemoryMB,
		allowNoLimits: os.Getenv(envAllowNoLimits) == "1",
	}
	if raw := os.Getenv(envTimeoutMS); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 && value <= maxTimeoutMS {
			limits.timeoutMS = value
		} else {
			fmt.Fprintf(os.Stderr, "MGP worker: %s=%q 无效，使用默认 %d\n", envTimeoutMS, raw, defaultTimeoutMS)
		}
	}
	if raw := os.Getenv(envMemoryMB); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value >= minMemoryMB && value <= maxMemoryMB {
			limits.memoryMB = value
		} else {
			fmt.Fprintf(os.Stderr, "MGP worker: %s=%q 无效，使用默认 %d\n", envMemoryMB, raw, defaultMemoryMB)
		}
	}
	limits.memoryBytes = int64(limits.memoryMB) << 20
	return limits
}

func init() {
	if os.Getenv(envWorker) == "1" {
		os.Exit(runChild())
	}
}

func runChild() int {
	input := os.Getenv(envInput)
	output := os.Getenv(envOutput)
	mode := os.Getenv(envMode)
	if input == "" || output == "" || mode == "" {
		fmt.Fprintln(os.Stderr, "MGP worker: 缺少输入/输出/模式参数")
		return 2
	}
	timeout := defaultTimeoutMS
	if raw := os.Getenv(envTimeoutMS); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			timeout = value
		}
	}
	memoryBytes := int64(defaultMemoryMB) << 20
	if raw := os.Getenv(envMemoryMB); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value >= minMemoryMB {
			memoryBytes = int64(value) << 20
		}
	}
	// 子进程只设置 Go 软限制。硬内存上限与 KILL_ON_JOB_CLOSE 由父进程的
	// Job Object 统一设置（见包注释）：子进程自建 Job 无法表达"父进程崩溃即
	// 清理"，且失败时只能被静默忽略，所以这里不再自建 Job Object。
	debug.SetMemoryLimit(memoryBytes)
	data, err := os.ReadFile(input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "MGP worker: 读取输入失败: %v\n", err)
		return 1
	}
	if len(data) == 0 || len(data) > maxInputBytes {
		fmt.Fprintln(os.Stderr, "MGP worker: 输入文件大小无效")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Millisecond)
	defer cancel()
	result, err := mgp.ConvertWorkerContext(ctx, data, mode, maxFileBytes, func(name string) (io.WriteCloser, error) {
		return os.OpenFile(filepath.Join(output, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "MGP worker: 转换失败: %v\n", err)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return 3
		}
		return 1
	}
	files := map[string][]byte{
		"preview.png":      result.PreviewPNG,
		"candidates.json":  result.CandidatesJSON,
		"diagnostics.json": result.DiagnosticsJSON,
	}
	// Only the qualified large rectangle model was written during conversion.
	// Other modes and shapes return these original indented artifacts.
	if result.EditableHT != nil {
		files["editable.ht.json"] = result.EditableHT
	}
	if result.AppearanceHT != nil {
		files["appearance.ht.json"] = result.AppearanceHT
	}
	manifestBytes, err := json.Marshal(result.Manifest)
	if err != nil {
		fmt.Fprintf(os.Stderr, "MGP worker: 序列化清单失败: %v\n", err)
		return 1
	}
	files["manifest.json"] = manifestBytes
	for name, content := range files {
		if int64(len(content)) > maxFileBytes {
			fmt.Fprintf(os.Stderr, "MGP worker: 输出文件 %s 过大\n", name)
			return 1
		}
		if err := os.WriteFile(filepath.Join(output, name), content, 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "MGP worker: 写输出失败: %v\n", err)
			return 1
		}
	}
	return 0
}

// testChildStartedHook 仅供测试观察成功启动的子进程号（生产为 nil），用于
// 断言取消/超时后没有残留进程。
var testChildStartedHook func(pid int)

// testChildReclaimedHook 仅供测试观察 startGuarded 在子进程已创建但后续步骤
// （Windows JobList 路径的 ResumeThread/Job 成员校验等）失败时已回收的子进程
// 号（生产为 nil），用于断言失败路径没有残留子进程。
var testChildReclaimedHook func(pid int)

// Run 在受限子进程中执行一次转换，并读取输出文件。ctx 取消或超时会强制结束
// 子进程树（Windows Job Object / Unix 进程组），不会留下孤儿进程。
// tmpBase 非空时临时目录建在该目录下（服务进程把转换工作区放在自己的数据
// 目录，避免依赖系统临时目录的写权限）；为空时退回系统临时目录。
func Run(ctx context.Context, data []byte, mode, tmpBase string) (*mgp.Result, error) {
	if len(data) == 0 || len(data) > maxInputBytes {
		return nil, fmt.Errorf("MGP 文件大小无效")
	}
	limits := limitsFromEnv()
	executable, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("定位转换子进程可执行文件失败: %w", err)
	}
	if tmpBase != "" {
		if err := os.MkdirAll(tmpBase, 0o700); err != nil {
			return nil, fmt.Errorf("创建转换临时根目录失败: %w", err)
		}
	}
	root, err := os.MkdirTemp(tmpBase, "mini-scada-mgp-worker-")
	if err != nil {
		return nil, fmt.Errorf("创建转换临时目录失败: %w", err)
	}
	defer os.RemoveAll(root)
	input := filepath.Join(root, "input.mgp")
	output := filepath.Join(root, "output")
	if err := os.Mkdir(output, 0o700); err != nil {
		return nil, fmt.Errorf("创建转换输出目录失败: %w", err)
	}
	if err := os.WriteFile(input, data, 0o600); err != nil {
		return nil, fmt.Errorf("写入转换输入失败: %w", err)
	}
	// 父进程硬超时：子进程软超时 + 宽限期，卡死时由父进程 kill 进程组兜底。
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(limits.timeoutMS)*time.Millisecond+workerKillGrace)
	defer cancel()
	stderr := &limitedBuffer{max: 8192}
	stdout := &limitedBuffer{max: 4096}
	// newCommand 每次调用都构造一个全新的 exec.Cmd（相同可执行文件、参数、
	// 环境变量与输出缓冲）。F-11：Windows 上 startGuarded 可能已经创建过子
	// 进程之后才失败（ResumeThread/Job 成员校验失败等），而 Go 的 exec.Cmd
	// 不能重复 Start；因此显式降级路径必须用本工厂创建全新命令，绝不能复用
	// 失败调用里的命令。
	newCommand := func() *exec.Cmd {
		command := exec.Command(executable)
		command.Env = append(os.Environ(),
			envWorker+"=1",
			envInput+"="+input,
			envOutput+"="+output,
			envMode+"="+mode,
			envTimeoutMS+"="+strconv.Itoa(limits.timeoutMS),
			envMemoryMB+"="+strconv.Itoa(limits.memoryMB),
		)
		command.Stderr = stderr
		command.Stdout = stdout
		return command
	}
	outcome, err := startGuarded(newCommand, limits.memoryBytes)
	if err != nil {
		if !limits.allowNoLimits {
			return nil, fmt.Errorf("MGP 转换子进程无法建立资源限制与隔离（失败关闭，未降级）：%w（如需显式降级为无硬限制运行（Windows 下同时失去 Job 隔离/KILL_ON_JOB_CLOSE），设置 %s=1）", err, envAllowNoLimits)
		}
		fmt.Fprintf(os.Stderr, "MGP worker: 无法建立资源限制与隔离，按 %s=1 显式降级为无 Job 隔离、无硬限制运行：隔离能力丢失（无 KILL_ON_JOB_CLOSE 孤儿清理、无 PROCESS_MEMORY 硬上限，仅保留子进程树 kill/超时兜底）；降级使用工厂创建的全新命令直接启动，不经过 Job 与 Assign，因而不存在旧 R5 窗口。失败原因：%v\n", envAllowNoLimits, err)
		// 降级：startGuarded 失败时可能已创建/Start 过子进程，这里必须用
		// 工厂创建全新命令；复用旧 exec.Cmd 会得到 exec: already started。
		outcome, err = startUnguarded(newCommand)
		if err != nil {
			return nil, fmt.Errorf("启动 MGP 转换子进程失败: %w", err)
		}
	}
	guard := outcome.guard
	if pid := outcome.pid(); pid > 0 && testChildStartedHook != nil {
		testChildStartedHook(pid)
	}
	waitErr := make(chan error, 1)
	go func() { waitErr <- outcome.wait() }()
	select {
	case <-runCtx.Done():
		// 取消/超时：kill 整个子进程树（Job Object/进程组），并回收直接子进程。
		guard.kill()
		<-waitErr
		guard.release()
		return nil, fmt.Errorf("MGP 转换已取消: %w", runCtx.Err())
	case err := <-waitErr:
		guard.release()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("MGP 转换已取消: %w", ctxErr)
			}
			if timeoutErr := runCtx.Err(); timeoutErr != nil {
				return nil, fmt.Errorf("MGP 转换超时: %w", timeoutErr)
			}
			return nil, fmt.Errorf("MGP 转换子进程失败: %w（%s）", err, stderr.String())
		}
	}
	return readResult(output)
}

func readResult(dir string) (*mgp.Result, error) {
	names := []string{"manifest.json", "editable.ht.json", "preview.png", "candidates.json", "diagnostics.json", "appearance.ht.json"}
	files := map[string][]byte{}
	var total int64
	for _, name := range names {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) && name == "appearance.ht.json" {
				continue
			}
			return nil, fmt.Errorf("转换输出缺少 %s: %w", name, err)
		}
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxFileBytes {
			return nil, fmt.Errorf("转换输出 %s 无效", name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		total += int64(len(data))
		if total > maxTotalBytes {
			return nil, fmt.Errorf("转换输出总大小超限")
		}
		files[name] = data
	}
	var manifest mgp.Manifest
	if err := json.Unmarshal(files["manifest.json"], &manifest); err != nil {
		return nil, fmt.Errorf("转换清单无效: %w", err)
	}
	return &mgp.Result{
		Manifest:        manifest,
		EditableHT:      files["editable.ht.json"],
		AppearanceHT:    files["appearance.ht.json"],
		PreviewPNG:      files["preview.png"],
		CandidatesJSON:  files["candidates.json"],
		DiagnosticsJSON: files["diagnostics.json"],
	}, nil
}

type limitedBuffer struct {
	buffer bytes.Buffer
	max    int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if left := b.max - b.buffer.Len(); left > 0 {
		if len(p) > left {
			p = p[:left]
		}
		_, _ = b.buffer.Write(p)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buffer.String() }
