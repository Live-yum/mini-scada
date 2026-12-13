package collector

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	_ "modernc.org/sqlite"
)

func TestOPCUASubscriptionCollector(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(portText)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewNodeNameSpace(s, "urn:collector-subscription")
	nodeID := ua.NewStringNodeID(ns.ID(), "Tag")
	// The value lives in an atomic and is served by the node callback so the
	// test's write never races with a server goroutine reading a namespace map.
	// A changed value is published with an explicit change notification, which
	// is the supported way to notify subscribers without SetAttribute.
	var valueBits atomic.Uint64
	valueBits.Store(math.Float64bits(21.5))
	ns.AddNode(server.NewVariableNode(nodeID, "Tag", func() *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue, Value: ua.MustVariant(math.Float64frombits(valueBits.Load()))}
	}))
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
	_, err = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB); CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT)`)
	if err != nil {
		t.Fatal(err)
	}
	options := fmt.Sprintf(`{"endpoint":"opc.tcp://127.0.0.1:%d","timeoutMs":2000,"allowInsecure":true,"sampleMode":"subscription"}`, port)
	_, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c',?,1,'opcua'); INSERT INTO points VALUES('p','c','{"namespaceUri":"urn:collector-subscription","identifier":"s=Tag"}',1000,'1','0',0,1,0,'float64','{}')`, options)
	if err != nil {
		t.Fatal(err)
	}
	addHistoryColumns(t, db)
	m := New()
	defer m.Close()
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	waitValue := func(want float64) {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			v := m.Latest([]string{"p"})[0]
			if v.Quality == "good" && v.Value == want && v.Source == "opcua" {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("no subscription value %v: %+v", want, m.Latest([]string{"p"})[0])
	}
	waitValue(21.5)
	valueBits.Store(math.Float64bits(22.5))
	s.ChangeNotification(nodeID)
	waitValue(22.5)
}
