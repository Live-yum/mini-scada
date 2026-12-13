package backupctl

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"mini-scada/internal/backup"
)

// Run 执行 backup 子命令（create/restore/verify），args 为旧 `backup` 工具的
// os.Args[1:]。退出码：0 成功、1 运行失败、2 用法错误。
func Run(args []string) int {
	if len(args) < 1 {
		usage()
		return 2
	}
	switch args[0] {
	case "create":
		return create(args[1:])
	case "restore":
		return restore(args[1:])
	case "verify":
		return verify(args[1:])
	default:
		usage()
		return 2
	}
}
func usage() {
	fmt.Fprintln(os.Stderr, "Usage: backup create --db FILE [--assets DIR] [--originals DIR] --out FILE [--iotdb-snapshot DIR] --confirm-stopped\n       backup restore --archive FILE --out NEW_DIR --confirm-stopped\n       backup verify --archive FILE")
}
func create(args []string) int {
	f := flag.NewFlagSet("create", flag.ContinueOnError)
	db := f.String("db", "", "SQLite config.db")
	assets := f.String("assets", "", "assets directory (optional)")
	originals := f.String("originals", "", "retained import originals directory (optional)")
	iotdb := f.String("iotdb-snapshot", "", "offline IoTDB snapshot directory (optional)")
	out := f.String("out", "", "new archive path")
	confirm := f.Bool("confirm-stopped", false, "app and IoTDB are stopped")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *db == "" || *out == "" {
		usage()
		return 2
	}
	e := backup.Create(context.Background(), backup.Options{Database: *db, Assets: *assets, Originals: *originals, IoTDBSnapshot: *iotdb, Output: *out, ConfirmStopped: *confirm})
	if e != nil {
		fmt.Fprintln(os.Stderr, "backup:", e)
		return 1
	}
	fmt.Println("备份已创建。IoTDB 快照须按官方版本的流程单独验证；密钥需另行安全保管。")
	return 0
}
func verify(args []string) int {
	f := flag.NewFlagSet("verify", flag.ContinueOnError)
	archive := f.String("archive", "", "backup ZIP")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *archive == "" {
		usage()
		return 2
	}
	m, e := backup.Verify(context.Background(), *archive)
	if e != nil {
		fmt.Fprintln(os.Stderr, "verify:", e)
		return 1
	}
	fmt.Printf("归档校验通过：%d 个文件，IoTDB 快照存在: %t。\n", len(m.Entries), m.HasIoTDBSnapshot)
	return 0
}
func restore(args []string) int {
	f := flag.NewFlagSet("restore", flag.ContinueOnError)
	archive := f.String("archive", "", "backup ZIP")
	out := f.String("out", "", "new restore directory")
	confirm := f.Bool("confirm-stopped", false, "app and IoTDB are stopped")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *archive == "" || *out == "" {
		usage()
		return 2
	}
	m, e := backup.Restore(context.Background(), *archive, *out, *confirm)
	if e != nil {
		fmt.Fprintln(os.Stderr, "restore:", e)
		return 1
	}
	fmt.Printf("已验证并恢复 %d 个文件。IoTDB 快照存在: %t；请按对应版本的官方流程恢复并单独恢复密钥。\n", len(m.Entries), m.HasIoTDBSnapshot)
	return 0
}
