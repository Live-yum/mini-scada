package historian

import (
	"context"
	"database/sql"
	"errors"
	_ "modernc.org/sqlite"
	"testing"
)

type sink struct {
	fail bool
	seen []Record
}

func (s *sink) Write(_ context.Context, r []Record) error {
	s.seen = append(s.seen, r...)
	if s.fail {
		return errors.New("offline")
	}
	return nil
}
func TestQueueSurvivesRestartAndReplaysOnce(t *testing.T) {
	path := t.TempDir() + "/outbox.db"
	open := func() *sql.DB {
		db, e := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
		if e != nil {
			t.Fatal(e)
		}
		db.SetMaxOpenConns(1)
		return db
	}
	db := open()
	_, e := db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`)
	if e != nil {
		t.Fatal(e)
	}
	q := Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}
	for i := 1; i <= 3; i++ {
		if e = q.Enqueue(context.Background(), Sample{PointID: "a", TimeMS: int64(i), ReceivedMS: int64(i), Value: float64(i), Quality: "good"}); e != nil {
			t.Fatal(e)
		}
	}
	// Simulate a process restart: the file keeps the queue, counters and rows.
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db = open()
	defer db.Close()
	if e = (Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}).Reconcile(context.Background()); e != nil {
		t.Fatal(e)
	}
	var rows int
	if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil || rows != 3 {
		t.Fatalf("rows after reopen: %d %v", rows, e)
	}
	s := &sink{}
	n, e := (Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}).Flush(context.Background(), s, 500)
	if e != nil || n != 3 || len(s.seen) != 3 {
		t.Fatalf("replay: n=%d seen=%d err=%v", n, len(s.seen), e)
	}
	for i, rec := range s.seen {
		if rec.Sample.TimeMS != int64(i+1) || rec.Sample.Value != float64(i+1) {
			t.Fatalf("replayed record %d: %#v", i, rec.Sample)
		}
	}
	if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil || rows != 0 {
		t.Fatalf("rows after replay: %d %v", rows, e)
	}
	var count, size int64
	if e = db.QueryRow(`SELECT (SELECT value FROM history_stats WHERE key='queue_rows'),(SELECT value FROM history_stats WHERE key='queue_bytes')`).Scan(&count, &size); e != nil || count != 0 || size != 0 {
		t.Fatalf("counters after replay: %d %d %v", count, size, e)
	}
}

func TestQueueRetainsUntilAcknowledged(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER)`)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`); e != nil {
		t.Fatal(e)
	}
	q := Queue{DB: db, MaxRows: 1, MaxBytes: 10000}
	ctx := context.Background()
	sample := Sample{PointID: "a", TimeMS: 1, ReceivedMS: 1, Value: 1, Quality: "good"}
	if e = q.Enqueue(ctx, sample); e != nil {
		t.Fatal(e)
	}
	var initialCount, initialBytes int64
	if e = db.QueryRow(`SELECT (SELECT value FROM history_stats WHERE key='queue_rows'),(SELECT value FROM history_stats WHERE key='queue_bytes')`).Scan(&initialCount, &initialBytes); e != nil || initialCount != 1 || initialBytes <= 0 {
		t.Fatalf("insert counters: %d %d %v", initialCount, initialBytes, e)
	}
	if _, e = db.Exec(`UPDATE history_stats SET value=99 WHERE key IN ('queue_rows','queue_bytes')`); e != nil {
		t.Fatal(e)
	}
	if e = q.Reconcile(ctx); e != nil {
		t.Fatal(e)
	}
	var recalculatedBytes int64
	if e = db.QueryRow(`SELECT value FROM history_stats WHERE key='queue_bytes'`).Scan(&recalculatedBytes); e != nil || recalculatedBytes != initialBytes {
		t.Fatalf("recalculate bytes: %d %v", recalculatedBytes, e)
	}
	if !errors.Is(q.Enqueue(ctx, sample), ErrFull) {
		t.Fatal("expected queue limit")
	}
	var drops int
	if e = db.QueryRow("SELECT value FROM history_stats WHERE key='dropped_full'").Scan(&drops); e != nil || drops != 1 {
		t.Fatalf("drop count: %d %v", drops, e)
	}
	s := &sink{fail: true}
	if _, e = q.Flush(ctx, s, 500); e == nil {
		t.Fatal("expected failure")
	}
	s.fail = false
	if n, e := q.Flush(ctx, s, 500); e != nil || n != 1 {
		t.Fatalf("replay: %d %v", n, e)
	}
	if n, e := q.Flush(ctx, s, 500); e != nil || n != 0 {
		t.Fatalf("empty: %d %v", n, e)
	}
	var count, bytes int64
	if e = db.QueryRow(`SELECT (SELECT value FROM history_stats WHERE key='queue_rows'),(SELECT value FROM history_stats WHERE key='queue_bytes')`).Scan(&count, &bytes); e != nil || count != 0 || bytes != 0 {
		t.Fatalf("counters after flush: %d %d %v", count, bytes, e)
	}
	if _, e = db.Exec(`UPDATE history_stats SET value=99 WHERE key IN ('queue_rows','queue_bytes')`); e != nil {
		t.Fatal(e)
	}
	if e = q.Reconcile(ctx); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow(`SELECT value FROM history_stats WHERE key='queue_rows'`).Scan(&count); e != nil || count != 0 {
		t.Fatalf("reconciliation: %d %v", count, e)
	}
}
