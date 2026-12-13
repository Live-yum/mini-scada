package main

import (
	"fmt"
	"sort"
	"strings"
)

// renderRecordMarkdown 渲染单个环境记录。heading 是标题级别（#、## ...）。
func renderRecordMarkdown(builder *strings.Builder, record *Record, heading string) {
	title := "MGP 无依赖目标环境验收记录"
	if record.Label != "" {
		title += "（" + record.Label + "）"
	}
	fmt.Fprintf(builder, "%s %s\n\n", heading, title)
	if record.Note != "" {
		fmt.Fprintf(builder, "> %s\n\n", record.Note)
	}
	builder.WriteString("| 项 | 值 |\n|---|---|\n")
	builder.WriteString("| 工具 | cmd/mgpaccept（Go 标准库；不依赖 Docker/Python） |\n")
	fmt.Fprintf(builder, "| 结论 | **%s** %s |\n", mark(record.Status == "passed"), oneLine(record.Error))
	fmt.Fprintf(builder, "| 代码提交 | %s |\n", emptyDash(record.Commit))
	fmt.Fprintf(builder, "| 操作系统/架构 | %s/%s |\n", record.Environment.OS, record.Environment.Arch)
	fmt.Fprintf(builder, "| 主机/CPU | %s；%d 核；%s |\n", record.Environment.Hostname, record.Environment.NumCPU, record.Environment.GoVersion)
	if record.Environment.Distro != "" || record.Environment.Kernel != "" || record.Environment.WSL {
		fmt.Fprintf(builder, "| 发行版/内核 | %s；%s；WSL=%t |\n", emptyDash(record.Environment.Distro), emptyDash(record.Environment.Kernel), record.Environment.WSL)
	}
	fmt.Fprintf(builder, "| 时间 | %s → %s |\n", record.StartedAt, record.FinishedAt)
	builder.WriteString("\n")

	renderHarnessMarkdown(builder, record, heading+"#")
	renderServerMarkdown(builder, record, heading+"#")
	renderSourcesMarkdown(builder, record, heading+"#")
	renderMatrixMarkdown(builder, record, heading+"#")
	renderNegativeMarkdown(builder, record, heading+"#")
	renderConclusionMarkdown(builder, record, heading+"#")
}

func renderHarnessMarkdown(builder *strings.Builder, record *Record, heading string) {
	harness := record.Harness
	fmt.Fprintf(builder, "%s 运行时隔离（验收夹具强制）\n\n", heading)
	builder.WriteString("| 项 | 值 |\n|---|---|\n")
	fmt.Fprintf(builder, "| 工作目录 | %s |\n", harness.WorkDir)
	fmt.Fprintf(builder, "| 数据目录 | %s |\n", harness.DataDir)
	fmt.Fprintf(builder, "| 临时目录（子进程 TEMP/TMPDIR） | %s |\n", harness.TempDir)
	fmt.Fprintf(builder, "| 子进程 PATH | %s（新空临时目录，仅此一项） |\n", harness.PathValue)
	fmt.Fprintf(builder, "| 监听地址 | %s（随机回环端口） |\n", harness.Listen)
	fmt.Fprintf(builder, "| 子进程环境变量（完整） | %s |\n", strings.Join(harness.ChildEnvKeys, ", "))
	fmt.Fprintf(builder, "| MINISCADA_MGP_ENGINE | %s（默认 go） |\n", envState(harness.EngineEnv, harness.EngineEnvSet))
	fmt.Fprintf(builder, "| MINISCADA_MGP_ISOLATION | %s（默认 worker） |\n", envState(harness.IsolationEnv, harness.IsolationEnvSet))
	fmt.Fprintf(builder, "| MINISCADA_MGP_IMAGE | %s |\n", envState(harness.ImageEnv, harness.ImageEnvSet))
	forbidden := "无（python/python3/py/docker/go 均不可解析）"
	if len(harness.ExternalToolsInChild) > 0 {
		names := make([]string, 0, len(harness.ExternalToolsInChild))
		for name := range harness.ExternalToolsInChild {
			names = append(names, name)
		}
		sort.Strings(names)
		forbidden = "发现：" + strings.Join(names, ", ")
	}
	fmt.Fprintf(builder, "| 子进程 PATH 中的 Python/Docker/Go | %s |\n", forbidden)
	harnessTools := "无"
	if len(harness.ExternalToolsInHarness) > 0 {
		names := make([]string, 0, len(harness.ExternalToolsInHarness))
		for name := range harness.ExternalToolsInHarness {
			names = append(names, name)
		}
		sort.Strings(names)
		harnessTools = strings.Join(names, ", ") + "（仅验收工具自身环境，不传给被测服务）"
	}
	fmt.Fprintf(builder, "| 验收工具自身 PATH 中的同名工具 | %s |\n", harnessTools)
	builder.WriteString("\n")
}

func envState(value string, set bool) string {
	if !set {
		return "未设置"
	}
	return "已设置（" + value + "）"
}
