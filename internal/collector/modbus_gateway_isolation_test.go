package collector

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// Separate units behind the same endpoint share a scanner. Verify that the
// healthy unit is still reached, but measure how much silent ranges cost it.
func TestModbusTCPGatewaySilentUnitDoesNotHideHealthyUnit(t *testing.T) {
	var silent atomic.Bool
	silent.Store(true)
	host, port, requests := fakeModbusServer(t, func(r modbusTestRequest) ([]uint16, byte) {
		if r.unit == 1 && silent.Load() {
			return nil, 0
		}
		values := make([]uint16, r.quantity)
		for i := range values {
			values[i] = r.address + uint16(i)
		}
		return values, 0
	})
	db := modbusTestDB(t, "tcp-shared-gateway", host, port, []uint16{10, 11, 12, 30, 31, 32})
	defer db.Close()
	if _, err := db.Exec(`UPDATE connections SET options_json=json_set(options_json,'$.timeoutMs',100) WHERE id='c'`); err != nil {
		t.Fatal(err)
	}
	const healthy = "00000000000000000000000000000007"
	isolationTestPoint(t, db, healthy, "c", `{"unit":2,"area":"holding","address":100,"type":"uint16","order":"AB"}`, "int32", "off")
	m := New()
	defer m.Close()
	if err := m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}

	var blocks, singles int
	var first time.Time
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
observe:
	for {
		select {
		case r := <-requests:
			if first.IsZero() {
				first = time.Now()
			}
			switch r.unit {
			case 1:
				if r.quantity > 1 {
					blocks++
				} else {
					singles++
				}
			case 2:
				break observe
			default:
				t.Fatalf("unexpected unit %d", r.unit)
			}
		case <-timer.C:
			t.Fatal("healthy unit never reached")
		}
	}
	if blocks != 2 || singles != 0 {
		t.Fatalf("want one probe per silent range and no fallback before healthy unit; got %d block and %d single requests", blocks, singles)
	}
	t.Logf("healthy unit reached after %d silent block and %d silent single requests in %v", blocks, singles, time.Since(first))
	waitForValue(t, m, healthy, int32(100))
	// The endpoint is connected once a complete scan has observed a valid
	// response. Bad samples on the silent unit must not mark the link down.
	until := time.Now().Add(time.Second)
	for m.States()["c"] != "connected" {
		if time.Now().After(until) {
			t.Fatalf("reachable gateway did not become connected: %v", m.States())
		}
		time.Sleep(5 * time.Millisecond)
	}
	for i := 1; i <= 6; i++ {
		id := fmt.Sprintf("%032x", i)
		if v := m.Latest([]string{id})[0]; v.Quality != "bad" || v.Value != nil {
			t.Fatalf("silent unit retained a value: %+v", v)
		}
	}
	silent.Store(false)
	waitForValue(t, m, "00000000000000000000000000000001", int32(10))
	waitForValue(t, m, "00000000000000000000000000000006", int32(32))
}
