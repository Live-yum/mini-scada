package transport

import (
	"context"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/collector"
)

func TestAlarmPointExpiryFromLocalMQTTSilence(t *testing.T) {
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	broker := startD14Broker(t)
	t.Cleanup(func() {
		select {
		case broker.drop <- struct{}{}:
		default:
		}
	})
	h.s.collector = collector.New()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { h.s.shutdownBarrier(cancel, func() {}) })
	if err := h.s.startAlarmRuntime(ctx); err != nil {
		t.Fatal(err)
	}
	var connection, point, definition struct{ ID string }
	request := func(method, path string, data, result any) {
		t.Helper()
		r := h.do(method, "/api/v1"+path, data, true)
		if r.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body)
		}
		if result != nil {
			h.data(r, result)
		}
	}
	request("POST", "/connections", map[string]any{"name": "quiet broker", "protocol": "mqtt", "options": map[string]any{"broker": "tcp://" + broker.addr(), "allowInsecure": true, "timeoutMs": 1000}}, &connection)
	request("POST", "/points", map[string]any{"connectionId": connection.ID, "name": "PV", "code": "quiet-pv", "type": "float64", "source": map[string]any{"topic": "test/d14", "jsonPath": "v"}, "scanMs": 100, "historyMode": "off"}, &point)
	if _, err := h.s.db.Exec("UPDATE points SET max_silence_ms=350 WHERE id=?", point.ID); err != nil {
		t.Fatal(err)
	}
	request("POST", "/alarms/rules", map[string]any{"pointId": point.ID, "comparator": "stale"}, &definition)
	var roundtrip struct{ Rules []alarmRuleView }
	request("GET", "/alarms/rules?pointId="+point.ID, nil, &roundtrip)
	if len(roundtrip.Rules) != 1 || roundtrip.Rules[0].Comparator != alarm.Stale || roundtrip.Rules[0].Threshold != nil || roundtrip.Rules[0].Target != nil {
		t.Fatalf("unexpected rule projection: %+v", roundtrip)
	}
	prefix := "/alarms/rules/" + definition.ID
	events := func(want int) []alarmEventJSON {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for {
			var result struct{ Items []alarmEventJSON }
			request("GET", prefix+"/events", nil, &result)
			if len(result.Items) == want {
				return result.Items
			}
			if time.Now().After(until) {
				t.Fatalf("want %d events, got %+v", want, result.Items)
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	request("POST", "/connections/"+connection.ID+"/start", nil, nil)
	broker.nextConnect(t)
	// A connection that has never produced a value is Unknown, not stale.
	time.Sleep(500 * time.Millisecond)
	events(0)
	broker.publishJSON(t, map[string]any{"v": 9})
	active := events(1)
	if active[0].Kind != alarm.EventActivated {
		t.Fatalf("stale timeout didn't activate: %+v", active)
	}
	// Silence is independent of link health: the wire is still connected.
	got := h.s.collector.Latest([]string{point.ID})[0]
	if got.Quality != "stale" || !got.FreshnessExpired || got.ConnectionState != "connected" {
		t.Fatalf("wrong collector verdict: %+v", got)
	}
	request("POST", prefix+"/activations/1/ack", nil, nil)
	ack := events(2)
	if ack[1].Kind != alarm.EventAcknowledged {
		t.Fatalf("wrong ack: %+v", ack)
	}
	broker.publishJSON(t, map[string]any{"v": "not numeric"})
	time.Sleep(70 * time.Millisecond)
	events(2)
	// Same physical value as before still counts as fresh after a timeout.
	broker.publishJSON(t, map[string]any{"v": 9})
	history := events(3)
	if history[2].Kind != alarm.EventRecovered || history[2].ActivationSequence != "1" {
		t.Fatalf("fresh sample didn't recover: %+v", history)
	}
	request("POST", "/connections/"+connection.ID+"/stop", nil, nil)
}
