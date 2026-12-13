//go:build windows

package worker

// 本文件实现 R5 的彻底方案：用 CreateProcessW + STARTUPINFOEX +
// PROC_THREAD_ATTRIBUTE_JOB_LIST 在**创建子进程的同一次内核调用内**把它加入
// 父进程的 Job Object，随后 ResumeThread 恢复被 CREATE_SUSPENDED 挂起的主线程。
//
// 与"先 os/exec.Start 再 AssignProcessToJobObject"相比，这里不存在
// CreateProcess→Assign 的时间窗口：父进程无论在哪一刻崩溃/被强杀，进程退出时
// Job 句柄被内核关闭（KILL_ON_JOB_CLOSE），内核会连同尚未恢复执行的挂起子进程
// 一起终止，不会留下孤儿。os/exec 既不暴露 CreateProcess 返回的主线程句柄
// （syscall.StartProcess 内即关闭，旧实现只能靠 Toolhelp 线程快照找回），也不
// 支持 JobList，因此这一步必须直接调用 kernel32!CreateProcessW。
//
// 兼容性：若旧系统、权限限制或 EDR/安全软件阻止处理器属性列表初始化、
// JOB_LIST 属性更新、扩展 CreateProcessW、ResumeThread 或 Job 成员关系校验，
// 这里返回 *jobListUnavailableError（或明确的失败错误）：startGuarded 默认
// 失败关闭并上抛可诊断错误，不提供 CREATE_SUSPENDED→Assign 回退（旧路径已
// 彻底删除，见 process_windows.go）；其余失败（可执行文件缺失等）同样失败
// 关闭。

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// procThreadAttributeJobList 是 Win32 PROC_THREAD_ATTRIBUTE_JOB_LIST
	// （winnt.h: ProcThreadAttributeValue(13, FALSE, FALSE, TRUE) = 0x0002000D）。
	// golang.org/x/sys/windows v0.28.0 尚未导出该常量，这里显式定义。
	procThreadAttributeJobList = 0x0002000D
)

var (
	// createProcessW 是 CreateProcessW 的注入点：测试替换为必然失败的实现，
	// 覆盖"JobList 原子创建子进程失败"的失败关闭路径（不残留子进程/Job）。
	createProcessW = func(application, commandLine, environment, currentDirectory *uint16, creationFlags uint32, startupInfo *windows.StartupInfo) (*windows.ProcessInformation, error) {
		processInfo := new(windows.ProcessInformation)
		if err := windows.CreateProcess(application, commandLine, nil, nil, true, creationFlags, environment, currentDirectory, startupInfo, processInfo); err != nil {
			return nil, err
		}
		return processInfo, nil
	}

	// initializeProcThreadAttributeList 是 InitializeProcThreadAttributeList
	// （x/sys 的 NewProcThreadAttributeList）的注入点：测试替换为失败实现，
	// 模拟旧系统/权限/EDR 阻止处理器属性列表，验证 startGuarded 默认失败关闭
	// （不回退旧 Start→Assign 路径）。
	initializeProcThreadAttributeList = func(maxAttrCount uint32) (*windows.ProcThreadAttributeListContainer, error) {
		return windows.NewProcThreadAttributeList(maxAttrCount)
	}

	// updateJobListAttribute 是 UpdateProcThreadAttribute(PROC_THREAD_ATTRIBUTE_JOB_LIST)
	// 的注入点：测试替换为失败实现，模拟旧系统/权限/EDR 阻止 JobList，验证
	// startGuarded 默认失败关闭并返回可诊断错误。
	updateJobListAttribute = func(attributes *windows.ProcThreadAttributeListContainer, job windows.Handle) error {
		return attributes.Update(procThreadAttributeJobList, unsafe.Pointer(&job), unsafe.Sizeof(job))
	}

	// findChildProcess 包装 os.FindProcess（Windows 上内部是 OpenProcess）：EDR
	// 阻止打开刚创建的子进程时测试注入失败，验证失败关闭（用 CreateProcess
	// 返回的全权句柄 TerminateProcess+Wait 回收，不残留子进程）。
	findChildProcess = os.FindProcess

	// resumeCreatedThread 是原子路径 ResumeThread 的注入点：真实句柄的失败难以
	// 稳定构造，测试替换为必然失败的实现覆盖失败关闭。
	resumeCreatedThread = func(thread windows.Handle) (uint32, error) {
		return windows.ResumeThread(thread)
	}

	// isProcessInJobProc 对应 kernel32!IsProcessInJob；x/sys/windows v0.28.0
	// 尚未导出该函数，用安全方式（仅系统目录）加载系统 DLL。
	isProcessInJobProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

	// newChildOutputPipe 是 os.Pipe 的注入点：stdout/stderr 匿名管道的创建
	// 失败（句柄耗尽、EMFILE、安全软件拦截）真实环境难以稳定构造，测试替换后
	// 覆盖"管道创建失败 → 失败关闭、不创建子进程、不泄漏句柄/goroutine"。
	newChildOutputPipe = func() (*os.File, *os.File, error) {
		return os.Pipe()
	}

	// duplicateChildHandle 是 duplicateInheritableHandle 的注入点：复制可继承
	// 句柄（stdout/stderr/管道写端/stdin）失败几乎只能在句柄耗尽或 EDR 拦截时
	// 出现，测试替换后覆盖每个失败点的回收语义（管道读端、写端副本、已创建
	// stream 的复制 goroutine 都必须关闭/结束，且不启动子进程）。
	duplicateChildHandle = duplicateInheritableHandle
)

// jobListUnavailableError 表示当前环境无法使用 JobList 原子创建子进程
// （旧系统、权限限制或 EDR/安全软件阻止处理器属性/属性列表/CreateProcess/
// Job 成员校验）。startGuarded 收到该错误后默认失败关闭并附加“受管环境”
// 诊断信息，不回退任何旧 Start→Assign 路径。
type jobListUnavailableError struct {
	cause error
}

func (e *jobListUnavailableError) Error() string { return e.cause.Error() }

func (e *jobListUnavailableError) Unwrap() error { return e.cause }

func jobListUnavailable(format string, args ...any) error {
	return &jobListUnavailableError{cause: fmt.Errorf(format, args...)}
}

// processSpec 是从 *exec.Cmd 提取的、CreateProcessW 所需的最小启动参数。
// nil env 表示继承父进程环境，空 dir 表示继承父进程工作目录。
type processSpec struct {
	path          string
	args          []string
	env           []string
	dir           string
	stdin         io.Reader
	stdout        io.Writer
	stderr        io.Writer
	creationFlags uint32
	hideWindow    bool
}

// canLaunchWithJobList 判断命令形状能否被 JobList 原子启动器忠实复现。凡是
// 无法用裸 CreateProcessW 表达的形状（相对路径、ExtraFiles、Token/ParentProcess
// 等高级 SysProcAttr、非文件 stdin、exec 的 Context 取消/延迟）都返回 false，
// 由 startGuarded 按“JobList 不可用”默认失败关闭，既避免静默改变语义，也不
// 回退到不存在的旧 os/exec Assign 路径。生产 worker 命令（绝对可执行文件 +
// 环境变量 + 两个输出 writer，无 SysProcAttr）始终满足该条件。
func canLaunchWithJobList(command *exec.Cmd) bool {
	if command == nil || command.Err != nil {
		return false
	}
	if command.Path == "" || !filepath.IsAbs(command.Path) {
		return false
	}
	// os/exec 在 Start 时按 PATHEXT 解析扩展名；这里只接受已带扩展名的绝对
	// 路径（生产为 os.Executable，必为 .exe），其余交给兼容路径。
	if filepath.Ext(command.Path) == "" {
		return false
	}
	if len(command.ExtraFiles) > 0 || command.Cancel != nil || command.WaitDelay != 0 {
		return false
	}
	if command.Stdin != nil {
		if _, ok := command.Stdin.(*os.File); !ok {
			return false
		}
	}
	attributes := command.SysProcAttr
	if attributes == nil {
		return true
	}
	return attributes.Token == 0 &&
		!attributes.NoInheritHandles &&
		attributes.ParentProcess == 0 &&
		attributes.CmdLine == "" &&
		len(attributes.AdditionalInheritedHandles) == 0 &&
		attributes.ProcessAttributes == nil &&
		attributes.ThreadAttributes == nil
}

// specFromCommand 提取启动参数；调用前必须已通过 canLaunchWithJobList。
func specFromCommand(command *exec.Cmd) processSpec {
	args := command.Args
	if len(args) == 0 {
		args = []string{command.Path}
	}
	spec := processSpec{
		path:   command.Path,
		args:   args,
		env:    command.Env,
		dir:    command.Dir,
		stdin:  command.Stdin,
		stdout: command.Stdout,
		stderr: command.Stderr,
	}
	if attributes := command.SysProcAttr; attributes != nil {
		spec.creationFlags = attributes.CreationFlags
		spec.hideWindow = attributes.HideWindow
	}
	return spec
}

// buildEnvironmentBlock 构造 CREATE_UNICODE_ENVIRONMENT 所需的 UTF-16 环境块：
// 每个 "KEY=VALUE" 以 NUL 结尾，整块再以一个 NUL 结尾。env 为 nil 时返回
// nil，表示不传 lpEnvironment、由子进程继承父进程环境（CreateProcess 语义）。
func buildEnvironmentBlock(env []string) ([]uint16, error) {
	if env == nil {
		return nil, nil
	}
	block := make([]uint16, 0, len(env)*16+1)
	for _, entry := range env {
		encoded, err := windows.UTF16FromString(entry) // 含结尾 NUL；内嵌 NUL 返回错误
		if err != nil {
			return nil, fmt.Errorf("环境变量 %q 非法（不能包含 NUL）: %w", entry, err)
		}
		block = append(block, encoded...)
	}
	block = append(block, 0)
	return block, nil
}

// classifyCreateProcessFailure 判断 CreateProcessW 失败是否可归因于 JobList/
// 扩展启动信息不可用（旧系统或 EDR/权限阻止）。命中时返回
// *jobListUnavailableError，由 startGuarded 附加“受管环境”诊断并失败关闭；
// 其余错误（可执行文件缺失、路径非法等）直接失败关闭，避免无谓重试。
func classifyCreateProcessFailure(err error) error {
	for _, errno := range []syscall.Errno{
		windows.ERROR_ACCESS_DENIED,
		windows.ERROR_INVALID_PARAMETER,
		windows.ERROR_NOT_SUPPORTED,
		windows.ERROR_CALL_NOT_IMPLEMENTED,
		windows.ERROR_INVALID_HANDLE,
		windows.ERROR_PRIVILEGE_NOT_HELD,
		windows.ERROR_BAD_ARGUMENTS,
	} {
		if errors.Is(err, errno) {
			return jobListUnavailable("CreateProcessW（EXTENDED_STARTUPINFO_PRESENT|PROC_THREAD_ATTRIBUTE_JOB_LIST）失败，可能被旧系统/权限/EDR 阻止: %w", err)
		}
	}
	return fmt.Errorf("CreateProcessW 启动 MGP 转换子进程失败: %w", err)
}

// duplicateInheritableHandle 复制一个可继承句柄。不直接修改调用方句柄的继承
// 标志（例如 StdoutPipe 的写端之后还可能复用），与 syscall.StartProcess 的做法
// 一致；复制出的句柄在 CreateProcess 返回后由父进程立即关闭。
func duplicateInheritableHandle(handle windows.Handle) (windows.Handle, error) {
	self, err := windows.GetCurrentProcess()
	if err != nil {
		return 0, fmt.Errorf("获取当前进程句柄失败: %w", err)
	}
	var duplicated windows.Handle
	if err := windows.DuplicateHandle(self, handle, self, &duplicated, 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return 0, fmt.Errorf("复制可继承句柄失败: %w", err)
	}
	return duplicated, nil
}

// openNullHandle 打开 NUL 设备并返回可继承句柄，用于命令未显式设置的
// stdin/stdout/stderr（与 os/exec 把 nil 流接到 os.DevNull 的语义一致）。
func openNullHandle(write bool) (windows.Handle, error) {
	flags := os.O_RDONLY
	if write {
		flags = os.O_WRONLY
	}
	file, err := os.OpenFile(os.DevNull, flags, 0)
	if err != nil {
		return 0, fmt.Errorf("打开 %s 失败: %w", os.DevNull, err)
	}
	defer file.Close()
	return duplicateChildHandle(windows.Handle(file.Fd()))
}

// childOutputStream 是一个标准输出/错误流在父进程侧的连接：
//   - handle 是子进程继承的写句柄（父进程持有的可继承副本，CreateProcess
//     返回后立即关闭，子进程持有自己的副本）；
//   - 显式 *os.File 直接复制句柄，不启动复制 goroutine；
//   - 其余 io.Writer（生产为 limitedBuffer）用匿名管道 + io.Copy goroutine
//     收集，drain 在 Wait 时等待 goroutine 结束（与 exec.Cmd.Wait 语义一致）。
type childOutputStream struct {
	handle windows.Handle
	read   *os.File
	done   chan error
}

func (s *childOutputStream) closeChildHandle() {
	if s == nil || s.handle == 0 || s.handle == windows.InvalidHandle {
		return
	}
	_ = windows.CloseHandle(s.handle)
	s.handle = 0
}

// abort 用在"子进程未成功启动"的路径：关闭子进程句柄副本与管道读端，并等待
// 复制 goroutine 退出，确保不泄漏 goroutine、句柄或管道。
func (s *childOutputStream) abort() {
	if s == nil {
		return
	}
	s.closeChildHandle()
	if s.read != nil {
		_ = s.read.Close()
		s.read = nil
	}
	if s.done != nil {
		<-s.done
		s.done = nil
	}
}

// drain 在子进程退出后等待输出收集完成，返回复制错误。
func (s *childOutputStream) drain() error {
	if s == nil {
		return nil
	}
	s.closeChildHandle()
	if s.done == nil {
		return nil
	}
	err := <-s.done
	s.done = nil
	return err
}

func newChildOutputStream(writer io.Writer) (*childOutputStream, error) {
	if file, ok := writer.(*os.File); ok && file != nil {
		handle, err := duplicateChildHandle(windows.Handle(file.Fd()))
		if err != nil {
			return nil, fmt.Errorf("复制子进程标准输出句柄失败: %w", err)
		}
		return &childOutputStream{handle: handle}, nil
	}
	read, write, err := newChildOutputPipe()
	if err != nil {
		return nil, fmt.Errorf("创建子进程输出管道失败: %w", err)
	}
	handle, err := duplicateChildHandle(windows.Handle(write.Fd()))
	_ = write.Close()
	if err != nil {
		_ = read.Close()
		return nil, fmt.Errorf("复制子进程输出管道句柄失败: %w", err)
	}
	target := writer
	if target == nil {
		target = io.Discard
	}
	stream := &childOutputStream{handle: handle, read: read, done: make(chan error, 1)}
	go func() {
		_, copyErr := io.Copy(target, read)
		_ = read.Close()
		stream.done <- copyErr
	}()
	return stream, nil
}

// newChildInputHandle 为子进程准备可继承的标准输入句柄（未设置时接 NUL）。
func newChildInputHandle(reader io.Reader) (windows.Handle, error) {
	if file, ok := reader.(*os.File); ok && file != nil {
		return duplicateChildHandle(windows.Handle(file.Fd()))
	}
	return openNullHandle(false)
}

// isProcessInJob 调用 kernel32!IsProcessInJob 判断进程是否属于指定 Job。
// 这里只作纵深防御校验：CreateProcessW 带 JOB_LIST 属性成功时子进程必然已在
// Job 内。校验调用本身失败（如 EDR 拦截）或返回 false（属性未生效）都按
// JobList 不可用处理：回收子进程、默认失败关闭，不再“告警后继续”。
func isProcessInJob(process windows.Handle, job windows.Handle) (bool, error) {
	var result int32
	ok, _, callErr := isProcessInJobProc.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&result)))
	if ok != 0 {
		return result != 0, nil
	}
	if errno, isErrno := callErr.(syscall.Errno); isErrno && errno == 0 {
		return false, errors.New("IsProcessInJob 调用失败且未返回错误码")
	}
	if callErr == nil {
		return false, errors.New("IsProcessInJob 调用失败且未返回错误码")
	}
	return false, fmt.Errorf("IsProcessInJob 调用失败: %w", callErr)
}

// checkProcessInJob 是 IsProcessInJob 的注入点：测试替换为“调用失败”或
// “返回 false”的实现，验证 Job 成员关系无法确认时 launchJobListed 回收子进程
// 并默认失败关闭（生产实现固定为 isProcessInJob）。
var checkProcessInJob = isProcessInJob

// jobListedChild 是 JobList 原子路径创建的子进程：创建后已加入 Job 且处于
// CREATE_SUSPENDED 挂起态；主线程句柄由本结构持有（os/exec 会提前关闭它，
// 这也是必须自建 CreateProcessW 的原因），ResumeThread 后立即关闭。
type jobListedChild struct {
	processID int
	process   *os.Process
	thread    windows.Handle
	stdout    *childOutputStream
	stderr    *childOutputStream
}

func (c *jobListedChild) pid() int { return c.processID }

// resume 恢复 CREATE_SUSPENDED 的主线程并立即关闭线程句柄，返回 ResumeThread
// 的先前挂起计数（>0 证明创建时确实处于挂起态）。
func (c *jobListedChild) resume() (uint32, error) {
	if c.thread == 0 || c.thread == windows.InvalidHandle {
		return 0, nil
	}
	thread := c.thread
	c.thread = 0
	previous, err := resumeCreatedThread(thread)
	_ = windows.CloseHandle(thread)
	if err != nil {
		return 0, fmt.Errorf("ResumeThread 恢复挂起子进程 %d 失败: %w", c.processID, err)
	}
	return previous, nil
}

// kill 立即终止子进程。孙进程/残留由 guard 关闭 Job 句柄（KILL_ON_JOB_CLOSE）
// 统一清理；调用方随后必须 wait 释放进程句柄与输出 goroutine。
func (c *jobListedChild) kill() {
	if c.process != nil {
		_ = c.process.Kill()
	}
}

// wait 等待子进程退出、等待 stdout/stderr 收集 goroutine 结束并释放进程句柄，
// 语义对齐 exec.Cmd.Wait：退出码非 0 或 I/O 失败返回错误。
func (c *jobListedChild) wait() error {
	if c.thread != 0 && c.thread != windows.InvalidHandle {
		_ = windows.CloseHandle(c.thread)
		c.thread = 0
	}
	state, err := c.process.Wait()
	var waitErr error
	switch {
	case err != nil:
		waitErr = fmt.Errorf("等待子进程 %d 失败: %w", c.processID, err)
	case !state.Success():
		waitErr = fmt.Errorf("MGP 转换子进程 %d 退出码 %d", c.processID, state.ExitCode())
	}
	for _, stream := range []*childOutputStream{c.stdout, c.stderr} {
		if stream == nil {
			continue
		}
		if drainErr := stream.drain(); drainErr != nil && waitErr == nil {
			waitErr = fmt.Errorf("收集子进程输出失败: %w", drainErr)
		}
	}
	return waitErr
}

// reapRawChildProcess 回收"CreateProcessW 已创建但尚未包装成 *os.Process"的
// 子进程：先 TerminateProcess 再 WaitForSingleObject 等待结束，最后关闭进程/
// 线程句柄。子进程自创建起一直处于 CREATE_SUSPENDED 挂起态，从未执行用户代码、
// 不存在可挽救的"窗口内已完成转换"结果（R5），直接终止回收即可。
func reapRawChildProcess(processInfo *windows.ProcessInformation) {
	if processInfo == nil {
		return
	}
	if processInfo.Process != 0 && processInfo.Process != windows.InvalidHandle {
		_ = windows.TerminateProcess(processInfo.Process, 1)
		_, _ = windows.WaitForSingleObject(processInfo.Process, windows.INFINITE)
		_ = windows.CloseHandle(processInfo.Process)
		processInfo.Process = 0
	}
	if processInfo.Thread != 0 && processInfo.Thread != windows.InvalidHandle {
		_ = windows.CloseHandle(processInfo.Thread)
		processInfo.Thread = 0
	}
}

// launchJobListed 用 CreateProcessW + PROC_THREAD_ATTRIBUTE_JOB_LIST 原子创建
// "已加入 Job、处于 CREATE_SUSPENDED 挂起态" 的子进程。成功返回时：
//   - 子进程不可能不在 Job 内：Job 成员身份在 CreateProcess 的同一次内核调用
//     内完成，不存在 Start→Assign 窗口；父进程此后任何时刻崩溃/退出，内核关闭
//     Job 句柄（KILL_ON_JOB_CLOSE）都会杀死这个尚未恢复执行的挂起子进程；
//   - 主线程句柄保留在 jobListedChild 中，由调用方 ResumeThread 后关闭；
//   - stdout/stderr 的父进程侧管道/复制 goroutine 已就绪，Wait 时统一 drain。
//
// 失败时已创建的子进程（若有）已被终止回收、所有句柄已关闭；Job 句柄仍由
// 调用方负责关闭。JobList 不可用时返回 *jobListUnavailableError。
func launchJobListed(spec processSpec, job windows.Handle) (child *jobListedChild, err error) {
	if job == 0 || job == windows.InvalidHandle {
		return nil, fmt.Errorf("Job Object 句柄无效")
	}
	attributes, err := initializeProcThreadAttributeList(1)
	if err != nil {
		return nil, jobListUnavailable("InitializeProcThreadAttributeList 创建处理器属性列表失败（PROC_THREAD_ATTRIBUTE_JOB_LIST 不可用）: %w", err)
	}
	defer attributes.Delete()
	if err := updateJobListAttribute(attributes, job); err != nil {
		return nil, jobListUnavailable("UpdateProcThreadAttribute(PROC_THREAD_ATTRIBUTE_JOB_LIST) 失败: %w", err)
	}

	startup := windows.StartupInfoEx{
		StartupInfo: windows.StartupInfo{
			Cb:    uint32(unsafe.Sizeof(windows.StartupInfoEx{})),
			Flags: windows.STARTF_USESTDHANDLES,
		},
		ProcThreadAttributeList: attributes.List(),
	}
	if spec.hideWindow {
		startup.StartupInfo.Flags |= windows.STARTF_USESHOWWINDOW
		startup.StartupInfo.ShowWindow = windows.SW_HIDE
	}

	stdout, err := newChildOutputStream(spec.stdout)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			stdout.abort()
		}
	}()
	stderr, err := newChildOutputStream(spec.stderr)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			stderr.abort()
		}
	}()
	stdin, err := newChildInputHandle(spec.stdin)
	if err != nil {
		return nil, err
	}
	startup.StartupInfo.StdInput = stdin
	startup.StartupInfo.StdOutput = stdout.handle
	startup.StartupInfo.StdErr = stderr.handle

	closedChildHandles := false
	closeChildHandles := func() {
		if closedChildHandles {
			return
		}
		closedChildHandles = true
		stdout.closeChildHandle()
		stderr.closeChildHandle()
		if stdin != 0 && stdin != windows.InvalidHandle {
			_ = windows.CloseHandle(stdin)
			stdin = 0
		}
	}
	defer closeChildHandles()

	application, err := windows.UTF16PtrFromString(spec.path)
	if err != nil {
		return nil, fmt.Errorf("子进程可执行路径无效: %w", err)
	}
	commandLineText := windows.ComposeCommandLine(spec.args)
	commandLine, err := windows.UTF16PtrFromString(commandLineText)
	if err != nil {
		return nil, fmt.Errorf("子进程命令行无效: %w", err)
	}
	environmentBlock, err := buildEnvironmentBlock(spec.env)
	if err != nil {
		return nil, err
	}
	var environment *uint16
	if environmentBlock != nil {
		environment = &environmentBlock[0]
	}
	var directory *uint16
	if spec.dir != "" {
		directory, err = windows.UTF16PtrFromString(spec.dir)
		if err != nil {
			return nil, fmt.Errorf("子进程工作目录无效: %w", err)
		}
	}

	creationFlags := spec.creationFlags | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT
	processInfo, err := createProcessW(application, commandLine, environment, directory, creationFlags, &startup.StartupInfo)
	runtime.KeepAlive(environmentBlock)
	runtime.KeepAlive(startup)
	runtime.KeepAlive(commandLineText)
	if err != nil {
		return nil, classifyCreateProcessFailure(err)
	}
	closeChildHandles()
	processID := int(processInfo.ProcessId)
	if processInfo.Process == 0 || processInfo.Process == windows.InvalidHandle {
		reapRawChildProcess(processInfo)
		return nil, fmt.Errorf("CreateProcessW 返回了无效的进程句柄（pid=%d）", processID)
	}
	if processInfo.Thread == 0 || processInfo.Thread == windows.InvalidHandle {
		// 没有主线程句柄就无法 ResumeThread；子进程仍挂起，直接回收后失败关闭。
		if testChildReclaimedHook != nil {
			testChildReclaimedHook(processID)
		}
		reapRawChildProcess(processInfo)
		return nil, fmt.Errorf("CreateProcessW 返回了无效的主线程句柄（pid=%d）", processID)
	}

	// 纵深防御：确认 JobList 属性确实生效（内核在 CreateProcess 内完成入 Job）。
	// 校验失败或返回 false 一律默认失败关闭：无法证明子进程在 Job 内时继续使用
	// 会重新引入“未入 Job 就运行”的窗口（该子进程从未 Resume、也从未执行用户
	// 代码，直接 TerminateProcess+Wait 回收，不残留进程/句柄）。
	inJob, membershipErr := checkProcessInJob(processInfo.Process, job)
	if membershipErr != nil || !inJob {
		if testChildReclaimedHook != nil {
			testChildReclaimedHook(processID)
		}
		reapRawChildProcess(processInfo)
		if membershipErr != nil {
			return nil, jobListUnavailable("IsProcessInJob 校验子进程 %d 的 Job 成员关系失败（可能被 EDR/安全软件拒绝），默认失败关闭: %v", processID, membershipErr)
		}
		return nil, jobListUnavailable("子进程 %d 创建后不在 Job 内（PROC_THREAD_ATTRIBUTE_JOB_LIST 未生效），默认失败关闭", processID)
	}

	process, findErr := findChildProcess(processID)
	if findErr != nil {
		if testChildReclaimedHook != nil {
			testChildReclaimedHook(processID)
		}
		reapRawChildProcess(processInfo)
		return nil, fmt.Errorf("OpenProcess 打开已加入 Job 的子进程 %d 失败（可能被安全软件阻止）: %w", processID, findErr)
	}
	_ = windows.CloseHandle(processInfo.Process)
	return &jobListedChild{
		processID: processID,
		process:   process,
		thread:    processInfo.Thread,
		stdout:    stdout,
		stderr:    stderr,
	}, nil
}
