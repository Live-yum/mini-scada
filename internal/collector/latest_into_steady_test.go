package collector

import (
	"strconv"
	"testing"
	"time"
)

func TestLatestIntoKeepsOrderingAndExpiresRepeatedPointOnce(t *testing.T) {
	now := time.Unix(1735689600, 0).UTC()
	m := NewWithClock(func() time.Time { return now })
	defer m.Close()
	staleTime := now.Add(-4 * time.Second)
	m.mu.Lock()
	m.latest["a"] = Sample{PointID: "a", Quality: qualityGood, Value: float64(14), ReceivedTime: staleTime, LastGoodTime: &staleTime, Revision: 4}
	m.latest["b"] = Sample{PointID: "b", Quality: qualityGood, Value: false, ReceivedTime: now, Revision: 8}
	m.latest["c"] = Sample{PointID: "c", Quality: qualityUncertain, Value: int32(0), ReceivedTime: staleTime, Revision: 12}
	for _, id := range []string{"a", "b", "c"} {
		m.staleAfter[id] = 3 * time.Second
		m.pointConnection[id] = "link"
	}
	m.connState["link"] = "reconnecting"
	m.subscriptionVerified["c"] = now
	var observed []Sample
	m.alarmObservation = func(s Sample) { observed = append(observed, s) }
	m.mu.Unlock()
	dst := make([]Sample, 6)
	dst[5] = Sample{Value: "not retained"}
	ids := []string{"a", "missing", "b", "a", "c"}
	for i := 0; i < 2; i++ {
		out := m.LatestInto(ids, dst)
		if len(out) != len(ids) || dst[5].Value != nil {
			t.Fatal("destination length or cleanup changed")
		}
		for k, id := range ids {
			if out[k].PointID != id {
				t.Fatalf("order changed at %d", k)
			}
		}
		for _, k := range []int{0, 3} {
			s := out[k]
			if s.Quality != qualityStale || s.Value != nil || s.Revision != 5 || !s.FreshnessExpired || s.ConnectionState != "reconnecting" || s.LastGoodTime == nil || !s.LastGoodTime.Equal(staleTime) {
				t.Fatalf("stale row: %+v", s)
			}
		}
		if out[1].Quality != qualityUnknown || out[1].Value != nil || out[2].Value != false || out[2].Revision != 8 ||
			out[4].Quality != qualityUncertain || out[4].Value != int32(0) || out[4].Revision != 12 || !out[4].ReceivedTime.Equal(staleTime) {
			t.Fatalf("projection changed: %+v", out)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(observed) != 1 || observed[0].PointID != "a" || observed[0].Revision != 5 {
		t.Fatalf("unexpected observation count: %d", len(observed))
	}
}

func BenchmarkLatestIntoSteady(b *testing.B) {
	now := time.Unix(1735689600, 0)
	for _, size := range []int{1000, 5000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			m := NewWithClock(func() time.Time { return now })
			defer m.Close()
			ids := benchLatestIDs(size)
			m.mu.Lock()
			for _, id := range ids {
				m.latest[id] = Sample{PointID: id, Quality: qualityGood, Value: float64(7), ReceivedTime: now, Revision: 1}
				m.staleAfter[id] = 3 * time.Second
				m.pointConnection[id] = "sim"
			}
			m.connState["sim"] = "connected"
			m.mu.Unlock()
			out := make([]Sample, 0, len(ids))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				out = m.LatestInto(ids, out)
			}
			b.StopTimer()
			if len(out) != size || out[size-1].ConnectionState != "connected" {
				b.Fatal("read failed")
			}
		})
	}
}
