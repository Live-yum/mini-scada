package collector

import (
	"context"
	"fmt"
	"testing"

	"mini-scada/drivers/simulator"
)

func TestSimulatorBatchPreservesEveryObservationAndRetiresCleanly(t *testing.T) {
	m := New()
	defer m.Close()
	sink := &isolationHistorySink{}
	if err := m.AttachHistory(sink); err != nil {
		t.Fatal(err)
	}
	w := worker{cancel: func() {}, generation: 7, sequence: map[string]uint64{}, historyTypes: map[string]string{}, historyModes: map[string]string{}}
	c := config{ID: "test", Protocol: "simulator"}
	var ids []string
	for i := 0; i < 19; i++ {
		id := fmt.Sprintf("p%d", i)
		sim, err := simulator.Parse([]byte(fmt.Sprintf(`{"kind":"constant","value":%d}`, i)), "float64")
		if err != nil {
			t.Fatal(err)
		}
		p := point{ID: id, Type: "float64", simulator: sim}
		if i == 7 {
			p.Limits = `{"max":5}`
		}
		if i == 8 {
			p.Scale = "invalid"
		}
		c.Points = append(c.Points, p)
		ids = append(ids, id)
		w.historyTypes[id] = p.Type
		w.historyModes[id] = "all"
	}
	m.mu.Lock()
	m.workers[c.ID] = w
	m.mu.Unlock()
	var events []Sample
	m.AttachAlarmObservation(func(s Sample) { events = append(events, s) })
	ctx := context.Background()
	m.readSimulatorDue(ctx, c, 6, c.Points)
	if len(events) != 0 || len(sink.events) != 0 {
		t.Fatal("retired generation published samples")
	}
	for n := 1; n <= 2; n++ {
		m.readSimulatorDue(ctx, c, w.generation, c.Points)
		live := m.Latest(ids)
		if len(live) != len(ids) || len(events) != n*len(ids) || len(sink.events) != n*len(ids) {
			t.Fatalf("round %d did not deliver every point", n)
		}
		for i, id := range ids {
			j := (n-1)*len(ids) + i
			s, e, h := live[i], events[j], sink.events[j]
			q := qualityGood
			var v any = float64(i)
			if i == 7 {
				q = qualityUncertain
			}
			if i == 8 {
				q = qualityBad
				v = nil
			}
			if s.PointID != id || s.Quality != q || s.Value != v || s.Revision != uint64(n) ||
				e.PointID != id || e.Quality != q || e.Value != v || e.Revision != s.Revision ||
				h.Sample.PointID != id || h.Sample.Quality != q || h.Sample.Value != v || h.Generation != 7 || h.Sequence != uint64(n) ||
				h.Sample.ReceivedMS != e.ReceivedTime.UnixMilli() {
				t.Fatalf("sample %d round %d: %+v %+v %+v", i, n, s, e, h)
			}
		}
	}
	// A cancellation between two callbacks must stop the remainder of the
	// prepared batch as well as the next batch.
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.AttachAlarmObservation(func(s Sample) { events = append(events, s); cancel() })
	m.readSimulatorDue(cancelCtx, c, w.generation, c.Points)
	if len(events) != 2*len(ids)+1 || len(sink.events) != len(events) {
		t.Fatal("cancellation allowed extra publications")
	}
}
