package transport

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

// This is a short engineering smoke check, not the required 24-hour benchmark.
func TestHistoryLoadSmoke(t *testing.T) {
	if os.Getenv("MINISCADA_LOAD_SMOKE") != "1" {
		t.Skip("set MINISCADA_LOAD_SMOKE=1 for 3000-point smoke check")
	}
	t.Setenv("MINISCADA_IOTDB_HOST", "")
	t.Setenv("MINISCADA_IOTDB_USER", "")
	t.Setenv("MINISCADA_IOTDB_PASSWORD", "")
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "load.db")+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('load','load','simulator',1,'{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	statement, e := tx.Prepare(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,history_ms,created_ms,updated_ms) VALUES(?,'load',?,?,?,'{"kind":"constant","value":1}','float64',1000,'interval',10000,0,0)`)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 3000; i++ {
		id := fmt.Sprintf("%032x", i+1)
		code := fmt.Sprintf("p%d", i)
		if _, e = statement.Exec(id, code, code, code); e != nil {
			t.Fatal(e)
		}
	}
	statement.Close()
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &server{db: db, collector: collector.New()}
	h, e := startHistory(ctx, s)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { s.collector.Close(); h.Close() }()
	started := time.Now()
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatal(e)
	}
	time.Sleep(12 * time.Second)
	stats := h.hub.Stats()
	var rows int
	if e = db.QueryRow(`SELECT count(*) FROM history_outbox`).Scan(&rows); e != nil {
		t.Fatal(e)
	}
	t.Logf("points=3000 elapsed=%s outbox=%d event_queue=%d overflow=%d write_errors=%d", time.Since(started).Round(time.Millisecond), rows, stats.Queued, stats.Overflow, stats.WriteFailed)
	if stats.Overflow != 0 || stats.WriteFailed != 0 {
		t.Errorf("event pipeline reported loss or write errors")
	}
	s.collector.Close()
	drainCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	drainStarted := time.Now()
	if e = h.hub.Barrier(drainCtx); e != nil {
		t.Errorf("queue did not drain within 10 seconds: %v", e)
	} else {
		t.Logf("shutdown drain=%s", time.Since(drainStarted).Round(time.Millisecond))
	}
}
