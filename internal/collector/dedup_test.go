package collector

import (
	"context"
	"sync"
	"testing"
	"time"

	"mini-scada/internal/historian"
)

// recordingSink accepts every event so tests can count exactly what would be
// archived without a database.
type recordingSink struct {
	mu     sync.Mutex
	events []historian.Event
}

func (r *recordingSink) InstallContext(context.Context, string, uint64, map[string]historian.Policy) error {
	return nil
}
func (r *recordingSink) Publish(e historian.Event) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return true
}
func (r *recordingSink) Barrier(context.Context) error { return nil }
func (r *recordingSink) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}
func (r *recordingSink) last() historian.Sample {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		return historian.Sample{}
	}
	return r.events[len(r.events)-1].Sample
}

func TestDuplicateMessageDoesNotCreateHistory(t *testing.T) {
	m := New()
	defer m.Close()
	sink := &recordingSink{}
	if e := m.AttachHistory(sink); e != nil {
		t.Fatal(e)
	}
	m.mu.Lock()
	m.workers["c"] = worker{
		generation:   1,
		cancel:       func() {},
		sequence:     map[string]uint64{},
		historyTypes: map[string]string{"p": "float64"},
		historyModes: map[string]string{"p": "all"},
	}
	m.mu.Unlock()
	now := time.Now().UTC()
	m.publish("c", 1, "p", "mqtt", modbusSample(1.0, now), "good", nil)
	if got := sink.count(); got != 1 {
		t.Fatalf("first sample events = %d, want 1", got)
	}
	// A redelivered frame refreshes the live cache but is not archived, even
	// under the "all" policy.
	m.publishFlagged("c", 1, "p", "mqtt", modbusSample(1.0, now.Add(time.Millisecond)), "good", nil, true)
	if got := sink.count(); got != 1 {
		t.Fatalf("duplicate sample events = %d, want 1", got)
	}
	v := m.Latest([]string{"p"})[0]
	if v.Quality != "good" || v.Value != 1.0 {
		t.Fatalf("duplicate did not refresh live value: %+v", v)
	}
	// A later genuine sample is archived normally.
	m.publish("c", 1, "p", "mqtt", modbusSample(2.0, now.Add(time.Second)), "good", nil)
	if got := sink.count(); got != 2 {
		t.Fatalf("new sample events = %d, want 2", got)
	}
}

func TestStaleAfterDuplicateIsStillArchived(t *testing.T) {
	m := New()
	defer m.Close()
	sink := &recordingSink{}
	if e := m.AttachHistory(sink); e != nil {
		t.Fatal(e)
	}
	m.mu.Lock()
	m.workers["c"] = worker{
		generation:   1,
		cancel:       func() {},
		sequence:     map[string]uint64{},
		historyTypes: map[string]string{"p": "float64"},
		historyModes: map[string]string{"p": "all"},
	}
	m.pointConnection["p"] = "c"
	m.staleAfter["p"] = time.Millisecond
	m.mu.Unlock()
	m.publishFlagged("c", 1, "p", "mqtt", modbusSample(1.0, time.Now().UTC()), "good", nil, true)
	m.mu.Lock()
	// Force the cached sample to look old, then run one stale pass by hand.
	v := m.latest["p"]
	v.ReceivedTime = time.Now().Add(-time.Minute)
	m.latest["p"] = v
	m.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for sink.count() < 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if sink.count() != 1 {
		t.Fatalf("stale transition events = %d, want 1", sink.count())
	}
	last := sink.last()
	if last.Quality != "stale" || last.Value != nil {
		t.Fatalf("stale event = %+v", last)
	}
}
