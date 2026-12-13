package collector

// 本文件补 B01 正式回归（方案 6.2）：Sync 在 m.mu 之外删除 connState 会与
// State/States/Latest 的加锁读取形成数据竞争。
//
//  1. TestSyncConnStateRaceFree：内存 SQLite + 1 连接 2 点，400 轮"禁用→启用"
//     并并发调用 State/States/Latest。未补丁时 -race 必现 DATA RACE；补丁把
//     delete(m.connState,id) 移入 Sync 第一段 m.mu 内后通过。
//  2. TestOldGenerationCannotResurrectState：停 worker 后用旧 generation 调
//     publish，不得复活连接状态或写回旧值；重新启用后旧 generation 仍然无效。

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"
)

// syncRaceDB 在 connectionTestDB 的内存 SQLite 夹具上补第二个点位，满足
// "1 个连接 2 个点位"的并发启停场景。不断言 sample 值的具体内容，只用于
// 让每个 worker 同时持有两个点，放大启停期间的状态读写窗口。
func syncRaceDB(t *testing.T, name string) *sql.DB {
	t.Helper()
	db := connectionTestDB(t, name)
	if _, e := db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,history_ms,created_ms,updated_ms) VALUES('p2','c','P2','Point2','sim:2','{"kind":"constant","value":2.5}','float64',100,'off',1000,0,0)`); e != nil {
		t.Fatal(e)
	}
	return db
}

// TestSyncConnStateRaceFree 覆盖 B01：并发启停时必须没有数据竞争。
// 读协程只走公开读接口，写入全部发生在 Sync 内，因此 -race 报出的竞争点
// 必然属于连接状态/最新值缓存，而不是测试代码。
func TestSyncConnStateRaceFree(t *testing.T) {
	db := syncRaceDB(t, "sync-race")
	defer db.Close()
	m := New()
	defer m.Close()

	// 先正常启用一轮，确认 worker 真实采集到样本，避免只测到空转启停。
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	waitForSample(t, m, "p")

	// 读协程持续读取连接状态和最新值：缺陷实现里 delete(m.connState,id) 在
	// m.mu 之外执行，这里的加锁读取与之无序，-race 会报 DATA RACE。
	stop := make(chan struct{})
	var stopOnce sync.Once
	var readers sync.WaitGroup
	stopReaders := func() {
		stopOnce.Do(func() { close(stop) })
		readers.Wait()
	}
	defer stopReaders()
	for i := 0; i < 4; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				m.State("c")
				m.States()
				m.Latest([]string{"p", "p2"})
			}
		}()
	}

	const rounds = 400
	for i := 0; i < rounds; i++ {
		if _, e := db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
			t.Fatal(e)
		}
		if e := m.Sync(context.Background(), db); e != nil {
			t.Fatal(e)
		}
		if _, e := db.Exec(`UPDATE connections SET enabled=1 WHERE id='c'`); e != nil {
			t.Fatal(e)
		}
		if e := m.Sync(context.Background(), db); e != nil {
			t.Fatal(e)
		}
	}

	// 轮次结束后再收敛到确定状态：禁用后 State 无记录，重新启用后恢复
	// connected，证明竞态修复没有改变对外语义。
	if _, e := db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if _, ok := m.State("c"); ok {
		t.Fatal("disabled connection still reports a runtime state")
	}
	if _, e := db.Exec(`UPDATE connections SET enabled=1 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	waitForSample(t, m, "p")
	if state, ok := m.State("c"); !ok || state != "connected" {
		t.Fatalf("re-enabled state = %q,%v, want connected", state, ok)
	}
}

// TestOldGenerationCannotResurrectState 覆盖 B01 的旧 generation 语义：Sync
// 停掉 worker 后连接状态已失效，任何迟到的旧 generation publish 都不得复活
// 状态或写回旧值；重新启用产生新 generation 后，旧 generation 仍然无效。
func TestOldGenerationCannotResurrectState(t *testing.T) {
	db := syncRaceDB(t, "old-generation")
	defer db.Close()
	m := New()
	defer m.Close()
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	waitForSample(t, m, "p")
	m.mu.Lock()
	oldGeneration := m.workers["c"].generation
	m.mu.Unlock()

	// 禁用连接后再 Sync：worker 停止，connState 与 latest 一并失效。
	if _, e := db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if _, ok := m.State("c"); ok {
		t.Fatal("stopped connection still reports a runtime state")
	}
	m.publish("c", oldGeneration, "p", "simulator", modbusSample(9.5, time.Now()), "good", nil)
	if _, ok := m.State("c"); ok {
		t.Fatal("old generation resurrected the connection state")
	}
	for _, id := range []string{"p", "p2"} {
		if v := m.Latest([]string{id})[0]; v.Quality != "unknown" || v.Value != nil {
			t.Fatalf("old generation wrote %s: %+v", id, v)
		}
	}

	// 重新启用后 worker 拿到更大的 generation，旧 generation 仍必须被拒绝。
	if _, e := db.Exec(`UPDATE connections SET enabled=1 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	waitForSample(t, m, "p")
	state, ok := m.State("c")
	if !ok || state != "connected" {
		t.Fatalf("re-enabled state = %q,%v, want connected", state, ok)
	}
	m.publish("c", oldGeneration, "p", "simulator", modbusSample(9.5, time.Now()), "good", nil)
	if v := m.Latest([]string{"p"})[0]; v.Value == 9.5 {
		t.Fatalf("old generation overwrote the re-enabled value: %+v", v)
	}
	if state, ok := m.State("c"); !ok || state != "connected" {
		t.Fatalf("old generation changed the runtime state: %q,%v", state, ok)
	}
}
