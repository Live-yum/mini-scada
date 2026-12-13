package historian

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"mini-scada/migrations"
)

// deadLetterTestSQL 模拟 001 的 outbox/统计表与 002 的死信表结构。测试直接用最小
// schema 是为了绕过 001 上 sample_json 的 json_valid CHECK，从而能构造坏 JSON 行。
const deadLetterTestSQL = `
CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT NOT NULL DEFAULT '',time_ms INTEGER NOT NULL DEFAULT 0,received_ms INTEGER NOT NULL DEFAULT 0,sample_json TEXT NOT NULL,bytes INTEGER NOT NULL,created_ms INTEGER NOT NULL);
CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL);
CREATE TABLE history_outbox_dead(id INTEGER PRIMARY KEY,sample_json TEXT NOT NULL,bytes INTEGER NOT NULL,error TEXT NOT NULL,created_ms INTEGER NOT NULL,dead_ms INTEGER NOT NULL);
`

const validQueueSample = `{"pointId":"a","type":"float64","timeMs":1,"receivedMs":1,"value":1,"quality":"good"}`
const badQueueSample = `{"pointId":`

// openDeadLetterQueue 建立死信测试所需的队列、统计与死信表。
// Worker 取消 SQL 上下文后，database/sql 可重新连接。临时文件与生产数据库一样
// 保留 schema；匿名 :memory: 数据库会随唯一连接关闭而消失。
func openDeadLetterQueue(t *testing.T) (*sql.DB, Queue) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "dead-letter.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err = db.Exec(deadLetterTestSQL); err != nil {
		t.Fatal(err)
	}
	return db, Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}
}

func TestDeadLetterFixtureRetainsSchemaOnReconnect(t *testing.T) {
	db, _ := openDeadLetterQueue(t)
	insertQueueRow(t, db, 1, badQueueSample, 1001)
	// Forcing a new connection demonstrates the property the worker test
	// needs without depending on a driver cancellation race.
	db.SetMaxIdleConns(0)
	if got := countTableRows(t, db, "history_outbox"); got != 1 {
		t.Fatalf("new connection lost queued rows: %d", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 0 {
		t.Fatalf("unexpected dead-letter rows after reconnect: %d", got)
	}
}

// insertQueueRow 直接写入一行队列样本（绕过 Enqueue，便于精确控制 id 与 sample_json）。
func insertQueueRow(t *testing.T, db *sql.DB, id int64, raw string, createdMS int64) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO history_outbox(id,point_id,time_ms,received_ms,sample_json,bytes,created_ms) VALUES(?,?,?,?,?,?,?)`, id, "a", id, id, raw, len(raw), createdMS); err != nil {
		t.Fatal(err)
	}
}

// countTableRows 返回指定表的行数（参数只来自本文件常量，不拼接外部输入）。
func countTableRows(t *testing.T, db *sql.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("统计 %s 行数: %v", table, err)
	}
	return n
}

// statsValue 返回 history_stats 中某个键的值；键不存在时 ok=false。
func statsValue(t *testing.T, db *sql.DB, key string) (value int64, ok bool) {
	t.Helper()
	err := db.QueryRow("SELECT value FROM history_stats WHERE key=?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false
	}
	if err != nil {
		t.Fatalf("读取统计 %s: %v", key, err)
	}
	return value, true
}

// TestOutboxDeadLetterIsolatesBadRows 验证坏 JSON 行不再阻塞整条 outbox：健康行照常
// 写入 sink，坏行原子转入死信表，后续入队的健康行仍能写入。
func TestOutboxDeadLetterIsolatesBadRows(t *testing.T) {
	db, q := openDeadLetterQueue(t)
	ctx := context.Background()
	insertQueueRow(t, db, 1, `{"pointId":"a","timeMs":1,"receivedMs":1,"value":1,"quality":"good"}`, 1001)
	insertQueueRow(t, db, 2, badQueueSample, 1002)
	insertQueueRow(t, db, 3, `{"pointId":"c","timeMs":3,"receivedMs":3,"value":3,"quality":"good"}`, 1003)

	s := &sink{}
	n, err := q.Flush(ctx, s, 10)
	if err != nil || n != 3 {
		t.Fatalf("flush: n=%d err=%v，期望处理 3 行（2 健康 + 1 死信）", n, err)
	}
	if len(s.seen) != 2 || s.seen[0].ID != 1 || s.seen[1].ID != 3 {
		t.Fatalf("健康行写入顺序或数量不符: %+v", s.seen)
	}
	if got := countTableRows(t, db, "history_outbox"); got != 0 {
		t.Fatalf("flush 后 outbox 剩余 %d 行，期望 0（健康行已确认、坏行已死信）", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("死信表行数 = %d，期望 1", got)
	}
	var deadID, deadBytes, deadCreated, deadMS int64
	var raw, reason string
	if err = db.QueryRow(`SELECT id,sample_json,bytes,error,created_ms,dead_ms FROM history_outbox_dead`).Scan(&deadID, &raw, &deadBytes, &reason, &deadCreated, &deadMS); err != nil {
		t.Fatal(err)
	}
	if deadID != 2 || raw != badQueueSample || deadBytes != int64(len(badQueueSample)) || deadCreated != 1002 || deadMS <= 0 {
		t.Fatalf("死信行内容不完整: id=%d raw=%q bytes=%d created=%d dead=%d", deadID, raw, deadBytes, deadCreated, deadMS)
	}
	if reason == "" || !strings.Contains(reason, "unexpected end") {
		t.Fatalf("死信错误信息没有保留反序列化原因: %q", reason)
	}
	if v, ok := statsValue(t, db, "queue_rows"); !ok || v != 0 {
		t.Fatalf("queue_rows = %d（存在=%t），期望 0", v, ok)
	}
	if v, ok := statsValue(t, db, "queue_bytes"); !ok || v != 0 {
		t.Fatalf("queue_bytes = %d（存在=%t），期望 0", v, ok)
	}
	if v, ok := statsValue(t, db, "dead_letter_total"); !ok || v != 1 {
		t.Fatalf("dead_letter_total = %d（存在=%t），期望 1", v, ok)
	}

	// 坏行移走后再入队的健康行照常写入，证明队首不再被永久格式错误阻塞。
	if err = q.Enqueue(ctx, Sample{PointID: "d", TimeMS: 4, ReceivedMS: 4, Value: 4.0, Quality: "good"}); err != nil {
		t.Fatal(err)
	}
	if n, err = q.Flush(ctx, s, 10); err != nil || n != 1 {
		t.Fatalf("死信后的健康行 flush: n=%d err=%v", n, err)
	}
	if n, err = q.Flush(ctx, s, 10); err != nil || n != 0 {
		t.Fatalf("空队列 flush: n=%d err=%v", n, err)
	}
}

// TestOutboxTransientFailureKeepsDeadRows 验证 sink 写失败是 transient 错误：整批
// （包括已识别的坏行）保留在 outbox，死信表不变，恢复后再一次性隔离并写入。
func TestOutboxTransientFailureKeepsDeadRows(t *testing.T) {
	db, q := openDeadLetterQueue(t)
	ctx := context.Background()
	insertQueueRow(t, db, 1, validQueueSample, 1001)
	insertQueueRow(t, db, 2, badQueueSample, 1002)

	if _, err := q.Flush(ctx, &sink{fail: true}, 10); !errors.Is(err, ErrSinkWrite) {
		t.Fatalf("sink 失败错误 = %v，期望 ErrSinkWrite", err)
	}
	if got := countTableRows(t, db, "history_outbox"); got != 2 {
		t.Fatalf("transient 失败后 outbox 剩余 %d 行，期望整批保留 2 行", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 0 {
		t.Fatalf("transient 失败后死信表已有 %d 行，期望整批回滚为 0", got)
	}

	s := &sink{}
	n, err := q.Flush(ctx, s, 10)
	if err != nil || n != 2 || len(s.seen) != 1 {
		t.Fatalf("恢复后 flush: n=%d seen=%d err=%v，期望写入 1 健康行并处理 1 死信", n, len(s.seen), err)
	}
	if got := countTableRows(t, db, "history_outbox"); got != 0 {
		t.Fatalf("恢复后 outbox 行数 = %d，期望 0", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("恢复后死信行数 = %d，期望 1", got)
	}
}

// TestOutboxAckFailureRollsBackDeadLetter 验证确认事务失败时整批回滚：健康行不删除、
// 坏行不转入死信表、统计不变，修复后重试可正常提交。
func TestOutboxAckFailureRollsBackDeadLetter(t *testing.T) {
	db, q := openDeadLetterQueue(t)
	ctx := context.Background()
	insertQueueRow(t, db, 1, validQueueSample, 1001)
	insertQueueRow(t, db, 2, badQueueSample, 1002)
	if _, err := db.Exec(`CREATE TRIGGER reject_ack BEFORE DELETE ON history_outbox WHEN OLD.id=1 BEGIN SELECT RAISE(ABORT,'reject'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Flush(ctx, &sink{}, 10); !errors.Is(err, ErrQueueAck) {
		t.Fatalf("ack 失败错误 = %v，期望 ErrQueueAck", err)
	}
	if got := countTableRows(t, db, "history_outbox"); got != 2 {
		t.Fatalf("ack 失败后 outbox 行数 = %d，期望回滚为 2", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 0 {
		t.Fatalf("ack 失败后死信表行数 = %d，期望回滚为 0", got)
	}
	if v, ok := statsValue(t, db, "dead_letter_total"); ok {
		t.Fatalf("ack 失败后 dead_letter_total = %d，期望未写入", v)
	}
	if _, err := db.Exec("DROP TRIGGER reject_ack"); err != nil {
		t.Fatal(err)
	}
	if n, err := q.Flush(ctx, &sink{}, 10); err != nil || n != 2 {
		t.Fatalf("修复后 flush: n=%d err=%v", n, err)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("修复后死信行数 = %d，期望 1", got)
	}
}

// deadOnlySink 记录调用次数；只剩永久错误行时 Flush 不应调用 sink。
type deadOnlySink struct {
	mu    sync.Mutex
	calls int
}

func (s *deadOnlySink) Write(context.Context, []Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return errors.New("sink must not be called for dead-only batches")
}

func (s *deadOnlySink) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// TestWorkerDrainsPermanentRowsWithoutSinkWrite 验证只剩永久错误行时 Worker 仍能推进：
// 坏行转入死信表、不调用 sink、OnError 不被触发，而不是永远阻塞重试。
func TestWorkerDrainsPermanentRowsWithoutSinkWrite(t *testing.T) {
	db, q := openDeadLetterQueue(t)
	insertQueueRow(t, db, 1, badQueueSample, 1001)
	s := &deadOnlySink{}
	failures := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- (Worker{Queue: q, Sink: s, BatchSize: 10, FlushInterval: time.Millisecond, MaxBackoff: 4 * time.Millisecond, OnError: func(err error) {
			select {
			case failures <- err:
			default:
			}
		}}).Run(ctx)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for countTableRows(t, db, "history_outbox_dead") != 1 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("Worker 未在期限内把永久错误行转入死信表")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Worker 退出错误 = %v，期望 context.Canceled", err)
	}
	if got := s.callCount(); got != 0 {
		t.Fatalf("只剩死信行时 sink 被调用 %d 次，期望 0", got)
	}
	select {
	case err := <-failures:
		t.Fatalf("永久错误行被当作 transient 报告: %v", err)
	default:
	}
	if got := countTableRows(t, db, "history_outbox"); got != 0 {
		t.Fatalf("死信隔离后 outbox 行数 = %d，期望 0", got)
	}
}

// TestMigrationsApplyDeadLetterSchema 验证 001/002/003 通过 migrations.All 连续应用：
// 初始 schema、outbox/统计表、死信表与 dead_ms 索引按设计顺序建立，死信表列与 002 一致。
func TestMigrationsApplyDeadLetterSchema(t *testing.T) {
	if len(migrations.All) < 3 {
		t.Fatalf("migrations.All 长度 = %d，至少需要 001、002、003 迁移", len(migrations.All))
	}
	index := migrations.All[2]
	if index.Version != migrations.OutboxDeadIndexVersion || index.Name != "003_outbox_dead_index" {
		t.Fatalf("第三条迁移 = v%d %q，期望 v%d %q", index.Version, index.Name, migrations.OutboxDeadIndexVersion, "003_outbox_dead_index")
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	for _, m := range migrations.All {
		if _, err = db.Exec(strings.TrimPrefix(m.SQL, "\ufeff")); err != nil {
			t.Fatalf("应用迁移 v%d（%s）: %v", m.Version, m.Name, err)
		}
	}
	var indexCount int
	if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name='idx_history_outbox_dead_dead_ms'`).Scan(&indexCount); err != nil {
		t.Fatal(err)
	}
	if indexCount != 1 {
		t.Fatalf("连续应用 %d 条迁移后缺少 dead_ms 索引", len(migrations.All))
	}
	for _, table := range []string{"history_outbox", "history_stats", "history_outbox_dead"} {
		var n int
		if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("连续应用 %d 条迁移后缺少表 %s", len(migrations.All), table)
		}
	}
	want := []string{"id", "sample_json", "bytes", "error", "created_ms", "dead_ms"}
	rows, err := db.Query("PRAGMA table_info(history_outbox_dead)")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sql.NullString
		if err = rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		got = append(got, name)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("history_outbox_dead 列 = %v，期望 %v", got, want)
	}
	// 死信表可容纳格式非法但被隔离的样本（sample_json 不做 json_valid 约束）。
	if _, err = db.Exec(`INSERT INTO history_outbox_dead(id,sample_json,bytes,error,created_ms,dead_ms) VALUES(1,'not-json',7,'invalid',10,20)`); err != nil {
		t.Fatalf("写入死信行: %v", err)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("死信表行数 = %d，期望 1", got)
	}
}

// insertDeadLetterRow 直接写入一行死信；PruneDead 只按 dead_ms 删除，不解析
// sample_json，因此这里用最小占位内容即可。
func insertDeadLetterRow(t *testing.T, db *sql.DB, id, createdMS, deadMS int64) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO history_outbox_dead(id,sample_json,bytes,error,created_ms,dead_ms) VALUES(?,?,?,?,?,?)`,
		id, badQueueSample, len(badQueueSample), "invalid sample", createdMS, deadMS); err != nil {
		t.Fatalf("写入死信行 %d: %v", id, err)
	}
}

// deadLetterIDs 返回按 id 升序排列的死信行 id，便于精确断言保留/删除集合。
func deadLetterIDs(t *testing.T, db *sql.DB) []int64 {
	t.Helper()
	rows, err := db.Query("SELECT id FROM history_outbox_dead ORDER BY id")
	if err != nil {
		t.Fatalf("查询死信行: %v", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			t.Fatalf("读取死信行 id: %v", err)
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		t.Fatalf("遍历死信行: %v", err)
	}
	return ids
}

// seedOutboxStats 写入容量/累计统计，用于验证死信清理不改写队列统计。
func seedOutboxStats(t *testing.T, db *sql.DB, rows, bytes, deadTotal int64) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO history_stats(key,value,updated_ms) VALUES('queue_rows',?,1),('queue_bytes',?,1),('dead_letter_total',?,1)`,
		rows, bytes, deadTotal); err != nil {
		t.Fatalf("写入统计: %v", err)
	}
}

// TestQueuePruneDeadRemovesOnlyOldRows 验证死信保留清理只删除 dead_ms 早于截止
// 时间的行：更旧的行删除、边界与更新的行保留、返回删除行数、重复清理幂等；
// 队列容量统计与累计死信计数（dead_letter_total）保持不变。
func TestQueuePruneDeadRemovesOnlyOldRows(t *testing.T) {
	db, q := openDeadLetterQueue(t)
	ctx := context.Background()
	insertDeadLetterRow(t, db, 10, 900, 1000) // 截止时间之前：删除
	insertDeadLetterRow(t, db, 11, 4900, 4999)
	insertDeadLetterRow(t, db, 12, 5000, 5000) // 恰好等于截止时间：保留
	insertDeadLetterRow(t, db, 13, 5001, 5001)
	insertDeadLetterRow(t, db, 14, 9000, 9000)
	seedOutboxStats(t, db, 7, 42, 5)

	deleted, err := q.PruneDead(ctx, 5000)
	if err != nil {
		t.Fatalf("PruneDead: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("PruneDead 删除 %d 行，期望 2（dead_ms<5000）", deleted)
	}
	if ids := deadLetterIDs(t, db); len(ids) != 3 || ids[0] != 12 || ids[1] != 13 || ids[2] != 14 {
		t.Fatalf("保留的死信行 = %v，期望 [12 13 14]", ids)
	}
	// 死信清理只删诊断数据，不改写队列容量/字节与累计隔离计数。
	for key, want := range map[string]int64{"queue_rows": 7, "queue_bytes": 42, "dead_letter_total": 5} {
		if got, ok := statsValue(t, db, key); !ok || got != want {
			t.Fatalf("%s = %d（存在=%t），期望保持 %d", key, got, ok, want)
		}
	}

	if deleted, err = q.PruneDead(ctx, 5000); err != nil || deleted != 0 {
		t.Fatalf("重复 PruneDead = %d 行 err=%v，期望 0/nil（幂等）", deleted, err)
	}
	// beforeMs<=0 表示没有可清理的死信（保留期禁用/时钟异常保护），不删除任何行。
	if deleted, err = q.PruneDead(ctx, 0); err != nil || deleted != 0 {
		t.Fatalf("PruneDead(0) = %d 行 err=%v，期望 0/nil（非正截止时间禁用）", deleted, err)
	}
	if ids := deadLetterIDs(t, db); len(ids) != 3 {
		t.Fatalf("非正截止时间后死信行 = %v，期望仍为 3 行", ids)
	}

	// ctx 取消后尽快返回错误，数据保持不变（关闭屏障中可安全放弃）。
	insertDeadLetterRow(t, db, 15, 8000, 8000)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if deleted, err = q.PruneDead(canceled, 999999); !errors.Is(err, context.Canceled) || deleted != 0 {
		t.Fatalf("取消 ctx 的 PruneDead = %d 行 err=%v，期望 0/context.Canceled", deleted, err)
	}
	if ids := deadLetterIDs(t, db); len(ids) != 4 {
		t.Fatalf("取消 ctx 后死信行 = %v，期望仍为 4 行", ids)
	}
}

// TestQueuePruneDeadEmptyTable 验证空死信表清理返回 0 且不报错（周期任务在从未
// 产生死信的库上必须安静通过）。
func TestQueuePruneDeadEmptyTable(t *testing.T) {
	db, q := openDeadLetterQueue(t)
	deleted, err := q.PruneDead(context.Background(), 1)
	if err != nil || deleted != 0 {
		t.Fatalf("空表 PruneDead = %d 行 err=%v，期望 0/nil", deleted, err)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 0 {
		t.Fatalf("空表清理后死信行数 = %d，期望 0", got)
	}
}
