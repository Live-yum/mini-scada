package historian

import (
	"context"
	"database/sql"
	"errors"
	_ "modernc.org/sqlite"
	"sync"
	"testing"
	"time"
)

type recoveringSink struct {
	mu       sync.Mutex
	calls    int
	received []Record
}

func (s *recoveringSink) Write(_ context.Context, r []Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.calls < 3 {
		return errors.New("offline")
	}
	s.received = append(s.received, r...)
	return nil
}
func TestRecoveryAndSampling(t *testing.T) {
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
	q := Queue{DB: db, MaxRows: 20, MaxBytes: 10000}
	sampler := Sampler{Queue: q}
	policy := Policy{Mode: "interval", IntervalMS: 1000}
	sample := Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "float64", TimeMS: 1, ReceivedMS: 1000, Value: 1.0, Quality: "good"}
	ctx := context.Background()
	if ok, e := sampler.Accept(ctx, sample, policy); e != nil || !ok {
		t.Fatal(ok, e)
	}
	sample.ReceivedMS = 1500
	if ok, e := sampler.Accept(ctx, sample, policy); e != nil || ok {
		t.Fatal(ok, e)
	}
	sample.Quality = "bad"
	sample.Value = nil
	if ok, e := sampler.Accept(ctx, sample, policy); e != nil || !ok {
		t.Fatal(ok, e)
	}
	sink := &recoveringSink{}
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- (Worker{Queue: q, Sink: sink, BatchSize: 10, FlushInterval: time.Millisecond, MaxBackoff: 4 * time.Millisecond}).Run(run)
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		n := len(sink.received)
		sink.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.calls < 3 || len(sink.received) != 2 || sink.received[0].ID >= sink.received[1].ID {
		t.Fatalf("recovery calls=%d records=%v", sink.calls, sink.received)
	}
}
