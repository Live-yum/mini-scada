package turso

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"testing"
	"time"

	"mini-scada/internal/historian"
)

type distribution struct {
	N                   int
	P50NS, P95NS, MaxNS int64
}

func dist(series []int64) distribution {
	sort.Slice(series, func(i, j int) bool { return series[i] < series[j] })
	n := len(series)
	return distribution{n, series[(n*50+99)/100-1], series[(n*95+99)/100-1], series[n-1]}
}

type measure struct {
	WindowP95NS                                                          []int64
	Engine                                                               string
	OpenNS                                                               int64
	Read, Accept, Flush, RoundTrip                                       distribution
	Profile                                                              string
	CheckpointBytes, GCThreshold, GroupCommit, CacheSetting, TempSetting int
	Rows                                                                 int
	RowsPerSecond                                                        float64
	GoBytesPerRow, GoAllocsPerRow                                        float64
}

// Run via compare.py. Each arm is a fresh process and database, never a
// production path. Assertions and input generation are outside the timers.
func TestCompareLocalEngines(t *testing.T) {
	name := os.Getenv("SCADA_COMPARE_ENGINE")
	if name == "" {
		t.Skip("use compare.py for balanced replicated runs")
	}
	var selected engine
	for _, eng := range engines {
		if eng.name == name {
			selected = eng
		}
	}
	if selected.open == nil {
		t.Fatal("unknown engine")
	}
	dir := t.TempDir()
	trial := measure{Engine: name}
	trial.Profile = os.Getenv("SCADA_PROFILE_PROBE")
	if name == "turso-mvcc" && (trial.Profile == "cp32" || trial.Profile == "cp64" || trial.Profile == "cp128") {
		opener, err := MVCCOpener(trial.Profile[2:])
		require(t, err)
		selected.open = opener
	}
	start := time.Now()
	db, err := selected.open(dir)
	trial.OpenNS = time.Since(start).Nanoseconds()
	require(t, err)
	defer db.Close()
	if db.Stats().MaxOpenConnections != 1 {
		t.Fatal("pool size")
	}
	journal := "wal"
	if name == "turso-mvcc" {
		journal = "mvcc"
	}
	for key, want := range map[string]string{"foreign_keys": "1", "busy_timeout": "5000", "journal_mode": journal, "synchronous": "2"} {
		require(t, expectPragma(db, key, want))
	}
	configureProbe(t, db, &trial)
	fixture(t, db)
	selectPoint, err := db.Prepare("SELECT name FROM points WHERE id=?")
	require(t, err)
	var reads, accepts, flushes []int64
	for i := -50; i < 1000; i++ {
		var got string
		start = time.Now()
		err = selectPoint.QueryRow(point).Scan(&got)
		d := time.Since(start).Nanoseconds()
		require(t, err)
		if got != "PV" {
			t.Fatal("point changed")
		}
		if i >= 0 {
			reads = append(reads, d)
		}
	}
	require(t, selectPoint.Close())
	ctx := context.Background()
	q := openQueue(t, db)
	s := historian.Sampler{Queue: q}
	const batch, warm = 64, 5
	iterations := 100
	if os.Getenv("SCADA_LONG_PROBE") == "1" {
		iterations = 300
	}
	var before, after runtime.MemStats
	var spent int64
	input := make([][]historian.SampleRequest, iterations+warm)
	for i := range input {
		input[i] = requests(batch, 1700000000000+int64(i*batch))
	}
	accepts, flushes = make([]int64, iterations), make([]int64, iterations)
	combined := make([]int64, iterations)
	for i := -warm; i < iterations; i++ {
		if i == 0 {
			runtime.GC()
			runtime.ReadMemStats(&before)
		}
		start = time.Now()
		got, err := s.AcceptBatch(ctx, input[i+warm])
		enqueue := time.Since(start).Nanoseconds()
		require(t, err)
		if len(got) != batch {
			t.Fatal("sampler size")
		}
		for _, v := range got {
			if !v.Accepted || v.Err != nil {
				t.Fatal(v)
			}
		}
		sink := &receiver{}
		start = time.Now()
		n, err := q.Flush(ctx, sink, batch)
		flush := time.Since(start).Nanoseconds()
		require(t, err)
		if n != batch || sink.received != batch {
			t.Fatal("flush size")
		}
		if i >= 0 {
			accepts[i] = enqueue
			flushes[i] = flush
			combined[i] = enqueue + flush
			spent += enqueue + flush
			trial.Rows += batch
		}
	}
	runtime.ReadMemStats(&after)
	counts(t, db, 0)
	require(t, expectPragma(db, "integrity_check", "ok"))
	trial.GoBytesPerRow = float64(after.TotalAlloc-before.TotalAlloc) / float64(trial.Rows)
	trial.GoAllocsPerRow = float64(after.Mallocs-before.Mallocs) / float64(trial.Rows)
	trial.RowsPerSecond = float64(trial.Rows) * 1e9 / float64(spent)
	for offset := 0; offset < iterations; offset += 50 {
		trial.WindowP95NS = append(trial.WindowP95NS, dist(combined[offset:offset+50]).P95NS)
	}
	trial.RoundTrip = dist(combined)
	trial.Read, trial.Accept, trial.Flush = dist(reads), dist(accepts), dist(flushes)
	require(t, db.Close())
	raw, err := json.Marshal(trial)
	require(t, err)
	fmt.Printf("[engine-trial] %s\n", raw)
}
