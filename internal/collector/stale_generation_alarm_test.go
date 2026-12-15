package collector

import (
	"context"
	"errors"
	"testing"
	"time"

	"mini-scada/internal/alarm"
)

// Release an old callback only after the replacement worker has produced a
// sample. Its newer arrival time must not bypass the generation check.
func TestRetiredGenerationCannotReachAlarmOrHistory(t *testing.T) {
	db := syncRaceDB(t, "stale-generation-outputs")
	defer db.Close()
	if _, err := db.Exec(`UPDATE points SET history_mode='all' WHERE id='p'`); err != nil {
		t.Fatal(err)
	}
	m := New()
	defer m.Close()
	history := &isolationHistorySink{}
	if err := m.AttachHistory(history); err != nil {
		t.Fatal(err)
	}
	rule, err := alarm.NewRule(alarm.Config{Comparator: alarm.High, Threshold: 10})
	if err != nil {
		t.Fatal(err)
	}
	var state alarm.State
	activations := make(chan float64, 4)
	m.AttachAlarmObservation(func(s Sample) {
		if s.PointID != "p" {
			return
		}
		number, ok := s.Value.(float64)
		in := alarm.Sample{At: s.ReceivedTime, Quality: s.Quality}
		if ok {
			in.Number = &number
		}
		next, change := rule.Step(state, in)
		state = next // Collector serializes this callback under its lock.
		if change == alarm.Activated {
			select {
			case activations <- number:
			default:
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Sync(ctx, db); err != nil {
		t.Fatal(err)
	}
	waitForValue(t, m, "p", 1.5)
	old := isolationGeneration(t, m, "c")
	parked, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		close(parked)
		select {
		case <-release:
			m.publish("c", old, "p", "simulator", modbusSample(99.0, time.Now()), "good", nil)
			m.publish("c", old, "p", "simulator", modbusSample(nil, time.Now()), "bad", errors.New("late driver error"))
		case <-ctx.Done():
		}
	}()
	defer func() { cancel(); <-done }()
	<-parked
	if _, err := db.Exec(`UPDATE points SET source_json='{"kind":"constant","value":3.5}' WHERE id='p'`); err != nil {
		t.Fatal(err)
	}
	if err := m.Sync(ctx, db); err != nil {
		t.Fatal(err)
	}
	waitForValue(t, m, "p", 3.5)
	current := isolationGeneration(t, m, "c")
	if current <= old {
		t.Fatalf("worker did not advance: %d -> %d", old, current)
	}
	close(release)
	<-done
	if v := m.Latest([]string{"p"})[0]; v.Value != 3.5 || v.Quality != "good" {
		t.Fatalf("retired callback overwrote current sample: %+v", v)
	}
	if got, ok := m.State("c"); !ok || got != "connected" {
		t.Fatalf("retired callback changed connection state: %s", got)
	}
	select {
	case n := <-activations:
		t.Fatalf("retired callback triggered the alarm evaluator: %v", n)
	default:
	}
	history.mu.Lock()
	for _, e := range history.events {
		if e.Generation == old && (e.Sample.Value == 99.0 || e.Sample.RawQuality == "read_error") {
			history.mu.Unlock()
			t.Fatalf("retired callback reached history: %+v", e)
		}
	}
	history.mu.Unlock()

	// Positive control: a genuine current-generation high sample still trips.
	m.publish("c", current, "p", "simulator", modbusSample(30.0, time.Now()), "good", nil)
	select {
	case n := <-activations:
		if n != 30 {
			t.Fatalf("alarm input = %v, want 30", n)
		}
	default:
		t.Fatal("current-generation sample did not activate alarm")
	}
	if sample, ok := history.sampleFor("c", "p"); !ok || sample.Value != 30.0 || sample.Quality != "good" {
		t.Fatalf("current-generation sample missing from history: %+v", sample)
	}
}
