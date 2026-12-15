package collector

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"
)

// The pre-change scheduler, used only for the equivalence test and paired
// allocation benchmark. It intentionally allocates the full vector per scan.
func copyPollSchedule(ctx context.Context, points []point, next map[string]time.Time, now func() time.Time) ([]point, time.Time) {
	earliest := now().Add(time.Hour)
	due := make([]point, 0, len(points))
	for _, p := range points {
		if ctx.Err() != nil {
			return nil, time.Time{}
		}
		now := now()
		if d := next[p.ID]; d.After(now) {
			if d.Before(earliest) {
				earliest = d
			}
			continue
		}
		interval := time.Duration(p.ScanMS) * time.Millisecond
		if interval <= 0 {
			interval = time.Second
		}
		next[p.ID] = now.Add(interval)
		due = append(due, p)
		if next[p.ID].Before(earliest) {
			earliest = next[p.ID]
		}
	}

	return due, earliest
}

func TestPollScheduleMatchesPerPointClockAcrossDisjointWindows(t *testing.T) {
	ctx := context.Background()
	points := []point{{ID: "a", ScanMS: 250}, {ID: "b", ScanMS: 900}, {ID: "c", ScanMS: 250}, {ID: "d", ScanMS: -1}, {ID: "e", ScanMS: 500}, {ID: "f", ScanMS: 0}, {ID: "a", ScanMS: 45}}
	original := append([]point(nil), points...)
	expected := make(map[string]time.Time)
	schedule := pollSchedule{next: make(map[string]time.Time)}
	epoch := time.Unix(1700000000, 0)
	clock := func(base time.Time) func() time.Time {
		return func() time.Time { base = base.Add(10 * time.Microsecond); return base }
	}
	for _, ms := range []int{0, 1, 249, 250, 251, 500, 701, 900, 1000, 1001, 1250, 2250, 10000} {
		now := epoch.Add(time.Duration(ms) * time.Millisecond)
		want, at := copyPollSchedule(ctx, points, expected, clock(now))
		got, next := schedule.ready(ctx, points, clock(now))
		if !next.Equal(at) || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(schedule.next, expected) || cap(got) != len(got) {
			t.Fatalf("at %dms got %d at %v, want %d at %v", ms, len(got), next, len(want), at)
		}
		if !reflect.DeepEqual(points, original) {
			t.Fatal("source mutated")
		}
	}
	if len(schedule.scratch) > len(points) || cap(schedule.scratch) > len(points) {
		t.Fatal("scratch grew beyond generation")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if got, _ := schedule.ready(stopped, points, time.Now); len(got) != 0 {
		t.Fatal("work escaped cancel")
	}
}

func pollFixture(size int) []point {
	points := make([]point, size)
	for i := range points {
		points[i] = point{ID: fmt.Sprintf("%032x", i+1), ScanMS: int64(250 + 250*(i%2))}
	}
	return points
}

func TestPollScheduleHasNoSteadyBatchAllocation(t *testing.T) {
	points := pollFixture(500)
	s := pollSchedule{next: make(map[string]time.Time, len(points))}
	at := time.Unix(1700000000, 0)
	clock := func() time.Time { return at }
	run := func() int {
		due, _ := s.ready(context.Background(), points, clock)
		at = at.Add(250 * time.Millisecond)
		return len(due)
	}
	if run() != 500 || s.scratch != nil {
		t.Fatal("first contiguous batch copied")
	}
	if run() != 250 || cap(s.scratch) != 500 {
		t.Fatal("fragmented batch is not bounded")
	}
	if alloc := testing.AllocsPerRun(100, func() {
		n := run()
		if n != 250 && n != 500 {
			panic("unexpected batch")
		}
	}); alloc != 0 {
		t.Fatalf("steady allocations: %v", alloc)
	}
}

func BenchmarkPollSchedule(b *testing.B) {
	for _, size := range []int{500, 5000} {
		for _, reuse := range []bool{false, true} {
			b.Run(fmt.Sprintf("points-%d/reuse-%t", size, reuse), func(b *testing.B) {
				points := pollFixture(size)
				s := pollSchedule{next: make(map[string]time.Time, len(points))}
				at := time.Unix(1700000000, 0)
				clock := func() time.Time { return at }
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					var due []point
					if reuse {
						due, _ = s.ready(context.Background(), points, clock)
					} else {
						due, _ = copyPollSchedule(context.Background(), points, s.next, clock)
					}
					if len(due) != size-(i%2)*(size/2) {
						b.Fatal("incorrect coverage")
					}
					at = at.Add(250 * time.Millisecond)
				}
			})
		}
	}
}
