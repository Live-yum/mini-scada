package collector

import (
	"context"
	"time"
)

// One worker owns one plan for one immutable generation. Returned slices are
// read-only and valid until its next call. All protocol readers finish before
// the worker advances the plan; sorting/grouping uses independent slices.
type pollSchedule struct {
	next    map[string]time.Time
	scratch []point
}

// Keep the original per-point clock, ID deadlines and input order (including
// nonpositive interval fallback). A contiguous batch borrows its input; only
// disjoint runs require copies, with one bounded worker-local allocation.
func (s *pollSchedule) ready(ctx context.Context, points []point, now func() time.Time) ([]point, time.Time) {
	earliest := now().Add(time.Hour)
	s.scratch = s.scratch[:0]
	first, end := 0, 0
	for i := range points {
		if ctx.Err() != nil {
			return nil, time.Time{}
		}
		p := &points[i]
		at := now()
		if deadline := s.next[p.ID]; deadline.After(at) {
			if deadline.Before(earliest) {
				earliest = deadline
			}
			continue
		}
		interval := time.Duration(p.ScanMS) * time.Millisecond
		if interval <= 0 {
			interval = time.Second
		}
		deadline := at.Add(interval)
		s.next[p.ID] = deadline
		if deadline.Before(earliest) {
			earliest = deadline
		}
		if i != end {
			if first < end {
				if s.scratch == nil {
					s.scratch = make([]point, 0, len(points))
				}
				s.scratch = append(s.scratch, points[first:end]...)
			}
			first = i
		}
		end = i + 1
	}
	if len(s.scratch) == 0 {
		return points[first:end:end], earliest
	}
	s.scratch = append(s.scratch, points[first:end]...)
	return s.scratch[:len(s.scratch):len(s.scratch)], earliest
}
