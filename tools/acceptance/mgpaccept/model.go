package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// toolName 写入记录，便于追溯生成工具。
const toolName = "cmd/mgpaccept"

// Record 是一次环境验收的完整记录。--merge 时多个 Record 汇总到 Combined。
type Record struct {
	Workers       int           `json:"workers,omitempty"`
	StageSlots    int           `json:"stageSlots,omitempty"`
	SchemaVersion int           `json:"schemaVersion"`
	Tool          string        `json:"tool"`
	Label         string        `json:"label"`
	Note          string        `json:"note,omitempty"`
	Commit        string        `json:"commit"`
	StartedAt     string        `json:"startedAt"`
	FinishedAt    string        `json:"finishedAt"`
	Status        string        `json:"status"`
	Error         string        `json:"error,omitempty"`
	Environment   Environment   `json:"environment"`
	Harness       Harness       `json:"harness"`
	Server        ServerInfo    `json:"server"`
	Samples       []Sample      `json:"samples"`
	Negative      *NegativeCase `json:"negative,omitempty"`
	Summary       Summary       `json:"summary"`
}

// Combined 是两套目标环境记录的汇总文档（artifacts/mgp-accept-*.json）。
type Combined struct {
	SchemaVersion int      `json:"schemaVersion"`
	Tool          string   `json:"tool"`
	GeneratedAt   string   `json:"generatedAt"`
	Commit        string   `json:"commit"`
	Status        string   `json:"status"`
	Environments  []Record `json:"environments"`
}

type Environment struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	GoVersion string `json:"goVersion"`
	Hostname  string `json:"hostname"`
	Kernel    string `json:"kernel,omitempty"`
	Distro    string `json:"distro,omitempty"`
	WSL       bool   `json:"wsl"`
	NumCPU    int    `json:"numCpu"`
}

// Harness 记录“验收夹具”自身及它强制给被测服务的运行环境。
type Harness struct {
	ChildEnv               map[string]string `json:"childEnv"`
	ChildEnvKeys           []string          `json:"childEnvKeys"`
	PathValue              string            `json:"pathValue"`
	PathEntries            []string          `json:"pathEntries"`
	ExternalToolsInChild   map[string]string `json:"externalToolsInChildPath"`
	HarnessPath            string            `json:"harnessPath"`
	ExternalToolsInHarness map[string]string `json:"externalToolsInHarnessPath"`
	EngineEnv              string            `json:"engineEnv"`
	EngineEnvSet           bool              `json:"engineEnvSet"`
	EngineResolved         string            `json:"engineResolved"`
	IsolationEnv           string            `json:"isolationEnv"`
	IsolationEnvSet        bool              `json:"isolationEnvSet"`
	IsolationResolved      string            `json:"isolationResolved"`
	ImageEnv               string            `json:"imageEnv"`
	ImageEnvSet            bool              `json:"imageEnvSet"`
	WorkDir                string            `json:"workDir"`
	DataDir                string            `json:"dataDir"`
	TempDir                string            `json:"tempDir"`
	EmptyPathDir           string            `json:"emptyPathDir"`
	ServerLogPath          string            `json:"serverLogPath"`
	Listen                 string            `json:"listen"`
}

type ServerInfo struct {
	Executable      string           `json:"executable"`
	SHA256          string           `json:"sha256"`
	SizeBytes       int64            `json:"sizeBytes"`
	StartedAt       string           `json:"startedAt"`
	ReadyMs         int64            `json:"readyMs"`
	PID             int              `json:"pid"`
	Listen          string           `json:"listen"`
	HealthStatus    int              `json:"healthStatus"`
	StopMode        string           `json:"stopMode"`
	ExitCode        int              `json:"exitCode"`
	AuthSetupStatus int              `json:"authSetupStatus"`
	AuthLoginStatus int              `json:"authLoginStatus"`
	SettingsStatus  int              `json:"settingsStatus"`
	SettingsError   string           `json:"settingsError,omitempty"`
	Capabilities    *MGPCapabilities `json:"capabilities,omitempty"`
	LogTail         string           `json:"logTail,omitempty"`
}

// MGPCapabilities 对应 GET /settings 的 data.mgp（服务端运行能力诊断）。
type MGPCapabilities struct {
	Engine           string           `json:"engine"`
	EngineError      string           `json:"engineError,omitempty"`
	Isolation        string           `json:"isolation"`
	IsolationError   string           `json:"isolationError,omitempty"`
	ConverterVersion string           `json:"converterVersion"`
	Worker           json.RawMessage  `json:"worker,omitempty"`
	Fonts            []FontCapability `json:"fonts"`
	EmbeddedFont     EmbeddedFont     `json:"embeddedFont"`
	Issues           []string         `json:"issues,omitempty"`
}

type FontCapability struct {
	Family           string `json:"family"`
	Style            string `json:"style"`
	Requested        string `json:"requested"`
	Path             string `json:"path"`
	Digest           string `json:"digest"`
	Embedded         bool   `json:"embedded"`
	Fallback         bool   `json:"fallback"`
	FallbackPath     string `json:"fallbackPath,omitempty"`
	FallbackEmbedded bool   `json:"fallbackEmbedded"`
	Exact            bool   `json:"exact"`
	Error            string `json:"error,omitempty"`
}

type EmbeddedFont struct {
	Available bool   `json:"available"`
	Path      string `json:"path"`
	Digest    string `json:"digest"`
	License   string `json:"license"`
	Vendor    string `json:"vendor"`
}

type Sample struct {
	File       string       `json:"file"`
	SourcePath string       `json:"sourcePath"`
	SHA256     string       `json:"sha256"`
	Bytes      int64        `json:"bytes"`
	Modes      []ModeResult `json:"modes"`
}

type ModeResult struct {
	Mode                   string         `json:"mode"`
	StageStatus            int            `json:"stageStatus"`
	StageElapsedMs         int64          `json:"stageElapsedMs"`
	StageWaitMs            int64          `json:"stageWaitMs"`
	BatchID                string         `json:"batchId,omitempty"`
	BatchVersion           int            `json:"batchVersion"`
	CandidateCount         int            `json:"candidateCount"`
	CandidateIssueCount    int            `json:"candidateIssueCount"`
	ObjectCount            int            `json:"objectCount"`
	DiagnosticCount        int            `json:"diagnosticCount"`
	DiagnosticCodes        []string       `json:"diagnosticCodes"`
	DiagnosticsBySeverity  map[string]int `json:"diagnosticsBySeverity,omitempty"`
	ReportStatus           int            `json:"reportStatus"`
	ReportCandidates       int            `json:"reportCandidates"`
	ReportPending          int            `json:"reportPending"`
	ReportConfirmed        int            `json:"reportConfirmed"`
	ReportMappings         int            `json:"reportMappings"`
	CommitStatus           int            `json:"commitStatus"`
	CommitElapsedMs        int64          `json:"commitElapsedMs"`
	ScreenID               string         `json:"screenId,omitempty"`
	ScreenName             string         `json:"screenName,omitempty"`
	Slug                   string         `json:"slug,omitempty"`
	ScreensListStatus      int            `json:"screensListStatus"`
	ScreenVersion          int            `json:"screenVersion"`
	PublishStatus          int            `json:"publishStatus"`
	PublishElapsedMs       int64          `json:"publishElapsedMs"`
	PublishWarnings        int            `json:"publishWarnings"`
	RuntimeSceneStatus     int            `json:"runtimeSceneStatus"`
	RuntimeSceneElapsedMs  int64          `json:"runtimeSceneElapsedMs"`
	SceneVersion           string         `json:"sceneVersion,omitempty"`
	RuntimeObjects         int            `json:"runtimeObjects"`
	RuntimeImages          int            `json:"runtimeImages"`
	Background             bool           `json:"background"`
	RuntimeValuesStatus    int            `json:"runtimeValuesStatus"`
	RuntimeValuesElapsedMs int64          `json:"runtimeValuesElapsedMs"`
	ValueCount             int            `json:"valueCount"`
	Error                  string         `json:"error,omitempty"`
	Passed                 bool           `json:"passed"`
}

type NegativeCase struct {
	Name          string `json:"name"`
	FileName      string `json:"fileName"`
	Bytes         int64  `json:"bytes"`
	FileSHA256    string `json:"sha256"`
	StageStatus   int    `json:"stageStatus"`
	ElapsedMs     int64  `json:"elapsedMs"`
	ErrorCode     string `json:"errorCode,omitempty"`
	ErrorMessage  string `json:"errorMessage,omitempty"`
	ScreensBefore int    `json:"screensBefore"`
	ScreensAfter  int    `json:"screensAfter"`
	StagedBefore  int    `json:"stagedBatchesBefore"`
	StagedAfter   int    `json:"stagedBatchesAfter"`
	Passed        bool   `json:"passed"`
	Note          string `json:"note,omitempty"`
}

type Summary struct {
	Samples               int      `json:"samples"`
	Modes                 int      `json:"modes"`
	PassedModes           int      `json:"passedModes"`
	FailedModes           int      `json:"failedModes"`
	Candidates            int      `json:"candidates"`
	Objects               int      `json:"objects"`
	Diagnostics           int      `json:"diagnostics"`
	StageMsAvg            int64    `json:"stageMsAvg"`
	StageMsMax            int64    `json:"stageMsMax"`
	CommitMsAvg           int64    `json:"commitMsAvg"`
	CommitMsMax           int64    `json:"commitMsMax"`
	PublishMsAvg          int64    `json:"publishMsAvg"`
	PublishMsMax          int64    `json:"publishMsMax"`
	RuntimeSceneMsAvg     int64    `json:"runtimeSceneMsAvg"`
	RuntimeSceneMsMax     int64    `json:"runtimeSceneMsMax"`
	NegativeRan           bool     `json:"negativeRan"`
	NegativePassed        bool     `json:"negativePassed"`
	Engine                string   `json:"engine,omitempty"`
	Isolation             string   `json:"isolation,omitempty"`
	ConverterVersion      string   `json:"converterVersion,omitempty"`
	EmbeddedFontAvailable bool     `json:"embeddedFontAvailable"`
	EmbeddedFontDigest    string   `json:"embeddedFontDigest,omitempty"`
	FontNativeCount       int      `json:"fontNativeCount"`
	FontEmbeddedCount     int      `json:"fontEmbeddedCount"`
	FontFallbackCount     int      `json:"fontFallbackCount"`
	FontErrorCount        int      `json:"fontErrorCount"`
	FontSummary           string   `json:"fontSummary,omitempty"`
	ChildPathHasForbidden bool     `json:"childPathHasForbiddenTools"`
	ForbiddenToolsFound   []string `json:"forbiddenToolsFound,omitempty"`
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sha256File(path string) (string, int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	return sha256Hex(data), int64(len(data)), nil
}

// detectEnvironment 汇总验收工具自身所在的操作系统/发行版信息。
func detectEnvironment() Environment {
	env := Environment{OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version(), NumCPU: runtime.NumCPU()}
	env.Hostname, _ = os.Hostname()
	if runtime.GOOS == "linux" {
		if raw, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
			env.Kernel = strings.TrimSpace(string(raw))
		}
		if raw, err := os.ReadFile("/proc/version"); err == nil {
			env.WSL = strings.Contains(strings.ToLower(string(raw)), "microsoft")
		}
		if raw, err := os.ReadFile("/etc/os-release"); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				if strings.HasPrefix(line, "PRETTY_NAME=") {
					env.Distro = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), "\"")
				}
			}
		}
	}
	return env
}

// buildChildEnv 构造被测服务的最小环境：不继承调用者环境，PATH 指向新的空临时目录，
// 不设置 MINISCADA_MGP_ENGINE / MINISCADA_MGP_IMAGE / MINISCADA_MGP_ISOLATION。
func buildChildEnv(workRoot, dataDir, listen string) ([]string, Harness, error) {
	harness := Harness{DataDir: dataDir, Listen: listen, WorkDir: workRoot}
	emptyPath := filepath.Join(workRoot, "empty-path")
	tmpDir := filepath.Join(workRoot, "tmp")
	homeDir := filepath.Join(workRoot, "home")
	for _, dir := range []string{emptyPath, tmpDir, homeDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, harness, err
		}
	}
	harness.EmptyPathDir = emptyPath
	harness.TempDir = tmpDir
	harness.ServerLogPath = filepath.Join(workRoot, "server.log")

	child := map[string]string{
		"PATH":             emptyPath,
		"MINISCADA_DATA":   dataDir,
		"MINISCADA_LISTEN": listen,
	}
	if runtime.GOOS == "windows" {
		// Windows 运行库从系统目录加载 DLL，不依赖 PATH；只保留进程运行必需的少量变量。
		for _, key := range []string{"SystemRoot", "SystemDrive", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "COMPUTERNAME"} {
			if value := os.Getenv(key); value != "" {
				child[key] = value
			}
		}
		child["TEMP"] = tmpDir
		child["TMP"] = tmpDir
	} else {
		child["HOME"] = homeDir
		child["TMPDIR"] = tmpDir
		child["LANG"] = "C.UTF-8"
	}
	keys := make([]string, 0, len(child))
	for key := range child {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(child))
	for _, key := range keys {
		env = append(env, key+"="+child[key])
	}
	harness.ChildEnv = child
	harness.ChildEnvKeys = keys
	harness.PathValue = emptyPath
	harness.PathEntries = filepath.SplitList(emptyPath)
	harness.EngineEnv = child["MINISCADA_MGP_ENGINE"]
	harness.EngineEnvSet = hasKey(child, "MINISCADA_MGP_ENGINE")
	harness.EngineResolved = "go"
	if harness.EngineEnvSet && strings.TrimSpace(harness.EngineEnv) != "" {
		harness.EngineResolved = strings.ToLower(strings.TrimSpace(harness.EngineEnv))
	}
	harness.IsolationEnv = child["MINISCADA_MGP_ISOLATION"]
	harness.IsolationEnvSet = hasKey(child, "MINISCADA_MGP_ISOLATION")
	harness.IsolationResolved = "worker"
	if harness.IsolationEnvSet && strings.TrimSpace(harness.IsolationEnv) != "" {
		harness.IsolationResolved = strings.ToLower(strings.TrimSpace(harness.IsolationEnv))
	}
	harness.ImageEnv = child["MINISCADA_MGP_IMAGE"]
	harness.ImageEnvSet = hasKey(child, "MINISCADA_MGP_IMAGE")
	// 扫描子进程 PATH 与验收工具自身 PATH，记录是否可解析到 Python/Docker/Go。
	names := []string{"python", "python3", "py", "docker", "go"}
	harness.ExternalToolsInChild = map[string]string{}
	for _, name := range names {
		if path := lookPathIn(name, emptyPath); path != "" {
			harness.ExternalToolsInChild[name] = path
		}
	}
	harness.HarnessPath = os.Getenv("PATH")
	harness.ExternalToolsInHarness = map[string]string{}
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			harness.ExternalToolsInHarness[name] = path
		}
	}
	return env, harness, nil
}

func hasKey(m map[string]string, key string) bool {
	_, ok := m[key]
	return ok
}

// lookPathIn 只在给定 PATH 目录中查找可执行文件（不继承当前进程 PATH）。
func lookPathIn(name, pathValue string) string {
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{".exe", ".cmd", ".bat", ".com", ""}
	}
	for _, dir := range filepath.SplitList(pathValue) {
		if dir == "" {
			continue
		}
		for _, ext := range exts {
			candidate := filepath.Join(dir, name+ext)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

// summarize 汇总样本矩阵，并判定整体通过性。
func summarize(rec *Record) Summary {
	summary := Summary{Samples: len(rec.Samples)}
	var stage, commit, publish, scene []int64
	for _, sample := range rec.Samples {
		for index := range sample.Modes {
			mode := &sample.Modes[index]
			summary.Modes++
			summary.Candidates += mode.CandidateCount
			summary.Objects += mode.ObjectCount
			summary.Diagnostics += mode.DiagnosticCount
			stage = append(stage, mode.StageElapsedMs)
			if mode.CommitStatus != 0 {
				commit = append(commit, mode.CommitElapsedMs)
			}
			if mode.PublishStatus != 0 {
				publish = append(publish, mode.PublishElapsedMs)
			}
			if mode.RuntimeSceneStatus != 0 {
				scene = append(scene, mode.RuntimeSceneElapsedMs)
			}
			if mode.Passed {
				summary.PassedModes++
			} else {
				summary.FailedModes++
			}
		}
	}
	summary.StageMsAvg, summary.StageMsMax = avgMax(stage)
	summary.CommitMsAvg, summary.CommitMsMax = avgMax(commit)
	summary.PublishMsAvg, summary.PublishMsMax = avgMax(publish)
	summary.RuntimeSceneMsAvg, summary.RuntimeSceneMsMax = avgMax(scene)
	if rec.Negative != nil {
		summary.NegativeRan = true
		summary.NegativePassed = rec.Negative.Passed
	}
	for _, name := range []string{"python", "python3", "py", "docker", "go"} {
		if _, ok := rec.Harness.ExternalToolsInChild[name]; ok {
			summary.ChildPathHasForbidden = true
			summary.ForbiddenToolsFound = append(summary.ForbiddenToolsFound, name)
		}
	}
	if capability := rec.Server.Capabilities; capability != nil {
		summary.Engine = capability.Engine
		summary.Isolation = capability.Isolation
		summary.ConverterVersion = capability.ConverterVersion
		summary.EmbeddedFontAvailable = capability.EmbeddedFont.Available
		summary.EmbeddedFontDigest = capability.EmbeddedFont.Digest
		embeddedCount := 0
		for _, font := range capability.Fonts {
			if font.Error != "" {
				summary.FontErrorCount++
				continue
			}
			if font.Embedded {
				embeddedCount++
				summary.FontEmbeddedCount++
				continue
			}
			summary.FontNativeCount++
			if font.Fallback {
				summary.FontFallbackCount++
			}
		}
		summary.FontSummary = fmt.Sprintf("内嵌字体可用=%t；字体族/样式能力：系统原生=%d、实际使用内嵌=%d、声明回退=%d、错误=%d",
			capability.EmbeddedFont.Available, summary.FontNativeCount, embeddedCount, summary.FontFallbackCount, summary.FontErrorCount)
	}
	return summary
}

func avgMax(values []int64) (int64, int64) {
	if len(values) == 0 {
		return 0, 0
	}
	var total, max int64
	for _, value := range values {
		total += value
		if value > max {
			max = value
		}
	}
	return total / int64(len(values)), max
}

// evaluateStatus 根据矩阵/负向用例/运行时能力给出整体结论。
func evaluateStatus(rec *Record) (string, string) {
	if rec.Error != "" {
		return "failed", rec.Error
	}
	var failures []string
	for _, sample := range rec.Samples {
		for _, mode := range sample.Modes {
			if !mode.Passed {
				failures = append(failures, fmt.Sprintf("%s/%s: %s", sample.File, mode.Mode, mode.Error))
			}
		}
	}
	if rec.Negative != nil && !rec.Negative.Passed {
		failures = append(failures, "无效 MGP 负向用例未通过："+rec.Negative.Note)
	}
	if rec.Summary.ChildPathHasForbidden {
		failures = append(failures, "子进程 PATH 可解析到 Python/Docker/Go："+strings.Join(rec.Summary.ForbiddenToolsFound, ","))
	}
	if capability := rec.Server.Capabilities; capability != nil {
		if capability.Engine != "" && capability.Engine != "go" {
			failures = append(failures, "服务端 MGP 引擎不是默认 go 引擎："+capability.Engine)
		}
		if capability.Isolation != "" && capability.Isolation != "worker" {
			failures = append(failures, "服务端 MGP 隔离方式不是 worker："+capability.Isolation)
		}
	} else if rec.Server.SettingsStatus == 200 {
		failures = append(failures, "服务端 /settings 未返回 MGP 能力诊断，无法确认默认引擎/隔离/转换版本")
	}
	if rec.Server.ExitCode != 0 {
		// 主动结束进程的退出码在 Windows 上可能非 0；只在服务异常退出时判失败。
		if !strings.Contains(rec.Server.StopMode, "kill") {
			failures = append(failures, fmt.Sprintf("服务进程退出码 %d", rec.Server.ExitCode))
		}
	}
	if len(failures) > 0 {
		return "failed", strings.Join(failures, "；")
	}
	return "passed", ""
}

// readLogTail 读取服务日志末尾，便于失败诊断。
func readLogTail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	const limit = 4000
	if len(data) > limit {
		data = data[len(data)-limit:]
	}
	return strings.TrimSpace(string(data))
}

// parseFloat 兼容 JSON 数字与字符串。
func parseFloat(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	return 0
}

func parseInt(value any) int { return int(parseFloat(value)) }

func parseString(value any) string {
	if value == nil {
		return ""
	}
	if s, ok := value.(string); ok {
		return s
	}
	return fmt.Sprint(value)
}

func asMap(value any) map[string]any {
	if m, ok := value.(map[string]any); ok {
		return m
	}
	return nil
}

func asArray(value any) []any {
	if list, ok := value.([]any); ok {
		return list
	}
	return nil
}
