package alarm

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// BenchmarkObservePointFanout uses real, fresh SQLite stores. Fixed-count
// runs make the activation/recovery mix identical in each arm. The disabled
// case still has a watched rule; callers may have registered it in the past.
func BenchmarkObservePointFanout(b *testing.B) {
	for _, rules := range []int{0, 1, 8, maxPointRules} {
		b.Run(fmt.Sprintf("rules_%d", rules), func(b *testing.B) {
			ctx := context.Background()
			s, _ := alarmStore(b)
			for i := max(1, rules) - 1; i >= 0; i-- {
				id := fmt.Sprintf("%032x", i)
				if err := s.CreateRule(ctx, id, pointID, Config{Comparator: High, Threshold: 10, Deadband: 1}); err != nil {
					b.Fatal(err)
				}
			}
			if rules == 0 {
				if _, err := s.DB.Exec("UPDATE alarm_rules SET enabled=0"); err != nil {
					b.Fatal(err)
				}
			}
			obs := PointObservation{PointID: pointID, At: time.Unix(1750000000, 0).UTC(), Quality: "good", Value: float64(8)}
			for i := 0; i < 8; i++ {
				obs.At = obs.At.Add(time.Millisecond)
				events, err := s.ObservePoint(ctx, obs)
				if err != nil || len(events) != 0 {
					b.Fatalf("warm-up: %v %v", events, err)
				}
			}
			const sampleLimit = 65536
			durations := make([]int64, min(b.N, sampleLimit))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				obs.At = obs.At.Add(time.Millisecond)
				obs.Value = float64(8)
				if i%16 < 8 {
					obs.Value = float64(12)
				}
				started := time.Now()
				events, err := s.ObservePoint(ctx, obs)
				durations[i%len(durations)] = time.Since(started).Nanoseconds()
				want := 0
				kind := EventActivated
				if i%8 == 0 {
					want = rules
				}
				if i%16 >= 8 {
					kind = EventRecovered
				}
				if err != nil || len(events) != want {
					b.Fatalf("step %d: events=%d want=%d err=%v", i, len(events), want, err)
				}
				for j, e := range events {
					if e.Kind != kind || e.Sequence != int64(i/8+1) || !e.At.Equal(obs.At) || (j > 0 && e.RuleID <= events[j-1].RuleID) {
						b.Fatalf("step %d, rule %d: %+v", i, j, e)
					}
				}
			}
			b.StopTimer()
			slices.Sort(durations)
			n := len(durations)
			b.ReportMetric(float64(durations[(n-1)/2]), "p50-ns")
			b.ReportMetric(float64(durations[(95*n-1)/100]), "p95-ns")
			b.ReportMetric(float64(durations[n-1]), "max-ns")
		})
	}
}
