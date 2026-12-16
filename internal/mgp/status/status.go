// Package status 汇总 MGP 转换能力：引擎、隔离方式、转换版本、字体来源与限制，
// 供系统运行状态页和验收记录展示；只读，不改变转换行为。
package status

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"mini-scada/internal/mgp"
	"mini-scada/internal/mgp/render"
)

// Engine 校验并返回 MGP 转换引擎（空值与 go 均为 go，旧 Docker 配置明确拒绝）。
func Engine(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "go", nil
	case "go":
		return "go", nil
	case "docker":
		// 旧 Docker 引擎已随 Python 参考转换器一并移除（Go 等价验收见
		// docs/mgp-go-conversion.md）；保留明确报错而不是静默忽略。
		return "", fmt.Errorf("MGP 转换引擎 docker 已移除，请使用 Go 引擎（MINISCADA_MGP_ENGINE=go 或留空）")
	default:
		return "", fmt.Errorf("不支持的 MGP 转换引擎 %q：仅支持 go", value)
	}
}

// Isolation 校验并返回 Go 引擎执行方式。
func Isolation(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "worker", nil
	case "worker", "inproc":
		return strings.ToLower(strings.TrimSpace(value)), nil
	default:
		return "", fmt.Errorf("不支持的 MGP 转换隔离方式 %q：仅支持 worker 或 inproc", value)
	}
}

func EngineFromEnv() (string, error)    { return Engine(os.Getenv("MINISCADA_MGP_ENGINE")) }
func IsolationFromEnv() (string, error) { return Isolation(os.Getenv("MINISCADA_MGP_ISOLATION")) }

// WorkerLimits 描述受限子进程的超时与内存设置。
type WorkerLimits struct {
	TimeoutMS int `json:"timeoutMs"`
	MemoryMB  int `json:"memoryMb"`
}

type Capabilities struct {
	Engine           string                    `json:"engine"`
	EngineError      string                    `json:"engineError,omitempty"`
	Isolation        string                    `json:"isolation"`
	IsolationError   string                    `json:"isolationError,omitempty"`
	ConverterVersion string                    `json:"converterVersion"`
	Worker           WorkerLimits              `json:"worker"`
	Fonts            []render.FontCapability   `json:"fonts"`
	EmbeddedFont     render.EmbeddedFontStatus `json:"embeddedFont"`
	Issues           []string                  `json:"issues,omitempty"`
}

// Detect 读取当前进程环境，返回只读能力诊断（不抛错；非法配置写入 Issues）。
func Detect() Capabilities {
	capability := Capabilities{ConverterVersion: mgp.ConverterVersion, Fonts: render.FontCapabilities(), EmbeddedFont: render.EmbeddedFontStatusInfo()}
	defaults := WorkerLimits{TimeoutMS: 180000, MemoryMB: 1024}
	capability.Worker = defaults
	if engine, err := EngineFromEnv(); err != nil {
		capability.Engine = "invalid"
		capability.EngineError = err.Error()
		capability.Issues = append(capability.Issues, err.Error())
	} else {
		capability.Engine = engine
	}
	if isolation, err := IsolationFromEnv(); err != nil {
		capability.Isolation = "invalid"
		capability.IsolationError = err.Error()
		capability.Issues = append(capability.Issues, err.Error())
	} else {
		capability.Isolation = isolation
	}
	if raw := os.Getenv("MINISCADA_MGP_WORKER_TIMEOUT_MS"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 && value <= 3600000 {
			capability.Worker.TimeoutMS = value
		} else {
			capability.Issues = append(capability.Issues, "MINISCADA_MGP_WORKER_TIMEOUT_MS 无效，子进程使用默认 180000")
		}
	}
	if raw := os.Getenv("MINISCADA_MGP_WORKER_MEMORY_MB"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value >= 64 && value <= 32768 {
			capability.Worker.MemoryMB = value
		} else {
			capability.Issues = append(capability.Issues, "MINISCADA_MGP_WORKER_MEMORY_MB 无效，子进程使用默认 1024")
		}
	}
	if !capability.EmbeddedFont.Available {
		capability.Issues = append(capability.Issues, "当前构建未包含内嵌中文字体，非 Windows 环境可能缺少中文字形")
	}
	seenEmbedded := false
	for _, font := range capability.Fonts {
		if font.Error != "" {
			capability.Issues = append(capability.Issues, "字体 "+font.Family+"/"+font.Style+" 不可用："+font.Error)
		}
		if font.Embedded {
			seenEmbedded = true
		}
	}
	if seenEmbedded && capability.EmbeddedFont.Available {
		// 有代表性字体族回退到内嵌字体时说明当前平台缺少对应系统字体；
		// 具体到每个字体族的回退由 Fonts[].Embedded/Fallback 字段展示。
		_ = seenEmbedded
	}
	return capability
}
