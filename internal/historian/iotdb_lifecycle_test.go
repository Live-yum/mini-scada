package historian

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func newLifecycleTestStore(t *testing.T) *IoTDB {
	t.Helper()
	// No server is contacted: only the pool object is constructed, so the
	// lifecycle/ref-count behaviour can be asserted without a real IoTDB.
	store, err := NewIoTDB(Config{Host: "127.0.0.1", Port: "1", Username: "u", Password: "p", PoolSize: 1, TimeoutMS: 100})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// countPoolReleases wraps the injected pool release so a test can prove the
// forced close happens exactly once without exposing the real IoTDB pool.
func countPoolReleases(store *IoTDB) *atomic.Int32 {
	releases := &atomic.Int32{}
	original := store.releasePool
	store.releasePool = func() {
		releases.Add(1)
		original()
	}
	return releases
}

// TestIoTDBCloseWaitsForInflightOperations proves Close is a safe drain: the
// pool is not released while an operation that already acquired it is still
// running, and no new operation may start once the store is retiring.
func TestIoTDBCloseWaitsForInflightOperations(t *testing.T) {
	store := newLifecycleTestStore(t)
	if err := store.beginOp(); err != nil {
		t.Fatalf("begin op: %v", err)
	}
	closeDone := make(chan struct{})
	go func() {
		store.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
		t.Fatal("Close released the pool while an operation was in flight")
	case <-time.After(100 * time.Millisecond):
	}
	store.endOp()
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not finish after the last operation drained")
	}
	if err := store.beginOp(); !errors.Is(err, errStoreRetired) {
		t.Fatalf("operation after retire: %v", err)
	}
	// Close is idempotent and safe to call after the pool was released.
	store.Close()
}

// TestIoTDBRetiredStoreRejectsOperations proves callers that resolved a store
// just before a hot swap get a typed error instead of touching a closed pool.
func TestIoTDBRetiredStoreRejectsOperations(t *testing.T) {
	store := newLifecycleTestStore(t)
	store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := store.Health(ctx); !errors.Is(err, errStoreRetired) {
		t.Fatalf("health after retire: %v", err)
	}
	if err := store.Write(ctx, nil); !errors.Is(err, errStoreRetired) {
		t.Fatalf("write after retire: %v", err)
	}
	if _, _, err := store.Query(ctx, "0123456789abcdef0123456789abcdef", "float64", 0, 1, 1); !errors.Is(err, errStoreRetired) {
		t.Fatalf("query after retire: %v", err)
	}
	if _, err := store.TTLStatusFor(ctx, DefaultRetentionMS); !errors.Is(err, errStoreRetired) {
		t.Fatalf("ttl after retire: %v", err)
	}
	if host, port, user := store.Endpoint(); host == "" || port == "" || user == "" {
		t.Fatalf("endpoint must stay readable after retire: %q %q %q", host, port, user)
	}
}

// TestIoTDBConcurrentOperationsDrainOnce proves concurrent operations and
// repeated Close calls converge: every operation completes, the pool is released
// once, and later operations fail closed.
func TestIoTDBConcurrentOperationsDrainOnce(t *testing.T) {
	store := newLifecycleTestStore(t)
	releases := countPoolReleases(store)
	const n = 8
	started := make(chan struct{}, n)
	release := make(chan struct{})
	done := make(chan struct{}, n)
	for i := 0; i < n; i++ {
		go func() {
			if err := store.beginOp(); err != nil {
				done <- struct{}{}
				return
			}
			started <- struct{}{}
			<-release
			store.endOp()
			done <- struct{}{}
		}()
	}
	for i := 0; i < n; i++ {
		<-started
	}
	closeDone := make(chan struct{})
	go func() {
		store.Close()
		store.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
		t.Fatal("Close released the pool while operations were in flight")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for i := 0; i < n; i++ {
		<-done
	}
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent Close calls did not finish")
	}
	if got := releases.Load(); got != 1 {
		t.Fatalf("pool released %d times, want exactly once", got)
	}
}

// TestIoTDBCloseContextWaitsForInflightOperations proves the bounded close is
// still a safe drain when the caller's deadline is large enough: the pool is not
// released before the in-flight operation ends and the call reports success.
func TestIoTDBCloseContextWaitsForInflightOperations(t *testing.T) {
	store := newLifecycleTestStore(t)
	releases := countPoolReleases(store)
	if err := store.beginOp(); err != nil {
		t.Fatalf("begin op: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- store.CloseContext(ctx) }()
	select {
	case err := <-result:
		t.Fatalf("CloseContext returned %v while an operation was in flight", err)
	case <-time.After(100 * time.Millisecond):
	}
	store.endOp()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("CloseContext after drain: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CloseContext did not finish after the last operation drained")
	}
	if got := releases.Load(); got != 1 {
		t.Fatalf("pool released %d times, want exactly once", got)
	}
	// A drained store still rejects new operations and repeated closes converge.
	if err := store.beginOp(); !errors.Is(err, errStoreRetired) {
		t.Fatalf("operation after retire: %v", err)
	}
	if err := store.CloseContext(context.Background()); err != nil {
		t.Fatalf("second CloseContext: %v", err)
	}
	if got := releases.Load(); got != 1 {
		t.Fatalf("pool released %d times after repeated close, want exactly once", got)
	}
}

// TestIoTDBCloseContextTimeoutForceReleases covers R3: when the drain cannot
// finish before the caller's deadline the pool is force-released exactly once,
// the fixed timeout error is returned (no endpoint/credential text) and a late
// operation end cannot double-release or panic.
func TestIoTDBCloseContextTimeoutForceReleases(t *testing.T) {
	store := newLifecycleTestStore(t)
	releases := countPoolReleases(store)
	if err := store.beginOp(); err != nil {
		t.Fatalf("begin op: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := store.CloseContext(ctx)
	elapsed := time.Since(start)
	cancel()
	if !errors.Is(err, errCloseTimeout) {
		t.Fatalf("CloseContext error = %v, want the fixed timeout error", err)
	}
	if elapsed > time.Second {
		t.Fatalf("CloseContext blocked for %v with a 30ms deadline", elapsed)
	}
	if message := err.Error(); message != "history store close timed out" {
		t.Fatalf("timeout error text = %q, want the fixed non-leaking text", message)
	}
	if got := releases.Load(); got != 1 {
		t.Fatalf("pool released %d times on timeout, want exactly once", got)
	}
	// Operations already started may still end after the forced release; that
	// must not release the pool again nor panic.
	store.endOp()
	if err := store.beginOp(); !errors.Is(err, errStoreRetired) {
		t.Fatalf("operation after forced retire: %v", err)
	}
	store.Close()
	if got := releases.Load(); got != 1 {
		t.Fatalf("pool released %d times after a late end and repeated Close, want exactly once", got)
	}
}
