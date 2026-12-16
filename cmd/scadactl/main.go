// scadactl 是维护命令的统一入口：scadactl <子命令> [参数...]，把子命令后的参数
// 原样转发给对应工具（与独立命令时代的行为、提示文案和退出码一致）。
package main

import (
	"fmt"
	"io"
	"os"

	"mini-scada/internal/cli/assetsctl"
	"mini-scada/internal/cli/backupctl"
	"mini-scada/internal/cli/importctl"
	"mini-scada/internal/cli/mgpconvertctl"
	"mini-scada/internal/cli/mgphtctl"
	"mini-scada/internal/cli/outboxctl"
	"mini-scada/internal/cli/retentionctl"
)

// commands 把子命令映射到工具入口。变量形式便于测试替换假 Run 验证转发。
var commands = map[string]func([]string) int{
	"backup":        backupctl.Run,
	"assets":        assetsctl.Run,
	"outbox":        outboxctl.Run,
	"retention":     retentionctl.Run,
	"imports":       importctl.Run,
	"mgp":           mgpconvertctl.Run,
	"mgp-ht-export": mgphtctl.Run,
}

func usage(out io.Writer) {
	fmt.Fprintln(out, "Usage: scadactl <command> [args...]")
	fmt.Fprintln(out, "维护命令：")
	fmt.Fprintln(out, "  backup     离线备份、恢复与归档校验（create/restore/verify）")
	fmt.Fprintln(out, "  assets     孤儿资源扫描与回收（默认只报告，-apply 需确认语）")
	fmt.Fprintln(out, "  outbox     补传队列快照与死信运维（dead list/replay/drop）")
	fmt.Fprintln(out, "  retention  IoTDB TTL 规则预览与显式应用")
	fmt.Fprintln(out, "  imports    导入原件清理（默认只报告，-apply 需确认语）")
	fmt.Fprintln(out, "  mgp        MGP 流程图转换及诊断（原 mgpconvert）")
	fmt.Fprintln(out, "  mgp-ht-export  把单张 MGP 转为图扑 HT ZIP")
}

// dispatch 分发子命令；未知或缺失子命令打印子命令列表并返回 2，其余退出码
// 由对应工具决定。
func dispatch(args []string, errOut io.Writer) int {
	if len(args) == 0 {
		usage(errOut)
		return 2
	}
	run, ok := commands[args[0]]
	if !ok {
		usage(errOut)
		return 2
	}
	return run(args[1:])
}

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stderr))
}
