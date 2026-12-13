package transport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mini-scada/internal/historian"
	_ "modernc.org/sqlite"
)

func newHistoryTestStore(t *testing.T, port string) *historian.IoTDB {
	t.Helper()
	store, err := historian.NewIoTDB(historian.Config{Host: "127.0.0.1", Port: port, Username: "u", Password: "p", PoolSize: 2, TimeoutMS: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestHistoryRuntimeStoreSwap(t *testing.T) {
	ctx := context.Background()
	h := &historyRuntime{queue: historian.Queue{}, cancel: func() {}}
	h.sink = &dynamicHistorySink{runtime: h}
	first := newHistoryTestStore(t, "6667")
	if err := h.swapStore(ctx, first); err != nil {
		t.Fatal(err)
	}
	if h.activeStore() != first {
		t.Fatal("first store not active")
	}
	if got := h.storeGeneration(); got != 1 {
		t.Fatalf("generation after first store: %d", got)
	}
	second := newHistoryTestStore(t, "6668")
	if err := h.swapStore(ctx, second); err != nil {
		t.Fatal(err)
	}
	if h.activeStore() != second {
		t.Fatal("second store not active")
	}
	if got := h.storeGeneration(); got != 2 {
		t.Fatalf("generation after second store: %d", got)
	}
	h.mu.Lock()
	retired := len(h.retiredStores)
	h.mu.Unlock()
	if retired != 1 {
		t.Fatalf("retired stores: %d", retired)
	}
	if err := h.swapStore(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if h.activeStore() != nil {
		t.Fatal("store not cleared")
	}
	if err := h.sink.Write(context.Background(), nil); err == nil {
		t.Fatal("dynamic sink accepted missing store")
	}
	h.Close()
}

func TestSettingsIoTDBHotSwapAppliesWithoutRestart(t *testing.T) {
	t.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32))))
	h := newViewHarness(t)
	h.s.history = &historyRuntime{queue: historian.Queue{}, cancel: func() {}}
	t.Cleanup(func() { h.s.history.Close() })
	first := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 0, "iotdb": map[string]any{
		"host": "iotdb-one.internal", "port": 6667, "username": "root", "password": "synthetic-hot-password"}}, true)
	if first.Code != 200 {
		t.Fatalf("first iotdb save: %d %s", first.Code, first.Body)
	}
	store := h.s.history.activeStore()
	if store == nil {
		t.Fatal("saved IoTDB config was not applied to the running history runtime")
	}
	statusResponse := h.do("GET", "/api/v1/settings", nil, true)
	if statusResponse.Code != 200 {
		t.Fatalf("settings status: %d %s", statusResponse.Code, statusResponse.Body)
	}
	var statusPayload struct {
		Data struct {
			IoTDB map[string]any `json:"iotdb"`
		} `json:"data"`
	}
	if err := json.Unmarshal(statusResponse.Body.Bytes(), &statusPayload); err != nil {
		t.Fatal(err)
	}
	if statusPayload.Data.IoTDB["configured"] != true || statusPayload.Data.IoTDB["source"] != "runtime" || statusPayload.Data.IoTDB["host"] != "iotdb-one.internal" || statusPayload.Data.IoTDB["port"] != "6667" {
		t.Fatalf("runtime IoTDB status: %+v", statusPayload.Data.IoTDB)
	}
	if _, leaked := statusPayload.Data.IoTDB["password"]; leaked {
		t.Fatalf("password leaked in status: %+v", statusPayload.Data.IoTDB)
	}
	second := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 1, "iotdb": map[string]any{
		"host": "iotdb-two.internal", "port": 6668, "username": "admin"}}, true)
	if second.Code != 200 {
		t.Fatalf("second iotdb save: %d %s", second.Code, second.Body)
	}
	if h.s.history.activeStore() == store {
		t.Fatal("active store was not swapped on update")
	}
	h.s.history.mu.Lock()
	retired := len(h.s.history.retiredStores)
	h.s.history.mu.Unlock()
	if retired != 1 {
		t.Fatalf("retired stores: %d", retired)
	}
}

func TestSettingsStatusShowsSavedIoTDBWithoutRuntimeStore(t *testing.T) {
	t.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32))))
	h := newViewHarness(t)
	first := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 0, "iotdb": map[string]any{
		"host": "saved-iotdb.internal", "port": 6667, "username": "root", "password": "synthetic-saved-password"}}, true)
	if first.Code != 200 {
		t.Fatalf("save: %d %s", first.Code, first.Body)
	}
	response := h.do("GET", "/api/v1/settings", nil, true)
	if response.Code != 200 {
		t.Fatalf("status: %d %s", response.Code, response.Body)
	}
	var payload struct {
		Data struct {
			IoTDB map[string]any `json:"iotdb"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.IoTDB["configured"] != true || payload.Data.IoTDB["source"] != "saved" || payload.Data.IoTDB["host"] != "saved-iotdb.internal" || payload.Data.IoTDB["hasPassword"] != true {
		t.Fatalf("saved status: %+v", payload.Data.IoTDB)
	}
	for _, secret := range []string{"password", "ciphertext", "secret"} {
		if _, leaked := payload.Data.IoTDB[secret]; leaked {
			t.Fatalf("secret %s leaked: %+v", secret, payload.Data.IoTDB)
		}
	}
}

// swapTestStore is a historyStore whose write/query/close behaviour is
// controlled by the test. It records every batch it is handed so a test can
// reconcile exactly which generation accepted which data, without a real IoTDB
// server or a network.
type swapTestStore struct {
	name string

	mu             sync.Mutex
	onWrite        func(context.Context, []historian.Record) error
	onQuery        func(context.Context) error
	onClose        func()
	onCloseContext func(context.Context) error
	writes         [][]historian.Record
	queries        int
	closed         int
	closeContexts  int
}

func newSwapTestStore(name string) *swapTestStore { return &swapTestStore{name: name} }

func (s *swapTestStore) setOnWrite(fn func(context.Context, []historian.Record) error) {
	s.mu.Lock()
	s.onWrite = fn
	s.mu.Unlock()
}

func (s *swapTestStore) setOnQuery(fn func(context.Context) error) {
	s.mu.Lock()
	s.onQuery = fn
	s.mu.Unlock()
}

func (s *swapTestStore) setOnClose(fn func()) {
	s.mu.Lock()
	s.onClose = fn
	s.mu.Unlock()
}

// setOnCloseContext installs a close hook that receives the bounded context the
// runtime passes, so a test can model a hung pool that only returns when the
// caller's grace elapses.
func (s *swapTestStore) setOnCloseContext(fn func(context.Context) error) {
	s.mu.Lock()
	s.onCloseContext = fn
	s.mu.Unlock()
}

func (s *swapTestStore) Write(ctx context.Context, records []historian.Record) error {
	s.mu.Lock()
	s.writes = append(s.writes, append([]historian.Record(nil), records...))
	fn := s.onWrite
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, records)
	}
	return nil
}

func (s *swapTestStore) Query(ctx context.Context, id, typ string, start, end int64, limit int) ([]historian.Sample, bool, error) {
	s.mu.Lock()
	s.queries++
	fn := s.onQuery
	s.mu.Unlock()
	if fn != nil {
		return nil, false, fn(ctx)
	}
	return nil, false, nil
}

func (s *swapTestStore) Health(context.Context) error { return nil }

func (s *swapTestStore) TTLStatusFor(context.Context, int64) (historian.TTLStatus, error) {
	return historian.TTLStatus{}, nil
}

func (s *swapTestStore) Endpoint() (string, string, string) { return s.name, "0", s.name }

func (s *swapTestStore) CloseContext(ctx context.Context) error {
	s.mu.Lock()
	s.closed++
	s.closeContexts++
	contextFn, legacyFn := s.onCloseContext, s.onClose
	s.mu.Unlock()
	if contextFn != nil {
		return contextFn(ctx)
	}
	if legacyFn != nil {
		legacyFn()
	}
	return nil
}

func (s *swapTestStore) Close() { _ = s.CloseContext(context.Background()) }

func (s *swapTestStore) writeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.writes)
}

func (s *swapTestStore) writeRecords() [][]historian.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]historian.Record(nil), s.writes...)
}

func (s *swapTestStore) closeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *swapTestStore) queryCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queries
}

func openSwapTestQueue(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER); CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func enqueueSwapSample(t *testing.T, q historian.Queue, stamp int64) {
	t.Helper()
	if err := q.Enqueue(context.Background(), historian.Sample{PointID: "0123456789abcdef0123456789abcdef", Type: "float64", TimeMS: stamp, ReceivedMS: stamp, Quality: "good", Value: 1.5}); err != nil {
		t.Fatal(err)
	}
}

func swapTestQueueRows(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func newSwapTestRuntime() *historyRuntime {
	h := &historyRuntime{queue: historian.Queue{}, cancel: func() {}}
	h.sink = &dynamicHistorySink{runtime: h}
	return h
}

// TestHistorySwapWaitsForInFlightBatchBeforeCutover is the controlled
// interleaving the review reproduced: the old store write is blocked, a swap is
// requested, and only then is the write released. The fix must keep the
// write+acknowledge window atomic with respect to the swap, so the batch is
// acknowledged against the generation that actually accepted it and the pool is
// recycled only after the barrier drains.
func TestHistorySwapWaitsForInFlightBatchBeforeCutover(t *testing.T) {
	ctx := context.Background()
	db := openSwapTestQueue(t)
	q := historian.Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}
	enqueueSwapSample(t, q, 1)

	oldStore := newSwapTestStore("old")
	newStore := newSwapTestStore("new")
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	oldStore.setOnWrite(func(ctx context.Context, records []historian.Record) error {
		entered <- struct{}{}
		<-release
		return nil
	})

	h := newSwapTestRuntime()
	defer h.Close()
	if err := h.swapStore(ctx, oldStore); err != nil {
		t.Fatal(err)
	}

	type flushResult struct {
		n   int
		err error
	}
	flushDone := make(chan flushResult, 1)
	go func() {
		n, err := q.Flush(ctx, h.sink, 10)
		flushDone <- flushResult{n: n, err: err}
	}()
	<-entered // The write+acknowledge window is now open on the old generation.

	swapDone := make(chan error, 1)
	go func() { swapDone <- h.swapStore(ctx, newStore) }()
	select {
	case err := <-swapDone:
		t.Fatalf("swap cut over while a write+acknowledge window was open: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	close(release)
	result := <-flushDone
	if result.err != nil || result.n != 1 {
		t.Fatalf("in-flight flush: n=%d err=%v", result.n, result.err)
	}
	select {
	case err := <-swapDone:
		if err != nil {
			t.Fatalf("swap after drain: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("swap did not finish after the in-flight batch drained")
	}
	if h.currentStore() != newStore || h.storeGeneration() != 2 {
		t.Fatalf("cutover state: store=%v generation=%d", h.currentStore(), h.storeGeneration())
	}
	if oldStore.closeCount() != 1 {
		t.Fatalf("old pool closed %d times, want exactly once after the barrier", oldStore.closeCount())
	}
	if rows := swapTestQueueRows(t, db); rows != 0 {
		t.Fatalf("outbox rows after acknowledged batch: %d", rows)
	}
	// The acknowledged batch is pre-cutover data: it belongs to the old
	// generation and is accounted for there, never silently duplicated.
	if oldStore.writeCount() != 1 || newStore.writeCount() != 0 {
		t.Fatalf("batch attribution: old=%d new=%d", oldStore.writeCount(), newStore.writeCount())
	}

	enqueueSwapSample(t, q, 2)
	if n, err := q.Flush(ctx, h.sink, 10); err != nil || n != 1 {
		t.Fatalf("post-cutover flush: n=%d err=%v", n, err)
	}
	if oldStore.writeCount() != 1 || newStore.writeCount() != 1 {
		t.Fatalf("post-cutover attribution: old=%d new=%d", oldStore.writeCount(), newStore.writeCount())
	}
}

// TestHistorySwapDrainFailureKeepsOldStore proves a swap that cannot drain the
// in-flight write+acknowledge window reports the failure and leaves the old
// store active instead of publishing a half-applied generation.
func TestHistorySwapDrainFailureKeepsOldStore(t *testing.T) {
	ctx := context.Background()
	db := openSwapTestQueue(t)
	q := historian.Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}
	enqueueSwapSample(t, q, 1)

	oldStore := newSwapTestStore("old")
	newStore := newSwapTestStore("new")
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	oldStore.setOnWrite(func(ctx context.Context, records []historian.Record) error {
		entered <- struct{}{}
		<-release
		return nil
	})

	h := newSwapTestRuntime()
	defer h.Close()
	if err := h.swapStore(ctx, oldStore); err != nil {
		t.Fatal(err)
	}

	flushDone := make(chan error, 1)
	go func() {
		_, err := q.Flush(ctx, h.sink, 10)
		flushDone <- err
	}()
	<-entered

	drainCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := h.swapStore(drainCtx, newStore); err == nil {
		t.Fatal("swap succeeded while the in-flight write could not be drained")
	}
	if h.currentStore() != oldStore {
		t.Fatalf("old store lost after failed swap: %v", h.currentStore())
	}
	if h.storeGeneration() != 1 {
		t.Fatalf("generation advanced on failed swap: %d", h.storeGeneration())
	}
	if oldStore.closeCount() != 0 || newStore.closeCount() != 0 {
		t.Fatalf("stores closed on failed swap: old=%d new=%d", oldStore.closeCount(), newStore.closeCount())
	}

	close(release)
	if err := <-flushDone; err != nil {
		t.Fatalf("in-flight flush after failed swap: %v", err)
	}
	// The acknowledged batch is now defined pre-cutover data in the old store.
	if rows := swapTestQueueRows(t, db); rows != 0 {
		t.Fatalf("outbox rows after batch: %d", rows)
	}
	if err := h.swapStore(ctx, newStore); err != nil {
		t.Fatalf("retry swap: %v", err)
	}
	if h.currentStore() != newStore || oldStore.closeCount() != 1 {
		t.Fatalf("retry swap state: store=%v oldClosed=%d", h.currentStore(), oldStore.closeCount())
	}
}

// TestHistorySwapOldWriteFailureRetriesOnNewStore covers the old write failing
// while the cutover is requested: the failed batch must not be acknowledged,
// and after the cutover the same rows are retried against the new store.
func TestHistorySwapOldWriteFailureRetriesOnNewStore(t *testing.T) {
	ctx := context.Background()
	db := openSwapTestQueue(t)
	q := historian.Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}
	enqueueSwapSample(t, q, 1)

	oldStore := newSwapTestStore("old")
	newStore := newSwapTestStore("new")
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	oldStore.setOnWrite(func(ctx context.Context, records []historian.Record) error {
		entered <- struct{}{}
		<-release
		return errors.New("old store write failed")
	})

	h := newSwapTestRuntime()
	defer h.Close()
	if err := h.swapStore(ctx, oldStore); err != nil {
		t.Fatal(err)
	}

	flushErr := make(chan error, 1)
	go func() {
		_, err := q.Flush(ctx, h.sink, 10)
		flushErr <- err
	}()
	<-entered
	swapDone := make(chan error, 1)
	go func() { swapDone <- h.swapStore(ctx, newStore) }()

	close(release)
	if err := <-flushErr; err == nil || !errors.Is(err, historian.ErrSinkWrite) {
		t.Fatalf("failed old write must not acknowledge the batch: %v", err)
	}
	if rows := swapTestQueueRows(t, db); rows != 1 {
		t.Fatalf("outbox rows after failed write: %d, want 1", rows)
	}
	select {
	case err := <-swapDone:
		if err != nil {
			t.Fatalf("swap after failed write: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("swap did not finish after the failed write released the window")
	}
	if n, err := q.Flush(ctx, h.sink, 10); err != nil || n != 1 {
		t.Fatalf("retry on new store: n=%d err=%v", n, err)
	}
	if rows := swapTestQueueRows(t, db); rows != 0 {
		t.Fatalf("outbox rows after retry: %d", rows)
	}
	if newStore.writeCount() != 1 || oldStore.writeCount() != 1 {
		t.Fatalf("retry attribution: old=%d new=%d", oldStore.writeCount(), newStore.writeCount())
	}
	if newStore.writeRecords()[0][0].ID != 1 {
		t.Fatalf("retry record: %#v", newStore.writeRecords()[0])
	}
}

// TestHistorySwapPartialWriteNeedsRetry covers a sink that accepted part of a
// batch before reporting failure: nothing may be acknowledged until the whole
// batch succeeds, and the retry after the cutover goes to the new store.
func TestHistorySwapPartialWriteNeedsRetry(t *testing.T) {
	ctx := context.Background()
	db := openSwapTestQueue(t)
	q := historian.Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}
	enqueueSwapSample(t, q, 1)
	enqueueSwapSample(t, q, 2)

	oldStore := newSwapTestStore("old")
	newStore := newSwapTestStore("new")
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	oldStore.setOnWrite(func(ctx context.Context, records []historian.Record) error {
		entered <- struct{}{}
		<-release
		return errors.New("partial store failure")
	})
	h := newSwapTestRuntime()
	defer h.Close()
	if err := h.swapStore(ctx, oldStore); err != nil {
		t.Fatal(err)
	}

	flushErr := make(chan error, 1)
	go func() {
		_, err := q.Flush(ctx, h.sink, 10)
		flushErr <- err
	}()
	<-entered
	swapDone := make(chan error, 1)
	go func() { swapDone <- h.swapStore(ctx, newStore) }()
	close(release)
	if err := <-flushErr; err == nil {
		t.Fatal("partial batch was acknowledged")
	}
	if rows := swapTestQueueRows(t, db); rows != 2 {
		t.Fatalf("outbox rows after partial failure: %d, want 2", rows)
	}
	select {
	case err := <-swapDone:
		if err != nil {
			t.Fatalf("swap: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("swap did not finish")
	}
	if n, err := q.Flush(ctx, h.sink, 10); err != nil || n != 2 {
		t.Fatalf("retry after cutover: n=%d err=%v", n, err)
	}
	if rows := swapTestQueueRows(t, db); rows != 0 {
		t.Fatalf("outbox rows after retry: %d", rows)
	}
	if len(newStore.writeRecords()) != 1 || len(newStore.writeRecords()[0]) != 2 {
		t.Fatalf("retry batch: %#v", newStore.writeRecords())
	}
}

// TestHistorySwapRepeatedSwapsRecyclePools proves every retired pool is closed
// exactly once, so repeated hot swaps do not accumulate IoTDB connections.
func TestHistorySwapRepeatedSwapsRecyclePools(t *testing.T) {
	ctx := context.Background()
	h := newSwapTestRuntime()
	stores := make([]*swapTestStore, 21)
	for i := range stores {
		stores[i] = newSwapTestStore("store")
		if err := h.swapStore(ctx, stores[i]); err != nil {
			t.Fatalf("swap %d: %v", i, err)
		}
	}
	for i := 0; i < len(stores)-1; i++ {
		if got := stores[i].closeCount(); got != 1 {
			t.Fatalf("retired store %d closed %d times, want 1", i, got)
		}
	}
	if got := stores[len(stores)-1].closeCount(); got != 0 {
		t.Fatalf("active store closed %d times before shutdown", got)
	}
	h.Close()
	if got := stores[len(stores)-1].closeCount(); got != 1 {
		t.Fatalf("active store closed %d times on shutdown, want 1", got)
	}
	for i := 0; i < len(stores)-1; i++ {
		if got := stores[i].closeCount(); got != 1 {
			t.Fatalf("retired store %d closed %d times after shutdown", i, got)
		}
	}
}

// TestHistorySwapWaitsForConcurrentQueryBeforeClosingOldPool proves the swap
// publishes the new generation first and then safely drains the old pool: a
// request that resolved the old store just before the cutover finishes on that
// generation before the pool is recycled.
func TestHistorySwapWaitsForConcurrentQueryBeforeClosingOldPool(t *testing.T) {
	ctx := context.Background()
	oldStore := newSwapTestStore("old")
	newStore := newSwapTestStore("new")
	queryEntered := make(chan struct{}, 1)
	queryRelease := make(chan struct{})
	oldStore.setOnQuery(func(ctx context.Context) error {
		queryEntered <- struct{}{}
		<-queryRelease
		return nil
	})
	closeEntered := make(chan struct{}, 1)
	closeRelease := make(chan struct{})
	oldStore.setOnClose(func() {
		closeEntered <- struct{}{}
		<-closeRelease
	})

	h := newSwapTestRuntime()
	defer h.Close()
	if err := h.swapStore(ctx, oldStore); err != nil {
		t.Fatal(err)
	}

	// A request resolves the active store before the swap, exactly like the
	// HTTP history handlers do.
	resolved := h.currentStore()
	queryDone := make(chan error, 1)
	go func() {
		_, _, err := resolved.Query(ctx, "0123456789abcdef0123456789abcdef", "float64", 0, 1, 1)
		queryDone <- err
	}()
	<-queryEntered

	swapDone := make(chan error, 1)
	go func() { swapDone <- h.swapStore(ctx, newStore) }()
	<-closeEntered // the old pool close is in progress...
	select {
	case err := <-swapDone:
		t.Fatalf("swap finished before the old pool drained its readers: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(queryRelease)
	if err := <-queryDone; err != nil {
		t.Fatalf("concurrent query: %v", err)
	}
	close(closeRelease)
	select {
	case err := <-swapDone:
		if err != nil {
			t.Fatalf("swap: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("swap did not finish after the old pool drained")
	}
	if h.currentStore() != newStore || oldStore.closeCount() != 1 || oldStore.queryCount() != 1 {
		t.Fatalf("concurrent query state: store=%v oldClosed=%d queries=%d", h.currentStore(), oldStore.closeCount(), oldStore.queryCount())
	}
}

// TestHistoryCloseWaitsForInFlightBatch proves shutdown drains the write+ack
// window and recycles the active pool instead of closing it mid-write.
func TestHistoryCloseWaitsForInFlightBatch(t *testing.T) {
	ctx := context.Background()
	db := openSwapTestQueue(t)
	q := historian.Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}
	enqueueSwapSample(t, q, 1)

	store := newSwapTestStore("active")
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	store.setOnWrite(func(ctx context.Context, records []historian.Record) error {
		entered <- struct{}{}
		<-release
		return nil
	})

	h := newSwapTestRuntime()
	if err := h.swapStore(ctx, store); err != nil {
		t.Fatal(err)
	}
	flushErr := make(chan error, 1)
	go func() {
		_, err := q.Flush(ctx, h.sink, 10)
		flushErr <- err
	}()
	<-entered

	closeDone := make(chan struct{})
	go func() {
		h.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
		t.Fatal("Close returned while a write+acknowledge window was open")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-flushErr; err != nil {
		t.Fatalf("in-flight flush during shutdown: %v", err)
	}
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not finish after the batch drained")
	}
	if store.closeCount() != 1 {
		t.Fatalf("active pool closed %d times, want 1", store.closeCount())
	}
	if rows := swapTestQueueRows(t, db); rows != 0 {
		t.Fatalf("outbox rows after shutdown drain: %d", rows)
	}
}

// TestSettingsIoTDBSwapDrainFailureReturnsErrorAndKeepsStore drives the saved
// settings path end to end: while an outbox write+acknowledge window is open the
// runtime cannot drain, so the PATCH must report HISTORIAN_UNAVAILABLE, keep the
// previous store active and not advance the published generation.
func TestSettingsIoTDBSwapDrainFailureReturnsErrorAndKeepsStore(t *testing.T) {
	t.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32))))
	h := newViewHarness(t)
	h.s.history = &historyRuntime{queue: historian.Queue{}, cancel: func() {}}
	defer h.s.history.Close()

	// Hold one flush window open so the swap barrier cannot drain.
	release, err := h.s.history.gate.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	body, err := json.Marshal(map[string]any{"expectedVersion": 0, "iotdb": map[string]any{
		"host": "iotdb-swap-failure.internal", "port": 6667, "username": "root", "password": "synthetic-swap-password"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	request := httptest.NewRequest("PATCH", h.base+"/api/v1/settings", bytes.NewReader(body)).WithContext(ctx)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", h.base)
	request.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	request.Header.Set("X-CSRF-Token", "csrf")
	response := httptest.NewRecorder()
	h.router.ServeHTTP(response, request)
	if response.Code != 503 || !strings.Contains(response.Body.String(), "HISTORIAN_UNAVAILABLE") {
		t.Fatalf("swap failure response: %d %s", response.Code, response.Body.String())
	}
	if h.s.history.activeStore() != nil || h.s.history.storeGeneration() != 0 {
		t.Fatalf("failed swap published a store: active=%v generation=%d", h.s.history.activeStore(), h.s.history.storeGeneration())
	}
	release()
	// The runtime remains usable: a later save can swap successfully once the
	// in-flight window closed.
	second := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 1, "iotdb": map[string]any{
		"host": "iotdb-after-drain.internal", "port": 6667, "username": "root", "password": "synthetic-swap-password"}}, true)
	if second.Code != 200 || h.s.history.activeStore() == nil || h.s.history.storeGeneration() != 1 {
		t.Fatalf("retry save: %d %s active=%v generation=%d", second.Code, second.Body, h.s.history.activeStore(), h.s.history.storeGeneration())
	}
}

// TestHistorySwapBoundedCloseWhenRetiredStoreHangs covers R3: a store whose
// close hangs must not hang the swap that retires it. The swap publishes the new
// generation, waits at most the configured grace, records the timeout, keeps the
// retired handle for diagnostics and returns; PATCH /settings therefore cannot
// be blocked by a hung IoTDB pool.
func TestHistorySwapBoundedCloseWhenRetiredStoreHangs(t *testing.T) {
	ctx := context.Background()
	h := newSwapTestRuntime()
	defer h.Close()
	h.storeCloseGrace = 50 * time.Millisecond

	oldStore := newSwapTestStore("old")
	hanging := make(chan struct{}, 1)
	oldStore.setOnCloseContext(func(closeCtx context.Context) error {
		hanging <- struct{}{}
		<-closeCtx.Done()
		return closeCtx.Err()
	})
	if err := h.swapStore(ctx, oldStore); err != nil {
		t.Fatal(err)
	}

	newStore := newSwapTestStore("new")
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- h.swapStore(ctx, newStore) }()
	<-hanging // the old pool close is now blocked until the grace elapses
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("swap with a hung retired close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("swap hung on the retired store close")
	}
	if elapsed := time.Since(start); elapsed < h.storeCloseGrace {
		t.Fatalf("swap returned before the close grace elapsed: %v", elapsed)
	}
	if h.currentStore() != newStore {
		t.Fatalf("new store not published after bounded close: %v", h.currentStore())
	}
	h.mu.Lock()
	retired, timeouts := len(h.retiredStores), h.retiredCloseTimeouts
	h.mu.Unlock()
	if retired != 1 || timeouts != 1 {
		t.Fatalf("retired stores=%d close timeouts=%d, want 1/1", retired, timeouts)
	}
	if got := oldStore.closeCount(); got != 1 {
		t.Fatalf("hung store closed %d times, want exactly once", got)
	}
}

// TestHistorySwapRepeatedHungClosesDoNotStack proves repeated swaps over a hung
// pool stay bounded: every retired store is closed exactly once, each swap waits
// at most the grace, and shutdown closes only the active store.
func TestHistorySwapRepeatedHungClosesDoNotStack(t *testing.T) {
	ctx := context.Background()
	h := newSwapTestRuntime()
	h.storeCloseGrace = 15 * time.Millisecond
	stores := make([]*swapTestStore, 6)
	for i := range stores {
		stores[i] = newSwapTestStore("store")
		if i < len(stores)-1 {
			stores[i].setOnCloseContext(func(closeCtx context.Context) error {
				<-closeCtx.Done()
				return closeCtx.Err()
			})
		}
		start := time.Now()
		if err := h.swapStore(ctx, stores[i]); err != nil {
			t.Fatalf("swap %d: %v", i, err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("swap %d waited %v on the retired close", i, elapsed)
		}
	}
	for i := 0; i < len(stores)-1; i++ {
		if got := stores[i].closeCount(); got != 1 {
			t.Fatalf("retired store %d closed %d times, want 1", i, got)
		}
	}
	if got := stores[len(stores)-1].closeCount(); got != 0 {
		t.Fatalf("active store closed %d times before shutdown", got)
	}
	h.mu.Lock()
	retired, timeouts := len(h.retiredStores), h.retiredCloseTimeouts
	h.mu.Unlock()
	if retired != len(stores)-1 || timeouts != len(stores)-1 {
		t.Fatalf("retired=%d timeouts=%d, want %d/%d", retired, timeouts, len(stores)-1, len(stores)-1)
	}
	h.Close()
	if got := stores[len(stores)-1].closeCount(); got != 1 {
		t.Fatalf("active store closed %d times on shutdown, want 1", got)
	}
	for i := 0; i < len(stores)-1; i++ {
		if got := stores[i].closeCount(); got != 1 {
			t.Fatalf("retired store %d closed again on shutdown: %d", i, got)
		}
	}
}

// TestHistoryCloseBoundedWhenActiveStoreHangs proves shutdown also honors the
// grace: a hung active pool is force-released exactly once and Close returns.
func TestHistoryCloseBoundedWhenActiveStoreHangs(t *testing.T) {
	ctx := context.Background()
	h := newSwapTestRuntime()
	h.storeCloseGrace = 30 * time.Millisecond
	store := newSwapTestStore("active")
	entered := make(chan struct{}, 1)
	store.setOnCloseContext(func(closeCtx context.Context) error {
		entered <- struct{}{}
		<-closeCtx.Done()
		return closeCtx.Err()
	})
	if err := h.swapStore(ctx, store); err != nil {
		t.Fatal(err)
	}
	closeDone := make(chan struct{})
	go func() {
		h.Close()
		close(closeDone)
	}()
	<-entered
	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Close hung on a hung active store close")
	}
	if got := store.closeCount(); got != 1 {
		t.Fatalf("hung active store closed %d times, want exactly once", got)
	}
}

// TestHistorySwapBoundedWhenCloseIgnoresContext proves the grace is a hard bound
// even when a backend CloseContext never observes its deadline (a broken
// implementation): the swap still returns, records the timeout and keeps the
// retired handle instead of hanging the settings request.
func TestHistorySwapBoundedWhenCloseIgnoresContext(t *testing.T) {
	ctx := context.Background()
	h := newSwapTestRuntime()
	defer h.Close()
	h.storeCloseGrace = 30 * time.Millisecond

	oldStore := newSwapTestStore("old")
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	oldStore.setOnCloseContext(func(context.Context) error {
		entered <- struct{}{}
		<-release
		return nil
	})
	if err := h.swapStore(ctx, oldStore); err != nil {
		t.Fatal(err)
	}

	newStore := newSwapTestStore("new")
	done := make(chan error, 1)
	go func() { done <- h.swapStore(ctx, newStore) }()
	<-entered
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("swap with an uncooperative close: %v", err)
		}
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("swap hung on a CloseContext that ignored its deadline")
	}
	close(release)
	if h.currentStore() != newStore {
		t.Fatalf("new store not published after bounded close: %v", h.currentStore())
	}
	h.mu.Lock()
	retired, timeouts := len(h.retiredStores), h.retiredCloseTimeouts
	h.mu.Unlock()
	if retired != 1 || timeouts != 1 {
		t.Fatalf("retired stores=%d close timeouts=%d, want 1/1", retired, timeouts)
	}
	if got := oldStore.closeCount(); got != 1 {
		t.Fatalf("retired store closed %d times, want exactly once", got)
	}
}
