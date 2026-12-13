package collector

import (
	"context"
	"database/sql"
	"encoding/json"
	"mini-scada/internal/historian"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestMQTTRateLimiterTokenBucket(t *testing.T) {
	l := newMQTTRateLimiter(2)
	// Use the bucket start time so the simulated refill is exactly one second.
	now := l.last
	// A full bucket admits the burst of 2.
	if !l.allow(now) || !l.allow(now) {
		t.Fatal("burst of 2 not admitted")
	}
	if l.allow(now) {
		t.Fatal("third immediate message admitted")
	}
	// One second later the bucket refills to 2.
	if !l.allow(now.Add(time.Second)) || !l.allow(now.Add(time.Second)) {
		t.Fatal("refilled bucket not admitted")
	}
	// A zero rate admits everything.
	var nilLimiter *mqttRateLimiter
	if !nilLimiter.allow(now) {
		t.Fatal("nil limiter rejected")
	}
	if !newMQTTRateLimiter(0).allow(now) {
		t.Fatal("zero-rate limiter rejected")
	}
}

func mqttLimitTestDB(t *testing.T, broker string, points int, historyMode string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	opts, err := json.Marshal(Options{Broker: broker, TimeoutMS: 500, AllowInsecure: true, MaxPoints: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT,history_mode TEXT,history_ms INTEGER,deadband REAL,max_silence_ms INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO connections(id,options_json,enabled,protocol) VALUES(?, ?, 1, 'mqtt')", "c1", string(opts)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < points; i++ {
		id := strings.Repeat(string(rune('a'+i)), 32)
		source := `{"topic":"plant/` + string(rune('a'+i)) + `","jsonPath":"v"}`
		if _, err = db.Exec("INSERT INTO points VALUES(?,?,?,100,'1','0',0,1,0,'float64','{}',?,1000,0,60000)", id, "c1", source, historyMode); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestMQTTPointLimitRejectsWorker(t *testing.T) {
	// Three points with a limit of two: the worker must publish bad quality
	// for every point and never subscribe.
	db := mqttLimitTestDB(t, "tcp://127.0.0.1:1", 3, "all")
	m := New()
	defer m.Close()
	sink := &recordingSink{}
	if err := m.AttachHistory(sink); err != nil {
		t.Fatal(err)
	}
	if err := m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, over := m.MQTTDiagnostics(); over > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, over := m.MQTTDiagnostics(); over == 0 {
		t.Fatal("over-limit point set was not counted")
	}
	for _, id := range []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)} {
		v := m.Latest([]string{id})[0]
		if v.Quality != "bad" || !strings.Contains(v.RawQuality, "limit") {
			t.Fatalf("point %s = %+v, want bad with a limit reason", id, v)
		}
	}
}

func TestMQTTPointLimitAllowsWithinLimit(t *testing.T) {
	db := mqttLimitTestDB(t, "tcp://127.0.0.1:1", 2, "all")
	m := New()
	defer m.Close()
	if err := m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, over := m.MQTTDiagnostics(); over > 0 {
			t.Fatal("within-limit point set was rejected")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestMQTTPointLimitConcurrentSyncIsDeterministic drives Sync from several
// goroutines at once against an over-limit connection. The ceiling check and
// the worker enable must happen under the manager lock: exactly one worker may
// be started, the over-limit recheck must run once (not once per concurrent
// caller), the worker state must be rolled back to error instead of staying
// "connecting", and every point must report the limit as a bad quality.
func TestMQTTPointLimitConcurrentSyncIsDeterministic(t *testing.T) {
	db := mqttLimitTestDB(t, "tcp://127.0.0.1:1", 3, "all")
	m := New()
	defer m.Close()
	if err := m.AttachHistory(&recordingSink{}); err != nil {
		t.Fatal(err)
	}
	ids := []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)}
	const callers = 8
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := m.Sync(context.Background(), db); err != nil {
				errs <- err
				return
			}
			// Read-only observers run concurrently with the worker start.
			_ = m.Latest(ids)
			_, _ = m.MQTTDiagnostics()
			_ = m.States()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent sync: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, over := m.MQTTDiagnostics(); over > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, over := m.MQTTDiagnostics(); over != 1 {
		t.Fatalf("over-limit recheck ran %d times, want exactly 1 enabled worker", over)
	}
	if state, found := m.State("c1"); !found || state != "error" {
		t.Fatalf("state after over-limit recheck = %q (found=%v), want error", state, found)
	}
	m.mu.Lock()
	workers := len(m.workers)
	m.mu.Unlock()
	if workers != 1 {
		t.Fatalf("workers = %d, want 1: concurrent Sync must not double-enable the worker", workers)
	}
	for _, id := range ids {
		v := m.Latest([]string{id})[0]
		if v.Quality != "bad" || !strings.Contains(v.RawQuality, "limit") {
			t.Fatalf("point %s = %+v, want bad with a limit reason", id, v)
		}
	}
}

type gatedMQTTRejectionSink struct {
	recordingSink
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *gatedMQTTRejectionSink) Publish(e historian.Event) bool {
	s.once.Do(func() { close(s.entered); <-s.release })
	return s.recordingSink.Publish(e)
}

func TestMQTTPointLimitDiagnosticCannotPrecedeRejectedSamples(t *testing.T) {
	db := mqttLimitTestDB(t, "tcp://127.0.0.1:1", 3, "all")
	m := New()
	defer m.Close()
	sink := &gatedMQTTRejectionSink{entered: make(chan struct{}), release: make(chan struct{})}
	var unblock sync.Once
	release := func() { unblock.Do(func() { close(sink.release) }) }
	defer release()
	if err := m.AttachHistory(sink); err != nil {
		t.Fatal(err)
	}
	if err := m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sink.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("rejection path did not publish a sample")
	}
	if _, count := m.MQTTDiagnostics(); count != 0 {
		t.Errorf("diagnostic claimed completion before terminal state: %d", count)
	}
	release()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, count := m.MQTTDiagnostics(); count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("diagnostic was not published after rejection")
		}
		time.Sleep(time.Millisecond)
	}
	ids := []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)}
	for _, sample := range m.Latest(ids) {
		if sample.Quality != "bad" || sample.ConnectionState != "error" {
			t.Errorf("incoherent rejected point: %+v", sample)
		}
	}
}
