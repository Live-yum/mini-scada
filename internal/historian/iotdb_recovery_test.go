package historian

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// TestOutboxReplaysAfterIoTDBRecovery queues samples while the configured
// endpoint is unreachable, restarts the process view of the SQLite queue, then
// replays against a real isolated IoTDB. It needs MINISCADA_TEST_IOTDB_PORT.
func TestOutboxReplaysAfterIoTDBRecovery(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	path := filepath.Join(t.TempDir(), "queue.db")
	open := func() *sql.DB {
		db, e := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
		if e != nil {
			t.Fatal(e)
		}
		db.SetMaxOpenConns(1)
		return db
	}
	db := open()
	if _, e := db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	id := fmt.Sprintf("%032x", time.Now().UnixNano())
	stamp := time.Now().Add(-time.Minute).UnixMilli()
	q := Queue{DB: db, MaxRows: 1000, MaxBytes: 1 << 20}
	for i := 0; i < 5; i++ {
		if e := q.Enqueue(ctx, Sample{PointID: id, Type: "float64", TimeMS: stamp + int64(i), ReceivedMS: stamp + int64(i), Quality: "good", Value: float64(i)}); e != nil {
			t.Fatal(e)
		}
	}

	// The endpoint is closed: the worker must fail without deleting rows.
	down, e := NewIoTDB(Config{Host: "127.0.0.1", Port: "65534", Username: "root", Password: "root", PoolSize: 1, TimeoutMS: 300})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = q.Flush(ctx, down, 500); e == nil {
		t.Fatal("flush to a closed endpoint unexpectedly succeeded")
	}
	down.Close()
	var rows int
	if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil || rows != 5 {
		t.Fatalf("rows after failed flush: %d %v", rows, e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}

	// Restart: reopen the same file, reconcile counters and replay to the
	// recovered database. The whole batch must land once.
	db = open()
	defer db.Close()
	q = Queue{DB: db, MaxRows: 1000, MaxBytes: 1 << 20}
	if e = q.Reconcile(ctx); e != nil {
		t.Fatal(e)
	}
	store, e := NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 2, TimeoutMS: 5000})
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	n, e := q.Flush(ctx, store, 500)
	if e != nil || n != 5 {
		t.Fatalf("replay: n=%d err=%v", n, e)
	}
	if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil || rows != 0 {
		t.Fatalf("rows after replay: %d %v", rows, e)
	}
	if n, e = q.Flush(ctx, store, 500); e != nil || n != 0 {
		t.Fatalf("second replay: n=%d err=%v", n, e)
	}
	got, truncated, e := store.Query(ctx, id, "float64", stamp, stamp+10, 100)
	if e != nil || truncated || len(got) != 5 {
		t.Fatalf("query after replay: %#v truncated=%v err=%v", got, truncated, e)
	}
	for i, sample := range got {
		if sample.Quality != "good" || sample.Value != float64(i) {
			t.Fatalf("sample %d: %#v", i, sample)
		}
	}
}
