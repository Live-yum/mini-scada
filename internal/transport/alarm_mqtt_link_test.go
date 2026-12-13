package transport

import (
	"context"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/collector"
)

type captureMQTTEndpointState func(id, state, reason string)

func (f captureMQTTEndpointState) RecordConnectionState(id, state, reason string) {
	f(id, state, reason)
}

func TestAlarmMQTTLinkDistinguishesSilenceBadDataAndConfirmedReconnect(t *testing.T) {
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	b := startD14Broker(t)
	t.Cleanup(func() {
		select {
		case b.drop <- struct{}{}:
		default:
		}
	})
	h.s.collector = collector.New()
	transitions := make(chan [3]string, 32)
	h.s.collector.AttachStateRecorder(captureMQTTEndpointState(func(id, state, reason string) {
		select {
		case transitions <- [3]string{id, state, reason}:
		default:
		}
	}))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { h.s.shutdownBarrier(cancel, func() {}) })
	if err := h.s.startAlarmRuntime(ctx); err != nil {
		t.Fatal(err)
	}
	var connection, point, link, stale struct{ ID string }
	request := func(method, path string, body, out any) {
		t.Helper()
		r := h.do(method, "/api/v1"+path, body, true)
		if r.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body)
		}
		if out != nil {
			h.data(r, out)
		}
	}
	if r := h.do("POST", "/api/v1/alarms/rules", map[string]any{"pointId": alarmHTTPPointID, "comparator": "mqtt_link"}, true); r.Code != 409 {
		t.Fatalf("expected rejection for non-MQTT point: %d %s", r.Code, r.Body)
	}
	request("POST", "/connections", map[string]any{"name": "local reconnect test", "protocol": "mqtt", "options": map[string]any{"broker": "tcp://" + b.addr(), "allowInsecure": true, "timeoutMs": 1000}}, &connection)
	request("POST", "/points", map[string]any{"connectionId": connection.ID, "name": "PV", "code": "mqtt-comm-pv", "type": "float64", "source": map[string]any{"topic": "test/d14", "jsonPath": "v"}, "scanMs": 100, "historyMode": "off"}, &point)
	if _, err := h.s.db.Exec("UPDATE points SET max_silence_ms=200 WHERE id=?", point.ID); err != nil {
		t.Fatal(err)
	}
	request("POST", "/alarms/rules", map[string]any{"pointId": point.ID, "comparator": "mqtt_link"}, &link)
	request("POST", "/alarms/rules", map[string]any{"pointId": point.ID, "comparator": "stale"}, &stale)
	endpoint := "/connections/" + connection.ID
	pollEvents := func(id string, n int) []alarmEventJSON {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for {
			var result struct{ Items []alarmEventJSON }
			request("GET", "/alarms/rules/"+id+"/events", nil, &result)
			if len(result.Items) == n {
				return result.Items
			}
			if time.Now().After(until) {
				t.Fatalf("rule %s want %d events got %+v", id, n, result.Items)
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	request("POST", endpoint+"/start", nil, nil)
	b.nextConnect(t)
	waitLink := func(want string) {
		t.Helper()
		end := time.Now().Add(5 * time.Second)
		for {
			state := h.s.collector.States()[connection.ID]
			if state == want {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("connection status = %q, want %q", state, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// SUBACK is sufficient evidence even when no point has reported a value.
	waitLink("connected")
	b.publishJSON(t, map[string]any{"v": 12})
	if e := pollEvents(stale.ID, 1); e[0].Kind != alarm.EventActivated {
		t.Fatal("stale", e)
	}
	pollEvents(link.ID, 0)
	b.publishJSON(t, map[string]any{"v": "bad payload"})
	deadline := time.Now().Add(3 * time.Second)
	for {
		val := h.s.collector.Latest([]string{point.ID})[0]
		if val.Quality == "bad" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bad payload never reached the point: %+v", val)
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitLink("connected")
	pollEvents(link.ID, 0)
	b.drop <- struct{}{}
	if e := pollEvents(link.ID, 1); e[0].Kind != alarm.EventActivated {
		t.Fatal("link lost", e)
	}
	// The connection may already have recovered when the durable event is
	// read; validate the recorded disconnect, not a transient sampled state.
	loss := false
	for !loss {
		select {
		case state := <-transitions:
			loss = state == [3]string{connection.ID, "reconnecting", "mqtt_subscription_unavailable"}
		case <-time.After(3 * time.Second):
			t.Fatal("missing MQTT disconnect state transition")
		}
	}
	request("POST", "/alarms/rules/"+link.ID+"/activations/1/ack", nil, nil)
	b.nextConnect(t)
	waitLink("connected")
	// Broker acknowledged subscription; no new payload has been sent. This
	// confirms only the link: the point itself must still be considered stale.
	if e := pollEvents(link.ID, 3); e[1].Kind != alarm.EventAcknowledged || e[2].Kind != alarm.EventRecovered {
		t.Fatal("link restored", e)
	}
	pollEvents(stale.ID, 1)
	request("POST", endpoint+"/stop", nil, nil)
	time.Sleep(80 * time.Millisecond)
	pollEvents(link.ID, 3)
}
