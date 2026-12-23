package alarm

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestDispatcherBackoffResetsPerObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &Dispatcher{}
		for range 2 {
			start := time.Now()
			want := []int64{0, 100, 300, 700, 1100}
			err := d.persist(t.Context(), func(context.Context) error {
				if elapsed := time.Since(start).Milliseconds(); elapsed != want[0] {
					t.Fatalf("attempt after %dms, want %dms", elapsed, want[0])
				}
				want = want[1:]
				if len(want) == 0 {
					return nil
				}
				return errors.New("offline")
			})
			if err != nil || len(want) != 0 {
				t.Fatal("retry sequence incomplete")
			}
		}
		if d.Stats().WriteFailures != 8 {
			t.Fatal("missing retry failures")
		}
	})
}

// Signal after the real SQLite transaction returns, never on a fixed sleep.
type stormLedger struct {
	Store
	committed chan time.Time
}

func (s *stormLedger) ObservePoint(ctx context.Context, p PointObservation) ([]Event, error) {
	events, err := s.Store.ObservePoint(ctx, p)
	if err == nil {
		s.committed <- p.At
	}
	return events, err
}

func TestDispatcherStormKeepsActiveIdentityAndBreaksPendingContinuity(t *testing.T) {
	const delayed = "cccccccccccccccccccccccccccccccc"
	// Mirror the server capacity. Filling it before Run makes every admitted and
	// refused input deterministic even with concurrent producers and -race.
	const capacity = 1024
	const producers = 8
	const refused = 4096
	db, _ := alarmStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, spec := range []struct {
		id   string
		wait time.Duration
	}{
		{ruleID, 0}, {delayed, 2 * time.Second},
	} {
		if err := db.CreateRule(ctx, spec.id, pointID, Config{Comparator: High, Threshold: 10, Duration: spec.wait, MaxGap: 10 * time.Second}); err != nil {
			t.Fatal(err)
		}
	}
	sink := &stormLedger{Store: db, committed: make(chan time.Time, capacity+8)}
	d, err := NewDispatcher(sink, capacity)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sample := func(ms int, quality string, value float64) PointObservation {
		return PointObservation{PointID: pointID, At: start.Add(time.Duration(ms) * time.Millisecond), Quality: quality, Value: value}
	}
	for i := 0; i < capacity; i++ {
		if !d.Offer(sample(i, "good", 12)) {
			t.Fatalf("lost admitted input %d", i)
		}
	}
	var accepted atomic.Int64
	var writers sync.WaitGroup
	for n := 0; n < producers; n++ {
		writers.Add(1)
		go func(n int) {
			defer writers.Done()
			for i := n; i < refused; i += producers {
				low := sample(1100, "good", 2)
				low.At = low.At.Add(time.Duration(i) * time.Microsecond)
				if d.Offer(low) {
					accepted.Add(1)
				}
			}
		}(n)
	}
	writers.Wait()
	if got := d.Stats(); accepted.Load() != 0 || got.Queued != capacity || got.Dropped != refused || got.WriteFailures != 0 {
		t.Fatalf("bounded admission: %+v, admitted lows=%d", got, accepted.Load())
	}
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("shutdown: %v", err)
		}
	}()
	wait := func(at time.Time) {
		t.Helper()
		select {
		case got := <-sink.committed:
			if !got.Equal(at) {
				t.Fatalf("commit %v want %v", got, at)
			}
		case <-ctx.Done():
			t.Fatalf("no commit %v: %v, stats=%+v", at, ctx.Err(), d.Stats())
		}
	}
	for i := 0; i < capacity; i++ {
		wait(sample(i, "good", 12).At)
	}
	if got := eventRows(t, db.DB); got != 1 {
		t.Fatalf("burst emitted %d events", got)
	}
	ack, created, err := db.Acknowledge(ctx, ruleID, 1, "operator-first")
	if err != nil || !created || ack.Sequence != 2 || ack.ActivationSequence != 1 {
		t.Fatalf("initial ack: %+v %v", ack, err)
	}
	send := func(p PointObservation, want int) {
		t.Helper()
		if !d.Offer(p) {
			t.Fatal("queue stayed blocked")
		}
		wait(p.At)
		if got := eventRows(t, db.DB); got != want {
			t.Fatalf("after %v/%s: %d events want %d", p.At, p.Quality, got, want)
		}
	}
	// Without the gap marker the delayed rule would activate at 2.5s. The
	// max-gap rule alone cannot explain the reset because 1.477s < 10s.
	send(sample(2500, "good", 12), 2)
	send(sample(1100, "good", 2), 2) // late and now obsolete
	send(sample(2500, "good", 2), 2) // conflicting replay
	send(sample(4499, "good", 12), 2)
	send(sample(4500, "good", 12), 3)
	send(sample(4600, "bad", 2), 3)
	send(sample(4700, "stale", 2), 3)
	retry, created, err := db.Acknowledge(ctx, ruleID, 1, "operator-second")
	if err != nil || created || retry != ack {
		t.Fatalf("ack identity lost: %+v %v", retry, err)
	}
	send(sample(4800, "good", 2), 5)
	for id, seq := range map[string]int{ruleID: 3, delayed: 2} {
		var activation, recovery int64
		err := db.DB.QueryRowContext(ctx, `SELECT a.occurred_ns,r.occurred_ns FROM alarm_events a JOIN alarm_events r
    ON r.rule_id=a.rule_id AND r.activation_sequence=a.sequence
    WHERE a.rule_id=? AND a.sequence=1 AND a.kind='activated' AND r.kind='recovered' AND r.sequence=?`, id, seq).Scan(&activation, &recovery)
		ms := 0
		if id == delayed {
			ms = 4500
		}
		if err != nil || activation != sample(ms, "good", 12).At.UnixNano() || recovery != sample(4800, "good", 2).At.UnixNano() {
			t.Fatalf("event identity %s: %d/%d, %v", id, activation, recovery, err)
		}
	}
	if got := d.Stats(); got.Dropped != refused || got.Queued != 0 || got.WriteFailures != 0 || got.Capacity != capacity || got.Timing.Samples != dispatchWindow || got.Timing.TotalMaxUS < got.Timing.TotalP95US {
		t.Fatalf("final stats: %+v", got)
	}
}
