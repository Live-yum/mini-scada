package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/historian"
)

type contractHistorySink func(context.Context, []historian.Record) error

func (f contractHistorySink) Write(ctx context.Context, batch []historian.Record) error {
	return f(ctx, batch)
}

// A single simulator point exercises the real collector, runtime HTTP/WS,
// alarm ledger and SQLite outbox. The sink is deliberately local: this test
// does not claim to verify IoTDB query semantics.
func TestSampleContractAcrossRuntimeAlarmsAndOutbox(t *testing.T) {
	runSampleContract(t, "", nil, nil, nil)
}

// Run only with a disposable IoTDB instance on loopback. A separate local
// listener closes incoming connections to exercise the real driver's failure path
// without stopping the configured instance or using a fixed unused port.
func TestSampleContractAcrossRuntimeAlarmsAndIoTDB(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	defer func() {
		_ = listener.Close()
		<-done
	}()
	open := func(port string, timeout int) *historian.IoTDB {
		t.Helper()
		store, err := historian.NewIoTDB(historian.Config{
			Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 1, TimeoutMS: timeout,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		return store
	}
	down := open(strconv.Itoa(listener.Addr().(*net.TCPAddr).Port), 300)
	store := open(port, 3000)
	runSampleContract(t, fmt.Sprintf("%032x", time.Now().UnixNano()), down, store, nil)
}

func runSampleContract(t *testing.T, isolatedPointID string, failedStore, recoveredStore *historian.IoTDB, interruption *contractInterruption) {
	t.Helper()

	for _, key := range []string{"MINISCADA_IOTDB_HOST", "MINISCADA_IOTDB_USER", "MINISCADA_IOTDB_PASSWORD"} {
		t.Setenv(key, "")
	}
	dir := t.TempDir()
	h, closeService := openContractService(t, dir, true)
	const slug = contractSlug
	screen, point, version := publishContractMarker(t, h, slug, isolatedPointID)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.s.db.Exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE points SET source_json='{"kind":"constant","value":12}',scan_ms=100,history_mode='all' WHERE id=?`, point)
	if interruption != nil {
		// Keep the complete restart window in a single bounded replay batch.
		exec("UPDATE points SET scan_ms=500 WHERE id=?", point)
	}
	ctx := context.Background()
	history := h.s.history
	post := func(path string, body any) struct{ ID string } {
		t.Helper()
		res := h.do("POST", path, body, true)
		if res.Code != 200 {
			t.Fatalf("POST %s: %d %s", path, res.Code, res.Body)
		}
		var out struct{ ID string }
		if body != nil {
			h.data(res, &out)
		}
		return out
	}
	rule := post("/api/v1/alarms/rules", map[string]any{"pointId": point, "comparator": "high", "threshold": 10}).ID
	prefix := "/api/v1/alarms/rules/" + rule
	read := func() []alarmEventJSON { return contractLedger(t, h, prefix) }
	await := func(n int) []alarmEventJSON {
		t.Helper()
		deadline := time.After(5 * time.Second)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			out := read()
			if len(out) >= n {
				return out
			}
			select {
			case <-deadline:
				t.Fatalf("want %d events, got %+v", n, out)
			case <-tick.C:
			}
		}
	}
	conn := h.dialStream("/api/v1/runtime/"+slug+"/stream?version="+version, "session=token")
	defer conn.Close()
	requireQualityView(t, "initial WS", readStreamSnapshot(t, conn)[point], "unknown", nil)
	check := func(q string, v any) runtimeQualityView {
		t.Helper()
		waitStreamViews(t, conn, map[string]func(runtimeQualityView) bool{point: qualityIs(q, v)}, 5*time.Second)
		current := h.runtimeQualityValues(slug, version)[point]
		requireQualityView(t, "runtime HTTP", current, q, v)
		latest := h.s.collector.Latest([]string{point})[0]
		requireQualityView(t, "collector", runtimeQualityView{Quality: latest.Quality, Value: latest.Value}, q, v)
		return current
	}
	post("/api/v1/connections/c/start", nil)
	good := check("good", float64(12))
	events := await(1)
	if len(events) != 1 || events[0].Kind != alarm.EventActivated || events[0].RuleID != rule {
		t.Fatal(events)
	}
	activation := events[0].Sequence
	accepted := acknowledgeContract(t, h, rule, activation)
	post(prefix+"/activations/"+activation+"/ack", nil)
	if interruption != nil {
		interruption.pause()
		// Require a new observation *after* the store is confirmed down. An old
		// cached Good value or a successful read before the stop is not proof.
		previous := h.s.collector.Latest([]string{point})[0]
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		poll := time.NewTicker(10 * time.Millisecond)
		defer poll.Stop()
		for {
			latest := h.s.collector.Latest([]string{point})[0]
			if latest.Revision > previous.Revision && latest.ReceivedTime.After(previous.ReceivedTime) {
				if latest.Value != float64(12) || latest.Quality != "good" {
					t.Fatal("live sample lost during database outage")
				}
				break
			}
			select {
			case <-deadline.C:
				t.Fatal("no live update while database down")
			case <-poll.C:
			}
		}
		requireQualityView(t, "live while database down", h.runtimeQualityValues(slug, version)[point], "good", float64(12))
		verifyContractPixel(t, h, screen, point, version, 12)
		during, cancelDuring := context.WithTimeout(ctx, 8*time.Second)
		defer cancelDuring()
		if err := history.hub.Barrier(during); err != nil {
			t.Fatal(err)
		}
		var queued int
		if err := history.queue.DB.QueryRowContext(during, "SELECT count(*) FROM history_outbox WHERE point_id=?", point).Scan(&queued); err != nil || queued < 2 {
			t.Fatalf("queued while active: %d err=%v", queued, err)
		}
		if failedStore != nil {
			n, err := history.queue.Flush(during, failedStore, 500)
			if n != 0 || !errors.Is(err, historian.ErrSinkWrite) {
				t.Fatalf("live outage flush n=%d err=%v", n, err)
			}
		}
		t.Logf("fresh live observation while database unavailable, queued=%d", queued)
	}
	post("/api/v1/connections/c/stop", nil)
	// Operator stop removes the current cache entry, while the historian
	// preserves a terminal Bad sample. The two projections are intentional.
	check("unknown", nil)
	if _, err := time.Parse(time.RFC3339Nano, good.LastGoodTime); err != nil {
		t.Fatalf("invalid last good timestamp: %q", good.LastGoodTime)
	}

	drain, stopDrain := context.WithTimeout(ctx, 5*time.Second)
	defer stopDrain()
	if err := history.hub.Barrier(drain); err != nil {
		t.Fatal(err)
	}

	// The offline historian must retain Good and the connection's Bad sample.
	offline := errors.New("synthetic history offline")
	var attempted []int64
	_, err := history.queue.Flush(drain, contractHistorySink(func(ctx context.Context, batch []historian.Record) error {
		for _, record := range batch {
			attempted = append(attempted, record.ID)
		}
		if failedStore != nil {
			return failedStore.Write(ctx, batch)
		}
		return offline
	}), 500)
	if !errors.Is(err, historian.ErrSinkWrite) || (failedStore == nil && !errors.Is(err, offline)) || len(attempted) < 2 {
		t.Fatalf("offline flush batch %v: %v", attempted, err)
	}
	if events = read(); len(events) != 2 || events[1] != accepted || events[1].Kind != alarm.EventAcknowledged || events[1].ActivationSequence != activation {
		t.Fatalf("stop or double confirmation changed the ledger: %+v", events)
	}

	var collisionStamp int64
	if interruption != nil {
		collisionStamp = queueContractCollision(t, drain, history.queue, point, len(attempted))
	}
	exec(`UPDATE points SET source_json='{"kind":"constant","value":2}' WHERE id=?`, point)
	post("/api/v1/connections/c/start", nil)
	check("good", float64(2))
	if events = await(3); len(events) != 3 || events[2].Kind != alarm.EventRecovered || events[2].ActivationSequence != activation {
		t.Fatalf("unexpected recovery: %+v", events)
	}
	if err := history.hub.Barrier(drain); err != nil {
		t.Fatal(err)
	}
	if interruption != nil {
		// At this point the service has already received Good/2 and written
		// its recovery event, with the remote historian still unavailable.
		stopDrain()
		interruption.resume()
		var stopReplay context.CancelFunc
		drain, stopReplay = context.WithTimeout(ctx, 15*time.Second)
		defer stopReplay()
		if err := history.hub.Barrier(drain); err != nil {
			t.Fatal(err)
		}
	}
	var waterline int64
	if err := history.queue.DB.QueryRowContext(drain, "SELECT COALESCE(max(id),0) FROM history_outbox WHERE point_id=?", point).Scan(&waterline); err != nil || waterline == 0 {
		t.Fatalf("missing replay watermark: %d %v", waterline, err)
	}
	state := contractCheckpoint{
		Screen: screen, Point: point, Version: version, Prefix: prefix, Attempted: attempted,
		Events: events, Stamp: collisionStamp, Waterline: waterline,
	}
	if interruption == nil {
		state.replay(t, drain, h, recoveredStore)
		return
	}
	if interruption.exitBeforeAck {
		state.Pending = contractPrefix(t, drain, history.queue, waterline)
		state.exitBeforeAcknowledgement(t, drain, dir, history.queue, recoveredStore)
		t.Fatal("child returned without simulating a process exit")
	}
	rejectContractAck(t, drain, history.queue, recoveredStore, point, collisionStamp, waterline, attempted)
	state.Pending = contractPrefix(t, drain, history.queue, waterline)
	// No automatic writer is configured: the test controls the replay edge.
	_ = conn.Close()
	closeService()
	state.reopen(t, drain, dir, recoveredStore)
}

const contractSlug = "sample-contract"

// This is an independent oracle for the test. None of its rows are restored
// into the service or used to reconstruct missing application state.
type contractCheckpoint struct {
	Screen, Point, Version, Prefix string
	Events                         []alarmEventJSON
	Attempted                      []int64
	Stamp, Waterline               int64
	Pending                        []contractRow
}

func contractLedger(t *testing.T, h viewHarness, prefix string) []alarmEventJSON {
	t.Helper()
	res := h.do("GET", prefix+"/events", nil, true)
	if res.Code != 200 {
		t.Fatalf("events: %d %s", res.Code, res.Body)
	}
	var out struct{ Items []alarmEventJSON }
	h.data(res, &out)
	return out.Items
}

func (state contractCheckpoint) reopen(t *testing.T, drain context.Context, dir string, store *historian.IoTDB) {
	t.Helper()
	h, _ := openContractService(t, dir, false)
	verifyReopenedPrefix(t, drain, h.s.history.queue, state.Waterline, state.Pending)
	if after := contractLedger(t, h, state.Prefix); len(state.Events) != 3 || !slices.Equal(state.Events, after) {
		t.Fatalf("alarm ledger changed on reopen: %+v", after)
	}
	res := h.do("POST", state.Prefix+"/activations/"+state.Events[0].Sequence+"/ack", nil, true)
	if res.Code != 200 {
		t.Fatalf("ack retry: %d", res.Code)
	}
	var ack struct {
		Event   alarmEventJSON
		Created bool
	}
	h.data(res, &ack)
	if ack.Created || ack.Event != state.Events[1] {
		t.Fatal("ack retry did not return the original event")
	}
	version, point := state.Version, state.Point
	requireQualityView(t, "cold runtime", h.runtimeQualityValues(contractSlug, version)[point], "unknown", nil)
	conn := h.dialStream("/api/v1/runtime/"+contractSlug+"/stream?version="+version, "session=token")
	defer conn.Close()
	requireQualityView(t, "cold WS", readStreamSnapshot(t, conn)[point], "unknown", nil)
	if err := h.s.syncCollector(); err != nil {
		t.Fatal(err)
	}
	waitStreamViews(t, conn, map[string]func(runtimeQualityView) bool{point: qualityIs("good", float64(2))}, 5*time.Second)
	requireQualityView(t, "restarted runtime HTTP", h.runtimeQualityValues(contractSlug, version)[point], "good", float64(2))
	latest := h.s.collector.Latest([]string{point})[0]
	requireQualityView(t, "restarted collector", runtimeQualityView{Quality: latest.Quality, Value: latest.Value}, "good", float64(2))
	state.replay(t, drain, h, store)
}

func (state contractCheckpoint) replay(t *testing.T, drain context.Context, h viewHarness, recoveredStore *historian.IoTDB) {
	t.Helper()
	screen, point, version, slug := state.Screen, state.Point, state.Version, contractSlug
	attempted, waterline, collisionStamp := state.Attempted, state.Waterline, state.Stamp
	history, ctx := h.s.history, context.Background()
	var collisions int
	var healthy, disconnected, recovered bool
	expected := make(map[int64]historian.Sample)
	n, err := history.queue.Flush(drain, contractHistorySink(func(ctx context.Context, batch []historian.Record) error {
		for i, record := range batch {
			if i < len(attempted) && record.ID != attempted[i] {
				t.Fatalf("replay changed FIFO: %d != %d", record.ID, attempted[i])
			}
			s := record.Sample
			if state.Stamp != 0 && s.TimeMS == collisionStamp {
				if collisions >= 2 || s.Value != float64(13+collisions) {
					t.Fatalf("same-millisecond order at %d", collisions)
				}
				collisions++
			}
			expected[s.TimeMS] = s
			if s.PointID != point || s.ReceivedMS <= 0 {
				t.Fatalf("unexpected history sample: %+v", s)
			}
			healthy = healthy || (s.Quality == "good" && s.Value == float64(12))
			disconnected = disconnected || (s.Quality == "bad" && s.Value == nil)
			recovered = recovered || (s.Quality == "good" && s.Value == float64(2))
		}
		if recoveredStore != nil {
			return recoveredStore.Write(ctx, batch)
		}
		return nil
	}), 500)
	if err != nil || n < len(attempted)+1 || !healthy || !disconnected || !recovered {
		t.Fatalf("replay n=%d good=%v bad=%v recovered=%v err=%v", n, healthy, disconnected, recovered, err)
	}
	if state.Stamp != 0 {
		if collisions != 2 || expected[collisionStamp].Value != float64(14) {
			t.Fatalf("lost same-ms rows: %d", collisions)
		}
		if rows, size := contractAccounting(t, drain, history.queue, waterline); rows != 0 || size != 0 {
			t.Fatalf("confirmed prefix still present: %d/%d", rows, size)
		}
		t.Logf("retry: two same-ms rows, final value 14, rows and bytes reconciled")
	}
	var left int
	if err := history.queue.DB.QueryRowContext(drain, "SELECT count(*) FROM history_outbox WHERE point_id=? AND id<=?", point, waterline).Scan(&left); err != nil || left != 0 {
		t.Fatalf("committed backlog still present: %d err=%v", left, err)
	}
	if recoveredStore != nil {
		queryCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		var start, end int64
		for stamp := range expected {
			if start == 0 || stamp < start {
				start = stamp
			}
			if stamp >= end {
				end = stamp + 1
			}
		}
		got, truncated, err := recoveredStore.Query(queryCtx, point, "float64", start, end, 500)
		if err != nil || truncated || len(got) != len(expected) {
			t.Fatalf("IoTDB readback: %d rows want %d, truncated=%v err=%v", len(got), len(expected), truncated, err)
		}
		for _, actual := range got {
			want, ok := expected[actual.TimeMS]
			// The store fills the source-time column with sample time when the
			// source did not report its own timestamp; SourceKind is preserved.
			if want.SourceMS == 0 {
				want.SourceMS = want.TimeMS
			}
			if !ok || actual != want {
				t.Fatalf("IoTDB readback row %+v, want %+v", actual, want)
			}
			delete(expected, actual.TimeMS)
		}
		// The test owns the explicit FIFO writer. Attach the read-only view for
		// authenticated API calls, without starting an extra outbox worker.
		verifyReplayedHTTP(t, h, history, recoveredStore, point, start, end, got)
		t.Logf("replayed=%d distinct millisecond keys=%d backlog through watermark=%d", n, len(got), left)
	}
	requireQualityView(t, "runtime HTTP after replay", h.runtimeQualityValues(slug, version)[point], "good", float64(2))
	if state.Stamp != 0 {
		verifyContractPixel(t, h, screen, point, version, 2)
	}
	if after := contractLedger(t, h, state.Prefix); !slices.Equal(after, state.Events) {
		t.Fatalf("replay modified ledger: %+v", after)
	}
}
