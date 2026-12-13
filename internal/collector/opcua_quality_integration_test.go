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

type qualityHistorySink struct {
	events chan historian.Event
}

func (s *qualityHistorySink) InstallContext(context.Context, string, uint64, map[string]historian.Policy) error {
	return nil
}
func (s *qualityHistorySink) Publish(event historian.Event) bool {
	select {
	case s.events <- event:
	default:
	}
	return true
}
func (s *qualityHistorySink) Barrier(context.Context) error { return nil }

func TestOPCUASubscriptionBadStatusReachesHistory(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(portText)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewNodeNameSpace(s, "urn:collector-quality")
	nodeID := ua.NewStringNodeID(ns.ID(), "Tag")
	var status atomic.Uint32
	status.Store(uint32(ua.StatusOK))
	node := server.NewVariableNode(nodeID, "Tag", func() *ua.DataValue {
		current := ua.StatusCode(status.Load())
		if current == ua.StatusBadNoData {
			return &ua.DataValue{EncodingMask: ua.DataValueStatusCode, Status: current}
		}
		return &ua.DataValue{EncodingMask: ua.DataValueValue | ua.DataValueStatusCode, Value: ua.MustVariant(float64(21.5)), Status: current}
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
	options := fmt.Sprintf(`{"endpoint":"opc.tcp://127.0.0.1:%d","timeoutMs":2000,"allowInsecure":true,"sampleMode":"subscription"}`, port)
	if _, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c',?,1,'opcua'); INSERT INTO points VALUES('p','c','{"namespaceUri":"urn:collector-quality","identifier":"s=Tag"}',1000,'1','0',0,1,0,'float64','{}')`, options); err != nil {
		t.Fatal(err)
	}
	addHistoryColumns(t, db)
	if _, err = db.Exec(`UPDATE points SET history_mode='interval', history_ms=1000 WHERE id='p'`); err != nil {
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
	waitLatest := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			sample := m.Latest([]string{"p"})[0]
			if sample.Quality == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("latest quality did not become %q: %+v", want, m.Latest([]string{"p"})[0])
	}
	waitLatest("good")
	status.Store(uint32(ua.StatusBad))
	s.ChangeNotification(nodeID)
	waitLatest("bad")
	deadline := time.After(5 * time.Second)
	for {
		select {
		case event := <-sink.events:
			if event.Sample.Quality == "bad" {
				goto statusOnly
			}
		case <-deadline:
			t.Fatal("bad quality sample was not archived")
		}
	}
statusOnly:
	before := m.Latest([]string{"p"})[0].Revision
	status.Store(uint32(ua.StatusBadNoData))
	s.ChangeNotification(nodeID)
	end := time.Now().Add(5 * time.Second)
	for {
		latest := m.Latest([]string{"p"})[0]
		if latest.Revision > before && latest.RawQuality == ua.StatusBadNoData.Error() {
			if latest.Quality != "bad" || latest.Value != nil {
				t.Fatalf("status-only notification exposed a false value: %+v", latest)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("status-only notification was not processed: %+v", latest)
		}
		time.Sleep(20 * time.Millisecond)
	}
	status.Store(uint32(ua.StatusOK))
	s.ChangeNotification(nodeID)
	waitLatest("good")
	if got := m.Latest([]string{"p"})[0].Value; got != float64(21.5) {
		t.Fatalf("fresh value did not recover without restart: %+v", got)
	}

}
