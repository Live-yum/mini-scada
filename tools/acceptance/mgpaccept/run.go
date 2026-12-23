package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const acceptPassword = "synthetic-mgp-accept-2026-12"

type options struct {
	burst        bool
	stageSlots   chan struct{}
	workers      int
	server       string
	mgps         []string
	outDir       string
	workDir      string
	commit       string
	label        string
	note         string
	timeout      time.Duration
	keep         bool
	skipNegative bool
}

// runAcceptance 在干净目标环境下启动被测服务并跑完整的 MGP 导入/发布/运行态矩阵。
func runAcceptance(opts options) (*Record, error) {
	if opts.workers < 1 || opts.workers > 4 {
		return nil, errors.New("--workers 必须在 1 至 4 之间")
	}
	if opts.server == "" {
		return nil, errors.New("缺少 --server 被测服务可执行文件")
	}
	if len(opts.mgps) == 0 {
		return nil, errors.New("缺少 --mgp 真实 MGP 文件（可重复指定）")
	}
	if opts.outDir == "" {
		return nil, errors.New("缺少 --out 输出目录")
	}
	if opts.timeout <= 0 {
		opts.timeout = 5 * time.Minute
	}
	serverPath, err := filepath.Abs(opts.server)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(serverPath)
	if err != nil || info.IsDir() {
		return nil, fmt.Errorf("被测服务不可用: %v", err)
	}
	serverSHA, serverSize, err := sha256File(serverPath)
	if err != nil {
		return nil, err
	}
	label := opts.label
	if label == "" {
		label = runtime.GOOS + "-" + runtime.GOARCH
	}
	base := opts.workDir
	if base == "" {
		base = os.TempDir()
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, fmt.Errorf("创建工作目录失败: %w", err)
	}
	workRoot, err := os.MkdirTemp(base, "miniscada-mgpaccept-")
	if err != nil {
		return nil, fmt.Errorf("创建临时工作目录失败: %w", err)
	}
	workRoot, err = filepath.Abs(workRoot)
	if err != nil {
		return nil, err
	}
	if !opts.keep {
		defer os.RemoveAll(workRoot)
	}
	dataDir := filepath.Join(workRoot, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	listen := fmt.Sprintf("127.0.0.1:%d", port)
	env, harness, err := buildChildEnv(workRoot, dataDir, listen)
	if err != nil {
		return nil, err
	}
	// The isolated server admits one /imports/stage upload. Queue only that
	// step, leaving reports, commits, publishes and runtime reads concurrent.
	slots := 1
	if opts.burst {
		slots = opts.workers
	}
	opts.stageSlots = make(chan struct{}, slots)
	rec := &Record{
		StageSlots:    slots,
		Workers:       opts.workers,
		SchemaVersion: 1,
		Tool:          toolName,
		Label:         label,
		Note:          opts.note,
		Commit:        opts.commit,
		StartedAt:     nowRFC3339(),
		Environment:   detectEnvironment(),
		Harness:       harness,
	}
	logFile, err := os.OpenFile(harness.ServerLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	command := exec.Command(serverPath)
	command.Dir = dataDir
	command.Env = env
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("启动被测服务失败: %w", err)
	}
	rec.Server = ServerInfo{
		Executable: serverPath,
		SHA256:     serverSHA,
		SizeBytes:  serverSize,
		StartedAt:  nowRFC3339(),
		PID:        command.Process.Pid,
		Listen:     listen,
	}
	watcher := watchProcess(command)
	healthStatus, readyMs := waitForHealth(listen, opts.timeout, watcher)
	rec.Server.HealthStatus = healthStatus
	rec.Server.ReadyMs = readyMs
	if healthStatus != 200 {
		_ = command.Process.Kill()
		<-watcher.done
		logFile.Close()
		rec.Server.ExitCode = -1
		rec.Server.StopMode = "kill"
		rec.Server.LogTail = readLogTail(harness.ServerLogPath)
		rec.Status = "failed"
		rec.Error = "被测服务在超时内未就绪"
		rec.FinishedAt = nowRFC3339()
		return rec, nil
	}
	client, err := newAPIClient(baseURL(listen))
	if err != nil {
		_ = command.Process.Kill()
		<-watcher.done
		logFile.Close()
		return nil, err
	}
	ctx := context.Background()
	var workflowErr error
	stop := func() {
		logFile.Close()
		stopServer(command, watcher, rec)
		rec.Server.LogTail = readLogTail(harness.ServerLogPath)
	}
	func() {
		defer stop()
		// 认证：初始化本机管理员并登录，取得 CSRF 令牌。
		credentials := map[string]any{"username": "admin", "password": acceptPassword}
		setup := client.call(ctx, http.MethodPost, "/auth/setup", credentials, opts.timeout)
		rec.Server.AuthSetupStatus = setup.Status
		if !setup.ok() {
			code, message := setup.errorInfo()
			workflowErr = fmt.Errorf("本机管理员初始化失败: HTTP %d %s %s", setup.Status, code, message)
			return
		}
		login := client.call(ctx, http.MethodPost, "/auth/login", credentials, opts.timeout)
		rec.Server.AuthLoginStatus = login.Status
		if !login.ok() {
			code, message := login.errorInfo()
			workflowErr = fmt.Errorf("登录失败: HTTP %d %s %s", login.Status, code, message)
			return
		}
		client.csrf = parseString(login.data()["csrfToken"])
		if client.csrf == "" {
			workflowErr = errors.New("登录响应缺少 csrfToken")
			return
		}
		// 读取服务端运行能力诊断（默认引擎/隔离/转换版本/字体能力）。
		settings := client.get(ctx, "/settings", opts.timeout)
		rec.Server.SettingsStatus = settings.Status
		if settings.ok() {
			if raw, present := settings.data()["mgp"]; present && raw != nil {
				if payload, marshalErr := json.Marshal(raw); marshalErr == nil {
					var capability MGPCapabilities
					if json.Unmarshal(payload, &capability) == nil {
						rec.Server.Capabilities = &capability
					}
				}
			} else {
				rec.Server.SettingsError = "GET /settings 响应缺少 data.mgp 能力诊断"
			}
		} else {
			code, message := settings.errorInfo()
			rec.Server.SettingsError = fmt.Sprintf("HTTP %d %s %s", settings.Status, code, message)
		}
		rec.Samples = collectSamples(opts.mgps, opts.workers, func(sampleIndex int, path string) Sample {
			sourcePath, absErr := filepath.Abs(path)
			if absErr != nil {
				sourcePath = path
			}
			data, readErr := os.ReadFile(sourcePath)
			if readErr != nil {
				return Sample{File: filepath.Base(path), SourcePath: sourcePath, Modes: []ModeResult{{Mode: "read", Error: readErr.Error()}}}
			}
			sample := Sample{
				File:       filepath.Base(sourcePath),
				SourcePath: sourcePath,
				SHA256:     sha256Hex(data),
				Bytes:      int64(len(data)),
			}
			modes := [...]string{"editable", "appearance", "hybrid"}
			for index, mode := range modes {
				modeIndex := sampleIndex*len(modes) + index + 1
				sample.Modes = append(sample.Modes, runMode(ctx, client, opts, sample, data, mode, modeIndex, sampleIndex))
			}
			fmt.Fprintf(os.Stderr, "sample=%d/%d modes=%d\n", sampleIndex+1, len(opts.mgps), len(sample.Modes))
			return sample
		})
		if !opts.skipNegative {
			rec.Negative = runNegativeCase(ctx, client, opts, workRoot)
		}
	}()
	rec.FinishedAt = nowRFC3339()
	rec.Summary = summarize(rec)
	if workflowErr != nil {
		rec.Error = workflowErr.Error()
	}
	status, message := evaluateStatus(rec)
	rec.Status = status
	if message != "" {
		rec.Error = message
	}
	return rec, nil
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		return 0, err
	}
	return port, nil
}

// processWatcher 保证服务进程只 Wait 一次，并把退出结果共享给健康检查与停止逻辑。
type processWatcher struct {
	done chan struct{}
	err  error
}

func watchProcess(command *exec.Cmd) *processWatcher {
	watcher := &processWatcher{done: make(chan struct{})}
	go func() {
		watcher.err = command.Wait()
		close(watcher.done)
	}()
	return watcher
}

func (w *processWatcher) exited() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

// waitForHealth 轮询 /health/live，直到就绪、超时或服务进程提前退出。
func waitForHealth(listen string, timeout time.Duration, watcher *processWatcher) (int, int64) {
	started := time.Now()
	deadline := started.Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		if watcher.exited() {
			return 0, time.Since(started).Milliseconds()
		}
		request, err := http.NewRequest(http.MethodGet, baseURL(listen)+"/api/v1/health/live", nil)
		if err == nil {
			resp, doErr := client.Do(request)
			if doErr == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == 200 {
					return resp.StatusCode, time.Since(started).Milliseconds()
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, time.Since(started).Milliseconds()
}

// stopServer 先尝试优雅结束（Unix 发送 SIGINT），Windows 直接结束进程。
func stopServer(command *exec.Cmd, watcher *processWatcher, rec *Record) {
	if command.Process == nil {
		return
	}
	setExit := func(err error) {
		if err == nil {
			rec.Server.ExitCode = 0
			return
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			rec.Server.ExitCode = exitErr.ExitCode()
			return
		}
		rec.Server.ExitCode = -1
	}
	if runtime.GOOS != "windows" {
		if err := command.Process.Signal(os.Interrupt); err == nil {
			select {
			case <-watcher.done:
				rec.Server.StopMode = "interrupt"
				setExit(watcher.err)
				return
			case <-time.After(15 * time.Second):
			}
		}
	}
	_ = command.Process.Kill()
	<-watcher.done
	rec.Server.StopMode = "kill"
	setExit(watcher.err)
}

// Each worker owns one result slot at a time. File reads happen inside the
// worker so the in-memory source bytes are bounded by concurrency.
func collectSamples(paths []string, workers int, work func(int, string) Sample) []Sample {
	results := make([]Sample, len(paths))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(workers, len(paths)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = work(i, paths[i])
			}
		}()
	}
	for i := range paths {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}

func runMode(ctx context.Context, client *apiClient, opts options, sample Sample, source []byte, mode string, modeIndex, sampleIndex int) ModeResult {
	result := ModeResult{Mode: mode}
	waitStart := time.Now()
	select {
	case opts.stageSlots <- struct{}{}:
		result.StageWaitMs = time.Since(waitStart).Milliseconds()
	case <-ctx.Done():
		result.Error = ctx.Err().Error()
		return result
	}
	stage := client.upload(ctx, "/imports/stage", sample.File, source, map[string]string{"mode": mode}, opts.timeout)
	<-opts.stageSlots
	result.StageStatus = stage.Status
	result.StageElapsedMs = stage.Elapsed.Milliseconds()
	if stage.Err != nil {
		result.Error = "stage 请求失败: " + describeTransportError(stage.Err)
		return result
	}
	if stage.Status != http.StatusOK {
		code, message := stage.errorInfo()
		result.Error = fmt.Sprintf("stage HTTP %d %s %s", stage.Status, code, message)
		return result
	}
	batch := stage.data()
	if batch == nil {
		result.Error = "stage 响应缺少 data"
		return result
	}
	result.BatchID = parseString(batch["id"])
	result.BatchVersion = parseInt(batch["version"])
	result.CandidateCount = parseInt(batch["candidateCount"])
	result.CandidateIssueCount = parseInt(batch["candidateIssueCount"])
	diagnosticsBySeverity := map[string]int{}
	codes := map[string]bool{}
	diagnosticCount := 0
	collectDiagnostics := func(items []any) {
		for _, item := range items {
			record := asMap(item)
			if record == nil {
				continue
			}
			diagnosticCount++
			diagnosticsBySeverity[parseString(record["severity"])]++
			if code := parseString(record["code"]); code != "" {
				codes[code] = true
			}
		}
	}
	collectDiagnostics(asArray(batch["diagnostics"]))
	screens := asArray(batch["screens"])
	for _, screen := range screens {
		collectDiagnostics(asArray(asMap(screen)["diagnostics"]))
	}
	result.DiagnosticCount = diagnosticCount
	result.DiagnosticsBySeverity = diagnosticsBySeverity
	for code := range codes {
		result.DiagnosticCodes = append(result.DiagnosticCodes, code)
	}
	sort.Strings(result.DiagnosticCodes)
	if result.BatchID == "" {
		result.Error = "stage 响应缺少批次 ID"
		return result
	}
	// 候选状态报告（只读）。
	report := client.get(ctx, "/imports/"+result.BatchID+"/report", opts.timeout)
	result.ReportStatus = report.Status
	if report.ok() {
		reportData := report.data()
		if candidates := asMap(reportData["candidates"]); candidates != nil {
			result.ReportCandidates = parseInt(candidates["total"])
			result.ReportPending = parseInt(candidates["pending"])
			result.ReportConfirmed = parseInt(candidates["confirmed"])
		}
		result.ReportMappings = parseInt(reportData["mappings"])
	}
	if len(screens) == 0 {
		result.Error = "stage 响应没有暂存画面"
		return result
	}
	sourceScreen := asMap(screens[0])
	result.ObjectCount = parseInt(sourceScreen["objectCount"])
	stagedScreenID := parseString(sourceScreen["id"])
	if stagedScreenID == "" {
		result.Error = "stage 响应缺少暂存画面 ID"
		return result
	}
	slug := fmt.Sprintf("mgp-accept-%02d-%s", modeIndex, mode)
	name := fmt.Sprintf("MGP验收%02d-%s", modeIndex, mode)
	commit := client.call(ctx, http.MethodPost, "/imports/"+result.BatchID+"/commit", map[string]any{
		"expectedVersion": result.BatchVersion,
		"screens":         []any{map[string]any{"id": stagedScreenID, "name": name, "slug": slug}},
	}, opts.timeout)
	result.CommitStatus = commit.Status
	result.CommitElapsedMs = commit.Elapsed.Milliseconds()
	if commit.Err != nil {
		result.Error = "commit 请求失败: " + describeTransportError(commit.Err)
		return result
	}
	if commit.Status != http.StatusOK {
		code, message := commit.errorInfo()
		result.Error = fmt.Sprintf("commit HTTP %d %s %s", commit.Status, code, message)
		return result
	}
	created := asArray(commit.data()["screens"])
	if len(created) == 0 {
		result.Error = "commit 响应缺少已创建画面"
		return result
	}
	createdScreen := asMap(created[0])
	result.ScreenID = parseString(createdScreen["id"])
	result.ScreenName = parseString(createdScreen["name"])
	result.Slug = parseString(createdScreen["slug"])
	if result.Slug == "" {
		result.Slug = slug
	}
	listStatus, listed, listErr := findScreen(ctx, client, opts.timeout, result.Slug)
	result.ScreensListStatus = listStatus
	if listErr != nil {
		result.Error = "读取画面列表失败: " + listErr.Error()
		return result
	}
	if result.ScreenID == "" && listed != nil {
		result.ScreenID = parseString(listed["id"])
	}
	if listed != nil {
		result.ScreenVersion = parseInt(listed["version"])
	}
	if result.ScreenVersion < 1 {
		draft := client.get(ctx, "/screens/"+result.ScreenID+"/draft", opts.timeout)
		if draft.ok() {
			result.ScreenVersion = parseInt(draft.data()["screenVersion"])
		}
	}
	if result.ScreenID == "" || result.ScreenVersion < 1 {
		result.Error = "无法确定新画面 ID 或版本"
		return result
	}
	publish := client.call(ctx, http.MethodPost, "/screens/"+result.ScreenID+"/publish", map[string]any{
		"expectedVersion": result.ScreenVersion,
		"confirmWarnings": true,
	}, opts.timeout)
	result.PublishStatus = publish.Status
	result.PublishElapsedMs = publish.Elapsed.Milliseconds()
	if publish.Err != nil {
		result.Error = "publish 请求失败: " + describeTransportError(publish.Err)
		return result
	}
	if publish.Status != http.StatusOK {
		code, message := publish.errorInfo()
		result.Error = fmt.Sprintf("publish HTTP %d %s %s", publish.Status, code, message)
		return result
	}
	if data := publish.data(); data != nil {
		result.PublishWarnings = len(asArray(data["warnings"]))
	}
	scene := client.get(ctx, "/runtime/"+result.Slug+"/scene", opts.timeout)
	result.RuntimeSceneStatus = scene.Status
	result.RuntimeSceneElapsedMs = scene.Elapsed.Milliseconds()
	if scene.Err != nil {
		result.Error = "runtime scene 请求失败: " + describeTransportError(scene.Err)
		return result
	}
	if scene.Status != http.StatusOK {
		code, message := scene.errorInfo()
		result.Error = fmt.Sprintf("runtime scene HTTP %d %s %s", scene.Status, code, message)
		return result
	}
	result.SceneVersion = scene.sceneVersion
	objects := asArray(scene.data()["objects"])
	result.RuntimeObjects = len(objects)
	for _, object := range objects {
		record := asMap(object)
		if record == nil {
			continue
		}
		if parseString(record["type"]) == "image" {
			result.RuntimeImages++
			if strings.HasPrefix(parseString(record["id"]), "png-background-") {
				result.Background = true
			}
		}
	}
	version := result.SceneVersion
	if len(version) != 32 && listed != nil {
		version = parseString(listed["publishedVersionId"])
	}
	if len(version) != 32 {
		result.Error = "无法取得已发布画面版本（X-Scene-Version 缺失）"
		return result
	}
	values := client.get(ctx, withQuery("/runtime/"+result.Slug+"/values", "version", version), opts.timeout)
	result.RuntimeValuesStatus = values.Status
	result.RuntimeValuesElapsedMs = values.Elapsed.Milliseconds()
	if values.Err != nil {
		result.Error = "runtime values 请求失败: " + describeTransportError(values.Err)
		return result
	}
	if values.Status != http.StatusOK {
		code, message := values.errorInfo()
		result.Error = fmt.Sprintf("runtime values HTTP %d %s %s", values.Status, code, message)
		return result
	}
	result.ValueCount = len(asArray(values.data()["items"]))
	_ = sampleIndex
	result.Passed = true
	return result
}

func findScreen(ctx context.Context, client *apiClient, timeout time.Duration, slug string) (int, map[string]any, error) {
	listing := client.get(ctx, "/screens", timeout)
	if listing.Err != nil {
		return listing.Status, nil, listing.Err
	}
	if listing.Status != http.StatusOK {
		code, message := listing.errorInfo()
		return listing.Status, nil, fmt.Errorf("HTTP %d %s %s", listing.Status, code, message)
	}
	for _, item := range asArray(listing.data()["items"]) {
		record := asMap(item)
		if record == nil {
			continue
		}
		if parseString(record["slug"]) == slug {
			return listing.Status, record, nil
		}
	}
	return listing.Status, nil, nil
}

func countScreens(ctx context.Context, client *apiClient, timeout time.Duration) int {
	listing := client.get(ctx, "/screens", timeout)
	if !listing.ok() {
		return -1
	}
	return len(asArray(listing.data()["items"]))
}

func countStagedBatches(ctx context.Context, client *apiClient, timeout time.Duration) int {
	listing := client.get(ctx, "/imports", timeout)
	if !listing.ok() {
		return -1
	}
	return len(asArray(listing.data()["items"]))
}

// runNegativeCase 验证无效 MGP 被 4xx 拒绝，且不留下画面或暂存批次。
func runNegativeCase(ctx context.Context, client *apiClient, opts options, workRoot string) *NegativeCase {
	result := &NegativeCase{Name: "无效 MGP 拒绝且不留画面", FileName: "invalid-mgp.mgp"}
	payload := []byte(strings.Repeat("this-is-not-a-valid-mgp-payload\n", 64))
	result.Bytes = int64(len(payload))
	result.FileSHA256 = sha256Hex(payload)
	path := filepath.Join(workRoot, result.FileName)
	_ = os.WriteFile(path, payload, 0o600)
	result.ScreensBefore = countScreens(ctx, client, opts.timeout)
	result.StagedBefore = countStagedBatches(ctx, client, opts.timeout)
	stage := client.upload(ctx, "/imports/stage", result.FileName, payload, map[string]string{"mode": "editable"}, opts.timeout)
	result.StageStatus = stage.Status
	result.ElapsedMs = stage.Elapsed.Milliseconds()
	result.ErrorCode, result.ErrorMessage = stage.errorInfo()
	result.ScreensAfter = countScreens(ctx, client, opts.timeout)
	result.StagedAfter = countStagedBatches(ctx, client, opts.timeout)
	rejected := result.StageStatus >= 400 && result.StageStatus < 500
	noScreens := result.ScreensBefore >= 0 && result.ScreensAfter == result.ScreensBefore
	noStaged := result.StagedBefore >= 0 && result.StagedAfter == result.StagedBefore
	result.Passed = rejected && noScreens && noStaged
	result.Note = fmt.Sprintf("stage HTTP %d；画面 %d→%d；暂存批次 %d→%d", result.StageStatus, result.ScreensBefore, result.ScreensAfter, result.StagedBefore, result.StagedAfter)
	if !rejected {
		result.Note += "；期望 4xx 拒绝"
	}
	if !noScreens {
		result.Note += "；期望不新增画面"
	}
	if !noStaged {
		result.Note += "；期望不残留暂存批次"
	}
	return result
}
