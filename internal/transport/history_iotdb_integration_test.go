package transport

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"mini-scada/internal/collector"
	"mini-scada/internal/historian"
	_ "modernc.org/sqlite"
)

// TestHistoryEndToEndIoTDB drives the full chain (simulator -> collector ->
// event hub -> sampler -> SQLite outbox -> worker -> IoTDB) against an isolated
// IoTDB 2.x instance. It is skipped unless MINISCADA_TEST_IOTDB_PORT is set.
func TestHistoryEndToEndIoTDB(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	t.Setenv("MINISCADA_IOTDB_HOST", "127.0.0.1")
	t.Setenv("MINISCADA_IOTDB_PORT", port)
	t.Setenv("MINISCADA_IOTDB_USER", "root")
	t.Setenv("MINISCADA_IOTDB_PASSWORD", "root")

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
	id := fmt.Sprintf("%032x", time.Now().UnixNano())
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c','sim','simulator',1,'{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,history_ms,created_ms,updated_ms) VALUES(?,'c','e2e','e2e','e2e','{"kind":"constant","value":42.5}','float64',100,'all',100,0,0)`, id); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &server{db: db, collector: collector.New()}
	h, e := startHistory(ctx, s)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	defer s.collector.Close()
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatal(e)
	}
	start := time.Now().Add(-time.Minute).UnixMilli()
	waitSamples := func(pred func([]historian.Sample) bool) []historian.Sample {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			got, _, e := h.store.Query(ctx, id, "float64", start, time.Now().Add(time.Minute).UnixMilli(), 1000)
			if e != nil {
				t.Fatal(e)
			}
			if pred(got) {
				return got
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("history did not reach the expected state within 20s")
		return nil
	}
	got := waitSamples(func(v []historian.Sample) bool { return len(v) >= 2 })
	for _, sample := range got {
		if sample.Quality != "good" || sample.Value != 42.5 {
			t.Fatalf("unexpected live sample: %#v", sample)
		}
	}

	// Stopping the connection must archive a bad terminal sample with a null
	// value, not retain the last good value or substitute zero.
	if _, e = db.Exec(`UPDATE connections SET enabled=0 WHERE id='c'`); e != nil {
		t.Fatal(e)
	}
	if e = s.collector.Sync(ctx, db); e != nil {
		t.Fatal(e)
	}
	got = waitSamples(func(v []historian.Sample) bool {
		for _, sample := range v {
			if sample.Quality == "bad" && sample.RawQuality == "configuration_changed" {
				return true
			}
		}
		return false
	})
	var bad *historian.Sample
	for i := range got {
		if got[i].Quality == "bad" {
			bad = &got[i]
		}
	}
	if bad == nil || bad.Value != nil {
		t.Fatalf("bad terminal sample: %#v", got)
	}
}
