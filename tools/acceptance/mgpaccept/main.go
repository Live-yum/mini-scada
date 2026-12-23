package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(value string) error {
	*l = append(*l, value)
	return nil
}

func main() { os.Exit(execute()) }

func execute() int {
	var opts options
	var mgps stringList
	var timeoutSeconds int
	var merge bool
	var inputs string
	var mergeName string
	flag.StringVar(&opts.server, "server", "", "被测 Mini SCADA 服务可执行文件路径")
	flag.Var(&mgps, "mgp", "真实 MGP 文件路径（可重复指定）")
	flag.IntVar(&opts.workers, "workers", 1, "并发处理的图纸数（1 至 4，同一图纸的三种模式始终串行）")
	flag.BoolVar(&opts.burst, "burst", false, "不排队直接并发暂存，用于观察 IMPORT_BUSY，任何拒绝仍计失败")
	flag.StringVar(&opts.outDir, "out", "", "JSON/Markdown 输出目录")
	flag.StringVar(&opts.workDir, "work", "", "临时工作目录的父目录（默认系统临时目录；受限环境请指向可写目录）")
	flag.StringVar(&opts.commit, "commit", "", "记录的代码提交（如 git rev-parse --short HEAD）")
	flag.StringVar(&opts.label, "label", "", "环境标签（默认 GOOS-GOARCH）")
	flag.StringVar(&opts.note, "note", "", "环境说明，写入 Markdown")
	flag.IntVar(&timeoutSeconds, "timeout", 300, "服务就绪与单次 HTTP 请求超时（秒）")
	flag.BoolVar(&opts.keep, "keep", false, "保留临时工作目录便于排障")
	flag.BoolVar(&opts.skipNegative, "skip-negative", false, "跳过无效 MGP 负向用例")
	flag.BoolVar(&merge, "merge", false, "把多个环境记录合并为 docs 汇总记录")
	flag.StringVar(&inputs, "inputs", "", "--merge 时的记录 JSON 路径，逗号分隔")
	flag.StringVar(&mergeName, "merge-name", "mgp-accept", "--merge 输出文件名（不含扩展名）")
	flag.Parse()

	if merge {
		paths := splitNonEmpty(inputs)
		if opts.outDir == "" || len(paths) == 0 {
			fmt.Fprintln(os.Stderr, "mgpaccept: --merge 需要 --out 与 --inputs")
			return 1
		}
		records, err := loadRecords(paths)
		if err != nil {
			fmt.Fprintln(os.Stderr, "mgpaccept:", err)
			return 1
		}
		jsonPath, mdPath, err := writeCombinedFiles(opts.outDir, mergeName, records)
		if err != nil {
			fmt.Fprintln(os.Stderr, "mgpaccept:", err)
			return 1
		}
		status := "passed"
		for _, record := range records {
			if record.Status != "passed" {
				status = "failed"
			}
		}
		printSummary(map[string]any{
			"status":       status,
			"environments": len(records),
			"json":         jsonPath,
			"md":           mdPath,
		})
		if status != "passed" {
			return 1
		}
		return 0
	}

	opts.mgps = mgps
	opts.timeout = time.Duration(timeoutSeconds) * time.Second
	record, err := runAcceptance(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mgpaccept:", err)
		return 1
	}
	jsonPath, mdPath, err := writeRecordFiles(opts.outDir, record)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mgpaccept:", err)
		return 1
	}
	printSummary(map[string]any{
		"status":                    record.Status,
		"label":                     record.Label,
		"error":                     record.Error,
		"summary":                   record.Summary,
		"negative":                  record.Negative,
		"capabilities":              record.Server.Capabilities,
		"forbiddenToolsInChildPath": record.Harness.ExternalToolsInChild,
		"json":                      jsonPath,
		"md":                        mdPath,
	})
	if record.Status != "passed" {
		return 1
	}
	return 0
}

func splitNonEmpty(value string) []string {
	var out []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func printSummary(value any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", " ")
	_ = encoder.Encode(value)
}
