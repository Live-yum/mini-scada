package alarm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"
)

func TestObservePointAtomicAndQualitySafe(t *testing.T) {
	s, _ := alarmStore(t)
	ctx := context.Background()
	const second = "cccccccccccccccccccccccccccccccc"
	for _, id := range []string{ruleID, second} {
		if err := s.CreateRule(ctx, id, pointID, Config{Comparator: High, Threshold: 10, Deadband: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER fail_second BEFORE INSERT ON alarm_events WHEN NEW.rule_id='` + second + `' BEGIN SELECT RAISE(ABORT,'fixture'); END;`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := PointObservation{PointID: pointID, At: now, Quality: "good", Value: float64(12)}
	if events, err := s.ObservePoint(ctx, p); err == nil || len(events) != 0 || eventRows(t, s.DB) != 0 {
		t.Fatalf("partial write: %v %v", events, err)
	}
	if _, err := s.DB.Exec("DROP TRIGGER fail_second"); err != nil {
		t.Fatal(err)
	}
	check := func(want int, kind EventKind) {
		t.Helper()
		events, err := s.ObservePoint(ctx, p)
		if err != nil || len(events) != want {
			t.Fatalf("events=%+v err=%v", events, err)
		}
		for _, e := range events {
			if e.Kind != kind {
				t.Fatalf("wrong event: %+v", e)
			}
		}
	}
	check(2, EventActivated)
	check(0, "") // Replay at the exact receive time.
	for _, bad := range []any{math.NaN(), int64(2), "2", true, nil} {
		p.At = p.At.Add(time.Second)
		p.Value = bad
		check(0, "")
	}
	p.At = p.At.Add(time.Second)
	p.Quality = "stale"
	p.Value = float64(2)
	check(0, "")
	p.At = p.At.Add(time.Second)
	p.Quality = "good"
	check(2, EventRecovered)
	if got := eventRows(t, s.DB); got != 4 {
		t.Fatalf("transaction wrote %d events", got)
	}
}

func TestPointSampleAcceptsOnlyLosslessSupportedTypes(t *testing.T) {
	for _, v := range []any{float32(1), float64(1), int32(1)} {
		s := pointSample(PointObservation{Quality: "good", Value: v})
		if s.Number == nil || *s.Number != 1 {
			t.Fatalf("unexpected nonnumeric %T", v)
		}
	}
	s := pointSample(PointObservation{Quality: "good", Value: false})
	if s.Boolean == nil || *s.Boolean {
		t.Fatal("false was not preserved")
	}
}

func TestObservePointRuleLimitAndDelayedQualityReset(t *testing.T) {
	s, _ := alarmStore(t)
	ctx := context.Background()
	started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cfg := Config{Comparator: High, Threshold: 10, Duration: 2 * time.Second, MaxGap: time.Second}
	for i := 0; i < maxPointRules; i++ {
		if err := s.CreateRule(ctx, fmt.Sprintf("%032x", i), pointID, cfg); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateRule(ctx, ruleID, pointID, cfg); !errors.Is(err, ErrRuleUnavailable) {
		t.Fatalf("limit: %v", err)
	}
	for i, q := range []string{"good", "good", "bad", "good", "good", "good"} {
		p := PointObservation{PointID: pointID, At: started.Add(time.Duration(i) * time.Second), Quality: q, Value: float64(20)}
		got, err := s.ObservePoint(ctx, p)
		want := 0
		if i == 5 {
			want = maxPointRules
		}
		if err != nil || len(got) != want {
			t.Fatalf("step %d: got %d events, want %d; %v", i, len(got), want, err)
		}
	}
	if _, err := s.DB.Exec("UPDATE points SET archived=1 WHERE id=?", pointID); err != nil {
		t.Fatal(err)
	}
	got, err := s.ObservePoint(ctx, PointObservation{PointID: pointID, At: started.Add(10 * time.Second), Quality: "good", Value: float64(2)})
	if err != nil || len(got) != 0 {
		t.Fatalf("archived point advanced: %v %v", got, err)
	}
}

func TestObservePointIgnoresBacklogPredatingNewRule(t *testing.T) {
	s, _ := alarmStore(t)
	ctx := context.Background()
	cutover := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.CreateRuleAt(ctx, ruleID, pointID, Config{Comparator: High, Threshold: 2}, cutover); err != nil {
		t.Fatal(err)
	}
	p := PointObservation{PointID: pointID, At: cutover.Add(-time.Nanosecond), Quality: "good", Value: float64(5)}
	if e, err := s.ObservePoint(ctx, p); err != nil || len(e) != 0 {
		t.Fatalf("old backlog: %v %v", e, err)
	}
	p.At = cutover
	if e, err := s.ObservePoint(ctx, p); err != nil || len(e) != 1 || e[0].Kind != EventActivated {
		t.Fatalf("new sample: %v %v", e, err)
	}
}
