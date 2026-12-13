package transport

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"mini-scada/internal/collector"
)

// B08 统一关闭屏障的组件级测试：recorder 的排空/丢弃/限时关闭，以及 GC 协程
// 在 ctx 取消后可被统一 WaitGroup join。Run 的端到端启停依赖真实监听与进程
// 信号，本包没有可复用的 helper，因此这里覆盖关闭屏障的组成单元。

const lifecycleConnectionID = "0123456789abcdef0123456789abcdef"

// newLifecycleTestDB 复用资产 GC 测试的迁移 helper，并插入一条连接以满足
// connection_events.connection_id 的外键约束。
func newLifecycleTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db := newAssetGCTestDB(t)
	if _, err := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,?,?,0,0)`, lifecycleConnectionID, "lifecycle", "simulator", "{}"); err != nil {
		t.Fatal(err)
	}
	return db
}

func lifecycleEventRows(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM connection_events").Scan(&n); err != nil {
		t.Fatalf("count connection_events: %v", err)
	}
	return n
}

// 正常关闭：Close 在期限内排空已入队的状态变更，后台协程退出，Close 返回后
// 不再写入数据库；重复 Close 幂等。
func TestConnectionStateRecorderCloseDrainsQueue(t *testing.T) {
	db := newLifecycleTestDB(t)
	rec := newConnectionStateRecorder(db)
	const records = 32
	for i := 0; i < records; i++ {
		rec.RecordConnectionState(lifecycleConnectionID, "connected", "sample_ok")
	}
	drainCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rec.Close(drainCtx); err != nil {
		t.Fatalf("close: %v", err)
	}
	select {
	case <-rec.done:
	default:
		t.Fatal("recorder goroutine still running after Close")
	}
	if got := lifecycleEventRows(t, db); got != records {
		t.Fatalf("drained rows = %d, want %d", got, records)
	}
	stats := rec.Stats()
	if stats.Written != records || stats.Dropped != 0 || stats.WriteFailed != 0 {
		t.Fatalf("stats after drain: %+v", stats)
	}
	// 关闭后的记录只计入丢弃，数据库行数不变。
	rec.RecordConnectionState(lifecycleConnectionID, "disconnected", "server_shutdown")
	if got := lifecycleEventRows(t, db); got != records {
		t.Fatalf("write after close: rows = %d, want %d", got, records)
	}
	if got := rec.Stats().Dropped; got != 1 {
		t.Fatalf("dropped after close = %d, want 1", got)
	}
	if err := rec.Close(context.Background()); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

// 关闭后 RecordConnectionState 必须走丢弃计数（不得 panic、不得写入）。
func TestConnectionStateRecorderDropsAfterClose(t *testing.T) {
	db := newLifecycleTestDB(t)
	rec := newConnectionStateRecorder(db)
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := rec.Close(closeCtx); err != nil {
		t.Fatalf("close: %v", err)
	}
	cancel()
	for i := 0; i < 3; i++ {
		rec.RecordConnectionState(lifecycleConnectionID, "connected", "sample_ok")
	}
	stats := rec.Stats()
	if stats.Dropped != 3 || stats.Written != 0 || stats.WriteFailed != 0 {
		t.Fatalf("stats after close: %+v", stats)
	}
	if got := lifecycleEventRows(t, db); got != 0 {
		t.Fatalf("rows after close = %d, want 0", got)
	}
}

// 写阻塞时 Close 受排空期限约束：返回错误并且后台协程已退出，Close 返回后
// 不再有数据库写入。
func TestConnectionStateRecorderCloseBoundedWhenDatabaseBlocked(t *testing.T) {
	db := newLifecycleTestDB(t)
	// 占用唯一连接，模拟写入阻塞的数据库。
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	rec := newConnectionStateRecorder(db)
	for i := 0; i < 4; i++ {
		rec.RecordConnectionState(lifecycleConnectionID, "connected", "sample_ok")
	}
	drainCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := rec.Close(drainCtx); err == nil {
		t.Fatal("expected bounded drain error while database is blocked")
	}
	select {
	case <-rec.done:
	default:
		t.Fatal("recorder goroutine still running after bounded Close")
	}
	if stats := rec.Stats(); stats.Written != 0 {
		t.Fatalf("unexpected writes while blocked: %+v", stats)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := lifecycleEventRows(t, db); got != 0 {
		t.Fatalf("writes after drain deadline = %d, want 0", got)
	}
}

// GC 协程纳入统一后台 WaitGroup：ctx 取消后必须能被 join。
func TestBackgroundGCRoutinesJoinOnCancel(t *testing.T) {
	t.Setenv("MINISCADA_ASSET_GC", "on")
	t.Setenv("MINISCADA_ORIGINALS_GC", "on")
	db := newLifecycleTestDB(t)
	s := &server{db: db}
	ctx, cancel := context.WithCancel(context.Background())
	s.startAssetGC(ctx, filepath.Join(t.TempDir(), "assets"))
	s.startOriginalsGC(ctx, db, filepath.Join(t.TempDir(), "import-originals"))
	cancel()
	joined := make(chan struct{})
	go func() {
		s.backgroundWG.Wait()
		close(joined)
	}()
	select {
	case <-joined:
	case <-time.After(5 * time.Second):
		t.Fatal("GC goroutines were not joined after context cancellation")
	}
}

// lifecycleFinalPointID 是 F-02 关停屏障测试使用的模拟器点位。
const lifecycleFinalPointID = "fedcba9876543210fedcba9876543210"

// F-02 回归：关闭屏障必须先关闭采集器、再排空 recorder。采集器 Close 时对每个
// worker 发出 disconnected/server_shutdown 终态事件，若 recorder 先行关闭，这些
// 事件必然被计为丢弃（B08 旧顺序），connection_events 缺少关停记录。
// 本用例用真实 collector + recorder + SQLite 组装 server，调用与 Run 完全相同的
// shutdownBarrier，因此顺序一旦回退就会同时触发“终态行数=0”和“Dropped>0”。
func TestShutdownBarrierPersistsFinalConnectionState(t *testing.T) {
	db := newLifecycleTestDB(t)
	// 连接默认 enabled=0；打开并补一个模拟器点位，让 Sync 启动真实 worker。
	if _, err := db.Exec("UPDATE connections SET enabled=1 WHERE id=?", lifecycleConnectionID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,created_ms,updated_ms)
		VALUES(?,?,?,?,?,?,?,60000,0,0)`, lifecycleFinalPointID, lifecycleConnectionID, "final-point", "关停终态测试点", "final-key", `{"kind":"constant","value":1}`, "float64"); err != nil {
		t.Fatal(err)
	}
	rec := newConnectionStateRecorder(db)
	m := collector.New()
	t.Cleanup(m.Close)
	m.AttachStateRecorder(rec)
	if err := m.Sync(context.Background(), db); err != nil {
		t.Fatalf("collector sync: %v", err)
	}
	// 等待 worker 的初始状态事件先落库，确保随后关停走的是“已运行”路径。
	deadline := time.Now().Add(5 * time.Second)
	for rec.Stats().Written == 0 {
		if time.Now().After(deadline) {
			t.Fatal("recorder 未在期限内收到初始连接状态事件")
		}
		time.Sleep(5 * time.Millisecond)
	}

	s := &server{db: db, collector: m, stateRecorder: rec}
	s.shutdownBarrier(func() {}, func() {})

	stats := rec.Stats()
	if stats.Dropped != 0 {
		t.Fatalf("关闭屏障丢弃了 %d 条连接状态事件，期望 0（先关 recorder 会丢弃终态事件）", stats.Dropped)
	}
	select {
	case <-rec.done:
	default:
		t.Fatal("关闭屏障后 recorder 协程仍在运行")
	}
	var shutdownRows int
	if err := db.QueryRow(`SELECT count(*) FROM connection_events WHERE connection_id=? AND state='disconnected' AND reason='server_shutdown'`, lifecycleConnectionID).Scan(&shutdownRows); err != nil {
		t.Fatal(err)
	}
	if shutdownRows != 1 {
		t.Fatalf("server_shutdown 终态事件行数 = %d，期望 1", shutdownRows)
	}
	// 每条被 recorder 成功写入的事件都应恰好对应一行：终态事件确实落库而不是
	// 只增加内存计数。
	if got := lifecycleEventRows(t, db); got != int(stats.Written) || got == 0 {
		t.Fatalf("connection_events 行数 = %d，recorder Written = %d，期望两者一致且非 0", got, stats.Written)
	}
}
