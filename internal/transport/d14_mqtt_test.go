package transport

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"mini-scada/drivers/mqtt"
)

// D14 regression tests: stable MQTT client identity, configurable keepalive and
// clean session, duplicate broker+clientId detection, and opt-in device source
// time with correct quality/ordering semantics.

type d14Connect struct {
	clientID  string
	keepalive uint16
	clean     bool
}

func parseMQTTConnect(payload []byte) (d14Connect, error) {
	if len(payload) < 2 {
		return d14Connect{}, fmt.Errorf("short connect")
	}
	nameLen := int(binary.BigEndian.Uint16(payload[:2]))
	offset := 2 + nameLen
	if len(payload) < offset+4 {
		return d14Connect{}, fmt.Errorf("short variable header")
	}
	flags := payload[offset+1]
	keepalive := binary.BigEndian.Uint16(payload[offset+2 : offset+4])
	offset += 4
	if len(payload) < offset+2 {
		return d14Connect{}, fmt.Errorf("missing client id")
	}
	idLen := int(binary.BigEndian.Uint16(payload[offset : offset+2]))
	offset += 2
	if len(payload) < offset+idLen {
		return d14Connect{}, fmt.Errorf("truncated client id")
	}
	return d14Connect{clientID: string(payload[offset : offset+idLen]), keepalive: keepalive, clean: flags&0x02 != 0}, nil
}

type d14Broker struct {
	listener net.Listener
	connects chan d14Connect
	publish  chan []byte
	drop     chan struct{}
	errs     chan error
}

func startD14Broker(t *testing.T) *d14Broker {
	t.Helper()
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	b := &d14Broker{listener: listener, connects: make(chan d14Connect, 8), publish: make(chan []byte, 8), drop: make(chan struct{}, 1), errs: make(chan error, 8)}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			b.serve(conn)
		}
	}()
	return b
}

func (b *d14Broker) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	fixed := make([]byte, 1)
	if _, e := io.ReadFull(conn, fixed); e != nil || fixed[0]>>4 != 1 {
		select {
		case b.errs <- fmt.Errorf("connect header %x err %v", fixed[0], e):
		default:
		}
		return
	}
	_, payload, e := mqttPacket(conn)
	if e != nil {
		select {
		case b.errs <- fmt.Errorf("connect payload: %v", e):
		default:
		}
		return
	}
	info, e := parseMQTTConnect(payload)
	if e != nil {
		limit := len(payload)
		if limit > 48 {
			limit = 48
		}
		select {
		case b.errs <- fmt.Errorf("parse %v payload %x", e, payload[:limit]):
		default:
		}
		return
	}
	select {
	case b.connects <- info:
	default:
	}
	if _, e = conn.Write([]byte{0x20, 2, 0, 0}); e != nil {
		return
	}
	if _, e = io.ReadFull(conn, fixed); e != nil || fixed[0]>>4 != 8 {
		return
	}
	_, sub, e := mqttPacket(conn)
	if e != nil || len(sub) < 2 {
		return
	}
	if _, e = conn.Write([]byte{0x90, 3, sub[0], sub[1], 0}); e != nil {
		return
	}
	topic := []byte("test/d14")
	for {
		select {
		case raw := <-b.publish:
			frame := []byte{0x30, byte(2 + len(topic) + len(raw))}
			length := make([]byte, 2)
			binary.BigEndian.PutUint16(length, uint16(len(topic)))
			frame = append(frame, length...)
			frame = append(frame, topic...)
			frame = append(frame, raw...)
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, e = conn.Write(frame); e != nil {
				return
			}
		case <-b.drop:
			return
		}
	}
}

func (b *d14Broker) addr() string { return b.listener.Addr().String() }

func (b *d14Broker) nextConnect(t *testing.T) d14Connect {
	t.Helper()
	select {
	case info := <-b.connects:
		return info
	case brokerErr := <-b.errs:
		t.Fatalf("broker error: %v", brokerErr)
		return d14Connect{}
	case <-time.After(10 * time.Second):
		t.Fatal("broker never saw a CONNECT")
		return d14Connect{}
	}
}

func (b *d14Broker) publishJSON(t *testing.T, payload map[string]any) {
	t.Helper()
	raw, e := json.Marshal(payload)
	if e != nil {
		t.Fatal(e)
	}
	b.publish <- raw
}

type d14Identity struct {
	ClientID     string
	KeepaliveSec int
	CleanSession *bool
	Version      int
}

func (h *headerHarness) mqttConnection(name string, options map[string]any) (string, d14Identity) {
	h.t.Helper()
	res := h.do("POST", "/api/v1/connections", map[string]any{"name": name, "protocol": "mqtt", "options": options})
	if res.Code != 200 {
		h.t.Fatalf("create mqtt: %d %s", res.Code, res.Body)
	}
	var created struct {
		ID string `json:"id"`
	}
	h.data(res, &created)
	detail := h.detail(created.ID)
	var parsed mqtt.Options
	if e := json.Unmarshal(detail.Options, &parsed); e != nil {
		h.t.Fatalf("parse mqtt options: %v %s", e, detail.Options)
	}
	return created.ID, d14Identity{ClientID: parsed.ClientID, KeepaliveSec: parsed.KeepaliveSec, CleanSession: parsed.CleanSession, Version: detail.Version}
}

func (h *headerHarness) mqttPoint(connectionID, code string) string {
	h.t.Helper()
	res := h.do("POST", "/api/v1/points", map[string]any{"connectionId": connectionID, "code": code, "name": code, "type": "float64", "source": map[string]any{"topic": "test/d14", "jsonPath": "v", "timePath": "ts", "timeFormat": "unix", "timeUnit": "ms"}, "scanMs": 100, "historyMode": "all"})
	if res.Code != 200 {
		h.t.Fatalf("create mqtt point: %d %s", res.Code, res.Body)
	}
	var point struct {
		ID string `json:"id"`
	}
	h.data(res, &point)
	return point.ID
}

func (h *headerHarness) waitLatestValue(pointID string, want float64) map[string]any {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		value, ok := h.latestQuality(pointID)
		if ok && value["quality"] == "good" && value["value"] == want {
			return value
		}
		time.Sleep(20 * time.Millisecond)
	}
	value, _ := h.latestQuality(pointID)
	h.t.Fatalf("latest never became good %v: %v", want, value)
	return nil
}

func TestD14MQTTIdentityOptionsAndConflicts(t *testing.T) {
	h := newHeaderHarness(t)
	broker := "tcp://127.0.0.1:1883"
	base := map[string]any{"broker": broker, "timeoutMs": 1000, "qos": 0, "allowInsecure": true}
	connID, identity := h.mqttConnection("d14-default-id", base)
	want := mqtt.DefaultClientID(connID)
	if identity.ClientID != want {
		t.Fatalf("materialized clientId = %q, want %q", identity.ClientID, want)
	}
	if identity.KeepaliveSec != 0 || identity.CleanSession != nil {
		t.Fatalf("defaults changed: %+v", identity)
	}
	var stored string
	if e := h.db.QueryRow(`SELECT options_json FROM connections WHERE id=?`, connID).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(stored, want) {
		t.Fatalf("clientId not persisted: %s", stored)
	}
	// A second connection with the same broker+clientId is rejected instead of
	// silently fighting the first one off the broker.
	conflict := map[string]any{"broker": broker, "timeoutMs": 1000, "qos": 0, "allowInsecure": true, "clientId": want}
	if res := h.do("POST", "/api/v1/connections", map[string]any{"name": "d14-conflict", "protocol": "mqtt", "options": conflict}); res.Code != 409 {
		t.Fatalf("duplicate clientId accepted: %d %s", res.Code, res.Body)
	}
	// Custom identity, keepalive and clean-session=false are accepted and stored.
	custom := map[string]any{"broker": broker, "timeoutMs": 1000, "qos": 1, "allowInsecure": true, "clientId": "stable-d14-a", "keepaliveSec": 7, "cleanSession": false}
	customID, customIdentity := h.mqttConnection("d14-custom-id", custom)
	if customIdentity.ClientID != "stable-d14-a" || customIdentity.KeepaliveSec != 7 {
		t.Fatalf("custom identity not stored: %+v (id=%s)", customIdentity, customID)
	}
	if customIdentity.CleanSession == nil || *customIdentity.CleanSession {
		t.Fatalf("cleanSession=false not stored: %+v", customIdentity)
	}
	// Invalid values are rejected by the API.
	for _, bad := range []map[string]any{
		{"broker": broker, "timeoutMs": 1000, "qos": 0, "allowInsecure": true, "clientId": "bad id"},
		{"broker": broker, "timeoutMs": 1000, "qos": 0, "allowInsecure": true, "keepaliveSec": 3601},
		{"broker": broker, "timeoutMs": 1000, "qos": 0, "allowInsecure": true, "clientId": "stable-d14-b", "cleanSession": false, "keepaliveSec": -1},
	} {
		if res := h.do("POST", "/api/v1/connections", map[string]any{"name": "d14-bad", "protocol": "mqtt", "options": bad}); res.Code != 400 {
			t.Fatalf("invalid MQTT options accepted: %d %s %+v", res.Code, res.Body, bad)
		}
	}
}

func TestD14MQTTLegacyClientIDMigrationAndStartupConflict(t *testing.T) {
	h := newHeaderHarness(t)
	legacyID := strings.Repeat("b", 32)
	legacyOptions := `{"broker":"tcp://127.0.0.1:1883","timeoutMs":1000,"allowInsecure":true}`
	if _, e := h.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,?,?,?,?)`, legacyID, "legacy mqtt", "mqtt", legacyOptions, 0, 0); e != nil {
		t.Fatal(e)
	}
	if e := runStartupConnectionMigrations(context.Background(), h.db, t.TempDir()); e != nil {
		t.Fatalf("migration: %v", e)
	}
	var migrated string
	if e := h.db.QueryRow(`SELECT options_json FROM connections WHERE id=?`, legacyID).Scan(&migrated); e != nil {
		t.Fatal(e)
	}
	var parsed mqtt.Options
	if e := json.Unmarshal([]byte(migrated), &parsed); e != nil {
		t.Fatal(e)
	}
	want := mqtt.DefaultClientID(legacyID)
	if parsed.ClientID != want {
		t.Fatalf("legacy clientId = %q, want %q", parsed.ClientID, want)
	}
	if e := runStartupConnectionMigrations(context.Background(), h.db, t.TempDir()); e != nil {
		t.Fatalf("idempotent migration: %v", e)
	}
	if e := h.db.QueryRow(`SELECT options_json FROM connections WHERE id=?`, legacyID).Scan(&migrated); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(migrated, want) {
		t.Fatalf("second startup changed the clientId: %s", migrated)
	}
	// An already-conflicting database fails startup loudly instead of kicking.
	dupOptions := `{"broker":"tcp://127.0.0.1:2883","timeoutMs":1000,"allowInsecure":true,"clientId":"shared-d14"}`
	for _, id := range []string{strings.Repeat("c", 32), strings.Repeat("d", 32)} {
		if _, e := h.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,?,?,?,?)`, id, "dup "+id, "mqtt", dupOptions, 0, 0); e != nil {
			t.Fatal(e)
		}
	}
	if e := runStartupConnectionMigrations(context.Background(), h.db, t.TempDir()); e == nil {
		t.Fatal("startup accepted two connections with the same broker and clientId")
	} else if !strings.Contains(e.Error(), "clientId") {
		t.Fatalf("startup conflict message: %v", e)
	}
}

func TestD14MQTTSourceTimeQualityAndStableIdentity(t *testing.T) {
	h := newHeaderHarness(t)
	broker := startD14Broker(t)
	options := map[string]any{"broker": "tcp://" + broker.addr(), "timeoutMs": 2000, "qos": 0, "allowInsecure": true}
	connID, identity := h.mqttConnection("d14-source-time", options)
	wantID := mqtt.DefaultClientID(connID)
	if identity.ClientID != wantID {
		t.Fatalf("clientId = %q, want %q", identity.ClientID, wantID)
	}
	point := h.mqttPoint(connID, "D14-TS")
	h.start(connID)
	first := broker.nextConnect(t)
	if first.clientID != wantID {
		t.Fatalf("CONNECT clientId = %q, want %q", first.clientID, wantID)
	}
	if first.keepalive != mqtt.DefaultKeepaliveSec {
		t.Fatalf("CONNECT keepalive = %d, want %d", first.keepalive, mqtt.DefaultKeepaliveSec)
	}
	if !first.clean {
		t.Fatal("CONNECT clean session = false by default")
	}
	nowMS := time.Now().UTC().UnixMilli()
	broker.publishJSON(t, map[string]any{"v": 10.0, "ts": nowMS})
	value := h.waitLatestValue(point, 10)
	sourceText, ok := value["sourceTime"].(string)
	if !ok {
		t.Fatalf("sourceTime missing from sample: %v", value)
	}
	sourceTime, e := time.Parse(time.RFC3339Nano, sourceText)
	if e != nil || sourceTime.UnixMilli() != nowMS {
		t.Fatalf("sourceTime = %v (%v), want %d", sourceText, e, nowMS)
	}
	// A future device time is never good and never overwrites the live value.
	broker.publishJSON(t, map[string]any{"v": 99.0, "ts": time.Now().UTC().Add(time.Hour).UnixMilli()})
	time.Sleep(300 * time.Millisecond)
	value, _ = h.latestQuality(point)
	if value["quality"] != "good" || value["value"] != 10.0 {
		t.Fatalf("future source time overwrote the live value: %v", value)
	}
	// A malformed device time is a bad sample, never a good one.
	broker.publishJSON(t, map[string]any{"v": 77.0, "ts": "not-a-time"})
	h.waitQuality(point, "bad")
	value, _ = h.latestQuality(point)
	if value["value"] != nil {
		t.Fatalf("bad source time kept a value: %v", value)
	}
	// A newer valid source time becomes current; an older source time later does
	// not overwrite the newer value.
	newerMS := time.Now().UTC().Add(time.Second).UnixMilli()
	broker.publishJSON(t, map[string]any{"v": 30.0, "ts": newerMS})
	h.waitLatestValue(point, 30)
	broker.publishJSON(t, map[string]any{"v": 20.0, "ts": time.Now().UTC().Add(-5 * time.Minute).UnixMilli()})
	time.Sleep(300 * time.Millisecond)
	value, _ = h.latestQuality(point)
	if value["value"] != 30.0 || value["quality"] != "good" {
		t.Fatalf("older source time overwrote the newer value: %v", value)
	}
	// Reconnects reuse the same stable identity instead of a fresh random one.
	broker.drop <- struct{}{}
	second := broker.nextConnect(t)
	if second.clientID != wantID {
		t.Fatalf("reconnect clientId = %q, want %q", second.clientID, wantID)
	}
	if !second.clean || second.keepalive != mqtt.DefaultKeepaliveSec {
		t.Fatalf("reconnect session options changed: %+v", second)
	}
	h.stop(connID)
}
