package turso

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/historian"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage"
	"mini-scada/migrations"
)

const point = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const rule = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type engine struct {
	name string
	open func(string) (*sql.DB, error)
}

var engines = []engine{{"sqlite", storage.Open}, {"turso", OpenWAL}, {"turso-mvcc", OpenMVCC}}

func require(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fixture(t testing.TB, db *sql.DB) {
	t.Helper()
	_, err := db.Exec("INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('sim','fixture','simulator','{}',0,0)")
	require(t, err)
	_, err = db.Exec("INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'sim','pv','PV','key','{}','float64',0,0)", point)
	require(t, err)
}
func openQueue(t testing.TB, db *sql.DB) historian.Queue {
	t.Helper()
	q := historian.Queue{DB: db, MaxRows: 2000000, MaxBytes: 1073741824}
	require(t, q.Reconcile(context.Background()))
	return q
}
func requests(n int, start int64) []historian.SampleRequest {
	rows := make([]historian.SampleRequest, n)
	for i := range rows {
		ms := start + int64(i)
		rows[i] = historian.SampleRequest{Policy: historian.Policy{Mode: "all", IntervalMS: 100}, Sample: historian.Sample{PointID: point, Type: "float64", Quality: "good", TimeMS: ms, ReceivedMS: ms, Value: float64(i)}}
	}
	return rows
}

type receiver struct {
	fail     bool
	received int
}

func (r *receiver) Write(_ context.Context, rows []historian.Record) error {
	if r.fail {
		return errors.New("test-only unavailable sink")
	}
	for _, x := range rows {
		if x.Sample.PointID != point || x.Sample.Quality != "good" || x.Sample.Value != float64(r.received) {
			return fmt.Errorf("unexpected outbox value at offset %d", r.received)
		}
		r.received++
	}
	return nil
}
func counts(t testing.TB, db *sql.DB, want int) {
	t.Helper()
	var rows, declared int
	var size, stored int64
	require(t, db.QueryRow("SELECT count(*),coalesce(sum(bytes),0),(SELECT value FROM history_stats WHERE key='queue_rows'),(SELECT value FROM history_stats WHERE key='queue_bytes') FROM history_outbox").Scan(&rows, &size, &declared, &stored))
	if rows != want || declared != rows || size != stored || (size == 0) != (rows == 0) {
		t.Fatalf("rows=%d declared=%d bytes=%d recorded=%d", rows, declared, size, stored)
	}
}
func TestApplicationContract(t *testing.T) {
	for _, eng := range engines {
		t.Run(eng.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			db, err := eng.open(dir)
			require(t, err)
			defer func() {
				if db != nil {
					_ = db.Close()
				}
			}()
			var version int
			require(t, db.QueryRow("SELECT max(version) FROM schema_migrations").Scan(&version))
			if version != migrations.All[len(migrations.All)-1].Version {
				t.Fatal("schema version")
			}
			fixture(t, db)
			// Force a physical connection replacement, not just a return to the pool.
			db.SetMaxIdleConns(0)
			db.SetMaxIdleConns(1)
			require(t, expectPragma(db, "foreign_keys", "1"))
			if _, err = db.Exec("DELETE FROM connections WHERE id='sim'"); err == nil {
				t.Fatal("foreign key was not enforced")
			}
			svc := scada.Service{DB: db, AssetRoot: filepath.Join(dir, "assets")}
			screen, err := svc.Create("fixture", "test-scene", "editable")
			require(t, err)
			scene := []byte(`{"schemaVersion":1,"canvas":{"width":320,"height":180},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[]}`)
			_, err = svc.SaveDraft(screen.ID, screen.Version, scene)
			require(t, err)
			if _, err = svc.SaveDraft(screen.ID, screen.Version, scene); err == nil {
				t.Fatal("stale update accepted")
			}
			_, err = svc.PublishChecked(screen.ID, screen.Version+1, true)
			require(t, err)
			store := alarm.Store{DB: db}
			require(t, store.CreateRule(ctx, rule, point, alarm.Config{Comparator: alarm.High, Threshold: 10}))
			stamp := time.Now().UTC()
			high := 12.0
			active, emitted, err := store.Observe(ctx, rule, alarm.Sample{At: stamp, Quality: "good", Number: &high})
			require(t, err)
			if !emitted {
				t.Fatal("no activation")
			}
			var wg sync.WaitGroup
			creates := make(chan bool, 8)
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, created, err := store.Acknowledge(ctx, rule, active.Sequence, "operator")
					if err != nil {
						t.Error(err)
					}
					creates <- created
				}()
			}
			wg.Wait()
			close(creates)
			n := 0
			for created := range creates {
				if created {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("created %d acknowledgements", n)
			}
			q := openQueue(t, db)
			sampler := historian.Sampler{Queue: q}
			outcomes, err := sampler.AcceptBatch(ctx, requests(128, stamp.UnixMilli()))
			require(t, err)
			if len(outcomes) != 128 {
				t.Fatal("sampler output size")
			}
			for _, v := range outcomes {
				if !v.Accepted || v.Err != nil {
					t.Fatal(v)
				}
			}
			failed := &receiver{fail: true}
			if n, err := q.Flush(ctx, failed, 500); n != 0 || !errors.Is(err, historian.ErrSinkWrite) {
				t.Fatalf("failed flush %d %v", n, err)
			}
			counts(t, db, 128)
			verify := func(current *sql.DB) {
				t.Helper()
				counts(t, current, 128)
				var ledger int
				require(t, current.QueryRow("SELECT count(*) FROM alarm_events WHERE rule_id=?", rule).Scan(&ledger))
				if ledger != 2 {
					t.Fatalf("ledger=%d", ledger)
				}
				read, err := (scada.Service{DB: current}).Published(screen.Slug)
				require(t, err)
				if !bytes.Equal(read, scene) {
					t.Fatal("published scene changed")
				}
			}
			if eng.name != "sqlite" {
				snap := filepath.Join(t.TempDir(), "copy '中文'.db")
				require(t, Snapshot(ctx, db, snap))
				if Snapshot(ctx, db, snap) == nil {
					t.Fatal("overwrote an existing snapshot")
				}
				restored, err := sql.Open("sqlite", snap+"?mode=ro")
				require(t, err)
				defer restored.Close()
				verify(restored)
				if eng.name == "turso-mvcc" {
					require(t, expectPragma(db, "journal_mode", "mvcc"))
				}
			}
			require(t, db.Close())
			db, err = eng.open(dir)
			require(t, err)
			verify(db)
			sink := &receiver{}
			if n, err := openQueue(t, db).Flush(ctx, sink, 500); err != nil || n != 128 || sink.received != 128 {
				t.Fatalf("replay %d/%d %v", n, sink.received, err)
			}
			counts(t, db, 0)
			require(t, expectPragma(db, "integrity_check", "ok"))
			t.Logf("schema=%d draft conflict, publication, 8 acknowledgers -> 1, 128 outbox replayed", version)
		})
	}
}

func TestEngineDirectoryIsolation(t *testing.T) {
	for _, engine := range engines {
		dir := t.TempDir()
		db, err := engine.open(dir)
		require(t, err)
		require(t, db.Close())
		for _, other := range engines {
			if other.name == engine.name {
				continue
			}
			if accidental, err := other.open(dir); err == nil {
				accidental.Close()
				t.Fatalf("%s opened %s", other.name, engine.name)
			}
		}
	}
	dir := t.TempDir()
	require(t, os.WriteFile(filepath.Join(dir, "turso.db-wal"), []byte("retained"), 0600))
	if _, err := OpenWAL(dir); err == nil {
		t.Fatal("orphan WAL adopted")
	}
	if _, err := OpenMVCC(filepath.Join(dir, "invalid?uri")); err == nil || !strings.Contains(err.Error(), "DSN") {
		t.Fatal(err)
	}
}

func TestConcurrentMVCCWriters(t *testing.T) {
	db, err := OpenMVCC(t.TempDir())
	require(t, err)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db.SetMaxOpenConns(2)
	a, err := db.Conn(ctx)
	require(t, err)
	defer a.Close()
	b, err := db.Conn(ctx)
	require(t, err)
	defer b.Close()
	conns := []*sql.Conn{a, b}
	for i, c := range conns {
		_, err = c.ExecContext(ctx, "BEGIN CONCURRENT")
		require(t, err)
		_, err = c.ExecContext(ctx, "INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", fmt.Sprint(i), "fixture", 1, 2)
		require(t, err)
	}
	for _, c := range conns {
		_, err = c.ExecContext(ctx, "COMMIT")
		require(t, err)
	}
	var n int
	require(t, a.QueryRowContext(ctx, "SELECT count(*) FROM sessions").Scan(&n))
	if n != 2 {
		t.Fatal(n)
	}
}
