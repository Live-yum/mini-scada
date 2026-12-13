package collector

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"mini-scada/internal/historian"
	_ "modernc.org/sqlite"
)

// TestLatestValueUnaffectedByHistoryDeadband proves the history deadband only
// gates archiving: the live value cache advances on every successful read even
// when the change policy drops the sample from the history outbox.
func TestLatestValueUnaffectedByHistoryDeadband(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`)
	if e != nil {
		t.Fatal(e)
	}
	sampler := &historian.Sampler{Queue: historian.Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}}
	hub, e := historian.NewEventHub(sampler, db, 100, nil)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go hub.Run(ctx)
	const pointID = "0123456789abcdef0123456789abcdef"
	policy := historian.Policy{Mode: "change", IntervalMS: 1000, Deadband: 1000}
	if e = hub.InstallContext(ctx, "c", 1, map[string]historian.Policy{pointID: policy}); e != nil {
		t.Fatal(e)
	}
	m := New()
	defer m.Close()
	if e = m.AttachHistory(hub); e != nil {
		t.Fatal(e)
	}
	m.mu.Lock()
	m.workers["c"] = worker{
		generation:   1,
		cancel:       func() {},
		sequence:     map[string]uint64{},
		historyTypes: map[string]string{pointID: "float64"},
		historyModes: map[string]string{pointID: "change"},
	}
	m.mu.Unlock()
	now := time.Now().UTC()
	for i := 0; i < 5; i++ {
		m.publish("c", 1, pointID, "simulator", modbusSample(float64(i), now.Add(time.Duration(i)*time.Millisecond)), "good", nil)
		v := m.Latest([]string{pointID})[0]
		if v.Quality != "good" || v.Value != float64(i) {
			t.Fatalf("latest after sample %d: %+v", i, v)
		}
	}
	if e = hub.Barrier(ctx); e != nil {
		t.Fatal(e)
	}
	var count int
	if e = db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&count); e != nil {
		t.Fatal(e)
	}
	if count != 1 {
		t.Fatalf("archived %d samples under deadband 1000, want only the first", count)
	}
}
