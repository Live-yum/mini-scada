package historian

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestFlushFailureStagesRetainQueue(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	q := Queue{DB: db, MaxRows: 2, MaxBytes: 10000}
	ctx := context.Background()
	if _, err = q.Flush(ctx, &sink{}, 10); !errors.Is(err, ErrQueueRead) {
		t.Fatalf("read stage: %v", err)
	}
	_, err = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.Enqueue(ctx, Sample{PointID: "a", TimeMS: 1, ReceivedMS: 1, Value: 1, Quality: "good"}); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Flush(ctx, &sink{fail: true}, 10); !errors.Is(err, ErrSinkWrite) {
		t.Fatalf("sink stage: %v", err)
	}
	if _, err = db.Exec(`CREATE TRIGGER reject_ack BEFORE DELETE ON history_outbox BEGIN SELECT RAISE(ABORT,'reject'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Flush(ctx, &sink{}, 10); !errors.Is(err, ErrQueueAck) {
		t.Fatalf("ack stage: %v", err)
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("queue changed: %d %v", count, err)
	}
}

type cancelSink struct{ entered chan struct{} }

func (s cancelSink) Write(ctx context.Context, _ []Record) error {
	close(s.entered)
	<-ctx.Done()
	return ctx.Err()
}
func TestWorkerShutdownDoesNotReportFailure(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY, sample_json TEXT, bytes INTEGER); INSERT INTO history_outbox VALUES(1,'{}',2)`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	entered, done := make(chan struct{}), make(chan error, 1)
	failures := make(chan struct{}, 1)
	go func() {
		done <- (Worker{Queue: Queue{DB: db}, Sink: cancelSink{entered}, BatchSize: 1, FlushInterval: time.Millisecond, MaxBackoff: time.Second, OnError: func(error) { failures <- struct{}{} }}).Run(ctx)
	}()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("shutdown: %v", err)
	}
	select {
	case <-failures:
		t.Fatal("shutdown reported as write failure")
	default:
	}
}
