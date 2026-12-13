package alarm

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

type dispatchProbe struct {
	records  chan string
	gate     chan struct{}
	failNext atomic.Bool
}

func (p *dispatchProbe) ResetPending(ctx context.Context) error {
	select {
	case p.records <- "reset":
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *dispatchProbe) ObservePoint(ctx context.Context, o PointObservation) ([]Event, error) {
	if p.failNext.Swap(false) {
		return nil, errors.New("test transient database failure")
	}
	select {
	case <-p.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case p.records <- fmt.Sprint(o.Value):
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestDispatcherOrdersGapsAndRetriesWithoutDroppingEarlierInput(t *testing.T) {
	s := &dispatchProbe{records: make(chan string, 10), gate: make(chan struct{})}
	d, err := NewDispatcher(s, 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	offer := func(n int32) bool {
		return d.Offer(PointObservation{PointID: pointID, At: at.Add(time.Duration(n) * time.Second), Quality: "good", Value: n})
	}
	if !offer(1) || offer(2) || d.Stats().Dropped != 1 {
		t.Fatal("queue lost its bounds")
	}
	s.failNext.Store(true)
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	need := func(want string) {
		t.Helper()
		select {
		case got := <-s.records:
			if got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatal("no worker output")
		}
	}
	need("reset")
	close(s.gate)
	need("1")
	if !offer(3) {
		t.Fatal("queue did not free")
	}
	need("reset")
	need("3")
	if d.Stats().WriteFailures != 1 {
		t.Fatal("transient write failure was not surfaced")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestResetPendingLeavesActiveAndRequiresNewContinuousEvidence(t *testing.T) {
	s, _ := alarmStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const second = "cccccccccccccccccccccccccccccccc"
	for _, x := range []struct {
		id       string
		duration time.Duration
	}{{ruleID, 0}, {second, 2 * time.Second}} {
		if err := s.CreateRule(ctx, x.id, pointID, Config{Comparator: High, Threshold: 5, Duration: x.duration, MaxGap: 10 * time.Second}); err != nil {
			t.Fatal(err)
		}
	}
	p := PointObservation{PointID: pointID, At: t0, Quality: "good", Value: float64(8)}
	if e, err := s.ObservePoint(ctx, p); err != nil || len(e) != 1 {
		t.Fatalf("initial evidence: %v %v", e, err)
	}
	if err := s.ResetPending(ctx); err != nil {
		t.Fatal(err)
	}
	p.At = t0.Add(3 * time.Second)
	if e, err := s.ObservePoint(ctx, p); err != nil || len(e) != 0 {
		t.Fatalf("gap advanced pending: %v %v", e, err)
	}
	p.At = t0.Add(5 * time.Second)
	if e, err := s.ObservePoint(ctx, p); err != nil || len(e) != 1 || e[0].RuleID != second {
		t.Fatalf("new continuity: %v %v", e, err)
	}
}
