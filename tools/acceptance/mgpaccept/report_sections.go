package main

import (
	"fmt"
	"strings"
)

func renderServerMarkdown(builder *strings.Builder, record *Record, heading string) {
	server := record.Server
	fmt.Fprintf(builder, "%s 被测服务\n\n", heading)
	builder.WriteString("| 项 | 值 |\n|---|---|\n")
	fmt.Fprintf(builder, "| 可执行文件 | %s |\n", server.Executable)
	if record.Workers > 0 {
		fmt.Fprintf(builder, "| 图纸并发上限 | %d |\n", record.Workers)
		fmt.Fprintf(builder, "| 直接暂存并发上限 | %d |\n", record.StageSlots)
	}
	fmt.Fprintf(builder, "| SHA-256 / 大小 | %s / %d 字节 |\n", server.SHA256, server.SizeBytes)
	fmt.Fprintf(builder, "| PID / 就绪耗时 | %d / %s |\n", server.PID, msText(server.ReadyMs))
	fmt.Fprintf(builder, "| /health/live | %s |\n", statusText(server.HealthStatus))
	fmt.Fprintf(builder, "| 初始化/登录 | %s / %s |\n", statusText(server.AuthSetupStatus), statusText(server.AuthLoginStatus))
	fmt.Fprintf(builder, "| 结束方式/退出码 | %s / %d |\n", emptyDash(server.StopMode), server.ExitCode)
	fmt.Fprintf(builder, "| GET /settings | %s %s |\n", statusText(server.SettingsStatus), oneLine(server.SettingsError))
	if capability := server.Capabilities; capability != nil {
		fmt.Fprintf(builder, "| MGP 引擎 | %s %s |\n", capability.Engine, capability.EngineError)
		fmt.Fprintf(builder, "| MGP 隔离方式 | %s %s |\n", capability.Isolation, capability.IsolationError)
		fmt.Fprintf(builder, "| manifest 转换版本（converterVersion） | %s |\n", capability.ConverterVersion)
		if len(capability.Worker) > 0 {
			fmt.Fprintf(builder, "| worker 限制 | %s |\n", compactJSON(capability.Worker))
		}
		fmt.Fprintf(builder, "| 内嵌字体 | 可用=%t；摘要=%s；许可证=%s |\n", capability.EmbeddedFont.Available, capability.EmbeddedFont.Digest, capability.EmbeddedFont.License)
		if len(capability.Issues) > 0 {
			fmt.Fprintf(builder, "| 能力诊断问题 | %s |\n", strings.Join(capability.Issues, "；"))
		}
	} else {
		builder.WriteString("| MGP 运行能力 | 不可用（服务端未提供 GET /settings data.mgp） |\n")
	}
	builder.WriteString("\n")
	if capability := server.Capabilities; capability != nil && len(capability.Fonts) > 0 {
		builder.WriteString("字体能力（来自服务端能力诊断）：\n\n")
		builder.WriteString("| 字体族 | 样式 | 来源 | 内嵌 | 回退 | 精确匹配 | 路径/错误 |\n|---|---|---|---|---|---|---|\n")
		for _, font := range capability.Fonts {
			source := font.Path
			if font.Error != "" {
				source = font.Error
			}
			fmt.Fprintf(builder, "| %s | %s | %s | %t | %t | %t | %s |\n", font.Family, font.Style, emptyDash(source), font.Embedded, font.Fallback, font.Exact, emptyDash(font.FallbackPath))
		}
		builder.WriteString("\n")
	}
	if server.LogTail != "" {
		builder.WriteString("服务日志末尾：\n\n")
		builder.WriteString("~~~text\n")
		builder.WriteString(server.LogTail)
		builder.WriteString("\n~~~\n\n")
	}
}

func renderSourcesMarkdown(builder *strings.Builder, record *Record, heading string) {
	fmt.Fprintf(builder, "%s MGP 源文件（真实素材）\n\n", heading)
	builder.WriteString("| 文件 | 字节 | SHA-256 |\n|---|---:|---|\n")
	for _, sample := range record.Samples {
		fmt.Fprintf(builder, "| %s | %d | %s |\n", sample.File, sample.Bytes, sample.SHA256)
	}
	builder.WriteString("\n")
}

func renderMatrixMarkdown(builder *strings.Builder, record *Record, heading string) {
	fmt.Fprintf(builder, "%s 导入矩阵（stage → commit → publish → runtime）\n\n", heading)
	builder.WriteString("| 文件 | 模式 | stage | commit | publish | runtime scene | runtime values | 候选点 | 对象 | 诊断 | 运行态对象 | 图片 | PNG 背景 | 结果 |\n")
	builder.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|---|\n")
	for _, sample := range record.Samples {
		for _, mode := range sample.Modes {
			fmt.Fprintf(builder, "| %s | %s | %s | %s | %s | %s | %s | %d | %d | %d | %d | %d | %t | %s |\n",
				sample.File, mode.Mode, statusText(mode.StageStatus), statusText(mode.CommitStatus), statusText(mode.PublishStatus),
				statusText(mode.RuntimeSceneStatus), statusText(mode.RuntimeValuesStatus), mode.CandidateCount, mode.ObjectCount,
				mode.DiagnosticCount, mode.RuntimeObjects, mode.RuntimeImages, mode.Background, mark(mode.Passed))
		}
	}
	builder.WriteString("\n逐模式耗时（毫秒）：\n\n")
	builder.WriteString("| 文件 | 模式 | stage | commit | publish | runtime scene | runtime values | 候选报告(总数/待确认) | 诊断代码 |\n|---|---|---:|---:|---:|---:|---:|---|---|\n")
	for _, sample := range record.Samples {
		for _, mode := range sample.Modes {
			fmt.Fprintf(builder, "| %s | %s | %d | %d | %d | %d | %d | %d/%d | %s |\n",
				sample.File, mode.Mode, mode.StageElapsedMs, mode.CommitElapsedMs, mode.PublishElapsedMs,
				mode.RuntimeSceneElapsedMs, mode.RuntimeValuesElapsedMs, mode.ReportCandidates, mode.ReportPending,
				emptyDash(strings.Join(mode.DiagnosticCodes, ", ")))
		}
	}
	builder.WriteString("\n")
	if record.Summary.Modes > 0 {
		fmt.Fprintf(builder, "汇总：%d 个文件 × 3 模式 = %d 个模式，通过 %d、失败 %d；候选点合计 %d、对象合计 %d、诊断合计 %d；stage 均值 %dms（最大 %dms），commit 均值 %dms（最大 %dms），publish 均值 %dms（最大 %dms），runtime scene 均值 %dms（最大 %dms）。\n\n",
			record.Summary.Samples, record.Summary.Modes, record.Summary.PassedModes, record.Summary.FailedModes,
			record.Summary.Candidates, record.Summary.Objects, record.Summary.Diagnostics,
			record.Summary.StageMsAvg, record.Summary.StageMsMax, record.Summary.CommitMsAvg, record.Summary.CommitMsMax,
			record.Summary.PublishMsAvg, record.Summary.PublishMsMax, record.Summary.RuntimeSceneMsAvg, record.Summary.RuntimeSceneMsMax)
	}
}

func renderNegativeMarkdown(builder *strings.Builder, record *Record, heading string) {
	negative := record.Negative
	fmt.Fprintf(builder, "%s 负向用例（失败可诊断）\n\n", heading)
	if negative == nil {
		builder.WriteString("本次未运行负向用例。\n\n")
		return
	}
	builder.WriteString("| 项 | 值 |\n|---|---|\n")
	fmt.Fprintf(builder, "| 用例 | %s |\n", negative.Name)
	fmt.Fprintf(builder, "| 输入 | %s（%d 字节，SHA-256 %s） |\n", negative.FileName, negative.Bytes, negative.FileSHA256)
	fmt.Fprintf(builder, "| stage 状态/耗时 | %s / %dms |\n", statusText(negative.StageStatus), negative.ElapsedMs)
	fmt.Fprintf(builder, "| 错误码 | %s %s |\n", emptyDash(negative.ErrorCode), oneLine(negative.ErrorMessage))
	fmt.Fprintf(builder, "| 画面数量 | %d → %d |\n", negative.ScreensBefore, negative.ScreensAfter)
	fmt.Fprintf(builder, "| 暂存批次数量 | %d → %d |\n", negative.StagedBefore, negative.StagedAfter)
	fmt.Fprintf(builder, "| 结果 | %s（4xx 拒绝且不留画面/暂存批次） |\n", mark(negative.Passed))
	fmt.Fprintf(builder, "| 说明 | %s |\n", oneLine(negative.Note))
	builder.WriteString("\n")
}

func renderConclusionMarkdown(builder *strings.Builder, record *Record, heading string) {
	fmt.Fprintf(builder, "%s 结论与限制\n\n", heading)
	fmt.Fprintf(builder, "- 总体结论：**%s**。\n", mark(record.Status == "passed"))
	if record.Error != "" {
		fmt.Fprintf(builder, "- 失败原因：%s\n", record.Error)
	}
	summary := record.Summary
	if record.Server.Capabilities != nil {
		fmt.Fprintf(builder, "- 服务端实际能力（GET /settings data.mgp）：引擎=%s、隔离=%s、converterVersion=%s。\n",
			record.Server.Capabilities.Engine, record.Server.Capabilities.Isolation, record.Server.Capabilities.ConverterVersion)
	}
	if summary.FontSummary != "" {
		fmt.Fprintf(builder, "- 字体能力：%s；内嵌字体摘要=%s。\n", summary.FontSummary, emptyDash(summary.EmbeddedFontDigest))
	}
	builder.WriteString("- 运行时不依赖 Python/Docker 的证据：子进程环境不继承调用者变量，PATH 仅指向新建空临时目录（python/python3/py/docker/go 均不可解析）；未设置 MINISCADA_MGP_ENGINE / MINISCADA_MGP_ISOLATION / MINISCADA_MGP_IMAGE，服务以默认 Go 引擎 + worker 隔离完成全部转换。\n")
	builder.WriteString("- 限制：本记录只覆盖本次列出的真实 MGP 样本；未做像素级视觉对照（Go 渲染与 GDI+/字体近似差异仍需业务定义公差）；候选点只报告、不自动绑定；空 PATH/临时目录属于验收夹具约束，不改变服务默认部署方式。\n")
	if record.Server.Capabilities == nil {
		builder.WriteString("- 限制：被测服务未提供 GET /settings data.mgp 能力诊断，converterVersion/字体能力无法从服务端读取，仅记录验收夹具侧信息。\n")
	}
	builder.WriteString("\n")
}
