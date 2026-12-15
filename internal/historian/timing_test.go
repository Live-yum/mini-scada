package historian

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestTimingWindowNearestRankAndNoRetainedTail(t *testing.T) {
	var w timingWindow
	w.add(-time.Second)
	if v := w.summary(); v.Samples != 0 || v.Window != 256 || v.P95US != 0 || v.MaxUS != 0 {
		t.Fatal(v)
	}
	w.add(3 * time.Hour)
	for i := 1; i <= 256; i++ {
		w.add(time.Duration(i)*time.Microsecond + 1)
	}
	if v := w.summary(); v.Samples != 256 || v.P95US != 245 || v.MaxUS != 257 {
		t.Fatal(v)
	}
	// Snapshots must not reorder the retained slots.
	w.add(0)
	if v := w.summary(); v.Samples != 256 || v.P95US != 245 || v.MaxUS != 257 {
		t.Fatal(v)
	}
}

func TestEventTimingClocksAndInvalidSource(t *testing.T) {
	samples := []Sample{
		{SourceMS: 25, ReceivedMS: 37, SourceKind: 1},
		{ReceivedMS: 38},
		{SourceMS: 40, ReceivedMS: 39, SourceKind: 1},
		{SourceMS: 1, ReceivedMS: 1<<63 - 1, SourceKind: 1},
		{SourceMS: 10, ReceivedMS: 10, SourceKind: 1},
	}
	items := make([]eventItem, len(samples))
	for i, s := range samples {
		items[i] = eventItem{event: Event{Sample: s}, enqueued: time.Duration(i) * time.Millisecond}
	}
	var hub EventHub
	hub.timing.record(items, 7*time.Millisecond, false, 5*time.Hour)
	result := hub.Timing()
	if result.SourceSkipped != 3 || result.SourceToReceive.Samples != 2 || result.SourceToReceive.MaxUS != 12000 ||
		result.Wait.Samples != 5 || result.Wait.P95US != 7000 || result.Sampler.Samples != 0 {
		t.Fatal(result)
	}
}

func TestEventTimingRealHubAndConcurrentReaders(t *testing.T) {
	db, _ := openBatchQueue(t)
	hub, err := NewEventHub(&eventRecorder{}, db, 512, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.Install("test", 1, map[string]Policy{"pt": {Mode: "all", IntervalMS: 1000}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	go func() { defer close(done); _ = hub.Run(ctx) }()
	for i := 1; i <= 400; i++ {
		if !hub.Publish(Event{ConnectionID: "test", Generation: 1, Sequence: uint64(i), Sample: Sample{PointID: "pt", SourceKind: 1, SourceMS: 100, ReceivedMS: 105}}) {
			t.Fatal(i)
		}
		if i%23 == 0 {
			_ = hub.Timing()
		}
	}
	if err := hub.Barrier(ctx); err != nil {
		t.Fatal(err)
	}
	v := hub.Timing()
	if v.Wait.Samples != 256 || v.SourceToReceive.Samples != 256 || v.SourceToReceive.P95US != 5000 || v.SourceSkipped != 0 || v.Sampler.Samples < 2 {
		t.Fatal(v)
	}
}

func TestFlushTimingDoesNotConfuseFailedWritesWithAcks(t *testing.T) {
	db, q := openBatchQueue(t)
	q.Timing = &FlushTiming{}
	ctx := context.Background()
	sink := &sink{fail: true}
	if n, err := q.Flush(ctx, sink, 500); n != 0 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	check := func(writes, acks int) {
		t.Helper()
		if v := q.Timing.Snapshot(); v.Sink.Samples != writes || v.Ack.Samples != acks {
			t.Fatal(v)
		}
	}
	check(0, 0)
	enqueueBatchSamples(t, q, 2)
	bytes := outboxSumBytes(t, db, "1=1")
	if _, err := q.Flush(ctx, sink, 500); !errors.Is(err, ErrSinkWrite) {
		t.Fatal(err)
	}
	check(1, 0)
	checkQueueStats(t, db, 2, bytes)
	sink.fail = false
	if _, err := db.Exec("CREATE TRIGGER reject_timing_ack BEFORE DELETE ON history_outbox BEGIN SELECT RAISE(ABORT,'reject'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Flush(ctx, sink, 500); !errors.Is(err, ErrQueueAck) {
		t.Fatal(err)
	}
	check(2, 1)
	checkQueueStats(t, db, 2, bytes)
	if _, err := db.Exec("DROP TRIGGER reject_timing_ack"); err != nil {
		t.Fatal(err)
	}
	if n, err := q.Flush(ctx, sink, 500); n != 2 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	check(3, 2)
	checkQueueStats(t, db, 0, 0)
}

func TestFlushTimingConcurrentSnapshotsAndDeadOnly(t *testing.T) {
	var timing FlushTiming
	start := time.Now()
	var done sync.WaitGroup
	done.Add(1)
	go func() {
		defer done.Done()
		for i := 0; i < 1000; i++ {
			timing.record(time.Time{}, start, start.Add(4*time.Millisecond))
		}
	}()
	for i := 0; i < 20; i++ {
		_ = timing.Snapshot()
	}
	done.Wait()
	v := timing.Snapshot()
	if v.Sink.Samples != 0 || v.Ack.Samples != 256 || v.Ack.P95US != 4000 {
		t.Fatal(v)
	}
}

func BenchmarkHistoryStageTiming(b *testing.B) {
	for _, n := range []int{1, 256} {
		label := "one"
		if n == 256 {
			label = "full"
		}
		b.Run(label, func(b *testing.B) {
			var stats eventTiming
			items := make([]eventItem, n)
			for i := range items {
				items[i].event.Sample = Sample{SourceMS: 100, ReceivedMS: 104, SourceKind: 1}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for j := range items {
					items[j].enqueued = time.Since(eventEpoch)
				}
				at := time.Since(eventEpoch)
				started := time.Now()
				stats.record(items, at, true, time.Since(started))
			}
		})
	}
}

func TestHistoryStageTimingHasNoSteadyAllocations(t *testing.T) {
	items := make([]eventItem, 256)
	for i := range items {
		items[i].event.Sample = Sample{SourceMS: 100, ReceivedMS: 104, SourceKind: 1}
	}
	var events eventTiming
	var flush FlushTiming
	n := testing.AllocsPerRun(100, func() {
		for i := range items {
			items[i].enqueued = time.Since(eventEpoch)
		}
		now := time.Now()
		events.record(items, now.Sub(eventEpoch), true, time.Since(now))
		flush.record(now, time.Now(), time.Now())
	})
	if n != 0 {
		t.Fatalf("timing capture allocated %v per batch", n)
	}
}
