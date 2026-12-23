package historian

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// partialSink writes every record it receives and then fails the batch, which
// models a sink whose acknowledgement is unknown: some data may have landed but
// the caller cannot confirm it. The queue must keep the whole batch.
type partialSink struct {
	seen     []Record
	attempts int
	failFor  int
}

func (s *partialSink) Write(_ context.Context, records []Record) error {
	s.attempts++
	s.seen = append(s.seen, records...)
	if s.attempts <= s.failFor {
		return errors.New("write result unknown")
	}
	return nil
}

func faultTestDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "outbox.db")
	db, e := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`); e != nil {
		t.Fatal(e)
	}
	return db
}

// TestQueueRetainsWholeBatchOnPartialWrite proves a batch whose sink reports an
// unknown result is never partially acknowledged: every record is retried and
// the retry succeeds, so no sample is lost.
func TestQueueRetainsWholeBatchOnPartialWrite(t *testing.T) {
	db := faultTestDB(t)
	q := Queue{DB: db, MaxRows: 1000, MaxBytes: 1 << 20}
	ctx := context.Background()
	for i := 1; i <= 5; i++ {
		if e := q.Enqueue(ctx, Sample{PointID: "a", TimeMS: int64(i), ReceivedMS: int64(i), Value: float64(i), Quality: "good"}); e != nil {
			t.Fatal(e)
		}
	}
	sink := &partialSink{failFor: 1}
	if _, e := q.Flush(ctx, sink, 500); e == nil {
		t.Fatal("unknown-result batch was acknowledged")
	}
	var rows int
	if e := db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil || rows != 5 {
		t.Fatalf("rows after unknown result: %d %v", rows, e)
	}
	// The retry must succeed and clear the queue exactly once.
	if n, e := q.Flush(ctx, sink, 500); e != nil || n != 5 {
		t.Fatalf("retry: n=%d err=%v", n, e)
	}
	if e := db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil || rows != 0 {
		t.Fatalf("rows after retry: %d %v", rows, e)
	}
	var count, size int64
	if e := db.QueryRow(`SELECT (SELECT value FROM history_stats WHERE key='queue_rows'),(SELECT value FROM history_stats WHERE key='queue_bytes')`).Scan(&count, &size); e != nil || count != 0 || size != 0 {
		t.Fatalf("counters after retry: %d %d %v", count, size, e)
	}
	// The retry re-sent the same records (same point/time keys), which is what
	// makes an idempotent sink converge on one value per key.
	if len(sink.seen) != 10 {
		t.Fatalf("sink saw %d records across attempts, want 10", len(sink.seen))
	}
}

// TestQueueByteBoundaryRejectsOverflowOnly proves the byte ceiling is exact: a
// record that fits is accepted and one that would cross the ceiling is rejected
// and counted.
func TestQueueByteBoundaryRejectsOverflowOnly(t *testing.T) {
	db := faultTestDB(t)
	ctx := context.Background()
	base := Sample{PointID: "a", TimeMS: 1, ReceivedMS: 1, Value: 1.0, Quality: "good"}
	// Measure one record then set the byte ceiling to exactly one record.
	probe := Queue{DB: db, MaxRows: 1000, MaxBytes: 1 << 20}
	if e := probe.Enqueue(ctx, base); e != nil {
		t.Fatal(e)
	}
	var one int64
	if e := db.QueryRow(`SELECT value FROM history_stats WHERE key='queue_bytes'`).Scan(&one); e != nil || one <= 0 {
		t.Fatalf("record bytes: %d %v", one, e)
	}
	q := Queue{DB: db, MaxRows: 1000, MaxBytes: one}
	if !errors.Is(q.Enqueue(ctx, base), ErrFull) {
		t.Fatal("record crossing the byte ceiling was accepted")
	}
	var drops int
	if e := db.QueryRow(`SELECT value FROM history_stats WHERE key='dropped_full'`).Scan(&drops); e != nil || drops != 1 {
		t.Fatalf("drop count: %d %v", drops, e)
	}
}

// TestKillRestartPreservesPersistedSamples hard-kills a child process while it
// holds unacknowledged samples, then confirms the file queue still has them and
// replays them once. This is the process-crash RPO evidence for the persisted
// window; samples still in the in-memory event queue are not covered.
func TestKillRestartPreservesPersistedSamples(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a child process")
	}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "kill.db")
	ready := filepath.Join(dir, "ready")
	cmd := exec.Command(os.Args[0], "-test.run=TestC2ChildEnqueueAndHang", "-test.timeout=60s")
	cmd.Env = append(os.Environ(), "C2_CHILD_DB="+dbPath, "C2_CHILD_READY="+ready)
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	started := false
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, e := os.Stat(ready); e == nil {
			started = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !started {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("child did not enqueue its samples")
	}
	// Hard kill: no deferred flush, no graceful SQLite close.
	if e := cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	_ = cmd.Wait()

	db, e := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	q := Queue{DB: db, MaxRows: 1000, MaxBytes: 1 << 20}
	if e = q.Reconcile(context.Background()); e != nil {
		t.Fatal(e)
	}
	var rows int
	if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil || rows != 4 {
		t.Fatalf("rows after kill: %d %v", rows, e)
	}
	sink := &sink{}
	if n, e := q.Flush(context.Background(), sink, 500); e != nil || n != 4 {
		t.Fatalf("replay after kill: n=%d err=%v", n, e)
	}
	if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil || rows != 0 {
		t.Fatalf("rows after replay: %d %v", rows, e)
	}
	for i, rec := range sink.seen {
		if rec.Sample.Value != float64(i+1) {
			t.Fatalf("replayed %d: %#v", i, rec.Sample)
		}
	}
}

// TestC2ChildEnqueueAndHang is the child half of the kill test. It writes four
// samples into a file queue, signals readiness, and then blocks until killed.
func TestC2ChildEnqueueAndHang(t *testing.T) {
	dbPath := os.Getenv("C2_CHILD_DB")
	if dbPath == "" {
		t.Skip("child helper")
	}
	db, e := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`); e != nil {
		t.Fatal(e)
	}
	q := Queue{DB: db, MaxRows: 1000, MaxBytes: 1 << 20}
	for i := 1; i <= 4; i++ {
		if e = q.Enqueue(context.Background(), Sample{PointID: "b", TimeMS: int64(i), ReceivedMS: int64(i), Value: float64(i), Quality: "good"}); e != nil {
			t.Fatal(e)
		}
	}
	if e = os.WriteFile(os.Getenv("C2_CHILD_READY"), []byte("ok"), 0o600); e != nil {
		t.Fatal(e)
	}
	select {}
}

type interruptedDrain struct {
	times  []time.Time
	cancel context.CancelFunc
}

func (s *interruptedDrain) Write(_ context.Context, _ []Record) error {
	s.times = append(s.times, time.Now())
	switch len(s.times) {
	case 2:
		return errors.New("offline again")
	case 3:
		s.cancel()
	}
	return nil
}

func TestBackoffAfterDrain(t *testing.T) {
	q := Queue{DB: faultTestDB(t), MaxRows: 1000, MaxBytes: 1 << 20}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for i := int64(1); i <= 2; i++ {
		if err := q.Enqueue(ctx, Sample{PointID: "a", TimeMS: i, ReceivedMS: i, Value: float64(i), Quality: "good"}); err != nil {
			t.Fatal(err)
		}
	}
	s := &interruptedDrain{cancel: cancel}
	w := Worker{Queue: q, Sink: s, BatchSize: 1, FlushInterval: 50 * time.Millisecond, MaxBackoff: time.Second}
	if err := w.Run(ctx); !errors.Is(err, context.Canceled) || len(s.times) != 3 {
		t.Fatalf("attempts=%d err=%v", len(s.times), err)
	}
	if elapsed := s.times[2].Sub(s.times[1]); elapsed < 90*time.Millisecond {
		t.Fatalf("retry too early: %v", elapsed)
	}
}
