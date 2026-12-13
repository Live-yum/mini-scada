package collector

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"mini-scada/internal/historian"
	_ "modernc.org/sqlite"
)

func TestOPCUAPollBadStatusReachesLatestAndHistory(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(portText)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewNodeNameSpace(s, "urn:collector-poll-quality")
	nodeID := ua.NewStringNodeID(ns.ID(), "Tag")
	var status atomic.Uint32
	status.Store(uint32(ua.StatusOK))
	node := server.NewVariableNode(nodeID, "Tag", func() *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue | ua.DataValueStatusCode, Value: ua.MustVariant(float64(21.5)), Status: ua.StatusCode(status.Load())}
	})
	ns.AddNode(node)
	if err = s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB); CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT)`); err != nil {
		t.Fatal(err)
	}
	options := fmt.Sprintf(`{"endpoint":"opc.tcp://127.0.0.1:%d","timeoutMs":2000,"allowInsecure":true,"sampleMode":"poll"}`, port)
	if _, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c',?,1,'opcua'); INSERT INTO points VALUES('p','c','{"namespaceUri":"urn:collector-poll-quality","identifier":"s=Tag"}',100,'1','0',0,1,0,'float64','{}')`, options); err != nil {
		t.Fatal(err)
	}
	addHistoryColumns(t, db)
	if _, err = db.Exec(`UPDATE points SET history_mode='interval', history_ms=100 WHERE id='p'`); err != nil {
		t.Fatal(err)
	}
	sink := &qualityHistorySink{events: make(chan historian.Event, 128)}
	m := New()
	defer m.Close()
	if err = m.AttachHistory(sink); err != nil {
		t.Fatal(err)
	}
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	waitLatest := func(want string) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			sample := m.Latest([]string{"p"})[0]
			if sample.Quality == want {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("latest quality did not become %q: %+v", want, m.Latest([]string{"p"})[0])
	}
	waitLatest("good")
	for _, tc := range []struct {
		status ua.StatusCode
		want   string
	}{{ua.StatusUncertain, "uncertain"}, {ua.StatusBad, "bad"}, {ua.StatusOK, "good"}} {
		status.Store(uint32(tc.status))
		waitLatest(tc.want)
	}
	deadline := time.After(5 * time.Second)
	seen := map[string]bool{}
	for {
		select {
		case event := <-sink.events:
			if event.Sample.Quality != "" {
				seen[event.Sample.Quality] = true
			}
			if seen["bad"] && seen["uncertain"] {
				return
			}
		case <-deadline:
			t.Fatalf("history qualities recorded: %v", seen)
		}
	}
}

// TestOPCUAPollBadStatusNeverKeepsValue reproduces the review's F-01 case end to
// end: a real OPC UA server returns a Bad status that still carries a value, and
// the point also has a limit that would make the conversion "uncertain". Bad must
// win the merge, the live value and the history value must be nil, and a later
// Good status only downgrades to uncertain (value retained) via out-of-limits.
func TestOPCUAPollBadStatusNeverKeepsValue(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(portText)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewNodeNameSpace(s, "urn:collector-poll-bad-value")
	nodeID := ua.NewStringNodeID(ns.ID(), "Tag")
	var status atomic.Uint32
	status.Store(uint32(ua.StatusBad))
	node := server.NewVariableNode(nodeID, "Tag", func() *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue | ua.DataValueStatusCode, Value: ua.MustVariant(float64(42)), Status: ua.StatusCode(status.Load())}
	})
	ns.AddNode(node)
	if err = s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB); CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT)`); err != nil {
		t.Fatal(err)
	}
	options := fmt.Sprintf(`{"endpoint":"opc.tcp://127.0.0.1:%d","timeoutMs":2000,"allowInsecure":true,"sampleMode":"poll"}`, port)
	if _, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c',?,1,'opcua')`, options); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO points(id,connection_id,source_json,scan_ms,scale,offset,invert,enabled,archived,type,limits_json) VALUES('p','c',?,100,'1','0',0,1,0,'float64',?)`, `{"namespaceUri":"urn:collector-poll-bad-value","identifier":"s=Tag"}`, `{"max":10}`); err != nil {
		t.Fatal(err)
	}
	addHistoryColumns(t, db)
	if _, err = db.Exec(`UPDATE points SET history_mode='interval', history_ms=100 WHERE id='p'`); err != nil {
		t.Fatal(err)
	}
	sink := &qualityHistorySink{events: make(chan historian.Event, 64)}
	m := New()
	defer m.Close()
	if err = m.AttachHistory(sink); err != nil {
		t.Fatal(err)
	}
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	waitLatest := func(want string) Sample {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if sample := m.Latest([]string{"p"})[0]; sample.Quality == want {
				return sample
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("latest quality did not become %q: %+v", want, m.Latest([]string{"p"})[0])
		return Sample{}
	}

	// Bad status with a decodable value plus an out-of-limits conversion: bad
	// must not be promoted to uncertain and the value must be cleared.
	sample := waitLatest("bad")
	if sample.Value != nil {
		t.Fatalf("bad sample kept a value: %+v", sample)
	}
	deadline := time.After(5 * time.Second)
	archivedBad := false
	for !archivedBad {
		select {
		case event := <-sink.events:
			if event.Sample.Quality == "bad" {
				if event.Sample.Value != nil {
					t.Fatalf("bad history sample kept a value: %+v", event.Sample)
				}
				archivedBad = true
			}
		case <-deadline:
			t.Fatal("bad quality sample was not archived")
		}
	}

	// A Good status with the same out-of-limits value is uncertain, not bad, and
	// keeps the finite value for operators.
	status.Store(uint32(ua.StatusOK))
	sample = waitLatest("uncertain")
	if sample.Value != float64(42) {
		t.Fatalf("uncertain sample lost its value: %+v", sample)
	}
}
