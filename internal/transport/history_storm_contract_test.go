package transport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/historian"
)

// A local sink blocks a real outbox worker, fails once, then accepts the
// missing prefix. The burst uses both production queues; the independent
// marker is collected by the simulator and observed through real HTTP/WS.
func TestSampleContractAlarmBurstDuringHistoryBacklog(t *testing.T) {
	runBackloggedAlarmBurst(t, nil)
}

// The owned loopback container is checked by tools/acceptance/iotdb_loopback.sh.
// Neither this test nor the service starts/stops a database.
func TestSampleContractAlarmBurstWithIoTDB(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" || os.Getenv("SCADA_TEST_OWNED_BURST") != "1" {
		t.Skip("requires disposable loopback IoTDB")
	}
	store, err := historian.NewIoTDB(historian.Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 1, TimeoutMS: 5000})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	runBackloggedAlarmBurst(t, store)
}

func runBackloggedAlarmBurst(t *testing.T, store *historian.IoTDB) {
	for _, key := range []string{"MINISCADA_IOTDB_HOST", "MINISCADA_IOTDB_USER", "MINISCADA_IOTDB_PASSWORD"} {
		t.Setenv(key, "")
	}
	h, closeService := openContractService(t, t.TempDir(), true)
	defer closeService()
	screen, marker, version := publishContractMarker(t, h, contractSlug, "")
	pressure := fmt.Sprintf("%032x", time.Now().UnixNano())
	for _, q := range []struct {
		sql    string
		params []any
	}{
		{`UPDATE points SET source_json='{"kind":"constant","value":12}',scan_ms=100,history_mode='off' WHERE id=?`, []any{marker}},
		{`INSERT INTO connections(id,name,protocol,options_json,enabled,created_ms,updated_ms) VALUES('burst','burst','simulator','{}',0,0,0)`, nil},
		{`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'burst','P','P','p1','{}','float64',0,0)`, []any{pressure}},
	} {
		if _, err := h.s.db.Exec(q.sql, q.params...); err != nil {
			t.Fatal(err)
		}
	}
	addRule := func(id string) string {
		res := h.do("POST", "/api/v1/alarms/rules", map[string]any{"pointId": id, "comparator": "high", "threshold": 10}, true)
		if res.Code != 200 {
			t.Fatalf("create alarm: %d %s", res.Code, res.Body)
		}
		var rule struct{ ID string }
		h.data(res, &rule)
		return rule.ID
	}
	pressureRule, liveRule := addRule(pressure), addRule(marker)
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	history := h.s.history
	if history.storeStarted {
		t.Fatal("another writer is already running")
	}
	hub, q, dispatch := history.hub, history.queue, h.s.alarms.dispatch
	if err := hub.Install("burst", 1, map[string]historian.Policy{pressure: {Mode: "all", IntervalMS: 100}}); err != nil {
		t.Fatal(err)
	}
	const wave = 128
	const waves = 16
	const total = waves * wave
	// Only replay observations taken after rule creation, never future samples.
	start := time.Now().UTC().Truncate(time.Millisecond).Add(time.Millisecond)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	await := func(label string, ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatalf("%s: %v", label, ctx.Err())
			}
		}
	}
	ledger := func(rule string, n int) []alarmEventJSON {
		t.Helper()
		var events []alarmEventJSON
		await("alarm ledger", func() bool { events = contractLedger(t, h, "/api/v1/alarms/rules/"+rule); return len(events) >= n })
		if len(events) != n {
			t.Fatalf("unexpected alarm events: %d/%d", len(events), n)
		}
		return events
	}
	expected := make([]historian.Sample, 0, total)
	publish := func(group int) {
		t.Helper()
		last := start.Add(time.Duration((group+1)*wave-1) * time.Millisecond)
		if delay := time.Until(last); delay > 0 {
			time.Sleep(delay)
		}
		for i := 0; i < wave; i++ {
			seq := group*wave + i
			at := start.Add(time.Duration(seq) * time.Millisecond)
			v := float64(12)
			if i >= wave/2 {
				v = 2
			}
			sample := historian.Sample{PointID: pressure, Type: "float64", Value: v, Quality: "good", ReceivedMS: at.UnixMilli(), TimeMS: at.UnixMilli()}
			expected = append(expected, sample)
			if !hub.Publish(historian.Event{ConnectionID: "burst", Generation: 1, Sequence: uint64(seq + 1), Sample: sample}) ||
				!dispatch.Offer(alarm.PointObservation{PointID: pressure, At: at, Value: v, Quality: "good"}) {
				t.Fatalf("lost input %d", seq)
			}
		}
		if err := hub.Barrier(ctx); err != nil {
			t.Fatal(err)
		}
		events := ledger(pressureRule, 2*(group+1))
		on, off := events[group*2], events[group*2+1]
		if on.Kind != alarm.EventActivated || off.Kind != alarm.EventRecovered || on.RuleID != pressureRule ||
			off.ActivationSequence != on.Sequence || !on.OccurredAt.Equal(start.Add(time.Duration(group*wave)*time.Millisecond)) ||
			!off.OccurredAt.Equal(start.Add(time.Duration(group*wave+wave/2)*time.Millisecond)) {
			t.Fatalf("incorrect activation %d: %+v %+v", group, on, off)
		}
	}
	for group := 0; group < 4; group++ {
		publish(group)
	}
	const allRows = int64(1<<63 - 1)
	initial, initialBytes := contractAccounting(t, ctx, q, allRows)
	if initial != 4*wave || initialBytes <= 0 {
		t.Fatalf("initial prefix %d/%d", initial, initialBytes)
	}

	blocked, release := make(chan struct{}), make(chan struct{})
	transient := errors.New("synthetic link interrupted")
	var attempted, accepted []historian.Record
	var failures []error
	sink := contractHistorySink(func(ctx context.Context, batch []historian.Record) error {
		first := attempted == nil
		if first {
			attempted = slices.Clone(batch)
			close(blocked)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if store != nil {
			if err := store.Write(ctx, batch); err != nil {
				return err
			}
		}
		// Lose the acknowledgement after remote acceptance, then require
		// the worker to submit exactly the same prefix before later rows.
		if first {
			return transient
		}
		accepted = append(accepted, batch...)
		return nil
	})
	worker := historian.Worker{Queue: q, Sink: sink, BatchSize: 500, FlushInterval: 10 * time.Millisecond, MaxBackoff: 100 * time.Millisecond, OnError: func(e error) { failures = append(failures, e) }}
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	stop := sync.OnceFunc(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("shutdown: %v", err)
		}
	})
	defer stop()
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal("writer did not start")
	}
	stream := h.dialStream("/api/v1/runtime/"+contractSlug+"/stream?version="+version, "session=token")
	defer stream.Close()
	requireQualityView(t, "cold marker", readStreamSnapshot(t, stream)[marker], "unknown", nil)
	if res := h.do("POST", "/api/v1/connections/c/start", nil, true); res.Code != 200 {
		t.Fatalf("marker start: %d", res.Code)
	}
	waitStreamViews(t, stream, map[string]func(runtimeQualityView) bool{marker: qualityIs("good", float64(12))}, 5*time.Second)
	current := h.s.collector.Latest([]string{marker})[0]
	on := ledger(liveRule, 1)[0]
	ack := acknowledgeContract(t, h, liveRule, on.Sequence)
	verifyContractPixel(t, h, screen, marker, version, 12)
	for group := 4; group < waves; group++ {
		publish(group)
	}
	requireQualityView(t, "live while writer blocked", h.runtimeQualityValues(contractSlug, version)[marker], "good", float64(12))
	next := h.s.collector.Latest([]string{marker})[0]
	if next.Revision <= current.Revision || !next.ReceivedTime.After(current.ReceivedTime) {
		t.Fatal("marker no longer advancing")
	}
	if events := ledger(liveRule, 2); events[0] != on || events[1] != ack {
		t.Fatal("incorrect live acknowledgement")
	}
	n, size := contractAccounting(t, ctx, q, allRows)
	if n != total || size <= initialBytes {
		t.Fatalf("blocked backlog %d/%d", n, size)
	}
	before := time.Now()
	close(release)
	await("dispatch and outbox drain", func() bool {
		n, b := contractAccounting(t, ctx, q, allRows)
		return n == 0 && b == 0 && dispatch.Stats().Queued == 0
	})
	drainMs := time.Since(before).Milliseconds()
	stop()
	if len(failures) != 1 || !errors.Is(failures[0], transient) || len(attempted) != 500 || len(accepted) != total || !slices.Equal(attempted, accepted[:500]) {
		t.Fatalf("retry: failures %v attempted %d accepted %d", failures, len(attempted), len(accepted))
	}
	for i, record := range accepted {
		if record.Sample != expected[i] || i > 0 && record.ID <= accepted[i-1].ID {
			t.Fatalf("reordered history at %d", i)
		}
	}
	if s := dispatch.Stats(); s.Dropped+s.WriteFailures != 0 {
		t.Fatalf("alarm failures: %+v", s)
	}
	if s := hub.Stats(); s.Overflow+s.Reordered+s.Stale+s.WriteFailed != 0 {
		t.Fatalf("history failures: %+v", s)
	}
	ledger(pressureRule, 2*waves)
	if store != nil {
		queryCtx, finish := context.WithTimeout(context.Background(), 12*time.Second)
		defer finish()
		first, last := start.UnixMilli(), start.UnixMilli()+total
		rows, truncated, err := store.Query(queryCtx, pressure, "float64", first, last, total+1)
		if err != nil || truncated || len(rows) != total {
			t.Fatalf("stored burst: %d rows, truncated=%t, %v", len(rows), truncated, err)
		}
		for i, got := range rows {
			want := expected[i]
			want.SourceMS = want.TimeMS // store fallback, source-kind stays unchanged
			if got != want {
				t.Fatalf("remote row %d differs", i)
			}
		}
		// Cross the SDK default fetch size in both directions on a one-session
		// pool. Limit=total is an exact fit, not a truncated response.
		for _, limit := range []int{1023, 1024, 1025, total - 1, total, 10000, 1} {
			got, cut, err := store.Query(queryCtx, pressure, "float64", first, last, limit)
			if err != nil || cut != (limit < total) || !slices.Equal(got, rows[:min(limit, total)]) {
				t.Fatalf("limit %d: rows=%d truncated=%t err=%v", limit, len(got), cut, err)
			}
		}
		t.Log("verified fetch boundaries: 1023 1024 1025 2047 2048 10000 1")
		verifyReplayedHTTP(t, h, history, store, pressure, first, last, rows)
		t.Logf("remote burst verified: keys=%d attempted=%d accepted=%d csv=%d aggregateGood=%d", len(rows), len(attempted)+len(accepted), len(accepted), len(rows), len(rows))
	}
	timing := dispatch.Stats().Timing
	t.Logf("dispatch bounded samples=%d queueP95Us=%d serviceP95Us=%d totalP95Us=%d", timing.Samples, timing.QueueP95US, timing.ServiceP95US, timing.TotalP95US)
	t.Logf("blocked rows=%d bytes=%d replay=%d retry=%d alarmTransitions=%d markerAdvance=%d recoveryMs=%d", n, size, len(accepted), len(attempted), waves*2, next.Revision-current.Revision, drainMs)
}
