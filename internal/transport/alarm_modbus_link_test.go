package transport

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/collector"
)

// A loopback read-only Modbus endpoint. A normal register, standard exception
// and no response are three different observations of the same endpoint.
func localModbusAlarmFixture(t *testing.T) (int, *atomic.Uint32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mode := new(atomic.Uint32)
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			workers.Add(1)
			go func(c net.Conn) {
				defer workers.Done()
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(time.Second))
				var hdr [7]byte
				if _, err := io.ReadFull(c, hdr[:]); err != nil {
					return
				}
				length := int(binary.BigEndian.Uint16(hdr[4:6])) - 1
				if length != 5 {
					return
				}
				var request [5]byte
				if _, err := io.ReadFull(c, request[:]); err != nil || request[0] != 3 {
					return
				}
				var pdu []byte
				switch mode.Load() {
				case 1:
					pdu = []byte{0x83, 2}
				case 2:
					_, _ = io.Copy(io.Discard, c)
					return // client times out, server remains listening
				default:
					pdu = []byte{3, 2, 0, 21}
				}
				binary.BigEndian.PutUint16(hdr[4:6], uint16(1+len(pdu)))
				_, _ = c.Write(append(hdr[:], pdu...))
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); workers.Wait() })
	return listener.Addr().(*net.TCPAddr).Port, mode
}

func TestAlarmModbusTCPLinkIgnoresIllegalAddressAndAcknowledgesRecovery(t *testing.T) {
	port, mode := localModbusAlarmFixture(t)
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	h.s.collector = collector.New()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { h.s.shutdownBarrier(cancel, func() {}) })
	if err := h.s.startAlarmRuntime(ctx); err != nil {
		t.Fatal(err)
	}
	req := func(method, path string, body, out any) {
		t.Helper()
		r := h.do(method, "/api/v1"+path, body, true)
		if r.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body)
		}
		if out != nil {
			h.data(r, out)
		}
	}
	var conn, point, link struct{ ID string }
	if r := h.do("POST", "/api/v1/alarms/rules", map[string]any{"pointId": alarmHTTPPointID, "comparator": "modbus_tcp_link"}, true); r.Code != 409 {
		t.Fatalf("non-Modbus point accepted: %d", r.Code)
	}
	req("POST", "/connections", map[string]any{"name": "Modbus endpoint", "protocol": "modbus_tcp", "options": map[string]any{"host": "127.0.0.1", "port": port, "timeoutMs": 300}}, &conn)
	req("POST", "/points", map[string]any{"connectionId": conn.ID, "name": "PV", "code": "modbus-alarm-pv", "type": "int32", "source": map[string]any{"unit": 1, "area": "holding", "address": 100, "type": "uint16", "order": "AB"}, "scanMs": 100, "historyMode": "off"}, &point)
	req("POST", "/alarms/rules", map[string]any{"pointId": point.ID, "comparator": "modbus_tcp_link", "severity": "critical"}, &link)
	path := "/alarms/rules/" + link.ID
	get := func() []alarmEventJSON {
		var r struct{ Items []alarmEventJSON }
		req("GET", path+"/events", nil, &r)
		return r.Items
	}
	check := func(n int) []alarmEventJSON {
		t.Helper()
		end := time.Now().Add(5 * time.Second)
		for {
			e := get()
			if len(e) == n {
				return e
			}
			if time.Now().After(end) {
				t.Fatalf("want %d events, got %+v", n, e)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitQuality := func(q string) {
		t.Helper()
		end := time.Now().Add(5 * time.Second)
		for {
			value := h.s.collector.Latest([]string{point.ID})[0]
			if value.Quality == q {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("want %s, got %+v", q, value)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	req("POST", "/connections/"+conn.ID+"/start", nil, nil)
	waitQuality("good")
	mode.Store(1)
	waitQuality("bad")
	time.Sleep(230 * time.Millisecond)
	if e := get(); len(e) != 0 {
		t.Fatalf("illegal address reported as link alarm: %+v", e)
	}
	mode.Store(2)
	if e := check(1); e[0].Kind != alarm.EventActivated {
		t.Fatalf("no activation: %+v", e)
	}
	req("POST", path+"/activations/1/ack", nil, nil)
	if e := check(2); e[1].Kind != alarm.EventAcknowledged {
		t.Fatalf("no acknowledgement: %+v", e)
	}
	// A standard endpoint reply restores link health even though the point is
	// still unreadable. Acknowledge and recovery stay separate events.
	mode.Store(1)
	if e := check(3); e[2].Kind != alarm.EventRecovered {
		t.Fatalf("no recovery: %+v", e)
	}
	if v := h.s.collector.Latest([]string{point.ID})[0]; v.Quality != "bad" || v.Value != nil {
		t.Fatalf("link recovery fabricated value: %+v", v)
	}
	req("POST", "/connections/"+conn.ID+"/stop", nil, nil)
	time.Sleep(160 * time.Millisecond)
	if e := get(); len(e) != 3 {
		t.Fatalf("operator stop changed alarm: %+v", e)
	}
}
