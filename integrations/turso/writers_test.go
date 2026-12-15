package turso

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"
)

// Distinct synthetic session IDs, no retries. The extra leases and concurrent
// transaction dialect are strictly for this probe, never the application pool.
func TestConcurrentProbe(t *testing.T) {
	name := os.Getenv("SCADA_WRITER_PROBE")
	if name == "" {
		t.Skip("opt in to isolated two-writer trial")
	}
	var eng engine
	for _, e := range engines {
		if e.name == name {
			eng = e
		}
	}
	if eng.open == nil {
		t.Fatal("unknown engine")
	}
	dir := t.TempDir()
	db, err := eng.open(dir)
	require(t, err)
	defer db.Close()
	const parallel, each = 2, 100
	db.SetMaxOpenConns(parallel)
	db.SetMaxIdleConns(parallel)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	begin := "BEGIN IMMEDIATE"
	if name == "turso-mvcc" {
		begin = "BEGIN CONCURRENT"
	}
	gate := make(chan struct{})
	type result struct {
		values []int64
		err    error
	}
	results := make(chan result, parallel)
	var conns [parallel]*sql.Conn
	for i := range conns {
		conns[i], err = db.Conn(ctx)
		require(t, err)
		defer conns[i].Close()
	}
	work := func(i int, c *sql.Conn) (samples []int64, err error) {
		samples = make([]int64, 0, each)
		<-gate
		for j := 0; j < each; j++ {
			id := fmt.Sprintf("writer-%d-%08d", i, j)
			started := time.Now()
			if _, err = c.ExecContext(ctx, begin); err != nil {
				return samples, fmt.Errorf("begin: %w", err)
			}
			if _, err = c.ExecContext(ctx, "INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", id, "synthetic", j, j+1); err != nil {
				_, _ = c.ExecContext(ctx, "ROLLBACK")
				return samples, fmt.Errorf("insert: %w", err)
			}
			if _, err = c.ExecContext(ctx, "COMMIT"); err != nil {
				return samples, fmt.Errorf("commit: %w", err)
			}
			samples = append(samples, time.Since(started).Nanoseconds())
		}
		return samples, nil
	}
	for i, c := range conns {
		go func() { times, err := work(i, c); results <- result{times, err} }()
	}
	start := time.Now()
	close(gate)
	var times []int64
	for range conns {
		r := <-results
		if r.err != nil {
			t.Error(r.err)
		}
		times = append(times, r.values...)
	}
	duration := time.Since(start)
	for _, c := range conns {
		require(t, c.Close())
	}
	require(t, db.Close())
	check, err := eng.open(dir)
	require(t, err)
	defer check.Close()
	rows, err := check.QueryContext(ctx, "SELECT token_hash,created_ms,expires_ms FROM sessions ORDER BY token_hash")
	require(t, err)
	defer rows.Close()
	n := 0
	for rows.Next() {
		var key string
		var created, expiry int
		require(t, rows.Scan(&key, &created, &expiry))
		if key != fmt.Sprintf("writer-%d-%08d", n/each, n%each) || created != n%each || expiry != created+1 {
			t.Fatalf("bad row at %d", n)
		}
		n++
	}
	require(t, rows.Err())
	if n != parallel*each || n != len(times) {
		t.Fatalf("rows=%d completed=%d", n, len(times))
	}
	require(t, expectPragma(check, "integrity_check", "ok"))
	fmt.Printf("[engine-writers] engine=%s n=%d p95ns=%d tps=%.2f\n", name, n, dist(times).P95NS, float64(n)/duration.Seconds())
}
