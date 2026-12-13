package transport

import (
	"context"
	"database/sql"
	"github.com/gin-gonic/gin"
	"mini-scada/internal/historian"
	_ "modernc.org/sqlite"
	"os"
	"strings"
	"testing"
	"time"
)

func TestHistoryCaptureDeduplicates(t *testing.T) {
	t.Setenv("MINISCADA_IOTDB_HOST", "")
	t.Setenv("MINISCADA_IOTDB_USER", "")
	t.Setenv("MINISCADA_IOTDB_PASSWORD", "")
	db, e := sql.Open("sqlite", ":memory:")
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
	_, e = db.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c','test','simulator',1,'{}',0,0); INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,history_mode,created_ms,updated_ms) VALUES('0123456789abcdef0123456789abcdef','c','a','a','a','{}','float64','all',0,0)`)
	if e != nil {
		t.Fatal(e)
	}
	id := "0123456789abcdef0123456789abcdef"
	s := &server{db: db, values: map[string]gin.H{id: {"value": 42.0, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}}}
	q := historian.Queue{DB: db, MaxRows: 100, MaxBytes: 100000}
	h := &historyRuntime{sampler: &historian.Sampler{Queue: q}, seen: map[string]time.Time{}}
	if e = h.capture(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	if e = h.capture(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	var count int
	if e = db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&count); e != nil || count != 1 {
		t.Fatalf("count=%d error=%v", count, e)
	}
	s.values[id]["quality"] = "stale"
	s.values[id]["value"] = nil
	if e = h.capture(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	var staleRaw string
	if e = db.QueryRow("SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1").Scan(&staleRaw); e != nil || !strings.Contains(staleRaw, `"quality":"stale"`) {
		t.Fatalf("stale event: %s %v", staleRaw, e)
	}
	if _, e = db.Exec("UPDATE connections SET enabled=0 WHERE id='c'"); e != nil {
		t.Fatal(e)
	}
	if e = h.capture(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	var raw string
	if e = db.QueryRow("SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1").Scan(&raw); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(raw, `"quality":"bad"`) || !strings.Contains(raw, `connection_stopped`) {
		t.Fatalf("missing stop event: %s", raw)
	}
	if e = h.capture(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&count); e != nil || count != 3 {
		t.Fatalf("duplicate event count=%d %v", count, e)
	}
	if _, e = db.Exec("UPDATE connections SET enabled=1 WHERE id='c'"); e != nil {
		t.Fatal(e)
	}
	s.values[id] = gin.H{"value": 43.0, "quality": "good", "receivedTime": time.Now().UTC().Add(time.Millisecond).Format(time.RFC3339Nano)}
	if e = h.capture(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("UPDATE points SET enabled=0 WHERE id=?", id); e != nil {
		t.Fatal(e)
	}
	if e = h.capture(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1").Scan(&raw); e != nil || !strings.Contains(raw, `"quality":"bad"`) {
		t.Fatalf("disabled point event: %s %v", raw, e)
	}
	if _, e = db.Exec("UPDATE points SET enabled=1 WHERE id=?", id); e != nil {
		t.Fatal(e)
	}
	s.values[id] = gin.H{"value": 44.0, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	if e = h.capture(context.Background(), s); e != nil {
		t.Fatal(e)
	}
	s.history = h
	if e = s.reconfigureCollector("c", ""); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT sample_json FROM history_outbox ORDER BY id DESC LIMIT 1").Scan(&raw); e != nil || !strings.Contains(raw, `configuration_changed`) {
		t.Fatalf("reconfiguration event: %s %v", raw, e)
	}
}
