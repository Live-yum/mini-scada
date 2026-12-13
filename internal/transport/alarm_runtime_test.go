package transport

import (
	"context"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/collector"
)

func TestAlarmRuntimeFromLocalSimulatorWhenHistoryIsOff(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	h.s.collector = collector.New()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { h.s.shutdownBarrier(cancel, func() {}) })
	if err := h.s.startAlarmRuntime(ctx); err != nil {
		t.Fatal(err)
	}
	conn := h.do("POST", "/api/v1/connections", map[string]any{"name": "alarm-e2e-isolated", "protocol": "simulator"}, true)
	if conn.Code != 200 {
		t.Fatalf("create simulator: %d %s", conn.Code, conn.Body)
	}
	var connection struct{ ID string }
	h.data(conn, &connection)
	point := h.do("POST", "/api/v1/points", map[string]any{"connectionId": connection.ID, "name": "pv", "code": "pv-alarm-e2e", "type": "float64", "scanMs": 100, "historyMode": "off", "source": map[string]any{"kind": "constant", "value": 12}}, true)
	if point.Code != 200 {
		t.Fatalf("create point: %d %s", point.Code, point.Body)
	}
	var p struct{ ID string }
	h.data(point, &p)
	created := h.do("POST", "/api/v1/alarms/rules", map[string]any{"pointId": p.ID, "comparator": "high", "threshold": 10}, true)
	if created.Code != 200 {
		t.Fatalf("create rule: %d %s", created.Code, created.Body)
	}
	var rule struct{ ID string }
	h.data(created, &rule)
	if start := h.do("POST", "/api/v1/connections/"+connection.ID+"/start", nil, true); start.Code != 200 {
		t.Fatalf("start isolated simulator: %d %s", start.Code, start.Body)
	}
	prefix := "/api/v1/alarms/rules/" + rule.ID
	read := func() []alarmEventJSON {
		res := h.do("GET", prefix+"/events", nil, true)
		if res.Code != 200 {
			t.Fatalf("ledger: %d %s", res.Code, res.Body)
		}
		var records struct{ Items []alarmEventJSON }
		h.data(res, &records)
		return records.Items
	}
	wait := func(n int) []alarmEventJSON {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for {
			events := read()
			if len(events) == n {
				return events
			}
			if time.Now().After(until) {
				t.Fatalf("want %d ledger events, got %+v", n, events)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if entries := wait(1); entries[0].Kind != alarm.EventActivated {
		t.Fatal(entries)
	}
	stop := h.do("POST", "/api/v1/connections/"+connection.ID+"/stop", nil, true)
	if stop.Code != 200 {
		t.Fatalf("stop simulator: %d %s", stop.Code, stop.Body)
	}
	time.Sleep(150 * time.Millisecond)
	if entries := read(); len(entries) != 1 {
		t.Fatalf("connection loss fabricated recovery: %+v", entries)
	}
	ack := h.do("POST", prefix+"/activations/1/ack", nil, true)
	if ack.Code != 200 {
		t.Fatalf("ack: %d %s", ack.Code, ack.Body)
	}
	if entries := wait(2); entries[1].Kind != alarm.EventAcknowledged {
		t.Fatal(entries)
	}
	if _, err := h.s.db.Exec("UPDATE points SET source_json=? WHERE id=?", `{"kind":"constant","value":2}`, p.ID); err != nil {
		t.Fatal(err)
	}
	start := h.do("POST", "/api/v1/connections/"+connection.ID+"/start", nil, true)
	if start.Code != 200 {
		t.Fatalf("restart simulator: %d %s", start.Code, start.Body)
	}
	entries := wait(3)
	if entries[2].Kind != alarm.EventRecovered || entries[2].ActivationSequence != "1" {
		t.Fatalf("recovery %+v", entries)
	}
}
