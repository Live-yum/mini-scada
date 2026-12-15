package collector

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestModbusTCPBlockTimeoutRetryKeepsFallback(t *testing.T) {
	for _, tc := range []struct {
		name            string
		alwaysDropBlock bool
		want            []uint16
	}{
		{name: "transient", want: []uint16{3, 3}},
		{name: "single-only-device", alwaysDropBlock: true, want: []uint16{3, 3, 1, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var blocks atomic.Int32
			host, port, requests := fakeModbusServer(t, func(r modbusTestRequest) ([]uint16, byte) {
				if r.quantity > 1 && (blocks.Add(1) == 1 || tc.alwaysDropBlock) {
					return nil, 0
				}
				values := make([]uint16, r.quantity)
				for i := range values {
					values[i] = r.address + uint16(i)
				}
				return values, 0
			})
			db := modbusTestDB(t, tc.name, host, port, []uint16{10, 11, 12})
			defer db.Close()
			if _, err := db.Exec(`UPDATE connections SET options_json=json_set(options_json,'$.timeoutMs',150)`); err != nil {
				t.Fatal(err)
			}
			m := New()
			defer m.Close()
			if err := m.Sync(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			deadline := time.After(3 * time.Second)
			start := time.Now()
			for i, want := range tc.want {
				select {
				case req := <-requests:
					if req.quantity != want {
						t.Fatalf("request %d at %v: quantity %d, want %d", i+1, time.Since(start), req.quantity, want)
					}
					t.Logf("request %d quantity=%d at %v", i+1, req.quantity, time.Since(start))
				case <-deadline:
					t.Fatalf("no request %d observed", i+1)
				}
			}
			waitForValue(t, m, "00000000000000000000000000000001", int32(10))
			waitForValue(t, m, "00000000000000000000000000000002", int32(11))
			waitForValue(t, m, "00000000000000000000000000000003", int32(12))
		})
	}
}
