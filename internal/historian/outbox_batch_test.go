package historian

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"

	"mini-scada/migrations"
)

// 本文件验证 Outbox ack 阶段改为“单条 DELETE ... WHERE id IN (...)”批量删除后，
// 行为与原先逐行 DELETE 完全等价：sink 每次仍收到整批、queue_rows/queue_bytes 按
// 实际删除行数与字节精确扣减、坏 JSON 行仍在同一确认事务内转入死信表、确认失败
// 仍整体回滚、重复 Flush 幂等。
//
// 测试直接使用现有 migrations.All 建库（001 全量 schema + 002 死信表），因此对
// history_outbox 的外键、CHECK(json_valid(sample_json)) 等真实约束也一并覆盖。

const (
	// batchTestPointID 是测试用点 ID；所有样本都引用它以满足 history_outbox 外键。
	batchTestPointID = "pt-batch"
	// batchTestHealthyRows 是“500 条/批”目标场景的健康行数。
	batchTestHealthyRows = 500
	// batchTestCorruptJSON 是截断的非法 JSON，用来模拟磁盘损坏/旧版本数据造成的
	// 永久格式错误行（json.Unmarshal 返回 unexpected end of JSON input）。
	batchTestCorruptJSON = `{"pointId":`
)

// batchSink 记录每次 Write 收到的整批记录，用于断言“整批只写一次”与写入顺序。
type batchSink struct {
	mu      sync.Mutex
	batches [][]Record
}

func (s *batchSink) Write(_ context.Context, records []Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, append([]Record(nil), records...))
	return nil
}

// batchCount 返回 sink Write 被调用的次数。
func (s *batchSink) batchCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.batches)
}

// seen 返回所有批次的记录拼接，便于整体断言写入顺序。
func (s *batchSink) seen() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := make([]Record, 0)
	for _, batch := range s.batches {
		all = append(all, batch...)
	}
	return all
}

// openBatchQueue 用 migrations.All 建立内存 SQLite，并写入一条最小连接与点，
// 满足 history_outbox.point_id 的外键约束。
func openBatchQueue(t testing.TB) (*sql.DB, Queue) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	for _, m := range migrations.All {
		if _, err = db.Exec(strings.TrimPrefix(m.SQL, "\ufeff")); err != nil {
			t.Fatalf("应用迁移 v%d（%s）: %v", m.Version, m.Name, err)
		}
	}
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('conn-batch','批量确认测试连接','simulator','{}',1,1)`); err != nil {
		t.Fatalf("插入测试连接: %v", err)
	}
	if _, err = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,1,1)`, batchTestPointID, "conn-batch", "batch-code", "批量确认测试点", "k", "{}", "float64"); err != nil {
		t.Fatalf("插入测试点: %v", err)
	}
	return db, Queue{DB: db, MaxRows: 10000, MaxBytes: 1 << 20}
}

// enqueueBatchSamples 通过 Queue.Enqueue 入队 n 条毫秒时间戳互不相同的健康样本，
// 让 queue_rows/queue_bytes 统计走真实路径。
func enqueueBatchSamples(t *testing.T, q Queue, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		sample := Sample{PointID: batchTestPointID, Type: "float64", TimeMS: int64(1000 + i), ReceivedMS: int64(1000 + i), Value: float64(i), Quality: "good"}
		if err := q.Enqueue(context.Background(), sample); err != nil {
			t.Fatalf("第 %d 条样本入队: %v", i, err)
		}
	}
}

// corruptSampleJSON 用 SQLite 的 ignore_check_constraints 开关把某一行的 sample_json
// 改成非法 JSON。001 对 history_outbox.sample_json 有 json_valid CHECK，正常写入无法
// 构造坏行；真实坏行来自磁盘损坏或旧版本数据，这里用该开关模拟而不改表结构。
func corruptSampleJSON(t *testing.T, db *sql.DB, id int64, raw string) {
	t.Helper()
	if _, err := db.Exec(`PRAGMA ignore_check_constraints=ON`); err != nil {
		t.Fatalf("打开 ignore_check_constraints: %v", err)
	}
	if _, err := db.Exec(`UPDATE history_outbox SET sample_json=? WHERE id=?`, raw, id); err != nil {
		t.Fatalf("写坏第 %d 行 sample_json: %v", id, err)
	}
	if _, err := db.Exec(`PRAGMA ignore_check_constraints=OFF`); err != nil {
		t.Fatalf("恢复 ignore_check_constraints: %v", err)
	}
}

// outboxRows 返回 history_outbox 当前行数。
func outboxRows(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	return countTableRows(t, db, "history_outbox")
}

// outboxSumBytes 返回 history_outbox 中按条件过滤后的字节总和；条件只来自本文件常量。
func outboxSumBytes(t *testing.T, db *sql.DB, where string) int64 {
	t.Helper()
	var sum int64
	if err := db.QueryRow("SELECT COALESCE(sum(bytes),0) FROM history_outbox WHERE " + where).Scan(&sum); err != nil {
		t.Fatalf("统计 outbox 字节: %v", err)
	}
	return sum
}

// checkQueueStats 断言 history_stats 中 queue_rows/queue_bytes 与期望值一致。
func checkQueueStats(t *testing.T, db *sql.DB, wantRows, wantBytes int64) {
	t.Helper()
	if v, ok := statsValue(t, db, "queue_rows"); !ok || v != wantRows {
		t.Fatalf("queue_rows = %d（存在=%t），期望 %d", v, ok, wantRows)
	}
	if v, ok := statsValue(t, db, "queue_bytes"); !ok || v != wantBytes {
		t.Fatalf("queue_bytes = %d（存在=%t），期望 %d", v, ok, wantBytes)
	}
}

// checkSeenIDs 断言 sink 收到的记录 ID 按期望顺序排列（记录 id 从 1 开始自增）。
func checkSeenIDs(t *testing.T, got []Record, wantIDs []int64) {
	t.Helper()
	if len(got) != len(wantIDs) {
		t.Fatalf("sink 收到 %d 条，期望 %d 条", len(got), len(wantIDs))
	}
	for i, want := range wantIDs {
		if got[i].ID != want {
			t.Fatalf("sink 第 %d 条记录 ID = %d，期望 %d（批内顺序必须稳定）", i, got[i].ID, want)
		}
	}
}

// TestOutboxBatchAck500Rows 验证 500 条/批时确认阶段只产生一条 DELETE ... IN (...)：
// sink 一次收到整批 500 条，outbox 清空，queue_rows/queue_bytes 归零，再 Flush 返回 0。
func TestOutboxBatchAck500Rows(t *testing.T) {
	db, q := openBatchQueue(t)
	ctx := context.Background()
	enqueueBatchSamples(t, q, batchTestHealthyRows)

	if got := outboxRows(t, db); got != batchTestHealthyRows {
		t.Fatalf("入队后 outbox 行数 = %d，期望 %d", got, batchTestHealthyRows)
	}
	allBytes := outboxSumBytes(t, db, "1=1")
	checkQueueStats(t, db, batchTestHealthyRows, allBytes)

	sink := &batchSink{}
	n, err := q.Flush(ctx, sink, 500)
	if err != nil || n != batchTestHealthyRows {
		t.Fatalf("批量确认 Flush: n=%d err=%v，期望 n=%d", n, err, batchTestHealthyRows)
	}
	if got := sink.batchCount(); got != 1 {
		t.Fatalf("sink Write 调用次数 = %d，期望整批只调用 1 次", got)
	}
	seen := sink.seen()
	wantIDs := make([]int64, batchTestHealthyRows)
	for i := range wantIDs {
		wantIDs[i] = int64(i + 1)
	}
	checkSeenIDs(t, seen, wantIDs)
	if seen[0].Sample.TimeMS != 1000 || seen[len(seen)-1].Sample.TimeMS != 1000+batchTestHealthyRows-1 {
		t.Fatalf("写入样本毫秒顺序不符: first=%d last=%d", seen[0].Sample.TimeMS, seen[len(seen)-1].Sample.TimeMS)
	}

	if got := outboxRows(t, db); got != 0 {
		t.Fatalf("确认后 outbox 行数 = %d，期望 0", got)
	}
	checkQueueStats(t, db, 0, 0)

	if n, err = q.Flush(ctx, sink, 500); err != nil || n != 0 {
		t.Fatalf("空队列再次 Flush: n=%d err=%v，期望 0/nil", n, err)
	}
	if got := sink.batchCount(); got != 1 {
		t.Fatalf("空队列 Flush 不应再调用 sink: 调用次数 = %d", got)
	}
}

// TestOutboxBatchFlushIsolatesDeadRow 覆盖“入队 500 条不同毫秒健康样本 + 1 条坏 JSON”：
// 第一批（limit 500）写 500 条健康行，第二批把坏行原子转入死信表，统计归零、
// dead_letter_total 增加，之后再次 Flush 返回 0（幂等）。
func TestOutboxBatchFlushIsolatesDeadRow(t *testing.T) {
	db, q := openBatchQueue(t)
	ctx := context.Background()
	enqueueBatchSamples(t, q, batchTestHealthyRows+1)

	const deadID = int64(batchTestHealthyRows + 1)
	var deadBytes, deadCreated int64
	if err := db.QueryRow(`SELECT bytes,created_ms FROM history_outbox WHERE id=?`, deadID).Scan(&deadBytes, &deadCreated); err != nil {
		t.Fatalf("读取待写坏行: %v", err)
	}
	corruptSampleJSON(t, db, deadID, batchTestCorruptJSON)
	checkQueueStats(t, db, batchTestHealthyRows+1, outboxSumBytes(t, db, "1=1"))

	sink := &batchSink{}
	// 第一批：前 500 条健康行；坏行 id 最大，被 ORDER BY id LIMIT 500 留在队尾。
	n, err := q.Flush(ctx, sink, 500)
	if err != nil || n != batchTestHealthyRows {
		t.Fatalf("第一批 Flush: n=%d err=%v，期望 %d", n, err, batchTestHealthyRows)
	}
	if got := sink.batchCount(); got != 1 {
		t.Fatalf("第一批 sink 调用次数 = %d，期望 1", got)
	}
	if got := len(sink.seen()); got != batchTestHealthyRows {
		t.Fatalf("第一批 sink 收到 %d 条，期望 %d", got, batchTestHealthyRows)
	}
	if got := outboxRows(t, db); got != 1 {
		t.Fatalf("第一批后 outbox 行数 = %d，期望仅剩坏行 1", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 0 {
		t.Fatalf("第一批后死信表行数 = %d，期望 0", got)
	}
	// 剩余统计应只剩坏行自身的字节。
	checkQueueStats(t, db, 1, deadBytes)

	// 第二批：只剩坏行，转入死信表；sink 不再被调用。
	n, err = q.Flush(ctx, sink, 500)
	if err != nil || n != 1 {
		t.Fatalf("第二批 Flush: n=%d err=%v，期望 n=1（转死信）", n, err)
	}
	if got := sink.batchCount(); got != 1 {
		t.Fatalf("只剩死信行时不应调用 sink: 调用次数 = %d", got)
	}
	if got := outboxRows(t, db); got != 0 {
		t.Fatalf("死信迁移后 outbox 行数 = %d，期望 0", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("死信表行数 = %d，期望 1", got)
	}
	checkQueueStats(t, db, 0, 0)

	var gotID, gotBytes, gotCreated, gotDeadMS int64
	var gotRaw, gotReason string
	if err = db.QueryRow(`SELECT id,sample_json,bytes,error,created_ms,dead_ms FROM history_outbox_dead`).Scan(&gotID, &gotRaw, &gotBytes, &gotReason, &gotCreated, &gotDeadMS); err != nil {
		t.Fatalf("读取死信行: %v", err)
	}
	if gotID != deadID || gotRaw != batchTestCorruptJSON || gotBytes != deadBytes || gotCreated != deadCreated || gotDeadMS <= 0 {
		t.Fatalf("死信行内容不符: id=%d raw=%q bytes=%d created=%d dead_ms=%d", gotID, gotRaw, gotBytes, gotCreated, gotDeadMS)
	}
	if !strings.Contains(gotReason, "unexpected end") {
		t.Fatalf("死信错误信息没有保留反序列化原因: %q", gotReason)
	}
	if v, ok := statsValue(t, db, "dead_letter_total"); !ok || v != 1 {
		t.Fatalf("dead_letter_total = %d（存在=%t），期望 1", v, ok)
	}

	// 幂等：空队列再次 Flush 不写 sink、不新增死信。
	if n, err = q.Flush(ctx, sink, 500); err != nil || n != 0 {
		t.Fatalf("空队列再次 Flush: n=%d err=%v，期望 0/nil", n, err)
	}
	if got := sink.batchCount(); got != 1 {
		t.Fatalf("空队列 Flush 不应再调用 sink: 调用次数 = %d", got)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("幂等 Flush 后死信表行数 = %d，期望仍为 1", got)
	}
}

// TestOutboxBatchCrossBatchWithDeadRowInFirstBatch 验证 600 条跨批（limit 500）场景：
// 坏行混在第一批中间时，健康行仍一次性写入 sink、坏行原子转死信，第二批写剩余 100 条；
// 两批之后 outbox 与统计都归零，且中间状态的 queue_bytes 精确等于剩余行字节和。
func TestOutboxBatchCrossBatchWithDeadRowInFirstBatch(t *testing.T) {
	db, q := openBatchQueue(t)
	ctx := context.Background()
	const totalRows = 600
	enqueueBatchSamples(t, q, totalRows)

	const deadID = int64(300)
	var deadBytes int64
	if err := db.QueryRow(`SELECT bytes FROM history_outbox WHERE id=?`, deadID).Scan(&deadBytes); err != nil {
		t.Fatalf("读取待写坏行: %v", err)
	}
	corruptSampleJSON(t, db, deadID, batchTestCorruptJSON)
	// 第一批只扫描 id 1..500；剩余行（id 501..600）的字节和是第一批确认后的期望统计。
	remainingBytes := outboxSumBytes(t, db, "id>500")

	sink := &batchSink{}
	n, err := q.Flush(ctx, sink, 500)
	// 处理量 = 499 条健康行 + 1 条转入死信，共 500。
	if err != nil || n != 500 {
		t.Fatalf("第一批 Flush: n=%d err=%v，期望 500", n, err)
	}
	if got := sink.batchCount(); got != 1 {
		t.Fatalf("第一批 sink 调用次数 = %d，期望 1", got)
	}
	firstWant := make([]int64, 0, 499)
	for id := int64(1); id <= 500; id++ {
		if id == deadID {
			continue
		}
		firstWant = append(firstWant, id)
	}
	checkSeenIDs(t, sink.seen(), firstWant)
	if got := outboxRows(t, db); got != totalRows-500 {
		t.Fatalf("第一批后 outbox 行数 = %d，期望 %d", got, totalRows-500)
	}
	if got := countTableRows(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("第一批后死信表行数 = %d，期望 1", got)
	}
	if v, ok := statsValue(t, db, "dead_letter_total"); !ok || v != 1 {
		t.Fatalf("第一批后 dead_letter_total = %d（存在=%t），期望 1", v, ok)
	}
	var gotDeadBytes int64
	if err = db.QueryRow(`SELECT bytes FROM history_outbox_dead WHERE id=?`, deadID).Scan(&gotDeadBytes); err != nil || gotDeadBytes != deadBytes {
		t.Fatalf("死信行 bytes = %d err=%v，期望 %d", gotDeadBytes, err, deadBytes)
	}
	checkQueueStats(t, db, totalRows-500, remainingBytes)

	// 第二批：写剩余 100 条健康行，队列与统计归零。
	n, err = q.Flush(ctx, sink, 500)
	if err != nil || n != 100 {
		t.Fatalf("第二批 Flush: n=%d err=%v，期望 100", n, err)
	}
	if got := sink.batchCount(); got != 2 {
		t.Fatalf("第二批 sink 调用次数 = %d，期望 2", got)
	}
	secondWant := make([]int64, 0, 100)
	for id := int64(501); id <= totalRows; id++ {
		secondWant = append(secondWant, id)
	}
	checkSeenIDs(t, sink.batches[1], secondWant)
	if got := outboxRows(t, db); got != 0 {
		t.Fatalf("两批后 outbox 行数 = %d，期望 0", got)
	}
	checkQueueStats(t, db, 0, 0)

	if n, err = q.Flush(ctx, sink, 500); err != nil || n != 0 {
		t.Fatalf("空队列再次 Flush: n=%d err=%v，期望 0/nil", n, err)
	}
}

// TestOutboxBatchAckFailureRollsBack500Rows 验证批量 DELETE 的确认事务失败时整批回滚：
// 500 条行（sink 已写入）全部保留、统计不变、错误仍是 ErrQueueAck；修复后重试成功。
func TestOutboxBatchAckFailureRollsBack500Rows(t *testing.T) {
	db, q := openBatchQueue(t)
	ctx := context.Background()
	enqueueBatchSamples(t, q, batchTestHealthyRows)
	allBytes := outboxSumBytes(t, db, "1=1")
	checkQueueStats(t, db, batchTestHealthyRows, allBytes)

	if _, err := db.Exec(`CREATE TRIGGER reject_batch_ack BEFORE DELETE ON history_outbox BEGIN SELECT RAISE(ABORT,'reject'); END`); err != nil {
		t.Fatalf("创建拒绝删除触发器: %v", err)
	}
	sink := &batchSink{}
	n, err := q.Flush(ctx, sink, 500)
	if !errors.Is(err, ErrQueueAck) {
		t.Fatalf("确认失败错误 = %v（n=%d），期望 ErrQueueAck", err, n)
	}
	if got := sink.batchCount(); got != 1 {
		t.Fatalf("sink 写入发生在确认前，应已调用 1 次，实际 %d", got)
	}
	if got := outboxRows(t, db); got != batchTestHealthyRows {
		t.Fatalf("确认失败后 outbox 行数 = %d，期望整批回滚为 %d", got, batchTestHealthyRows)
	}
	checkQueueStats(t, db, batchTestHealthyRows, allBytes)

	if _, err = db.Exec(`DROP TRIGGER reject_batch_ack`); err != nil {
		t.Fatalf("删除触发器: %v", err)
	}
	if n, err = q.Flush(ctx, sink, 500); err != nil || n != batchTestHealthyRows {
		t.Fatalf("修复后 Flush: n=%d err=%v，期望 %d", n, err, batchTestHealthyRows)
	}
	if got := outboxRows(t, db); got != 0 {
		t.Fatalf("修复后 outbox 行数 = %d，期望 0", got)
	}
	checkQueueStats(t, db, 0, 0)
}
