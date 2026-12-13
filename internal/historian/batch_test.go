package historian

import (
	"context"
	"database/sql"
	"errors"
	_ "modernc.org/sqlite"
	"path/filepath"
	"testing"
	"time"
)

func batchDB(t *testing.T) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "batch.db"))
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`)
	if e != nil {
		t.Fatal(e)
	}
	return db
}
func requestSample(id, quality string, ms int64) SampleRequest {
	return SampleRequest{Sample: Sample{PointID: id, Type: "float64", TimeMS: ms, ReceivedMS: ms, Quality: quality, Value: 1.0}, Policy: Policy{Mode: "interval", IntervalMS: 1000}}
}
func TestBatchCapacityAndState(t *testing.T) {
	db := batchDB(t)
	defer db.Close()
	id := "0123456789abcdef0123456789abcdef"
	s := Sampler{Queue: Queue{DB: db, MaxRows: 1, MaxBytes: 10000}}
	a := requestSample(id, "good", 1000)
	b := requestSample(id, "bad", 1100)
	b.Sample.Value = nil
	c := requestSample(id, "good", 1200)
	results, e := s.AcceptBatch(context.Background(), []SampleRequest{a, b, c})
	if e != nil {
		t.Fatal(e)
	}
	if !results[0].Accepted || !errors.Is(results[1].Err, ErrFull) || results[2].Accepted || results[2].Err != nil {
		t.Fatalf("results=%+v", results)
	}
	var drops, count int
	if e = db.QueryRow(`SELECT (SELECT value FROM history_stats WHERE key='dropped_full'),(SELECT count(*) FROM history_outbox)`).Scan(&drops, &count); e != nil || drops != 1 || count != 1 {
		t.Fatalf("stats %d %d %v", drops, count, e)
	}
}
func TestBatchRollbackDoesNotAdvanceState(t *testing.T) {
	db := batchDB(t)
	defer db.Close()
	id := "0123456789abcdef0123456789abcdef"
	id2 := "1123456789abcdef0123456789abcdef"
	_, e := db.Exec(`CREATE TRIGGER fail_second BEFORE INSERT ON history_outbox WHEN NEW.point_id='1123456789abcdef0123456789abcdef' BEGIN SELECT RAISE(ABORT,'fail'); END`)
	if e != nil {
		t.Fatal(e)
	}
	s := Sampler{Queue: Queue{DB: db, MaxRows: 10, MaxBytes: 10000}}
	a, b := requestSample(id, "good", 1000), requestSample(id2, "good", 1000)
	if _, e = s.AcceptBatch(context.Background(), []SampleRequest{a, b}); e == nil {
		t.Fatal("expected rollback")
	}
	var count int
	if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&count); e != nil || count != 0 {
		t.Fatalf("rollback %d %v", count, e)
	}
	if _, e = db.Exec("DROP TRIGGER fail_second"); e != nil {
		t.Fatal(e)
	}
	r, e := s.AcceptBatch(context.Background(), []SampleRequest{a, b})
	if e != nil || !r[0].Accepted || !r[1].Accepted {
		t.Fatalf("retry %+v %v", r, e)
	}
}
func TestBatchBarrierCommitsAll(t *testing.T) {
	db := batchDB(t)
	defer db.Close()
	id := "0123456789abcdef0123456789abcdef"
	s := &Sampler{Queue: Queue{DB: db, MaxRows: 1000, MaxBytes: 1000000}}
	h, e := NewEventHub(s, db, 1000, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.Install("c", 1, map[string]Policy{id: {Mode: "all", IntervalMS: 1}}); e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= 300; i++ {
		ms := int64(1000 + i)
		if !h.Publish(Event{ConnectionID: "c", Generation: 1, Sequence: uint64(i), Sample: Sample{PointID: id, Type: "float64", TimeMS: ms, ReceivedMS: ms, Value: 1.0, Quality: "good"}}) {
			t.Fatal("unexpected overflow")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = h.Run(ctx) }()
	wait, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if e = h.Barrier(wait); e != nil {
		t.Fatal(e)
	}
	var count int
	if e = db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&count); e != nil || count != 300 {
		t.Fatalf("barrier %d %v", count, e)
	}
	cancel()
	<-done
}
