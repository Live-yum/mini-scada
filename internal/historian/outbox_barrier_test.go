package historian

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

func openBarrierQueue(t *testing.T) (*sql.DB, Queue) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return db, Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}
}

func enqueueBarrierSample(t *testing.T, q Queue, stamp int64) {
	t.Helper()
	if err := q.Enqueue(context.Background(), Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "float64", TimeMS: stamp, ReceivedMS: stamp, Quality: "good", Value: 1.0}); err != nil {
		t.Fatal(err)
	}
}

// barrierTestSink records the order of the write window and exposes the queue
// state observed inside the release callback: the release callback runs after
// the acknowledgement transaction, so it proves the window spanned both the
// write and the delete without a swap being able to interleave.
type barrierTestSink struct {
	db       *sql.DB
	mu       sync.Mutex
	events   []string
	beginErr error
	writeErr error
	rowsSeen int
}

func (s *barrierTestSink) record(event string) {
	s.mu.Lock()
	s.events = append(s.events, event)
	s.mu.Unlock()
}

func (s *barrierTestSink) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.events...)
}

func (s *barrierTestSink) BeginBatch(context.Context) (Sink, func(), error) {
	if s.beginErr != nil {
		return nil, nil, s.beginErr
	}
	s.record("begin")
	return barrierRecordSink{parent: s}, func() {
		var n int
		_ = s.db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&n)
		s.mu.Lock()
		s.rowsSeen = n
		s.mu.Unlock()
		s.record("end")
	}, nil
}

// Write on the raw sink must never be used once the flush opened a batch window:
// the batch must be written through the window sink returned by BeginBatch.
func (s *barrierTestSink) Write(context.Context, []Record) error {
	s.record("direct-write")
	return errors.New("direct sink write must not be used while a batch window is available")
}

type barrierRecordSink struct{ parent *barrierTestSink }

func (s barrierRecordSink) Write(ctx context.Context, records []Record) error {
	s.parent.record("write")
	if s.parent.writeErr != nil {
		return s.parent.writeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func TestOutboxFlushHoldsBatchWindowAcrossWriteAndAck(t *testing.T) {
	db, q := openBarrierQueue(t)
	enqueueBarrierSample(t, q, 1)
	enqueueBarrierSample(t, q, 2)
	sink := &barrierTestSink{db: db}
	n, err := q.Flush(context.Background(), sink, 10)
	if err != nil || n != 2 {
		t.Fatalf("flush: n=%d err=%v", n, err)
	}
	events := sink.snapshot()
	if len(events) != 3 || events[0] != "begin" || events[1] != "write" || events[2] != "end" {
		t.Fatalf("batch window: %v", events)
	}
	if sink.rowsSeen != 0 {
		t.Fatalf("release ran while rows were still queued: %d", sink.rowsSeen)
	}
	var rows int
	if err := db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows after acknowledged flush: %d %v", rows, err)
	}
}

func TestOutboxFlushBeginBatchErrorKeepsRows(t *testing.T) {
	db, q := openBarrierQueue(t)
	enqueueBarrierSample(t, q, 1)
	sink := &barrierTestSink{db: db, beginErr: errors.New("no store generation available")}
	if _, err := q.Flush(context.Background(), sink, 10); err == nil || !errors.Is(err, ErrSinkWrite) {
		t.Fatalf("flush error: %v", err)
	}
	events := sink.snapshot()
	if len(events) != 0 {
		t.Fatalf("no write should start when the window cannot be opened: %v", events)
	}
	var rows int
	if err := db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("rows after refused window: %d %v", rows, err)
	}
}

func TestOutboxFlushWriteErrorEndsWindowWithoutAck(t *testing.T) {
	db, q := openBarrierQueue(t)
	enqueueBarrierSample(t, q, 1)
	sink := &barrierTestSink{db: db, writeErr: errors.New("store write failed")}
	if _, err := q.Flush(context.Background(), sink, 10); err == nil || !errors.Is(err, ErrSinkWrite) {
		t.Fatalf("flush error: %v", err)
	}
	events := sink.snapshot()
	if len(events) != 3 || events[0] != "begin" || events[1] != "write" || events[2] != "end" {
		t.Fatalf("batch window on failure: %v", events)
	}
	if sink.rowsSeen != 1 {
		t.Fatalf("rows seen inside release after failed write: %d, want 1 retained", sink.rowsSeen)
	}
	var rows int
	if err := db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("rows after failed write: %d %v", rows, err)
	}
}
