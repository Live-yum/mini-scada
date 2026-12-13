package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	_ "modernc.org/sqlite"
	"strings"
	"testing"
	"time"
)

type fakeProbe struct {
	err     error
	entered chan struct{}
	release chan struct{}
}

func (p fakeProbe) Health(context.Context) error {
	if p.entered != nil {
		close(p.entered)
		<-p.release
	}
	return p.err
}
func testStatusDB(t *testing.T) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL); CREATE TABLE history_outbox(id INTEGER PRIMARY KEY,created_ms INTEGER); INSERT INTO history_stats VALUES('queue_rows',2,1),('queue_bytes',128,1),('dropped_full',3,1); INSERT INTO history_outbox VALUES(1,1000)`)
	if e != nil {
		t.Fatal(e)
	}
	return db
}
func TestSystemStatusDoesNotLeakSecrets(t *testing.T) {
	db := testStatusDB(t)
	defer db.Close()
	h, d, e := systemSnapshot(context.Background(), db, fakeProbe{err: errors.New("sensitive password")}, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if h.Status != "unavailable" || h.QueueRows != 2 || h.QueueBytes != 128 || h.DroppedFull != 3 || h.OldestQueuedAt == nil || h.OldestQueuedAt.UnixMilli() != 1000 {
		t.Fatalf("history: %+v", h)
	}
	if d.Status == "unavailable" || d.TotalBytes == 0 || d.AvailableBytes > d.TotalBytes {
		t.Fatalf("disk: %+v", d)
	}
	b, _ := json.Marshal(h)
	if strings.Contains(string(b), "sensitive") {
		t.Fatal("probe error leaked")
	}
	h, _, e = systemSnapshot(context.Background(), db, nil, t.TempDir())
	if e != nil || h.Status != "unconfigured" {
		t.Fatalf("unconfigured: %+v %v", h, e)
	}
}
func TestSystemProbeConcurrencyBounded(t *testing.T) {
	db := testStatusDB(t)
	defer db.Close()
	dir := t.TempDir()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, e := systemSnapshot(context.Background(), db, fakeProbe{entered: entered, release: release}, dir)
		done <- e
	}()
	<-entered
	start := time.Now()
	h, _, e := systemSnapshot(context.Background(), db, fakeProbe{}, dir)
	if e != nil || h.Status != "checking" || time.Since(start) > time.Second {
		t.Fatalf("parallel probe: %+v %v", h, e)
	}
	close(release)
	if e = <-done; e != nil {
		t.Fatal(e)
	}
}
