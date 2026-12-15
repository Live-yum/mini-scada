package collector

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A shared-gateway deadline must not permanently hide units whose merged
// reads time out but whose individual registers are readable. Put such a unit
// behind several wholly silent ranges to measure the worst position in a scan.
func TestModbusTCPScanBudgetPreservesLateSingleReadUnit(t *testing.T) {
	const timeout = 80 * time.Millisecond
	const silentBlocks = 4
	var calls [4]atomic.Int32
	var arrivalsMu sync.Mutex
	var healthyArrivals []time.Time
	host, port, requests := fakeModbusServer(t, func(r modbusTestRequest) ([]uint16, byte) {
		calls[r.unit].Add(1)
		if r.unit == 2 {
			arrivalsMu.Lock()
			healthyArrivals = append(healthyArrivals, time.Now())
			arrivalsMu.Unlock()
		}
		if r.unit == 1 || (r.unit == 3 && r.quantity > 1) {
			return nil, 0
		}
		return []uint16{r.address}, 0
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-requests:
			}
		}
	}()
	db := modbusTestDB(t, "tcp-scan-budget", host, port, nil)
	defer db.Close()
	if _, err := db.Exec(`UPDATE connections SET options_json=json_set(options_json,'$.timeoutMs',?) WHERE id='c'`, timeout.Milliseconds()); err != nil {
		t.Fatal(err)
	}
	put := func(unit, address int) string {
		id := fmt.Sprintf("%032x", unit*1000+address)
		isolationTestPoint(t, db, id, "c", fmt.Sprintf(`{"unit":%d,"area":"holding","address":%d,"type":"uint16","order":"AB"}`, unit, address), "int32", "off")
		return id
	}
	var failedIDs []string
	for i := 0; i < silentBlocks; i++ {
		for j := 0; j < 3; j++ {
			failedIDs = append(failedIDs, put(1, (maxBatchGap+10)*i+j))
		}
	}
	healthy := put(2, 100)
	legacy := []string{put(3, 200), put(3, 201)}
	m := New()
	defer m.Close()
	start := time.Now()
	if err := m.Sync(ctx, db); err != nil {
		t.Fatal(err)
	}
	waitForValue(t, m, healthy, int32(100))
	fast := m.Latest([]string{healthy})[0].ReceivedTime.Sub(start)
	for i, id := range legacy {
		waitForValue(t, m, id, int32(200+i))
	}
	late := m.Latest(legacy)[1].ReceivedTime.Sub(start)
	previous := m.Latest(legacy)[1]
	sawStale := false
	secondBy := time.Now().Add(8 * time.Second)
	for {
		current := m.Latest(legacy)[1]
		sawStale = sawStale || current.Quality == "stale"
		if current.Quality == "good" && current.ReceivedTime.After(previous.ReceivedTime) {
			t.Logf("legacy second Good sample gap=%v stale observed=%v", current.ReceivedTime.Sub(previous.ReceivedTime), sawStale)
			break
		}
		if time.Now().After(secondBy) {
			t.Fatalf("legacy unit did not get a second Good sample: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}

	deadline := time.Now().Add(4 * time.Second)
	for {
		bad := 0
		for _, sample := range m.Latest(failedIDs) {
			if sample.Quality == "bad" && sample.Value == nil {
				bad++
			}
		}
		if bad == len(failedIDs) && m.States()["c"] == "connected" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("silent unit not isolated: Bad=%d/%d, states=%v", bad, len(failedIDs), m.States())
		}
		time.Sleep(5 * time.Millisecond)
	}
	arrivalsMu.Lock()
	var longest time.Duration
	for i := 1; i < len(healthyArrivals); i++ {
		longest = max(longest, healthyArrivals[i].Sub(healthyArrivals[i-1]))
	}
	count := len(healthyArrivals)
	arrivalsMu.Unlock()
	if sawStale {
		t.Fatalf("legacy point became Stale between successful reads (healthy requests: %d)", count)
	}
	t.Logf("healthy unit got %d turns; longest observed inter-read gap %v", count, longest)
	t.Logf("%d silent blocks, exchange timeout %v; first healthy: %v; legacy unit usable: %v; calls silent/healthy/legacy: %d/%d/%d",
		silentBlocks, timeout, fast, late, calls[1].Load(), calls[2].Load(), calls[3].Load())
}
