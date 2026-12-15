package historian

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openFaultQueue(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`); e != nil {
		t.Fatal(e)
	}
	return db
}

// unknownResultSink writes through to the real store and then reports failure,
// modelling a crash or timeout between the IoTDB insert and the SQLite ack.
type unknownResultSink struct {
	store    *IoTDB
	firstErr bool
}

func (s *unknownResultSink) Write(ctx context.Context, records []Record) error {
	if e := s.store.Write(ctx, records); e != nil {
		return e
	}
	if s.firstErr {
		s.firstErr = false
		return fmt.Errorf("write result unknown")
	}
	return nil
}

// TestIoTDBUnknownResultRetryIsIdempotent proves that an insert whose
// acknowledgement is lost is retried with the same point/time keys and leaves
// exactly one row per key: no sample is lost and no duplicate row appears.
func TestIoTDBUnknownResultRetryIsIdempotent(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	store, e := NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 2, TimeoutMS: 5000})
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	ctx := context.Background()
	if e = store.Health(ctx); e != nil {
		t.Fatalf("health: %v", e)
	}
	id := fmt.Sprintf("%032x", time.Now().UnixNano())
	stamp := time.Now().Add(-time.Minute).UnixMilli()
	db := openFaultQueue(t, filepath.Join(t.TempDir(), "unknown.db"))
	defer db.Close()
	q := Queue{DB: db, MaxRows: 1000, MaxBytes: 1 << 20}
	for i := 0; i < 5; i++ {
		if e = q.Enqueue(ctx, Sample{PointID: id, Type: "float64", TimeMS: stamp + int64(i), ReceivedMS: stamp + int64(i), Quality: "good", Value: float64(i)}); e != nil {
			t.Fatal(e)
		}
	}
	sink := &unknownResultSink{store: store, firstErr: true}
	if _, e = q.Flush(ctx, sink, 500); e == nil {
		t.Fatal("unknown-result batch was acknowledged")
	}
	var rows int
	if e = db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&rows); e != nil || rows != 5 {
		t.Fatalf("rows after unknown result: %d %v", rows, e)
	}
	// The retry writes the same keys again; IoTDB must converge on one row per
	// timestamp with the same value.
	if n, e := q.Flush(ctx, sink, 500); e != nil || n != 5 {
		t.Fatalf("retry: n=%d err=%v", n, e)
	}
	if e = db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&rows); e != nil || rows != 0 {
		t.Fatalf("rows after retry: %d %v", rows, e)
	}
	got, truncated, e := store.Query(ctx, id, "float64", stamp, stamp+10, 100)
	if e != nil || truncated || len(got) != 5 {
		t.Fatalf("query after retry: len=%d truncated=%v err=%v", len(got), truncated, e)
	}
	for i, sample := range got {
		if sample.Quality != "good" || sample.Value != float64(i) {
			t.Fatalf("sample %d: %#v", i, sample)
		}
	}
}

func waitLoopbackIoTDBWritable(port string) error {
	// After restart, Health can succeed before schema regions accept writes.
	// Retry one independent point/time key, never the queued replay itself.
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	now := time.Now()
	probe := Sample{PointID: fmt.Sprintf("%032x", now.UnixNano()), Type: "float64", TimeMS: now.UnixMilli(), ReceivedMS: now.UnixMilli(), Quality: "good", Value: float64(1)}
	for {
		d, e := NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 1, TimeoutMS: 1000})
		if e == nil {
			if e = d.Health(ctx); e == nil {
				e = d.Write(ctx, []Record{{Sample: probe}})
			}
			d.Close()
		}
		if e == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("IoTDB did not become writable after restart: %w", e)
		case <-time.After(2 * time.Second):
		}
	}
}

// The readiness write is independent from the replay assertions. A mere
// TCP connection or successful health check need not mean writable regions.
func TestIoTDBLoopbackReady(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	if err := waitLoopbackIoTDBWritable(port); err != nil {
		t.Fatal(err)
	}
}

// TestIoTDBContainerStopRestoreDuringWrites stops an isolated IoTDB container
// while records are queued, proves the queue retains them on failure, restarts
// the container, and proves the replay lands exactly once. It requires
// MINISCADA_TEST_IOTDB_PORT and MINISCADA_TEST_IOTDB_CONTAINER naming a
// disposable container; it never touches project data.
func TestIoTDBContainerStopRestoreDuringWrites(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	container := os.Getenv("MINISCADA_TEST_IOTDB_CONTAINER")
	if port == "" || container == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT and MINISCADA_TEST_IOTDB_CONTAINER not set")
	}
	docker := func(args ...string) error {
		cmd := exec.Command("docker", args...)
		var out strings.Builder
		cmd.Stdout = &out
		cmd.Stderr = &out
		if e := cmd.Run(); e != nil {
			return fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), e, out.String())
		}
		return nil
	}
	ctx := context.Background()
	store, e := NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 2, TimeoutMS: 3000})
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Health(ctx); e != nil {
		store.Close()
		t.Fatalf("initial health: %v", e)
	}
	id := fmt.Sprintf("%032x", time.Now().UnixNano())
	stamp := time.Now().Add(-time.Minute).UnixMilli()
	db := openFaultQueue(t, filepath.Join(t.TempDir(), "container.db"))
	defer db.Close()
	q := Queue{DB: db, MaxRows: 1000, MaxBytes: 1 << 20}
	for i := 0; i < 6; i++ {
		if e = q.Enqueue(ctx, Sample{PointID: id, Type: "float64", TimeMS: stamp + int64(i), ReceivedMS: stamp + int64(i), Quality: "good", Value: float64(100 + i)}); e != nil {
			t.Fatal(e)
		}
	}
	// Stop the database while the batch is still unacknowledged.
	if e = docker("stop", container); e != nil {
		store.Close()
		t.Fatal(e)
	}
	if _, e = q.Flush(ctx, store, 500); e == nil {
		docker("start", container)
		store.Close()
		t.Fatal("flush to a stopped container unexpectedly succeeded")
	}
	var rows int
	if e = db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&rows); e != nil || rows != 6 {
		docker("start", container)
		store.Close()
		t.Fatalf("rows while stopped: %d %v", rows, e)
	}
	// Restore the database and replay the retained batch exactly once.
	if e = docker("start", container); e != nil {
		store.Close()
		t.Fatal(e)
	}
	if e = waitLoopbackIoTDBWritable(port); e != nil {
		store.Close()
		t.Fatal(e)
	}
	store.Close()
	store, e = NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 2, TimeoutMS: 5000})
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if n, e := q.Flush(ctx, store, 500); e != nil || n != 6 {
		t.Fatalf("replay after restore: n=%d err=%v", n, e)
	}
	if e = db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&rows); e != nil || rows != 0 {
		t.Fatalf("rows after replay: %d %v", rows, e)
	}
	got, truncated, e := store.Query(ctx, id, "float64", stamp, stamp+10, 100)
	if e != nil || truncated || len(got) != 6 {
		t.Fatalf("query after restore: len=%d truncated=%v err=%v", len(got), truncated, e)
	}
	for i, sample := range got {
		if sample.TimeMS != stamp+int64(i) || sample.Quality != "good" || sample.Value != float64(100+i) {
			t.Fatalf("sample %d: %#v", i, sample)
		}
	}
	// Counters must be reconciled to zero and the oldest-queued timestamp gone.
	var count, size int64
	if e = db.QueryRow(`SELECT (SELECT value FROM history_stats WHERE key='queue_rows'),(SELECT value FROM history_stats WHERE key='queue_bytes')`).Scan(&count, &size); e != nil || count != 0 || size != 0 {
		t.Fatalf("counters after replay: %d %d %v", count, size, e)
	}
}
