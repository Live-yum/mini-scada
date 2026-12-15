package collector

import (
	"context"
	"testing"
	"time"
)

// A one-point TCP block already had one retry via per-point fallback.
// Move it behind the other probes, without silently adding a third read.
func TestModbusTCPSingletonTimeoutDoesNotDelayAnotherUnitTwice(t *testing.T) {
	host, port, requests := fakeModbusServer(t, func(r modbusTestRequest) ([]uint16, byte) {
		if r.unit == 1 {
			return nil, 0
		}
		return []uint16{r.address}, 0
	})
	db := modbusTestDB(t, "singleton-fairness", host, port, []uint16{10})
	defer db.Close()
	const healthy = "00000000000000000000000000000002"
	isolationTestPoint(t, db, healthy, "c", `{"unit":2,"area":"holding","address":100,"type":"uint16","order":"AB"}`, "int32", "off")
	// Both points are due initially. The next regular scan must be distant
	// enough to distinguish an unexpected third fallback from a new scan.
	if _, err := db.Exec(`UPDATE connections SET options_json=json_set(options_json,'$.timeoutMs',100)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE points SET scan_ms=3000`); err != nil {
		t.Fatal(err)
	}
	m := New()
	defer m.Close()
	if err := m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for i, unit := range []byte{1, 2, 1} {
		select {
		case req := <-requests:
			if req.unit != unit || req.quantity != 1 {
				t.Fatalf("probe %d: got unit=%d quantity=%d, want unit=%d and one point", i+1, req.unit, req.quantity, unit)
			}
		case <-timer.C:
			t.Fatal("initial scan did not finish")
		}
	}
	waitForValue(t, m, healthy, int32(100))
	for {
		failed := m.Latest([]string{"00000000000000000000000000000001"})[0]
		if failed.Quality == "bad" && failed.Value == nil && m.States()["c"] == "connected" {
			select {
			case extra := <-requests:
				t.Fatalf("extra retry: %+v", extra)
			default:
				return
			}
		}
		select {
		case extra := <-requests:
			t.Fatalf("extra retry: %+v", extra)
		case <-timer.C:
			t.Fatalf("silent unit never reported Bad; last=%+v", failed)
		case <-time.After(5 * time.Millisecond):
		}
	}
}
