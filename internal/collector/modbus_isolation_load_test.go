package collector

import (
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"sort"
	"sync/atomic"
	"testing"
	"time"
)

// This opt-in short comparison is not the mixed-protocol or long-duration
// gate. Each of the five independent endpoints is a read-only loopback stub.
func TestModbusIsolation500PointSmoke(t *testing.T) {
	if os.Getenv("MINISCADA_TEST_MODBUS_ISOLATION_LOAD") != "1" {
		t.Skip("set MINISCADA_TEST_MODBUS_ISOLATION_LOAD=1")
	}
	const links, perLink = 5, 100
	const window, poll = 3 * time.Second, 5 * time.Millisecond
	var fault atomic.Bool
	var requests, dropped [links]atomic.Uint64
	db := connectionTestDB(t, "modbus-isolation-500")
	defer db.Close()
	if _, err := db.Exec("DELETE FROM points; DELETE FROM connections"); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, links*perLink)
	sentinels := make([]string, 0, links)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := 0; i < links; i++ {
		host, port, seen := fakeModbusServer(t, func(req modbusTestRequest) ([]uint16, byte) {
			n := requests[i].Add(1)
			if fault.Load() && (i == 4 || (i == 3 && n%5 == 0)) {
				dropped[i].Add(1)
				return nil, 0
			}
			if req.function != 3 || req.quantity == 0 || req.quantity > perLink {
				return nil, 2
			}
			regs := make([]uint16, req.quantity)
			for j := range regs {
				regs[j] = uint16(n)
			}
			return regs, 0
		})
		// The shared fixture reports each request to a bounded observation
		// channel. Drain it so the observer cannot throttle the fake server.
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-seen:
				}
			}
		}()
		link := fmt.Sprintf("m%d", i)
		isolationTestConnection(t, db, link, link, "modbus_tcp",
			fmt.Sprintf(`{"host":%q,"port":%d,"timeoutMs":150}`, host, port))
		for j := 0; j < perLink; j++ {
			id := fmt.Sprintf("%032x", i*perLink+j+1)
			isolationTestPoint(t, db, id, link,
				fmt.Sprintf(`{"unit":1,"area":"holding","address":%d,"type":"uint16","order":"AB"}`, 10+j), "int32", "off")
			ids = append(ids, id)
			if j == 0 {
				sentinels = append(sentinels, id)
			}
		}
	}

	m := New()
	defer m.Close()
	if err := m.Sync(ctx, db); err != nil {
		t.Fatal(err)
	}
	allGoodSince := func(start time.Time) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			good := 0
			for _, s := range m.Latest(ids) {
				if s.Quality == "good" && s.ReceivedTime.After(start) {
					good++
				}
			}
			if good == len(ids) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("fresh Good: %d/%d points, link states %v", good, len(ids), m.States())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	allGoodSince(time.Time{})
	t.Logf("configured and sampled %d/%d points on %d links; configured scan 100ms; each window %v", len(ids), links*perLink, links, window)

	type stats struct {
		intervals          []time.Duration
		lastSeen, lastGood time.Time
		good, bad          int
		p50, p95, max      time.Duration
	}
	observe := func(phase string) [links]stats {
		t.Helper()
		var res [links]stats
		var initial [links]uint64
		for i := range initial {
			initial[i] = requests[i].Load()
		}
		start := time.Now()
		tick := time.NewTicker(poll)
		defer tick.Stop()
		stop := time.NewTimer(window)
		defer stop.Stop()
	observe:
		for {
			select {
			case <-stop.C:
				break observe
			case <-tick.C:
				for i, state := range m.Latest(sentinels) {
					s := &res[i]
					if state.ReceivedTime.Before(start) || !state.ReceivedTime.After(s.lastSeen) {
						continue
					}
					s.lastSeen = state.ReceivedTime
					if state.Quality != "good" {
						s.bad++
						continue
					}
					s.good++
					if !s.lastGood.IsZero() {
						s.intervals = append(s.intervals, state.ReceivedTime.Sub(s.lastGood))
					}
					s.lastGood = state.ReceivedTime
				}
			}
		}
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		t.Logf("%s: heap=%d B goroutines=%d", phase, memory.HeapAlloc, runtime.NumGoroutine())
		for i := range res {
			s := &res[i]
			sort.Slice(s.intervals, func(a, b int) bool { return s.intervals[a] < s.intervals[b] })
			if n := len(s.intervals); n > 0 {
				s.p50, s.p95, s.max = s.intervals[(n-1)/2], s.intervals[int(math.Ceil(.95*float64(n)))-1], s.intervals[n-1]
			}
			t.Logf("%s link=m%d requests=%d good=%d nonGood=%d p50=%v p95=%v max=%v", phase, i, requests[i].Load()-initial[i], s.good, s.bad, s.p50, s.p95, s.max)
		}
		return res
	}

	baseline := observe("baseline")
	fault.Store(true)
	during := observe("fault")
	if dropped[3].Load() == 0 || dropped[4].Load() == 0 || during[4].bad == 0 || m.States()["m4"] != "reconnecting" {
		t.Fatalf("faults not observed: intermittentDrops=%d stalledDrops=%d stalledBad=%d states=%v",
			dropped[3].Load(), dropped[4].Load(), during[4].bad, m.States())
	}
	fault.Store(false)
	allGoodSince(time.Now())
	observe("recovered")

	// Pressured CI scheduling is not a stable latency test environment. Log
	// comparative metrics, but fail on loss of progress or incorrect quality.
	for i := 0; i < 3; i++ {
		if baseline[i].good < 2 || during[i].good < 2 || during[i].bad != 0 {
			t.Fatalf("healthy link m%d did not sustain Good samples: baseline=%+v during=%+v", i, baseline[i], during[i])
		}
		t.Logf("healthy m%d p95 ratio fault/baseline=%.3f", i, float64(during[i].p95)/float64(baseline[i].p95))
	}
}
