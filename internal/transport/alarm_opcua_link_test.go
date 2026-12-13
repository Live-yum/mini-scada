package transport

import (
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	opcserver "github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"mini-scada/internal/alarm"
	"mini-scada/internal/collector"
)

func TestAlarmOPCUALinkIsIndependentOfBadNodeStatus(t *testing.T) {
	for _, mode := range []string{"poll", "subscription"} {
		t.Run(mode, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := listener.Addr().(*net.TCPAddr).Port
			_ = listener.Close()
			var bad atomic.Bool
			var sim *opcserver.Server
			var nodeID *ua.NodeID
			start := func() {
				t.Helper()
				sim = opcserver.New(opcserver.EndPoint("127.0.0.1", port), opcserver.EnableSecurity("None", ua.MessageSecurityModeNone), opcserver.EnableAuthMode(ua.UserTokenTypeAnonymous))
				ns := opcserver.NewNodeNameSpace(sim, "urn:mini-scada-alarm-link")
				nodeID = ua.NewStringNodeID(ns.ID(), "Pump")
				ns.AddNode(opcserver.NewVariableNode(nodeID, "Pump", func() *ua.DataValue {
					if bad.Load() {
						return &ua.DataValue{EncodingMask: ua.DataValueStatusCode, Status: ua.StatusBadNoData}
					}
					return &ua.DataValue{EncodingMask: ua.DataValueValue, Value: ua.MustVariant(float64(26))}
				}))
				if err := sim.Start(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			stop := func() {
				if sim != nil {
					_ = sim.Close()
					sim = nil
				}
			}
			start()
			t.Cleanup(stop)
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
			req("POST", "/connections", map[string]any{"name": "Local OPC UA", "protocol": "opcua", "options": map[string]any{
				"endpoint": fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), "allowInsecure": true, "timeoutMs": 1200, "sampleMode": mode}}, &conn)
			req("POST", "/points", map[string]any{"connectionId": conn.ID, "name": "PV", "code": "opcua-alarm-pv", "type": "float64",
				"source": map[string]any{"namespaceUri": "urn:mini-scada-alarm-link", "identifier": "s=Pump"}, "scanMs": 100, "historyMode": "off"}, &point)
			req("POST", "/alarms/rules", map[string]any{"pointId": point.ID, "comparator": "opcua_link", "severity": "critical"}, &link)
			path := "/alarms/rules/" + link.ID
			get := func() []alarmEventJSON {
				var v struct{ Items []alarmEventJSON }
				req("GET", path+"/events", nil, &v)
				return v.Items
			}
			waitEvents := func(n int) []alarmEventJSON {
				t.Helper()
				end := time.Now().Add(10 * time.Second)
				for {
					events := get()
					if len(events) == n {
						return events
					}
					if time.Now().After(end) {
						t.Fatalf("want %d events, got %+v", n, events)
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			waitValue := func(quality string) collector.Sample {
				t.Helper()
				end := time.Now().Add(10 * time.Second)
				for {
					v := h.s.collector.Latest([]string{point.ID})[0]
					if v.Quality == quality {
						return v
					}
					if time.Now().After(end) {
						t.Fatalf("want quality %s, got %+v", quality, v)
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			req("POST", "/connections/"+conn.ID+"/start", nil, nil)
			waitValue("good")
			bad.Store(true)
			sim.ChangeNotification(nodeID)
			if v := waitValue("bad"); v.Value != nil || v.ConnectionState != "connected" {
				t.Fatalf("bad node polluted link or value: %+v", v)
			}
			time.Sleep(280 * time.Millisecond)
			if e := get(); len(e) != 0 {
				t.Fatalf("bad point raised transport alarm: %+v", e)
			}
			stop()
			if e := waitEvents(1); e[0].Kind != alarm.EventActivated {
				t.Fatalf("not activated: %+v", e)
			}
			req("POST", path+"/activations/1/ack", nil, nil)
			if e := waitEvents(2); e[1].Kind != alarm.EventAcknowledged {
				t.Fatalf("not acknowledged: %+v", e)
			}
			start()
			if e := waitEvents(3); e[2].Kind != alarm.EventRecovered {
				t.Fatalf("not recovered: %+v", e)
			}
			if v := waitValue("bad"); v.Value != nil {
				t.Fatalf("restored session fabricated a value: %+v", v)
			}
			bad.Store(false)
			sim.ChangeNotification(nodeID)
			if v := waitValue("good"); v.Value != float64(26) {
				t.Fatalf("new point did not recover: %+v", v)
			}
			req("POST", "/connections/"+conn.ID+"/stop", nil, nil)
			time.Sleep(250 * time.Millisecond)
			if e := get(); len(e) != 3 {
				t.Fatalf("operator stop raised event: %+v", e)
			}
		})
	}
}
