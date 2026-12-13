package historian

import (
	"context"
	"database/sql"
	_ "modernc.org/sqlite"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type eventRecorder struct {
	mu      sync.Mutex
	samples []Sample
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *eventRecorder) Accept(_ context.Context, s Sample, _ Policy) (bool, error) {
	if r.entered != nil {
		r.once.Do(func() { close(r.entered); <-r.release })
	}
	r.mu.Lock()
	r.samples = append(r.samples, s)
	r.mu.Unlock()
	return true, nil
}
func openMetrics(t *testing.T, file string) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", file)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`CREATE TABLE IF NOT EXISTS history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`); e != nil {
		t.Fatal(e)
	}
	return db
}
func TestEventHubHighFrequencyAndGenerations(t *testing.T) {
	db := openMetrics(t, filepath.Join(t.TempDir(), "q.db"))
	defer db.Close()
	r := &eventRecorder{}
	hub, e := NewEventHub(r, db, 200, nil)
	if e != nil {
		t.Fatal(e)
	}
	policy := map[string]Policy{"p": {Mode: "all", IntervalMS: 1000}}
	if e = hub.Install("c", 1, policy); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = hub.Run(ctx) }()
	for i := 1; i <= 100; i++ {
		if !hub.Publish(Event{ConnectionID: "c", Generation: 1, Sequence: uint64(i), Sample: Sample{PointID: "p", TimeMS: int64(i)}}) {
			t.Fatal("event dropped")
		}
	}
	wait, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if e = hub.Barrier(wait); e != nil {
		t.Fatal(e)
	}
	r.mu.Lock()
	if len(r.samples) != 100 {
		t.Fatalf("fast samples: %d", len(r.samples))
	}
	r.mu.Unlock()
	if e = hub.Install("c", 2, policy); e != nil {
		t.Fatal(e)
	}
	if hub.Publish(Event{ConnectionID: "c", Generation: 1, Sequence: 101, Sample: Sample{PointID: "p"}}) {
		t.Fatal("stale generation accepted")
	}
	if !hub.Publish(Event{ConnectionID: "c", Generation: 2, Sequence: 1, Sample: Sample{PointID: "p", Quality: "bad"}}) {
		t.Fatal("terminal event rejected")
	}
	if e = hub.Barrier(wait); e != nil {
		t.Fatal(e)
	}
	r.mu.Lock()
	last := r.samples[len(r.samples)-1]
	r.mu.Unlock()
	if last.Quality != "bad" {
		t.Fatalf("terminal quality %v", last.Quality)
	}
	cancel()
	<-done
}
func TestEventOverflowAndMetricsSurviveRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "q.db")
	db := openMetrics(t, file)
	r := &eventRecorder{entered: make(chan struct{}), release: make(chan struct{})}
	hub, _ := NewEventHub(r, db, 1, nil)
	_ = hub.Install("c", 1, map[string]Policy{"p": {Mode: "all", IntervalMS: 1}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = hub.Run(ctx) }()
	event := Event{ConnectionID: "c", Generation: 1, Sequence: 1, Sample: Sample{PointID: "p"}}
	if !hub.Publish(event) {
		t.Fatal("first rejected")
	}
	<-r.entered
	event.Sequence = 2
	if !hub.Publish(event) {
		t.Fatal("second rejected")
	}
	event.Sequence = 3
	if hub.Publish(event) {
		t.Fatal("overflow accepted")
	}
	close(r.release)
	wait, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if e := hub.Barrier(wait); e != nil {
		t.Fatal(e)
	}
	if e := hub.FlushMetrics(wait); e != nil {
		t.Fatal(e)
	}
	cancel()
	<-done
	db.Close()
	db = openMetrics(t, file)
	defer db.Close()
	var count int
	if e := db.QueryRow(`SELECT value FROM history_stats WHERE key='event_queue_overflow'`).Scan(&count); e != nil || count != 1 {
		t.Fatalf("overflow: %d %v", count, e)
	}
}
