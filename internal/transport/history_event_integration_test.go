package transport

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

func TestHistoryReceivesFastSimulatorAndStop(t *testing.T) {
	t.Setenv("MINISCADA_IOTDB_HOST", "")
	t.Setenv("MINISCADA_IOTDB_USER", "")
	t.Setenv("MINISCADA_IOTDB_PASSWORD", "")
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	id := "0123456789abcdef0123456789abcdef"
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c','sim','simulator',1,'{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,created_ms,updated_ms) VALUES(?,'c','a','a','a','{"kind":"step","values":[1,2],"intervalMs":100}','float64',100,'all',0,0)`, id); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &server{db: db, collector: collector.New()}
	h, e := startHistory(ctx, s)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { s.collector.Close(); h.Close() }()
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(3 * time.Second)
	var n int
	for time.Now().Before(deadline) {
		if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&n); e != nil {
			t.Fatal(e)
		}
		if n >= 4 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if n < 4 {
		t.Fatalf("only %d samples captured", n)
	}
	if _, e = db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatal(e)
	}
	drain, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	if e = h.hub.Barrier(drain); e != nil {
		t.Fatal(e)
	}
	var raw string
	if e = db.QueryRow(`SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1`).Scan(&raw); e != nil || !strings.Contains(raw, `"quality":"bad"`) {
		t.Fatalf("stop event: %s %v", raw, e)
	}
	if _, e = db.Exec(`UPDATE connections SET enabled=1 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE points SET source_json='{"kind":"constant","value":7}' WHERE id=?`, id); e != nil {
		t.Fatal(e)
	}
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatal(e)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v := s.collector.Latest([]string{id})[0]
		if v.Quality == "good" && v.Value == float64(7) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if v := s.collector.Latest([]string{id})[0]; v.Quality != "good" || v.Value != float64(7) {
		t.Fatalf("restart sample: %+v", v)
	}
	restarted, stopRestart := context.WithTimeout(ctx, 3*time.Second)
	defer stopRestart()
	if e = h.hub.Barrier(restarted); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow(`SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1`).Scan(&raw); e != nil || !strings.Contains(raw, `"value":7`) || !strings.Contains(raw, `"quality":"good"`) {
		t.Fatalf("restart event: %s %v", raw, e)
	}
	// B06：单个点位 source 变坏只跳过该点，不再让整次 reconcile 失败。该连接配置
	// 了点位但全部被隔离，状态必须如实报 error（而不是永远 connecting），被跳过点
	// 位的终态历史样本带 reason=configuration_invalid。
	if _, e = db.Exec(`UPDATE points SET source_json='{"kind":"invalid"}' WHERE id=?`, id); e != nil {
		t.Fatal(e)
	}
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatalf("单点坏 source 不得返回全局错误: %v", e)
	}
	if state, ok := s.collector.State("c"); !ok || state != "error" {
		t.Fatalf("全部点位无效的连接状态 = %q,%v, want error", state, ok)
	}
	if v := s.collector.Latest([]string{id})[0]; v.Quality != "unknown" || v.Value != nil {
		t.Fatalf("无效点位最新值 = %+v, want unknown/nil", v)
	}
	failureCtx, stopFailure := context.WithTimeout(ctx, 3*time.Second)
	defer stopFailure()
	if e = h.hub.Barrier(failureCtx); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow(`SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1`).Scan(&raw); e != nil || !strings.Contains(raw, `"quality":"bad"`) || !strings.Contains(raw, `configuration_invalid`) {
		t.Fatalf("missing configuration-invalid event: %s %v", raw, e)
	}
	if _, e = db.Exec(`UPDATE points SET source_json='{"kind":"constant","value":8}' WHERE id=?`, id); e != nil {
		t.Fatal(e)
	}
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatal(e)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v := s.collector.Latest([]string{id})[0]
		if v.Quality == "good" && v.Value == float64(8) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if v := s.collector.Latest([]string{id})[0]; v.Quality != "good" || v.Value != float64(8) {
		t.Fatalf("recovered sample: %+v", v)
	}
	s.collector.Close()
	shutdownCtx, stopShutdown := context.WithTimeout(ctx, 3*time.Second)
	defer stopShutdown()
	if e = h.hub.Barrier(shutdownCtx); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow(`SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1`).Scan(&raw); e != nil || !strings.Contains(raw, `server_shutdown`) {
		t.Fatalf("missing shutdown event: %s %v", raw, e)
	}
}

// TestCollectorSyncFailureIsFailClosed 保留 B06 的全局失败边界：DB 整体不可读时
// Sync 仍返回 error，采集器清空全部运行态，并为已归档点位写入
// collector_sync_failed 终态样本（单连接/单点位错误不再走这条路径）。
func TestCollectorSyncFailureIsFailClosed(t *testing.T) {
	t.Setenv("MINISCADA_IOTDB_HOST", "")
	t.Setenv("MINISCADA_IOTDB_USER", "")
	t.Setenv("MINISCADA_IOTDB_PASSWORD", "")
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	id := "0123456789abcdef0123456789abcdef"
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c','sim','simulator',1,'{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,created_ms,updated_ms) VALUES(?,'c','a','a','a','{"kind":"constant","value":5}','float64',100,'all',0,0)`, id); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &server{db: db, collector: collector.New()}
	h, e := startHistory(ctx, s)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { s.collector.Close(); h.Close() }()
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatal(e)
	}
	// 先确认至少归档了一条 good 样本，DB 故障后的终态事件才有对照意义。
	deadline := time.Now().Add(3 * time.Second)
	var n int
	for time.Now().Before(deadline) {
		if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&n); e != nil {
			t.Fatal(e)
		}
		if n >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if n < 1 {
		t.Fatal("no sample archived before DB failure")
	}
	// 删 connections 表模拟 DB 整体不可读；先关外键检查，避免被 points 引用阻止。
	if _, e = db.Exec(`PRAGMA foreign_keys=OFF`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`DROP TABLE connections`); e != nil {
		t.Fatal(e)
	}
	if e = s.collector.Sync(ctx, db); e == nil {
		t.Fatal("DB 整体不可用时 Sync 必须返回 error")
	}
	if _, ok := s.collector.State("c"); ok {
		t.Fatal("DB 故障后仍残留连接运行态")
	}
	if v := s.collector.Latest([]string{id})[0]; v.Quality != "unknown" {
		t.Fatalf("DB 故障后最新值 = %+v, want unknown", v)
	}
	barrierCtx, stopBarrier := context.WithTimeout(ctx, 3*time.Second)
	defer stopBarrier()
	if e = h.hub.Barrier(barrierCtx); e != nil {
		t.Fatal(e)
	}
	var raw string
	if e = db.QueryRow(`SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1`).Scan(&raw); e != nil || !strings.Contains(raw, `collector_sync_failed`) || !strings.Contains(raw, `"quality":"bad"`) {
		t.Fatalf("missing fail-closed event: %s %v", raw, e)
	}
}
