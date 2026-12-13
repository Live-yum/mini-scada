package collector

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
	"mini-scada/drivers/opcua"
	"mini-scada/internal/historian"
)

// qualityRecorder captures the history projection so tests can assert that the
// live value and the archived event share the same quality/value verdict.
type qualityRecorder struct {
	mu     sync.Mutex
	events []historian.Sample
}

func (r *qualityRecorder) InstallContext(context.Context, string, uint64, map[string]historian.Policy) error {
	return nil
}
func (r *qualityRecorder) Publish(event historian.Event) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event.Sample)
	return true
}
func (r *qualityRecorder) Barrier(context.Context) error { return nil }

func (r *qualityRecorder) last() (historian.Sample, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		return historian.Sample{}, false
	}
	return r.events[len(r.events)-1], true
}
func (r *qualityRecorder) lastFor(pointID string) (historian.Sample, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.events) - 1; i >= 0; i-- {
		if r.events[i].PointID == pointID {
			return r.events[i], true
		}
	}
	return historian.Sample{}, false
}
func (r *qualityRecorder) hasQuality(quality string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, event := range r.events {
		if event.Quality == quality {
			return true
		}
	}
	return false
}
func (r *qualityRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// testClock returns a UTC clock backed by an atomic value so the background
// stale loop and the test goroutine can read/advance it without a data race.
func testClock(start time.Time) (func() time.Time, func(time.Time)) {
	var ns atomic.Int64
	ns.Store(start.UnixNano())
	return func() time.Time { return time.Unix(0, ns.Load()).UTC() }, func(at time.Time) { ns.Store(at.UnixNano()) }
}

// newQualityManager builds a manager with one history-enabled worker/point so
// the merge and stale rules are exercised through the real publish path.
func newQualityManager(t *testing.T, now func() time.Time) (*Manager, *qualityRecorder) {
	t.Helper()
	m := newManager(now)
	t.Cleanup(m.Close)
	sink := &qualityRecorder{}
	if err := m.AttachHistory(sink); err != nil {
		t.Fatal(err)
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
	m.mu.Unlock()
	return m, sink
}

func TestMergeQualityWorstWins(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want string
	}{
		{"no verdicts is good", nil, qualityGood},
		{"good and good", []string{qualityGood, qualityGood}, qualityGood},
		{"empty is good", []string{"", qualityGood}, qualityGood},
		{"case and spaces normalized", []string{" Good ", "UNCERTAIN"}, qualityUncertain},
		{"uncertain over good", []string{qualityGood, qualityUncertain}, qualityUncertain},
		{"bad not promoted by uncertain", []string{qualityBad, qualityUncertain}, qualityBad},
		{"bad over good", []string{qualityGood, qualityBad}, qualityBad},
		{"stale over bad", []string{qualityBad, qualityStale}, qualityStale},
		{"unknown over stale", []string{qualityStale, qualityUnknown}, qualityUnknown},
		{"unrecognized status is unknown", []string{qualityGood, "driver_timeout"}, qualityUnknown},
	}
	for _, tc := range cases {
		if got := mergeQuality(tc.in...); got != tc.want {
			t.Fatalf("%s: mergeQuality(%v) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
	for quality, holds := range map[string]bool{
		qualityGood:      true,
		qualityUncertain: true,
		qualityBad:       false,
		qualityStale:     false,
		qualityUnknown:   false,
	} {
		if got := qualityHoldsValue(quality); got != holds {
			t.Fatalf("qualityHoldsValue(%q) = %v, want %v", quality, got, holds)
		}
	}
}

// TestPublishConversionQualityMatrix is the long-term regression for F-01: the
// source status and the conversion/limit verdict merge worst-wins, and any
// non-displayable verdict publishes nil while preserving raw quality and the
// last good time. Every case also checks the history projection agrees with the
// live value.
func TestPublishConversionQualityMatrix(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, _ := testClock(base)
	m, sink := newQualityManager(t, now)
	// Seed a good sample so every failure case has a lastGoodTime to preserve.
	m.publishConverted(config{ID: "c", Protocol: "opcua"}, 1, point{ID: "p", Type: "float64"}, modbus.Sample{Value: 5.0, Received: base, Quality: qualityGood}, nil)
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityGood || v.LastGoodTime == nil {
		t.Fatalf("seed sample: %+v", v)
	}

	cases := []struct {
		name          string
		sourceQuality string
		sourceRaw     string
		value         any
		limits        string
		wantQuality   string
		wantValue     any
		wantRaw       string
	}{
		{"good normal", qualityGood, "", 5.0, "", qualityGood, 5.0, ""},
		{"good out of limits", qualityGood, "", 42.0, `{"max":10}`, qualityUncertain, 42.0, "out_of_limits"},
		{"good conversion error", qualityGood, "", math.NaN(), "", qualityBad, nil, "non_finite_value"},
		{"uncertain normal", qualityUncertain, "", 7.0, "", qualityUncertain, 7.0, ""},
		{"uncertain out of limits", qualityUncertain, "", 42.0, `{"max":10}`, qualityUncertain, 42.0, "out_of_limits"},
		{"uncertain conversion error", qualityUncertain, "", math.NaN(), "", qualityBad, nil, "non_finite_value"},
		{"bad carries value", qualityBad, "Bad", 42.0, "", qualityBad, nil, "Bad"},
		{"bad not promoted by out of limits", qualityBad, "Bad", 42.0, `{"max":10}`, qualityBad, nil, "Bad"},
		{"bad conversion error", qualityBad, "Bad", math.NaN(), "", qualityBad, nil, "non_finite_value"},
		{"unrecognized status", "driver_timeout", "driver_timeout", 5.0, "", qualityUnknown, nil, "driver_timeout"},
	}
	for _, tc := range cases {
		p := point{ID: "p", Type: "float64", Limits: tc.limits}
		sample := modbus.Sample{Value: tc.value, Received: base, Quality: tc.sourceQuality, RawQuality: tc.sourceRaw}
		m.publishConverted(config{ID: "c", Protocol: "opcua"}, 1, p, sample, nil)

		v := m.Latest([]string{"p"})[0]
		if v.Quality != tc.wantQuality {
			t.Fatalf("%s: quality = %q, want %q (%+v)", tc.name, v.Quality, tc.wantQuality, v)
		}
		if !reflect.DeepEqual(v.Value, tc.wantValue) {
			t.Fatalf("%s: value = %#v, want %#v", tc.name, v.Value, tc.wantValue)
		}
		if tc.wantRaw != "" && !strings.Contains(v.RawQuality, tc.wantRaw) {
			t.Fatalf("%s: raw quality = %q, want containing %q", tc.name, v.RawQuality, tc.wantRaw)
		}
		if v.LastGoodTime == nil {
			t.Fatalf("%s: last good time was dropped", tc.name)
		}
		event, ok := sink.last()
		if !ok {
			t.Fatalf("%s: no history event", tc.name)
		}
		if event.Quality != v.Quality || !reflect.DeepEqual(event.Value, v.Value) {
			t.Fatalf("%s: history = %+v differs from latest %+v", tc.name, event, v)
		}
		if !qualityHoldsValue(v.Quality) && event.Value != nil {
			t.Fatalf("%s: history kept a value for non-displayable quality %q", tc.name, v.Quality)
		}
	}

	// A subsequent good sample recovers and refreshes the last good time.
	recovered := base.Add(time.Second)
	m.publishConverted(config{ID: "c", Protocol: "opcua"}, 1, point{ID: "p", Type: "float64"}, modbus.Sample{Value: 9.0, Received: recovered, Quality: qualityGood}, nil)
	v := m.Latest([]string{"p"})[0]
	if v.Quality != qualityGood || v.Value != 9.0 || v.LastGoodTime == nil || !v.LastGoodTime.Equal(recovered) {
		t.Fatalf("recovery sample: %+v", v)
	}
	if event, _ := sink.last(); event.Quality != qualityGood || !reflect.DeepEqual(event.Value, 9.0) {
		t.Fatalf("recovery history: %+v", event)
	}
}

// TestSubscriptionMergeNeverPromotesBad covers the F-01 subscription path: an
// OPC UA Bad status that still decodes must remain bad with a nil value even
// when the conversion succeeds or the value is out of limits.
func TestSubscriptionMergeNeverPromotesBad(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, _ := testClock(base)
	m, sink := newQualityManager(t, now)
	p := point{ID: "p", Type: "float32", Limits: `{"max":10}`}

	poisoned := opcua.SubscriptionSample{Sample: opcua.Sample{Value: float32(42), ValueType: "float32", Quality: qualityBad, RawQuality: "Bad"}}
	sample, quality, err := opcSubscriptionSample(poisoned, p)
	if err != nil || quality != qualityBad {
		t.Fatalf("bad status promoted: %q %v", quality, err)
	}
	m.publish("c", 1, "p", "opcua", sample, quality, nil)
	v := m.Latest([]string{"p"})[0]
	if v.Quality != qualityBad || v.Value != nil || !strings.Contains(v.RawQuality, "Bad") {
		t.Fatalf("bad subscription sample: %+v", v)
	}
	if event, _ := sink.last(); event.Quality != qualityBad || event.Value != nil {
		t.Fatalf("bad subscription history: %+v", event)
	}

	// A Good status with an out-of-limits value stays uncertain and keeps its value.
	outOfRange := opcua.SubscriptionSample{Sample: opcua.Sample{Value: float32(42), ValueType: "float32", Quality: qualityGood}}
	sample, quality, err = opcSubscriptionSample(outOfRange, p)
	if err != nil || quality != qualityUncertain || sample.Value != float32(42) {
		t.Fatalf("out-of-limits status: %q %v %#v", quality, err, sample.Value)
	}
	m.publish("c", 1, "p", "opcua", sample, quality, nil)
	v = m.Latest([]string{"p"})[0]
	if v.Quality != qualityUncertain || v.Value != float32(42) {
		t.Fatalf("uncertain subscription sample: %+v", v)
	}
	if event, _ := sink.last(); event.Quality != qualityUncertain || !reflect.DeepEqual(event.Value, float32(42)) {
		t.Fatalf("uncertain subscription history: %+v", event)
	}

	// A conversion/type error is bad with nil even when the status is Good.
	mismatched := opcua.SubscriptionSample{Sample: opcua.Sample{Value: int32(2), ValueType: "int32", Quality: qualityGood}}
	sample, quality, err = opcSubscriptionSample(mismatched, p)
	if err == nil || quality != qualityBad {
		t.Fatalf("type mismatch: %q %v", quality, err)
	}
	m.publish("c", 1, "p", "opcua", sample, quality, err)
	if v = m.Latest([]string{"p"})[0]; v.Quality != qualityBad || v.Value != nil {
		t.Fatalf("conversion error sample: %+v", v)
	}
}

// TestUncertainSilenceBecomesStale is the F-02 regression: an uncertain value
// that stops updating must expire to stale/null even though the old rule only
// applied to good, while lastGoodTime is preserved and the history transition is
// recorded once.
func TestUncertainSilenceBecomesStale(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, sink := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = time.Second
	m.mu.Unlock()

	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 5.0, Received: base}, qualityGood, nil)
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 42.0, Received: base.Add(100 * time.Millisecond)}, qualityUncertain, nil)
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityUncertain || v.Value != 42.0 {
		t.Fatalf("uncertain sample before silence: %+v", v)
	}

	setClock(base.Add(2 * time.Second))
	v := m.Latest([]string{"p"})[0]
	if v.Quality != qualityStale || v.Value != nil {
		t.Fatalf("uncertain silence was not expired: %+v", v)
	}
	if v.LastGoodTime == nil || !v.LastGoodTime.Equal(base) {
		t.Fatalf("stale sample lost lastGoodTime: %+v", v)
	}
	event, ok := sink.last()
	if !ok || event.Quality != qualityStale || event.Value != nil {
		t.Fatalf("stale history transition: %+v (%v)", event, ok)
	}
}

// TestStaleLoopExpiresUncertainWithoutRead proves the background loop (not just
// Latest) applies the stale verdict to a silently quiet uncertain sample.
func TestStaleLoopExpiresUncertainWithoutRead(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, sink := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = time.Second
	m.mu.Unlock()
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 42.0, Received: base}, qualityUncertain, nil)

	setClock(base.Add(2 * time.Second))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sink.hasQuality(qualityStale) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sink.hasQuality(qualityStale) {
		t.Fatalf("background loop never expired the uncertain sample: %d events", sink.count())
	}
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityStale || v.Value != nil {
		t.Fatalf("latest after background expiry: %+v", v)
	}
}

// TestDisabledStaleThresholdNeverStales covers the explicitly disabled threshold:
// no quality may be rewritten as stale and the value must stay available.
func TestDisabledStaleThresholdNeverStales(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, sink := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = 0
	m.mu.Unlock()
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 42.0, Received: base}, qualityUncertain, nil)

	setClock(base.Add(time.Hour))
	time.Sleep(350 * time.Millisecond) // at least one background pass
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityUncertain || v.Value != 42.0 {
		t.Fatalf("disabled threshold expired the sample: %+v", v)
	}
	if sink.hasQuality(qualityStale) {
		t.Fatalf("disabled threshold recorded a stale transition: %d events", sink.count())
	}
}

// TestStaleDoesNotRewriteBadQuality keeps bad/unknown authoritative: only
// displayable qualities are eligible for the stale transition.
func TestStaleDoesNotRewriteBadQuality(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, sink := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = time.Second
	m.mu.Unlock()
	m.publish("c", 1, "p", "mqtt", modbus.Sample{}, "", errors.New("read failed"))
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityBad || v.Value != nil {
		t.Fatalf("bad sample: %+v", v)
	}

	setClock(base.Add(2 * time.Second))
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityBad || v.Value != nil {
		t.Fatalf("bad quality rewritten by stale: %+v", v)
	}
	if sink.hasQuality(qualityStale) {
		t.Fatalf("bad sample produced a stale transition: %d events", sink.count())
	}
}

// TestFreshSampleRecoversFromStale covers recovery after the stale verdict: a
// newly received displayable sample wins again and refreshes lastGoodTime.
func TestFreshSampleRecoversFromStale(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, _ := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = time.Second
	m.mu.Unlock()
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 5.0, Received: base}, qualityGood, nil)
	setClock(base.Add(2 * time.Second))
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityStale || v.Value != nil {
		t.Fatalf("sample did not expire: %+v", v)
	}
	recovered := base.Add(2 * time.Second)
	m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 7.0, Received: recovered}, qualityGood, nil)
	v := m.Latest([]string{"p"})[0]
	if v.Quality != qualityGood || v.Value != 7.0 || v.LastGoodTime == nil || !v.LastGoodTime.Equal(recovered) {
		t.Fatalf("recovery after stale: %+v", v)
	}
}
