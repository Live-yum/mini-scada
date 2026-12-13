// outboxctl reports queued samples before an explicit cutoff and can export a
// consistent snapshot. It never removes records or changes the source DB.
//
// B11 死信运维子命令（原有的 -db/-before/-export 快照命令语义不变）：
//
//	outboxctl dead list   -db <数据库> [-limit 50] [-offset 0]
//	outboxctl dead replay -db <数据库> -id <死信ID>
//	outboxctl dead drop   -db <数据库> -id <死信ID> -yes
//
// list 只读分页查看死信；replay 把死信行原子地放回 history_outbox 等待下一次 Flush；
// drop 在显式 -yes 确认后永久删除死信行。死信来自 history_outbox_dead（迁移 002）。
package outboxctl

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"mini-scada/internal/historian"
)

type report struct {
	Rows, CandidateRows, CandidateBytes int64
	Oldest, Newest, HeadID, HeadTime    sql.NullInt64
	ExportHash                          string
}

// openReadOnly uses a URI-escaped path and SQLite mode=ro so a missing path
// cannot accidentally create a new, empty database.
func openReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("数据库路径不是普通文件")
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&_pragma=busy_timeout%285000%29"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	if err = db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// openReadWrite 与 openReadOnly 一样校验并转义路径，但以 SQLite mode=rw 打开：
// 只允许写已存在的数据库，路径拼错不会新建空库。写连接沿用 SQLite 默认（不启用
// 外键），让“sample_json 仍非法 → 重放后再次进入死信”的运维闭环可以完成；
// 重放行的格式会在下一次 Flush 时重新校验。
func openReadWrite(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("数据库路径不是普通文件")
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=rw&_pragma=busy_timeout%285000%29"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	if err = db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

type exportRow struct {
	ID         int64  `json:"id"`
	PointID    string `json:"pointId"`
	TimeMS     int64  `json:"timeMs"`
	ReceivedMS int64  `json:"receivedMs"`
	SampleJSON string `json:"sampleJson"`
	Bytes      int64  `json:"bytes"`
	CreatedMS  int64  `json:"createdMs"`
}

// deadRow 是 history_outbox_dead 的一行，字段顺序与迁移 002 一致。
type deadRow struct {
	ID         int64
	SampleJSON string
	Bytes      int64
	Reason     string
	CreatedMS  int64
	DeadMS     int64
}

const (
	// defaultDeadLimit 是 dead list 默认返回条数，maxDeadLimit 是单页上限。
	defaultDeadLimit = 50
	maxDeadLimit     = 500
)

// deadSchemaError 为还没应用迁移 002 的旧库补充可执行的诊断提示。
func deadSchemaError(err error) error {
	if err != nil && strings.Contains(err.Error(), "no such table") {
		return fmt.Errorf("数据库缺少 history_outbox_dead 表（请先用新版本程序启动一次以应用迁移 002）: %w", err)
	}
	return err
}

// listDead 返回死信总数与按 id 升序排列的一页死信行。
func listDead(ctx context.Context, db *sql.DB, limit, offset int) ([]deadRow, int64, error) {
	if limit < 1 || limit > maxDeadLimit {
		return nil, 0, fmt.Errorf("限制必须在 1 到 %d 之间", maxDeadLimit)
	}
	if offset < 0 {
		return nil, 0, errors.New("偏移量不能为负数")
	}
	var total int64
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM history_outbox_dead").Scan(&total); err != nil {
		return nil, 0, deadSchemaError(err)
	}
	rows, err := db.QueryContext(ctx, "SELECT id,sample_json,bytes,error,created_ms,dead_ms FROM history_outbox_dead ORDER BY id LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		return nil, 0, deadSchemaError(err)
	}
	defer rows.Close()
	dead := make([]deadRow, 0, limit)
	for rows.Next() {
		var d deadRow
		if err = rows.Scan(&d.ID, &d.SampleJSON, &d.Bytes, &d.Reason, &d.CreatedMS, &d.DeadMS); err != nil {
			return nil, 0, err
		}
		dead = append(dead, d)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	return dead, total, nil
}

// loadDeadRow 在给定事务内读取一条死信；不存在时返回可读错误。
func loadDeadRow(ctx context.Context, tx *sql.Tx, id int64) (deadRow, error) {
	var d deadRow
	err := tx.QueryRowContext(ctx, "SELECT id,sample_json,bytes,error,created_ms,dead_ms FROM history_outbox_dead WHERE id=?", id).Scan(&d.ID, &d.SampleJSON, &d.Bytes, &d.Reason, &d.CreatedMS, &d.DeadMS)
	if errors.Is(err, sql.ErrNoRows) {
		return d, fmt.Errorf("死信 ID %d 不存在（可能已被重放或删除）", id)
	}
	if err != nil {
		return d, deadSchemaError(err)
	}
	return d, nil
}

// formatMillis 把 Unix 毫秒时间格式化为 UTC RFC3339Nano，便于现场诊断。
func formatMillis(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
}

// runDeadList 打印死信分页摘要；只读打开数据库，不改变死信与队列。
func runDeadList(dbPath string, limit, offset int, out io.Writer) error {
	if dbPath == "" {
		return errors.New("必须提供 -db")
	}
	db, err := openReadOnly(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	dead, total, err := listDead(context.Background(), db, limit, offset)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "死信共 %d 条；本页 %d 条（offset=%d，limit=%d）。\n", total, len(dead), offset, limit)
	for _, d := range dead {
		fmt.Fprintf(out, "ID=%d；入死信时间=%s；创建时间=%s；字节=%d；错误=%s\n", d.ID, formatMillis(d.DeadMS), formatMillis(d.CreatedMS), d.Bytes, d.Reason)
		fmt.Fprintf(out, "  样本=%s\n", d.SampleJSON)
	}
	if remain := total - int64(offset) - int64(len(dead)); remain > 0 {
		fmt.Fprintf(out, "还有 %d 条未显示，可用 -offset %d 继续查看。\n", remain, offset+len(dead))
	}
	fmt.Fprintln(out, "死信只用于诊断；重放用 dead replay -id <ID>，永久删除用 dead drop -id <ID> -yes。")
	return nil
}

// bumpQueueStats 在重放事务内同步 queue_rows/queue_bytes，保持与 Enqueue/Flush 的
// 统计口径一致；没有 history_stats 表（旧库/裁剪库）时跳过统计，重放本身仍然完成。
func bumpQueueStats(ctx context.Context, tx *sql.Tx, bytes int64) error {
	var tables int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='history_stats'").Scan(&tables); err != nil {
		return err
	}
	if tables == 0 {
		return nil
	}
	stamp := time.Now().UTC().UnixMilli()
	for _, v := range []struct {
		key   string
		value int64
	}{{"queue_rows", 1}, {"queue_bytes", bytes}} {
		if _, err := tx.ExecContext(ctx, "INSERT INTO history_stats(key,value,updated_ms) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=value+excluded.value,updated_ms=excluded.updated_ms", v.key, v.value, stamp); err != nil {
			return err
		}
	}
	return nil
}

// runDeadReplay 把一条死信原子地搬回 history_outbox：保留原始 sample_json/bytes/
// created_ms，删除死信行并同步队列统计。重放行会在下一次 Flush 时重新写入历史库，
// 若 sample_json 仍是永久格式错误则再次进入死信（不会重复写入或丢失）。
func runDeadReplay(dbPath string, id int64, out io.Writer) error {
	if dbPath == "" || id <= 0 {
		return errors.New("必须提供 -db 与正整数 -id")
	}
	db, err := openReadWrite(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := loadDeadRow(ctx, tx, id)
	if err != nil {
		return err
	}
	// point_id/time_ms/received_ms 只是 outbox 的索引列；sample_json 无法解析时用零值
	// 占位，让下一次 Flush 重新判定，而不是在重放阶段静默丢弃这条死信。
	var sample historian.Sample
	_ = json.Unmarshal([]byte(row.SampleJSON), &sample)
	if _, err = tx.ExecContext(ctx, "INSERT INTO history_outbox(id,point_id,time_ms,received_ms,sample_json,bytes,created_ms) VALUES(?,?,?,?,?,?,?)", row.ID, sample.PointID, sample.TimeMS, sample.ReceivedMS, row.SampleJSON, row.Bytes, row.CreatedMS); err != nil {
		return fmt.Errorf("重放死信 ID %d 失败（outbox 未改变）: %w", id, err)
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM history_outbox_dead WHERE id=?", id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return fmt.Errorf("重放死信 ID %d 失败（死信行状态已变化）", id)
	}
	if err = bumpQueueStats(ctx, tx, row.Bytes); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	fmt.Fprintf(out, "死信 ID %d 已重放回 history_outbox（保留 sample_json/bytes/created_ms）；下次 Flush 将重新写入历史库或再次进入死信。\n", id)
	return nil
}

// runDeadDrop 永久删除一条死信。调用方必须先做显式确认（CLI 的 -yes），
// 删除只影响死信表，不改变队列统计。
func runDeadDrop(dbPath string, id int64, out io.Writer) error {
	if dbPath == "" || id <= 0 {
		return errors.New("必须提供 -db 与正整数 -id")
	}
	db, err := openReadWrite(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := loadDeadRow(ctx, tx, id)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM history_outbox_dead WHERE id=?", id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return fmt.Errorf("删除死信 ID %d 失败（死信行状态已变化）", id)
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	fmt.Fprintf(out, "死信 ID %d 已永久删除（%d 字节）；该样本不会再被重放或写入历史库，队列统计不变。\n", id, row.Bytes)
	return nil
}

// runDeadCLI 分派 dead 子命令并返回进程退出码：0 成功、1 运行失败、2 用法错误。
func runDeadCLI(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errOut, "用法：outboxctl dead <list|replay|drop> -db <数据库路径> [选项]")
		return 2
	}
	command, rest := args[0], args[1:]
	flags := flag.NewFlagSet("dead "+command, flag.ContinueOnError)
	flags.SetOutput(errOut)
	dbPath := flags.String("db", "", "SQLite 数据库路径")
	switch command {
	case "list":
		limit := flags.Int("limit", defaultDeadLimit, "单页最多返回的死信条数（1-500）")
		offset := flags.Int("offset", 0, "跳过的死信条数，用于分页")
		if err := flags.Parse(rest); err != nil {
			return 2
		}
		if flags.NArg() != 0 {
			fmt.Fprintln(errOut, "不接受位置参数")
			return 2
		}
		if *dbPath == "" {
			fmt.Fprintln(errOut, "必须提供 -db")
			return 2
		}
		if err := runDeadList(*dbPath, *limit, *offset, out); err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		return 0
	case "replay":
		id := flags.Int64("id", 0, "要重放回 outbox 的死信 ID")
		if err := flags.Parse(rest); err != nil {
			return 2
		}
		if flags.NArg() > 1 {
			fmt.Fprintln(errOut, "最多接受一个位置参数：死信 ID")
			return 2
		}
		// 兼容设计文档中的 dead replay <id> 写法：-id 未给出时取位置参数。
		if *id <= 0 && flags.NArg() == 1 {
			parsed, parseErr := strconv.ParseInt(flags.Arg(0), 10, 64)
			if parseErr != nil {
				fmt.Fprintln(errOut, "位置参数必须是死信 ID")
				return 2
			}
			*id = parsed
		}
		if *dbPath == "" || *id <= 0 {
			fmt.Fprintln(errOut, "必须提供 -db 与正整数 -id（或位置参数死信 ID）")
			return 2
		}
		if err := runDeadReplay(*dbPath, *id, out); err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		return 0
	case "drop":
		id := flags.Int64("id", 0, "要永久删除的死信 ID")
		yes := flags.Bool("yes", false, "显式确认永久删除该死信（不可恢复）")
		if err := flags.Parse(rest); err != nil {
			return 2
		}
		if flags.NArg() > 1 {
			fmt.Fprintln(errOut, "最多接受一个位置参数：死信 ID")
			return 2
		}
		// 兼容设计文档中的 dead drop <id> 写法：-id 未给出时取位置参数。
		if *id <= 0 && flags.NArg() == 1 {
			parsed, parseErr := strconv.ParseInt(flags.Arg(0), 10, 64)
			if parseErr != nil {
				fmt.Fprintln(errOut, "位置参数必须是死信 ID")
				return 2
			}
			*id = parsed
		}
		if !*yes {
			fmt.Fprintln(errOut, "删除死信会永久丢弃该样本且不可恢复；确认后请加 -yes 重试。")
			return 2
		}
		if *dbPath == "" || *id <= 0 {
			fmt.Fprintln(errOut, "必须提供 -db 与正整数 -id（或位置参数死信 ID）")
			return 2
		}
		if err := runDeadDrop(*dbPath, *id, out); err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(errOut, "未知 dead 子命令 %q；可用：list、replay、drop\n", command)
		return 2
	}
}

// exportCandidates creates a new file exclusively. Any failure can leave a
// partial file; the source database and output path are never removed.
func exportCandidates(ctx context.Context, tx *sql.Tx, cutoff int64, destination string) (hash string, count int64, err error) {
	f, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", 0, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = f.Close()
		}
	}()
	rows, err := tx.QueryContext(ctx, `SELECT id,point_id,time_ms,received_ms,sample_json,bytes,created_ms FROM history_outbox WHERE time_ms<? ORDER BY id`, cutoff)
	if err != nil {
		return "", 0, err
	}
	defer rows.Close()
	h := sha256.New()
	w := bufio.NewWriterSize(io.MultiWriter(f, h), 64*1024)
	encoder := json.NewEncoder(w)
	for rows.Next() {
		var row exportRow
		if err = rows.Scan(&row.ID, &row.PointID, &row.TimeMS, &row.ReceivedMS, &row.SampleJSON, &row.Bytes, &row.CreatedMS); err != nil {
			return "", 0, err
		}
		if err = encoder.Encode(row); err != nil {
			return "", 0, err
		}
		count++
	}
	if err = rows.Err(); err != nil {
		return "", 0, err
	}
	if err = w.Flush(); err != nil {
		return "", 0, err
	}
	if err = f.Sync(); err != nil {
		return "", 0, err
	}
	if err = f.Close(); err != nil {
		return "", 0, err
	}
	complete = true
	return hex.EncodeToString(h.Sum(nil)), count, nil
}

func inspect(ctx context.Context, db *sql.DB, cutoff int64, destination string) (report, error) {
	var r report
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(CASE WHEN time_ms<? THEN 1 ELSE 0 END),0),COALESCE(sum(CASE WHEN time_ms<? THEN bytes ELSE 0 END),0),min(time_ms),max(time_ms) FROM history_outbox`, cutoff, cutoff).Scan(&r.Rows, &r.CandidateRows, &r.CandidateBytes, &r.Oldest, &r.Newest)
	if err != nil {
		return r, err
	}
	err = tx.QueryRowContext(ctx, `SELECT id,time_ms FROM history_outbox ORDER BY id LIMIT 1`).Scan(&r.HeadID, &r.HeadTime)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	if destination != "" {
		var exported int64
		r.ExportHash, exported, err = exportCandidates(ctx, tx, cutoff, destination)
		if err != nil {
			return r, err
		}
		if exported != r.CandidateRows {
			return r, errors.New("导出数量与快照统计不一致，请勿使用导出文件")
		}
	}
	return r, nil
}

func describeTime(t sql.NullInt64) string {
	if !t.Valid {
		return "无"
	}
	return time.UnixMilli(t.Int64).UTC().Format(time.RFC3339Nano)
}

func run(dbPath, before, destination string, out io.Writer) error {
	if dbPath == "" || before == "" {
		return errors.New("必须提供 -db 和 -before")
	}
	cutoff, err := time.Parse(time.RFC3339Nano, before)
	if err != nil {
		return errors.New("-before 必须是含时区的 RFC3339 时间")
	}
	if cutoff.Nanosecond()%int(time.Millisecond) != 0 {
		return errors.New("-before 精度不能高于毫秒")
	}
	db, err := openReadOnly(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	r, err := inspect(context.Background(), db, cutoff.UnixMilli(), destination)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "快照：队列 %d 条；样本时间早于 %s 的候选 %d 条、%d 字节。\n", r.Rows, cutoff.UTC().Format(time.RFC3339Nano), r.CandidateRows, r.CandidateBytes)
	fmt.Fprintf(out, "最早/最晚样本时间：%s / %s；队首样本时间：%s。\n", describeTime(r.Oldest), describeTime(r.Newest), describeTime(r.HeadTime))
	if r.HeadID.Valid {
		fmt.Fprintf(out, "队首 ID：%d；队首早于界限：%t。\n", r.HeadID.Int64, r.HeadTime.Int64 < cutoff.UnixMilli())
	}
	if destination != "" {
		fmt.Fprintf(out, "候选已导出到新文件；SHA-256：%s。\n", r.ExportHash)
	}
	fmt.Fprintln(out, "只按给定时间比较，未验证 IoTDB 实际 TTL、规则或失败原因；队列内容未删除。")
	return nil
}

// Run 执行队列快照或 dead 子命令，args 为旧 `outboxctl` 工具的 os.Args[1:]。
// 退出码：0 成功、1 运行失败、2 用法错误（dead 子命令另有 runDeadCLI 约定）。
func Run(args []string) int {
	if len(args) > 0 && args[0] == "dead" {
		return runDeadCLI(args[1:], os.Stdout, os.Stderr)
	}
	f := flag.NewFlagSet("outboxctl", flag.ContinueOnError)
	db := f.String("db", "", "SQLite 数据库路径")
	before := f.String("before", "", "仅比较早于此 RFC3339 时间的样本")
	export := f.String("export", "", "可选：将候选导出到不存在的 JSONL 文件")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if f.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "不接受位置参数")
		return 2
	}
	if err := run(*db, *before, *export, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
