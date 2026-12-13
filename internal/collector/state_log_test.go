package collector

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
	_ "modernc.org/sqlite"
)

type stateLog struct {
	mu     sync.Mutex
	events [][3]string
}

func (s *stateLog) RecordConnectionState(connectionID, state, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, [3]string{connectionID, state, reason})
}

func (s *stateLog) snapshot() [][3]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][3]string(nil), s.events...)
}

func TestConnectionStateTransitions(t *testing.T) {
	m := New()
	defer m.Close()
	log := &stateLog{}
	m.AttachStateRecorder(log)
	m.mu.Lock()
	m.workers["c"] = worker{generation: 1, cancel: func() {}, sequence: map[string]uint64{}}
	m.connState["c"] = "connecting"
	m.mu.Unlock()
	now := time.Now().UTC()

	// First success connects; further successes do not re-log.
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{Value: 1, Received: now}, "good", nil)
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{Value: 2, Received: now}, "good", nil)
	// First failure after connected warns once.
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{}, "", errBoom)
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{}, "", errBoom)
	// Recovery reconnects once.
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{Value: 3, Received: now}, "good", nil)

	got := log.snapshot()
	want := [][3]string{
		{"c", "connected", "sample_ok"},
		{"c", "reconnecting", "read_error"},
		{"c", "connected", "sample_ok"},
	}
	if len(got) != len(want) {
		t.Fatalf("events %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d: %v want %v", i, got[i], want[i])
		}
	}
}

func TestStateRecorderSurvivesShutdownAndSync(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB); CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT)`)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c','{}',1,'simulator'); INSERT INTO points VALUES('0123456789abcdef0123456789abcdef','c','{"kind":"constant","value":42}',100,'1','0',0,1,0,'float64','{}')`); e != nil {
		t.Fatal(e)
	}
	addHistoryColumns(t, db)
	m := New()
	log := &stateLog{}
	m.AttachStateRecorder(log)
	if e = m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	// Worker start logs connecting, then the simulator read connects.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if len(log.snapshot()) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no start events: %v", log.snapshot())
		}
		time.Sleep(10 * time.Millisecond)
	}
	got := log.snapshot()
	if got[0] != [3]string{"c", "connecting", "worker_started"} || got[1] != [3]string{"c", "connected", "sample_ok"} {
		t.Fatalf("start events: %v", got)
	}
	// Disabling the connection logs disabled; Close with no workers adds nothing.
	if _, e = db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e = m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	m.Close()
	got = log.snapshot()
	if last := got[len(got)-1]; last != [3]string{"c", "disabled", "configuration_changed"} {
		t.Fatalf("disable event: %v (all %v)", last, got)
	}
	for _, ev := range got {
		if ev == [3]string{"c", "disconnected", "server_shutdown"} {
			t.Fatalf("unexpected shutdown event after disable: %v", got)
		}
	}
}
