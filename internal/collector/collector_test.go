package collector

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"mini-scada/drivers/modbus"
	_ "modernc.org/sqlite"
)

func modbusSample(value any, received time.Time) modbus.Sample {
	return modbus.Sample{Value: value, Received: received}
}
func addHistoryColumns(t *testing.T, db *sql.DB) {
	t.Helper()
	_, e := db.Exec(`ALTER TABLE points ADD COLUMN history_mode TEXT NOT NULL DEFAULT 'off'; ALTER TABLE points ADD COLUMN history_ms INTEGER NOT NULL DEFAULT 1000; ALTER TABLE points ADD COLUMN deadband REAL NOT NULL DEFAULT 0; ALTER TABLE points ADD COLUMN max_silence_ms INTEGER NOT NULL DEFAULT 60000`)
	if e != nil {
		t.Fatal(e)
	}
}

func TestOPCUACollector(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(portText)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewMapNamespace(s, "urn:collector-test")
	ns.Data["Tag"] = float64(21.5)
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
	_, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c',?,1,'opcua'); INSERT INTO points VALUES('p','c','{"namespaceUri":"urn:collector-test","identifier":"s=Tag"}',1000,'1','0',0,1,0,'float64','{}')`, fmt.Sprintf(`{"endpoint":"opc.tcp://127.0.0.1:%d","timeoutMs":2000,"allowInsecure":true}`, port))
	if err != nil {
		t.Fatal(err)
	}
	addHistoryColumns(t, db)
	m := New()
	defer m.Close()
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		v := m.Latest([]string{"p"})[0]
		if v.Quality == "good" {
			if v.Value != 21.5 || v.Source != "opcua" {
				t.Fatalf("sample: %+v", v)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no good sample: %+v", m.Latest([]string{"p"})[0])
}

func TestModbusCollectionAndStop(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	var mu sync.Mutex
	var requests [][]byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				req := make([]byte, 12)
				if _, e := io.ReadFull(c, req); e != nil {
					return
				}
				mu.Lock()
				requests = append(requests, append([]byte(nil), req...))
				mu.Unlock()
				_, _ = c.Write([]byte{req[0], req[1], 0, 0, 0, 7, req[6], 3, 4, 0x42, 0x28, 0, 0})
			}()
		}
	}()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB); CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT);`)
	if e != nil {
		t.Fatal(e)
	}
	host, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	_, e = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c',?,1,'modbus_tcp'); INSERT INTO points VALUES('p','c','{"unit":1,"area":"holding","address":10,"type":"float32","order":"ABCD"}',50,'1','0',0,1,0,'float32','{}')`, fmt.Sprintf(`{"host":%q,"port":%d,"timeoutMs":500}`, host, port))
	if e != nil {
		t.Fatal(e)
	}
	addHistoryColumns(t, db)
	m := New()
	defer m.Close()
	if e = m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		v := m.Latest([]string{"p"})[0]
		if v.Quality == "good" {
			if v.Value != float32(42) {
				t.Fatalf("value = %v", v.Value)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if v := m.Latest([]string{"p"})[0]; v.Quality != "good" {
		t.Fatalf("no good sample: %+v", v)
	}
	mu.Lock()
	if len(requests) == 0 || requests[0][7] != 3 {
		t.Fatalf("not a read request: %v", requests)
	}
	mu.Unlock()
	if _, e = db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e = m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	time.Sleep(100 * time.Millisecond)
	if v := m.Latest([]string{"p"})[0]; v.Quality != "unknown" {
		t.Fatalf("stopped sample: %+v", v)
	}
	l.Close()
	<-done
}

func TestFailedReadDoesNotRetainGoodValue(t *testing.T) {
	m := New()
	defer m.Close()
	m.mu.Lock()
	m.workers["c"] = worker{generation: 1, cancel: func() {}}
	m.mu.Unlock()
	now := time.Now()
	m.publish("c", 1, "p", "modbus_tcp", modbusSample(5, now), "good", nil)
	m.publish("c", 1, "p", "modbus_tcp", modbusSample(0, now), "", fmt.Errorf("offline"))
	v := m.Latest([]string{"p"})[0]
	if v.Quality != "bad" || v.Value != nil || v.LastGoodTime == nil {
		t.Fatalf("failed sample: %+v", v)
	}
	m.publish("c", 0, "p", "modbus_tcp", modbusSample(9, now), "good", nil)
	if v = m.Latest([]string{"p"})[0]; v.Quality != "bad" {
		t.Fatal("stale generation published")
	}
}

func TestOldGoodSampleBecomesStale(t *testing.T) {
	m := New()
	defer m.Close()
	m.mu.Lock()
	m.workers["c"] = worker{generation: 1, cancel: func() {}}
	m.staleAfter["p"] = time.Second
	m.mu.Unlock()
	m.publish("c", 1, "p", "mqtt", modbusSample(42, time.Now().Add(-2*time.Second)), "good", nil)
	v := m.Latest([]string{"p"})[0]
	if v.Quality != "stale" || v.Value != nil || v.LastGoodTime == nil {
		t.Fatalf("stale sample: %+v", v)
	}
}
