package main

import (
	"fmt"
	"strings"
)

func renderCombinedMarkdown(builder *strings.Builder, combined Combined) {
	builder.WriteString("# MGP 无依赖目标环境验收记录（Windows + WSL Linux，2026-12-09）\n\n")
	builder.WriteString("范围：独立复核 M5 要求——在不依赖 Docker 与 Python（验收运行时不可见、不被调用）的干净目标环境中，用 Go 标准库验收工具 cmd/mgpaccept 启动被测服务，对真实 MGP 完成三模式导入、发布与运行态读取。\n\n")
	fmt.Fprintf(builder, "- 工具：%s（仅 Go 标准库）；生成时间：%s；代码提交：%s；总体结论：**%s**。\n", combined.Tool, combined.GeneratedAt, emptyDash(combined.Commit), mark(combined.Status == "passed"))
	builder.WriteString("- 两套环境均使用临时数据目录与随机回环端口；被测服务子进程 PATH 指向新建空临时目录，且不设置 MINISCADA_MGP_ENGINE / MINISCADA_MGP_IMAGE / MINISCADA_MGP_ISOLATION。\n\n")

	builder.WriteString("## 方法\n\n")
	builder.WriteString("1. 构建被测服务 \x60cmd/server\x60 与验收工具 \x60cmd/mgpaccept\x60；Linux 记录使用 \x60GOOS=linux GOARCH=amd64\x60 交叉编译，MGP 复制为 ASCII 文件名后经 \x60/mnt\x60 传入 WSL。\n")
	builder.WriteString("2. 验收工具创建临时工作目录（数据目录/TEMP/PATH），用随机回环端口启动被测服务；子进程环境只保留最小变量集，\x60PATH\x60 指向新建空临时目录，不设置 \x60MINISCADA_MGP_ENGINE\x60、\x60MINISCADA_MGP_ISOLATION\x60、\x60MINISCADA_MGP_IMAGE\x60。\n")
	builder.WriteString("3. 通过 HTTP 完成 \x60/auth/setup\x60、\x60/auth/login\x60 取 CSRF；对每个真实 MGP 依次以 editable/appearance/hybrid 上传 \x60/imports/stage\x60，读取候选报告，再 \x60/imports/:id/commit\x60、\x60/screens/:id/publish\x60（confirmWarnings=true），最后校验 \x60/runtime/:slug/scene\x60（200）与 \x60/runtime/:slug/values?version=...\x60（200）。\n")
	builder.WriteString("4. 记录每阶段 HTTP 状态与耗时、候选/对象/诊断计数、运行态对象与图片/PNG 背景、MGP 源 SHA-256，以及 \x60GET /settings data.mgp\x60 报告的引擎/隔离/converterVersion/字体能力；另跑一个无效 MGP 负向用例，要求 4xx 且不新增画面、不残留暂存批次。\n")
	builder.WriteString("5. 负向用例之外，\x60converterVersion\x60 通过服务端运行能力诊断读取（与写入每次 manifest.json 的 \x60mgp.ConverterVersion\x60 为同一常量）；HTTP 不暴露 manifest 本体，故记录该诊断值作为 manifest 转换版本证据。\n\n")
	builder.WriteString("> 两套环境的 server/mgpaccept 二进制均由当前工作树构建（HEAD \x60" + emptyDash(combined.Commit) + "\x60 + 未提交改动）；工作树改动包含 \x60GET /settings data.mgp\x60 能力诊断所需的内部能力汇总代码。\n\n")

	builder.WriteString("## 环境对比\n\n")
	builder.WriteString("| 环境 | 结论 | 模式通过 | 负向用例 | 引擎 | 隔离 | converterVersion | 内嵌字体 | 子进程 PATH 含 Python/Docker/Go |\n")
	builder.WriteString("|---|---|---:|---|---|---|---|---|---|\n")
	for _, record := range combined.Environments {
		capability := record.Server.Capabilities
		engine, isolation, converterVersion, embeddedFont := "-", "-", "-", "-"
		if capability != nil {
			engine = capability.Engine
			isolation = capability.Isolation
			converterVersion = capability.ConverterVersion
			embeddedFont = fmt.Sprintf("%t", capability.EmbeddedFont.Available)
		}
		negative := "未运行"
		if record.Negative != nil {
			negative = mark(record.Negative.Passed)
		}
		forbidden := "无"
		if record.Summary.ChildPathHasForbidden {
			forbidden = strings.Join(record.Summary.ForbiddenToolsFound, ", ")
		}
		fmt.Fprintf(builder, "| %s（%s/%s%s） | %s | %d/%d | %s | %s | %s | %s | %s | %s |\n",
			record.Label, record.Environment.OS, record.Environment.Arch, wslSuffix(record.Environment), mark(record.Status == "passed"),
			record.Summary.PassedModes, record.Summary.Modes, negative, engine, isolation, converterVersion, embeddedFont, forbidden)
	}
	builder.WriteString("\n")

	for index, record := range combined.Environments {
		fmt.Fprintf(builder, "## 环境 %d：%s\n\n", index+1, record.Label)
		renderRecordMarkdown(builder, &record, "###")
	}

	builder.WriteString("## 复现\n\n")
	builder.WriteString("Windows 侧可用脚本 scripts/run_mgp_accept.ps1 一次完成构建、两套环境运行与合并；等价手写命令如下。\n\n")
	builder.WriteString("~~~powershell\n")
	builder.WriteString("cd mini-scada\n")
	builder.WriteString("go build -o .tmp/accept-bin/server.exe ./cmd/server\n")
	builder.WriteString("go build -o .tmp/accept-bin/mgpaccept.exe ./cmd/mgpaccept\n")
	builder.WriteString(".tmp/accept-bin/mgpaccept.exe --server .tmp/accept-bin/server.exe --mgp <真实MGP1> --mgp <真实MGP2> --mgp <真实MGP3> --out .tmp/accept-out --work .tmp/accept-work --label windows-amd64 --commit <hash> --timeout 300\n")
	builder.WriteString("# WSL Linux：交叉编译后以空 PATH 运行（MGP 先复制为 ASCII 名）\n")
	builder.WriteString("$env:GOOS='linux'; $env:GOARCH='amd64'\n")
	builder.WriteString("go build -o .tmp/accept-linux/server-linux ./cmd/server\n")
	builder.WriteString("go build -o .tmp/accept-linux/mgpaccept-linux ./cmd/mgpaccept\n")
	builder.WriteString("wsl -d Ubuntu-20.04 -- bash /mnt/c/<repo>/.tmp/accept-linux/run-wsl.sh\n")
	builder.WriteString("# 合并两套环境记录\n")
	builder.WriteString(".tmp/accept-bin/mgpaccept.exe --merge --out artifacts --merge-name mgp-accept --inputs .tmp/accept-out/windows-amd64.json,.tmp/accept-linux/out/linux-amd64-wsl-ubuntu2004.json\n")
	builder.WriteString("~~~\n\n")
	builder.WriteString("## 总限制\n\n")
	builder.WriteString("- 每个环境仅使用本次列出的真实 MGP 样本。\n")
	builder.WriteString("- 未做像素级视觉对照与 GDI+/Linux 字体差异评审；候选点只报告、不自动绑定。\n")
	builder.WriteString("- WSL 运行中的 localhost 转发警告由 WSL 自身输出，验收工具与被测服务均只监听回环地址，不影响结果。\n")
	builder.WriteString("- 本记录不改变服务默认部署方式；空 PATH/临时目录只是验收夹具的隔离手段。\n")
}

func wslSuffix(environment Environment) string {
	if environment.WSL {
		return "，WSL"
	}
	return ""
}
