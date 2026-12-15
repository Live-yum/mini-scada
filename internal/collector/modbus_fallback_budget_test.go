package collector

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
)

// Exercise the actual worker scan synchronously so no following scan can
// contaminate request counts or the quality/state assertions.
func TestModbusTCPRepeatedSilenceLimitsOnlyProvenMultiBlockFallback(t *testing.T) {
	const (
		healthy = iota
		silent
		singlesOnly
		crossing
		isolated
		oneException
	)
	const blocks = 5
	const timeout = 40 * time.Millisecond
	var mode atomic.Int32
	var calls atomic.Int32
	host, port, _ := fakeModbusServer(t, func(r modbusTestRequest) ([]uint16, byte) {
		calls.Add(1)
		switch mode.Load() {
		case silent:
			return nil, 0
		case singlesOnly:
			if r.quantity > 1 {
				return nil, 0
			}
		case crossing:
			if r.address >= 20 {
				return nil, 0
			}
		case isolated:
			if r.address < 20 && r.quantity > 1 {
				return nil, 0
			}
		case oneException:
			if r.address >= 20 {
				return nil, 0
			}
			if r.quantity > 1 || r.address == 1 {
				return nil, 2
			}
		}
		out := make([]uint16, r.quantity)
		for i := range out {
			out[i] = r.address + uint16(i) + 1
		}
		return out, 0
	})
	m := New()
	defer m.Close()
	c := config{ID: "test", Protocol: "modbus_tcp"}
	cfg := modbus.Config{Host: host, Port: port, Timeout: timeout}
	var ids []string
	for i := 0; i < blocks; i++ {
		for j := 0; j < 3; j++ {
			id := fmt.Sprintf("p%d-%d", i, j)
			ids = append(ids, id)
			c.Points = append(c.Points, point{ID: id, Source: modbusPoint(uint16(i*20+j), "uint16"), Type: "int32"})
		}
	}
	m.mu.Lock()
	m.workers[c.ID] = worker{cancel: func() {}, generation: 7}
	m.mu.Unlock()
	var budget modbusFallbackBudget
	ctx := context.Background()
	scan := func(fault int32, wantCalls int, good func(int) bool, state string) {
		t.Helper()
		mode.Store(fault)
		calls.Store(0)
		start := time.Now()
		m.readModbusDue(ctx, c, cfg, 7, c.Points, &budget)
		t.Logf("mode=%d calls=%d elapsed=%v", fault, calls.Load(), time.Since(start))
		if int(calls.Load()) != wantCalls {
			t.Fatalf("mode=%d: got %d requests; want %d", fault, calls.Load(), wantCalls)
		}
		if got := m.States()[c.ID]; got != state {
			t.Fatalf("mode=%d: state=%s, want %s", fault, got, state)
		}
		values := m.Latest(ids)
		if len(values) != len(ids) {
			t.Fatalf("missing results for %d points", len(ids)-len(values))
		}
		for i, v := range values {
			if good(i) {
				want := int32(c.Points[i].Source.Address) + 1
				if v.Quality != qualityGood || v.Value != want {
					t.Fatalf("point %d not healthy: %+v", i, v)
				}
			} else if v.Quality != qualityBad || v.Value != nil || v.LastGoodTime == nil {
				t.Fatalf("point %d retained false Good or lost last-good time: %+v", i, v)
			}
		}
	}
	all := func(int) bool { return true }
	none := func(int) bool { return false }
	// First scan establishes that every merged range works. One straddling
	// scan with a valid reply must still count as connected. A fully silent
	// scan gets one first attempt and one retry per block, not 25 exchanges.
	scan(healthy, blocks, all, "connected")
	scan(crossing, 1+2*(blocks-1), func(i int) bool { return i < 3 }, "connected")
	scan(silent, 2*blocks, none, "reconnecting")
	// Even a previously block-capable device may now support singles only.
	// Force the compatibility probe and retain that discovery on the next scan.
	scan(singlesOnly, 5*blocks, all, "connected")
	scan(singlesOnly, 5*blocks, all, "connected")
	scan(healthy, blocks, all, "connected")
	scan(isolated, blocks+4, all, "connected")
	scan(healthy, blocks, all, "connected")
	// A real exception still needs single reads on both sides of the bad
	// address; successful singles disarm the optimization immediately.
	scan(oneException, 4+5*(blocks-1), func(i int) bool { return i == 0 || i == 2 }, "connected")
	scan(healthy, blocks, all, "connected")
	// A new worker or an incomplete due set must not inherit a prior proof.
	budget = modbusFallbackBudget{}
	scan(singlesOnly, 5*blocks, all, "connected")
	scan(healthy, blocks, all, "connected")
	mode.Store(singlesOnly)
	calls.Store(0)
	m.readModbusDue(ctx, c, cfg, 7, c.Points[3:], &budget)
	if calls.Load() != 5*(blocks-1) {
		t.Fatalf("cut a partial scan short: %d", calls.Load())
	}
	for _, v := range m.Latest(ids[3:]) {
		if v.Quality != qualityGood || v.Value == nil {
			t.Fatalf("partial scan lost a point: %+v", v)
		}
	}
}
