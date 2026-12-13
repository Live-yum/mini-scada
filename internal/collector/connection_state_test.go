package collector

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func connectionTestDB(t *testing.T, name string) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", "file:collector-"+name+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c','Sim','simulator',1,'{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,history_ms,created_ms,updated_ms) VALUES('p','c','P','Point','sim:1','{"kind":"constant","value":1.5}','float64',100,'off',1000,0,0)`); e != nil {
		t.Fatal(e)
	}
	return db
}

func waitForSample(t *testing.T, m *Manager, id string) Sample {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v := m.Latest([]string{id})[0]
		if v.Quality == "good" {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no good sample for %s within 3s", id)
	return Sample{}
}

func TestSampleCarriesConnectionState(t *testing.T) {
	db := connectionTestDB(t, "state")
	defer db.Close()
	m := New()
	defer m.Close()
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	v := waitForSample(t, m, "p")
	if v.ConnectionState != "connected" {
		t.Fatalf("sample connectionState = %q, want connected", v.ConnectionState)
	}
	if got, ok := m.State("c"); !ok || got != "connected" {
		t.Fatalf("State = %q,%v", got, ok)
	}
	if states := m.States(); states["c"] != "connected" {
		t.Fatalf("States = %v", states)
	}
	// A stopped connection keeps no worker and reports unknown for its point.
	if _, e := db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	if _, ok := m.State("c"); ok {
		t.Fatal("disabled connection still reports a runtime state")
	}
	if v = m.Latest([]string{"p"})[0]; v.Quality != "unknown" {
		t.Fatalf("disabled connection latest = %+v", v)
	}
}

func TestRequestRestartReplacesWorkerGeneration(t *testing.T) {
	db := connectionTestDB(t, "restart")
	defer db.Close()
	m := New()
	defer m.Close()
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	waitForSample(t, m, "p")
	m.mu.Lock()
	before := m.workers["c"].generation
	m.mu.Unlock()

	m.RequestRestart("c")
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	m.mu.Lock()
	after := m.workers["c"].generation
	_, pending := m.restart["c"]
	m.mu.Unlock()
	if after <= before {
		t.Fatalf("generation did not advance: before=%d after=%d", before, after)
	}
	if pending {
		t.Fatal("restart flag survived a successful sync")
	}
	if v := waitForSample(t, m, "p"); v.ConnectionState != "connected" {
		t.Fatalf("restarted sample state = %q", v.ConnectionState)
	}

	// Restarting a disabled connection must not leave a flag that restarts a
	// future worker unexpectedly.
	if _, e := db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	m.RequestRestart("c")
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	m.mu.Lock()
	pending = m.restart["c"]
	m.mu.Unlock()
	if pending {
		t.Fatal("restart flag for a disabled connection was not cleared")
	}
}
