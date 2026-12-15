package historian

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// No mock of the SQL read: use the same migrated SQLite fixture as the
// transactional batch tests. Query setup is outside the timed loop.
func BenchmarkIdleOutboxFlush(b *testing.B) {
	for _, limit := range []int{1, 500} {
		b.Run(fmt.Sprint(limit), func(b *testing.B) {
			_, q := openBatchQueue(b)
			sink := &sink{}
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				n, err := q.Flush(ctx, sink, limit)
				if n != 0 || err != nil {
					b.Fatalf("empty outbox: n=%d err=%v", n, err)
				}
			}
			b.StopTimer()
			if len(sink.seen) > 0 {
				b.Fatal("idle write")
			}
		})
	}
}

func TestHistoryHubReusedBatchDoesNotReplayPreviousTail(t *testing.T) {
	db, _ := openBatchQueue(t)
	recorder := &eventRecorder{}
	hub, err := NewEventHub(recorder, db, 1024, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = hub.Install("sim", 1, map[string]Policy{"tag": {Mode: "all", IntervalMS: 1000}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan struct{})
	started := false
	defer func() {
		cancel()
		if started {
			<-done
		}
	}()
	delivered := 0
	for _, count := range []int{256, 1, 257, 2, 511, 1} {
		for i := 0; i < count; i++ {
			delivered++
			ok := hub.Publish(Event{ConnectionID: "sim", Generation: 1, Sequence: uint64(delivered),
				Sample: Sample{PointID: "tag", TimeMS: int64(delivered), Value: float64(delivered)}})
			if !ok {
				t.Fatalf("unexpected rejection at %d", delivered)
			}
		}
		if !started {
			started = true
			go func() { defer close(done); _ = hub.Run(ctx) }()
		}
		if err := hub.Barrier(ctx); err != nil {
			t.Fatal(err)
		}
		recorder.mu.Lock()
		samples := append([]Sample(nil), recorder.samples...)
		recorder.mu.Unlock()
		if len(samples) != delivered {
			t.Fatalf("got %d samples after %d deliveries", len(samples), delivered)
		}
		for i, s := range samples {
			if s.TimeMS != int64(i+1) || s.Value != float64(i+1) {
				t.Fatalf("changed sample at %d", i)
			}
		}
	}
	stats := hub.Stats()
	if stats.Queued != 0 || stats.Reordered != 0 || stats.Overflow != 0 || stats.Stale != 0 || stats.WriteFailed != 0 {
		t.Fatalf("unexpected counters: %+v", stats)
	}
}
