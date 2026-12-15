package transport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"mini-scada/internal/historian"
)

type historyRuntime struct {
	mu               sync.Mutex
	writeMu          sync.RWMutex
	lastWriteFailure *historyWriteFailure
	store            historyStore
	storeStarted     bool
	retiredStores    []historyStore
	sink             *dynamicHistorySink
	queue            historian.Queue
	runCtx           context.Context
	hub              *historian.EventHub
	sampler          *historian.Sampler
	cancel           context.CancelFunc
	wg               sync.WaitGroup
	seen             map[string]time.Time
	qualities        map[string]string
	policies         map[string]historian.Policy
	gate             historyFlushGate
	generation       uint64
	// storeCloseGrace bounds how long a hot swap waits for the retired store to
	// drain before force-releasing it. Zero means defaultStoreCloseGrace; tests
	// shorten it to exercise the bounded path without real IoTDB hangs.
	storeCloseGrace time.Duration
	// retiredCloseTimeouts counts retired stores whose bounded close grace
	// elapsed. It is diagnostic only; a timed-out close never blocks the swap.
	retiredCloseTimeouts int
}

// defaultStoreCloseGrace is the production bound on retiring one store. A hung
// IoTDB pool is force-released after this grace instead of hanging PATCH
// /settings (or shutdown) forever.
const defaultStoreCloseGrace = 5 * time.Second

func (h *historyRuntime) closeGrace() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.storeCloseGrace > 0 {
		return h.storeCloseGrace
	}
	return defaultStoreCloseGrace
}

// historyStore is the subset of the IoTDB backend the runtime manages across hot
// swaps. It is an interface so tests can drive controlled interleavings (blocked
// write, failed write, slow close) without a real IoTDB server or network.
type historyStore interface {
	Write(context.Context, []historian.Record) error
	Query(context.Context, string, string, int64, int64, int) ([]historian.Sample, bool, error)
	Health(context.Context) error
	TTLStatusFor(context.Context, int64) (historian.TTLStatus, error)
	Endpoint() (string, string, string)
	// CloseContext retires the store with a bounded drain. It must reject new
	// operations, wait for in-flight ones until ctx expires, release the pool
	// exactly once and report a fixed, non-leaking error when the deadline was
	// reached before the drain completed.
	CloseContext(context.Context) error
	// Close retires the store with the backend's default grace. It stays on the
	// interface for startup/rollback paths that have no deadline of their own;
	// hot swaps use CloseContext so they can bound the wait.
	Close()
}

// historyFlushGate is the write barrier between outbox flushes and store swaps.
// A flush holds a shared slot for the whole "write batch + acknowledge outbox"
// window; a swap holds the exclusive slot and therefore completes only after
// every in-flight window is closed. The exclusive wait is bounded by its context:
// when it cannot drain in time the swap fails and the current store stays active.
type historyFlushGate struct {
	mu       sync.Mutex
	readers  int
	closed   bool
	drained  chan struct{}
	reopened chan struct{}
}

func (g *historyFlushGate) reopenLocked() chan struct{} {
	if g.reopened == nil {
		g.reopened = make(chan struct{})
	}
	return g.reopened
}

// enter opens one shared flush window. The returned release function must be
// called after the outbox acknowledgement committed or failed.
func (g *historyFlushGate) enter(ctx context.Context) (func(), error) {
	for {
		g.mu.Lock()
		if !g.closed {
			g.readers++
			g.mu.Unlock()
			var once sync.Once
			return func() { once.Do(g.leave) }, nil
		}
		reopened := g.reopenLocked()
		g.mu.Unlock()
		select {
		case <-reopened:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (g *historyFlushGate) leave() {
	g.mu.Lock()
	g.readers--
	if g.readers == 0 && g.drained != nil {
		close(g.drained)
		g.drained = nil
	}
	g.mu.Unlock()
}

// lock closes the gate to new flush windows and waits until the in-flight ones
// finish. On success the returned release re-opens the gate; on failure the gate
// is restored and the caller can keep the current store.
func (g *historyFlushGate) lock(ctx context.Context) (func(), error) {
	for {
		g.mu.Lock()
		if !g.closed {
			g.closed = true
			g.mu.Unlock()
			break
		}
		reopened := g.reopenLocked()
		g.mu.Unlock()
		select {
		case <-reopened:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	for {
		g.mu.Lock()
		if g.readers == 0 {
			g.mu.Unlock()
			var once sync.Once
			return func() { once.Do(g.release) }, nil
		}
		if g.drained == nil {
			g.drained = make(chan struct{})
		}
		drained := g.drained
		g.mu.Unlock()
		select {
		case <-drained:
		case <-ctx.Done():
			g.mu.Lock()
			g.closed = false
			if g.reopened != nil {
				close(g.reopened)
				g.reopened = nil
			}
			g.mu.Unlock()
			return nil, ctx.Err()
		}
	}
}

func (g *historyFlushGate) release() {
	g.mu.Lock()
	g.closed = false
	if g.reopened != nil {
		close(g.reopened)
		g.reopened = nil
	}
	g.mu.Unlock()
}

// activeStore returns the IoTDB store currently used for writes and diagnostics.
// It is nil when no store is configured (or when a test runtime holds a
// non-IoTDB fake). Callers must not cache it across long operations; HTTP
// history handlers resolve it through a historian.StoreProvider per request.
func (h *historyRuntime) activeStore() *historian.IoTDB {
	h.mu.Lock()
	defer h.mu.Unlock()
	store, _ := h.store.(*historian.IoTDB)
	return store
}

// currentStore returns the published store generation. Callers that need the
// abstract store (tests, swap bookkeeping) use it instead of activeStore.
func (h *historyRuntime) currentStore() historyStore {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.store
}

// storeGeneration reports how many store generations were published. A failed
// swap must not advance it.
func (h *historyRuntime) storeGeneration() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.generation
}

// dynamicHistorySink forwards each batch to the store pinned for its
// write+acknowledge window, so a saved connection change applies to the running
// process without acknowledging the queue under an undefined store ownership.
type dynamicHistorySink struct{ runtime *historyRuntime }

// pinnedHistorySink writes to the store pinned by BeginBatch.
type pinnedHistorySink struct{ store historyStore }

func (p pinnedHistorySink) Write(ctx context.Context, records []historian.Record) error {
	if p.store == nil {
		return errors.New("history store unavailable")
	}
	return p.store.Write(ctx, records)
}

// BeginBatch implements historian.BatchSink: it pins the active store for the
// whole write+acknowledge window, so the outbox row is deleted only after the
// store generation that owned the row accepted the whole batch.
func (d *dynamicHistorySink) BeginBatch(ctx context.Context) (historian.Sink, func(), error) {
	store, release, err := d.runtime.beginWriteWindow(ctx)
	if err != nil {
		return nil, nil, err
	}
	return pinnedHistorySink{store: store}, release, nil
}

func (d *dynamicHistorySink) Write(ctx context.Context, records []historian.Record) error {
	pinned, release, err := d.BeginBatch(ctx)
	if err != nil {
		return err
	}
	defer release()
	return pinned.Write(ctx, records)
}

// beginWriteWindow pins the store that owns this write+acknowledge window and
// blocks a concurrent swap until release is called.
func (h *historyRuntime) beginWriteWindow(ctx context.Context) (historyStore, func(), error) {
	release, err := h.gate.enter(ctx)
	if err != nil {
		return nil, nil, err
	}
	store := h.currentStore()
	if store == nil {
		release()
		return nil, nil, errors.New("history store unavailable")
	}
	return store, release, nil
}

// swapStore publishes next as the active store. It takes the exclusive write
// barrier, so every batch that already started its write+acknowledge window
// drains against the store it pinned before the cutover. When the barrier cannot
// drain within ctx the swap fails, the current store stays active and the error
// is returned so the caller can report the switch as rejected.
//
// Cross-store semantics (D12): the hot swap is a forward-only cutover at one
// waterline. Batches acknowledged before the cutover are guaranteed to be in the
// previous database and are not migrated or copied by the swap itself; copying
// history between databases remains an explicit operator migration task. Batches
// whose write failed remain queued and are retried against next after the
// cutover, so the outbox never contains a row that was silently acknowledged.
// Retired stores are drained (no write window and in-flight queries finish) and
// their pools are released within a bounded grace, so repeated swaps do not
// accumulate connections and a hung IoTDB pool cannot hang the swap. A failed
// swap leaves the previous store untouched.
func (h *historyRuntime) swapStore(ctx context.Context, next historyStore) error {
	release, err := h.gate.lock(ctx)
	if err != nil {
		return fmt.Errorf("history store swap aborted: %w", err)
	}
	h.mu.Lock()
	previous := h.store
	h.generation++
	h.store = next
	start := next != nil && !h.storeStarted && h.queue.DB != nil && h.runCtx != nil
	if start {
		h.storeStarted = true
	}
	runCtx, queue, sink, wg := h.runCtx, h.queue, h.sink, &h.wg
	h.mu.Unlock()
	release()
	if start {
		wg.Add(1)
		go func() {
			defer wg.Done()
			worker := historian.Worker{Queue: queue, Sink: sink, BatchSize: 500, FlushInterval: time.Second, MaxBackoff: time.Minute, OnError: func(e error) { slog.Warn("history write failed", "category", h.recordWriteFailure(e)) }}
			_ = worker.Run(runCtx)
		}()
	}
	if previous != nil && previous != next {
		h.retireStore(previous)
	}
	return nil
}

// closeStoreBounded closes one store with the configured grace. The close runs
// in its own goroutine and the wait is a hard bound, so even a backend whose
// CloseContext misbehaves (a broken/hung implementation that ignores its
// deadline) cannot hang the caller: the watchdog records the timeout and the
// swap/shutdown continues. The close itself still releases the pool exactly once
// through the store's own once. A truly hung backend leaves one abandoned
// closer goroutine behind; that bounded leak is deliberate and far cheaper than
// a hung settings request or process shutdown.
func (h *historyRuntime) closeStoreBounded(store historyStore) error {
	ctx, cancel := context.WithTimeout(context.Background(), h.closeGrace())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- store.CloseContext(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("history store close grace elapsed: %w", ctx.Err())
	}
}

// retireStore drains and releases a store that a swap just replaced. The drain
// is bounded by closeGrace so a hung IoTDB pool cannot hang the request that
// performs the swap: when the grace elapses the store is force-released, a
// warning is logged, the timeout is counted for diagnostics and the swap still
// succeeds. Repeated swaps therefore never stack an unbounded stack of waiting
// closers. The store handle is kept in retiredStores (bounded) for diagnostics.
func (h *historyRuntime) retireStore(previous historyStore) {
	err := h.closeStoreBounded(previous)
	h.mu.Lock()
	if err != nil {
		h.retiredCloseTimeouts++
	}
	h.retiredStores = append(h.retiredStores, previous)
	if len(h.retiredStores) > 64 {
		h.retiredStores = h.retiredStores[len(h.retiredStores)-64:]
	}
	h.mu.Unlock()
	if err != nil {
		slog.Warn("retired history store close exceeded grace; continuing", "error", err)
	}
}

type historyWriteFailure struct {
	At       time.Time `json:"at"`
	Category string    `json:"category"`
}

// Only fixed stage labels are retained; SDK errors can contain credentials or
// addresses and are never copied into status or logs.
func (h *historyRuntime) recordWriteFailure(err error) string {
	category := "other"
	switch {
	case errors.Is(err, historian.ErrQueueRead):
		category = "queue_read"
	case errors.Is(err, historian.ErrSinkWrite):
		category = "sink_write"
	case errors.Is(err, historian.ErrQueueAck):
		category = "queue_ack"
	}
	h.writeMu.Lock()
	h.lastWriteFailure = &historyWriteFailure{At: time.Now().UTC(), Category: category}
	h.writeMu.Unlock()
	return category
}

func (h *historyRuntime) lastFailure() *historyWriteFailure {
	h.writeMu.RLock()
	defer h.writeMu.RUnlock()
	if h.lastWriteFailure == nil {
		return nil
	}
	value := *h.lastWriteFailure
	return &value
}

type historyPoint struct {
	id, typ, mode     string
	interval, silence int64
	deadband          float64
	enabled           bool
	connectionEnabled bool
	pointEnabled      bool
	archived          bool
}

// startHistory starts independent bounded sampling and outbox workers. An
// unconfigured IoTDB is treated as offline; samples still enter the queue.
func startHistory(parent context.Context, s *server) (*historyRuntime, error) {
	q := historian.Queue{DB: s.db, Timing: &historian.FlushTiming{}, MaxRows: 2000000, MaxBytes: 1073741824}
	if err := q.Reconcile(parent); err != nil {
		return nil, fmt.Errorf("history queue reconciliation: %w", err)
	}
	h := &historyRuntime{sampler: &historian.Sampler{Queue: q}, seen: map[string]time.Time{}, queue: q}
	h.sink = &dynamicHistorySink{runtime: h}
	// A persisted connection wins over the environment so a saved change takes
	// effect on restart; the environment stays as the first-run fallback.
	storeHost, storePort, storeUser, storePass, persisted, e := resolveIoTDBConfig(parent, s.db)
	if e != nil {
		return nil, e
	}
	if !persisted {
		storeHost, storeUser, storePass = os.Getenv("MINISCADA_IOTDB_HOST"), os.Getenv("MINISCADA_IOTDB_USER"), os.Getenv("MINISCADA_IOTDB_PASSWORD")
		if storeHost != "" || storeUser != "" || storePass != "" {
			if storeHost == "" || storeUser == "" || storePass == "" {
				return nil, fmt.Errorf("IoTDB host, user and password must all be configured")
			}
			storePort = os.Getenv("MINISCADA_IOTDB_PORT")
			if storePort == "" {
				storePort = "6667"
			}
		}
	}
	if storeHost != "" {
		n, parseErr := strconv.Atoi(storePort)
		if parseErr != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("invalid IoTDB port")
		}
		store, storeErr := historian.NewIoTDB(historian.Config{Host: storeHost, Port: storePort, Username: storeUser, Password: storePass, PoolSize: 4, TimeoutMS: 5000})
		if storeErr != nil {
			return nil, storeErr
		}
		h.store = store
	}
	ctx, cancel := context.WithCancel(parent)
	h.cancel = cancel
	h.runCtx = ctx
	if s.collector != nil {
		var e error
		var lastEventLog time.Time
		h.hub, e = historian.NewEventHub(h.sampler, s.db, 65536, func(err error) {
			if time.Since(lastEventLog) >= 30*time.Second {
				slog.Warn("history event failed; further messages temporarily suppressed", "error", err)
				lastEventLog = time.Now()
			}
		})
		if e != nil {
			cancel()
			if h.store != nil {
				h.store.Close()
			}
			return nil, e
		}
		if e = s.collector.AttachHistory(h.hub); e != nil {
			cancel()
			if h.store != nil {
				h.store.Close()
			}
			return nil, e
		}
		h.wg.Add(1)
		go func() { defer h.wg.Done(); _ = h.hub.Run(ctx) }()
	} else {
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if e := h.capture(ctx, s); e != nil {
						slog.Warn("history sampling failed", "error", e)
					}
				}
			}
		}()
	}
	if h.store != nil {
		h.storeStarted = true
		h.sink = &dynamicHistorySink{runtime: h}
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			worker := historian.Worker{Queue: q, Sink: h.sink, BatchSize: 500, FlushInterval: time.Second, MaxBackoff: time.Minute, OnError: func(e error) { slog.Warn("history write failed", "category", h.recordWriteFailure(e)) }}
			_ = worker.Run(ctx)
		}()
	}
	return h, nil
}
func (h *historyRuntime) Close() {
	if h.hub != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := h.hub.Barrier(ctx); err != nil {
			slog.Error("history event queue did not drain", "error", err)
		}
		if err := h.hub.FlushMetrics(ctx); err != nil {
			slog.Error("history event metrics not saved", "error", err)
		}
		cancel()
	}
	if h.cancel != nil {
		h.cancel()
	}
	h.wg.Wait()
	// Close the write barrier before recycling the active pool: wait for any
	// in-flight write+acknowledge window, then release the store. Retired stores
	// were already drained and released when they were swapped out.
	drainCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	release, err := h.gate.lock(drainCtx)
	cancel()
	h.mu.Lock()
	store := h.store
	h.store = nil
	h.retiredStores = nil
	h.mu.Unlock()
	if release != nil {
		release()
	} else {
		slog.Warn("history store did not drain before shutdown", "error", err)
	}
	if store != nil {
		// CloseContext is itself a safe drain, so a window that outlived the
		// barrier check still finishes before the pool is released; the grace
		// bounds shutdown when the pool itself is hung.
		if err := h.closeStoreBounded(store); err != nil {
			slog.Warn("history store close exceeded grace during shutdown", "error", err)
		}
	}
}
func (h *historyRuntime) capture(ctx context.Context, s *server) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	rows, e := s.db.QueryContext(ctx, `SELECT p.id,p.type,p.history_mode,p.history_ms,p.deadband,p.max_silence_ms,c.enabled,p.enabled,p.archived FROM points p JOIN connections c ON c.id=p.connection_id`)
	if e != nil {
		return e
	}
	var points []historyPoint
	var ids []string
	for rows.Next() {
		var p historyPoint
		if e = rows.Scan(&p.id, &p.typ, &p.mode, &p.interval, &p.deadband, &p.silence, &p.connectionEnabled, &p.pointEnabled, &p.archived); e != nil {
			rows.Close()
			return e
		}
		p.enabled = p.connectionEnabled && p.pointEnabled && !p.archived && p.mode != "off"
		points = append(points, p)
		ids = append(ids, p.id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	s.mu.Lock()
	sim := make(map[string]map[string]any, len(s.values))
	for id, v := range s.values {
		copyValue := make(map[string]any, len(v))
		for k, x := range v {
			copyValue[k] = x
		}
		sim[id] = copyValue
	}
	s.mu.Unlock()
	var collectedValues = map[string]historian.Sample{}
	if s.collector != nil {
		for _, v := range s.collector.Latest(ids) {
			if v.ReceivedTime.IsZero() {
				continue
			}
			sample := historian.Sample{PointID: v.PointID, Value: v.Value, Quality: v.Quality, RawQuality: v.RawQuality, TimeMS: v.ReceivedTime.UnixMilli(), ReceivedMS: v.ReceivedTime.UnixMilli()}
			if v.SourceTime != nil {
				sample.SourceMS = v.SourceTime.UnixMilli()
				sample.SourceKind = 1
				if v.Quality == "good" {
					sample.TimeMS = sample.SourceMS
				}
			}
			collectedValues[v.PointID] = sample
		}
	}
	var firstErr error
	if h.qualities == nil {
		h.qualities = make(map[string]string)
	}
	if h.policies == nil {
		h.policies = make(map[string]historian.Policy)
	}
	for _, p := range points {
		sample, exists := collectedValues[p.id]
		var received time.Time
		if v, ok := sim[p.id]; ok {
			ts, ok := v["receivedTime"].(string)
			if !ok {
				continue
			}
			received, e = time.Parse(time.RFC3339Nano, ts)
			if e != nil {
				continue
			}
			quality, _ := v["quality"].(string)
			sample = historian.Sample{PointID: p.id, Value: v["value"], Quality: quality, TimeMS: received.UnixMilli(), ReceivedMS: received.UnixMilli()}
			exists = true
		} else if exists {
			received = time.UnixMilli(sample.ReceivedMS)
		}
		if !p.enabled {
			if _, seen := h.seen[p.id]; !seen || h.qualities[p.id] == "bad" {
				continue
			}
			received = time.Now().UTC()
			reason := "connection_stopped"
			if p.archived {
				reason = "point_archived"
			} else if !p.pointEnabled {
				reason = "point_disabled"
			} else if p.mode == "off" {
				reason = "history_disabled"
			}
			sample = historian.Sample{PointID: p.id, Quality: "bad", RawQuality: reason, TimeMS: received.UnixMilli(), ReceivedMS: received.UnixMilli()}
			exists = true
		} else if exists && h.qualities[p.id] != "" && sample.Quality != h.qualities[p.id] && !received.After(h.seen[p.id]) {
			received = time.Now().UTC()
			sample.TimeMS = received.UnixMilli()
			sample.ReceivedMS = sample.TimeMS
		}
		if !exists || (!received.After(h.seen[p.id]) && sample.Quality == h.qualities[p.id]) {
			continue
		}
		sample.Type = p.typ
		policy := historian.Policy{Mode: p.mode, IntervalMS: p.interval, Deadband: p.deadband, MaxSilenceMS: p.silence}
		if p.mode == "off" {
			policy = h.policies[p.id]
		}
		_, e = h.sampler.Accept(ctx, sample, policy)
		if e != nil {
			if errors.Is(e, historian.ErrFull) {
				h.seen[p.id] = received
				h.qualities[p.id] = sample.Quality
			}
			if firstErr == nil {
				firstErr = e
			}
			continue
		}
		h.seen[p.id] = received
		h.qualities[p.id] = sample.Quality
		if p.mode != "off" {
			h.policies[p.id] = policy
		}
	}
	return firstErr
}

// Capture a committed configuration transition independently of request cancellation.
func (s *server) captureHistoryTransition() {
	if s.history == nil || s.history.hub != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e := s.history.capture(ctx, s); e != nil {
		slog.Warn("history transition capture failed", "error", e)
	}
}

// reconfigureCollector serializes the history boundary with the collector's
// generation switch, so the previous value cannot be recorded as fresh after
// the explicit quality event. Network reads occur asynchronously in workers.
func (s *server) reconfigureCollector(connectionID, pointID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if s.history == nil {
		return s.syncCollector()
	}
	if s.history.hub != nil {
		return s.syncCollector()
	}
	h := s.history
	h.mu.Lock()
	defer h.mu.Unlock()
	rows, e := s.db.QueryContext(ctx, `SELECT p.id,p.type FROM points p WHERE (?='' OR p.connection_id=?) AND (?='' OR p.id=?)`, connectionID, connectionID, pointID, pointID)
	if e != nil {
		return e
	}
	type item struct{ id, typ string }
	var points []item
	for rows.Next() {
		var p item
		if e = rows.Scan(&p.id, &p.typ); e != nil {
			rows.Close()
			return e
		}
		points = append(points, p)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	var firstErr error
	for _, p := range points {
		if _, seen := h.seen[p.id]; !seen || h.qualities[p.id] == "bad" {
			continue
		}
		policy, ok := h.policies[p.id]
		if !ok || policy.Mode == "off" {
			continue
		}
		t := time.Now().UTC()
		sample := historian.Sample{PointID: p.id, Type: p.typ, Quality: "bad", RawQuality: "configuration_changed", TimeMS: t.UnixMilli(), ReceivedMS: t.UnixMilli()}
		_, err := h.sampler.Accept(ctx, sample, policy)
		if err != nil && !errors.Is(err, historian.ErrFull) {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		h.seen[p.id] = t
		h.qualities[p.id] = "bad"
	}
	if err := s.syncCollector(); err != nil {
		return err
	}
	return firstErr
}
