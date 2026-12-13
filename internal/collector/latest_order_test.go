package collector

import (
	"reflect"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
)

// latestOrderBase is the fixed clock origin for the ordering tests. It is far
// from the wall clock on purpose: every ordering/stale decision must come from
// the injected clock, so a test that accidentally uses time.Now fails
// deterministically instead of flaking.
var latestOrderBase = time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)

func latestOrderSource(t time.Time) *time.Time {
	src := t.UTC()
	return &src
}

// latestOrderSample builds a directly constructed live-cache sample: a zero
// source time means the driver supplied none, so ordering must fall back to the
// receive time for it.
func latestOrderSample(id, quality string, value any, source, received time.Time) Sample {
	s := Sample{PointID: id, Quality: quality, Value: value, ReceivedTime: received.UTC(), Source: "opcua"}
	if !source.IsZero() {
		s.SourceTime = latestOrderSource(source)
	}
	return s
}

// newLatestOrderManager returns a manager with one connected worker/point and a
// controlled clock so ordering and stale transitions are deterministic.
func newLatestOrderManager(t *testing.T, now func() time.Time, staleAfter time.Duration) *Manager {
	t.Helper()
	m := NewWithClock(now)
	t.Cleanup(m.Close)
	m.mu.Lock()
	m.workers["c"] = worker{generation: 1, cancel: func() {}, sequence: map[string]uint64{}}
	m.pointConnection["p"] = "c"
	if staleAfter != 0 {
		m.staleAfter["p"] = staleAfter
	}
	m.mu.Unlock()
	return m
}

// applyLatestOrder feeds one constructed sample through the same live-cache rule
// publish uses (sanitize, then order) and reports whether it became the value.
func applyLatestOrder(m *Manager, v Sample) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	sanitizeSample(&v)
	accepted := m.applyLatestLocked(v.PointID, v)
	if accepted {
		m.latest[v.PointID] = v
	}
	return accepted
}

func latestOrderLatest(t *testing.T, m *Manager) Sample {
	t.Helper()
	return m.Latest([]string{"p"})[0]
}

// TestLatestOrderingQualityMatrix is the F1 regression for the live-cache rule:
// ordering is decided by sample time alone, so a newer verdict of any quality
// replaces an older one and an older verdict of any quality never overwrites a
// newer value. The two clocks are never mixed: when both samples carry a device
// source time it decides, otherwise the shared receive time decides.
func TestLatestOrderingQualityMatrix(t *testing.T) {
	base := latestOrderBase
	T1, T2, T3 := base.Add(time.Second), base.Add(2*time.Second), base.Add(3*time.Second)
	R1, R2, R3 := base.Add(time.Second), base.Add(2*time.Second), base.Add(3*time.Second)
	zero := time.Time{}
	cases := []struct {
		name       string
		seed       Sample
		next       Sample
		accepted   bool
		quality    string
		value      any
		outOfOrder uint64
	}{
		{
			name: "older good keeps newer good", seed: latestOrderSample("p", qualityGood, 2.0, T2, R2),
			next: latestOrderSample("p", qualityGood, 1.0, T1, R3), accepted: false,
			quality: qualityGood, value: 2.0, outOfOrder: 1,
		},
		{
			name: "older bad never hides newer good", seed: latestOrderSample("p", qualityGood, 2.0, T2, R2),
			next: latestOrderSample("p", qualityBad, 3.0, T1, R3), accepted: false,
			quality: qualityGood, value: 2.0, outOfOrder: 1,
		},
		{
			name: "older good never revives newer bad", seed: latestOrderSample("p", qualityBad, nil, T2, R2),
			next: latestOrderSample("p", qualityGood, 1.0, T1, R3), accepted: false,
			quality: qualityBad, value: nil, outOfOrder: 1,
		},
		{
			name: "newer bad replaces older good", seed: latestOrderSample("p", qualityGood, 2.0, T1, R1),
			next: latestOrderSample("p", qualityBad, 3.0, T2, R2), accepted: true,
			quality: qualityBad, value: nil, outOfOrder: 0,
		},
		{
			name: "newer uncertain replaces older good", seed: latestOrderSample("p", qualityGood, 2.0, T1, R1),
			next: latestOrderSample("p", qualityUncertain, 3.0, T2, R2), accepted: true,
			quality: qualityUncertain, value: 3.0, outOfOrder: 0,
		},
		{
			name: "older uncertain never hides newer good", seed: latestOrderSample("p", qualityGood, 2.0, T2, R2),
			next: latestOrderSample("p", qualityUncertain, 3.0, T1, R3), accepted: false,
			quality: qualityGood, value: 2.0, outOfOrder: 1,
		},
		{
			name: "newer good replaces older uncertain", seed: latestOrderSample("p", qualityUncertain, 2.0, T1, R1),
			next: latestOrderSample("p", qualityGood, 3.0, T2, R2), accepted: true,
			quality: qualityGood, value: 3.0, outOfOrder: 0,
		},
		{
			name: "older good never replaces newer uncertain", seed: latestOrderSample("p", qualityUncertain, 2.0, T2, R2),
			next: latestOrderSample("p", qualityGood, 1.0, T1, R3), accepted: false,
			quality: qualityUncertain, value: 2.0, outOfOrder: 1,
		},
		{
			name: "equal source time later receipt refreshes", seed: latestOrderSample("p", qualityGood, 2.0, T2, R2),
			next: latestOrderSample("p", qualityGood, 3.0, T2, R3), accepted: true,
			quality: qualityGood, value: 3.0, outOfOrder: 0,
		},
		{
			name: "equal source time earlier receipt is late", seed: latestOrderSample("p", qualityGood, 2.0, T2, R3),
			next: latestOrderSample("p", qualityGood, 1.0, T2, R2), accepted: false,
			quality: qualityGood, value: 2.0, outOfOrder: 1,
		},
		{
			name: "no source time orders by receive time", seed: latestOrderSample("p", qualityGood, 2.0, zero, R2),
			next: latestOrderSample("p", qualityGood, 1.0, zero, R1), accepted: false,
			quality: qualityGood, value: 2.0, outOfOrder: 1,
		},
		{
			name: "no source time newer receipt updates", seed: latestOrderSample("p", qualityGood, 2.0, zero, R1),
			next: latestOrderSample("p", qualityGood, 3.0, zero, R2), accepted: true,
			quality: qualityGood, value: 3.0, outOfOrder: 0,
		},
		{
			name: "no source time equal receipt refreshes", seed: latestOrderSample("p", qualityGood, 2.0, zero, R2),
			next: latestOrderSample("p", qualityGood, 3.0, zero, R2), accepted: true,
			quality: qualityGood, value: 3.0, outOfOrder: 0,
		},
		{
			// A failed read has no source time, so it is ordered by receipt: the
			// fresh failure must replace the value even though the cache carries a
			// device timestamp.
			name: "fresh failure without source time orders by receipt", seed: latestOrderSample("p", qualityGood, 2.0, T2, R2),
			next: latestOrderSample("p", qualityBad, 3.0, zero, R3), accepted: true,
			quality: qualityBad, value: nil, outOfOrder: 0,
		},
		{
			// Mixed clock domains fall back to the shared receive clock, never to a
			// raw source-vs-receive comparison.
			name: "receive-time sample earlier than cache receipt is late", seed: latestOrderSample("p", qualityGood, 2.0, T3, R2),
			next: latestOrderSample("p", qualityGood, 1.0, zero, R1), accepted: false,
			quality: qualityGood, value: 2.0, outOfOrder: 1,
		},
		{
			// Recovery after a failed read: the device clock sits far behind the
			// host clock, but the later-received good sample must not be blocked by
			// the failure's receive timestamp.
			name: "recovery good without shared source clock wins by receipt", seed: latestOrderSample("p", qualityBad, nil, zero, R2),
			next: latestOrderSample("p", qualityGood, 5.0, base.Add(-time.Hour), R3), accepted: true,
			quality: qualityGood, value: 5.0, outOfOrder: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := func() time.Time { return base.Add(5 * time.Second) }
			m := newLatestOrderManager(t, now, time.Hour)
			if !applyLatestOrder(m, tc.seed) {
				t.Fatalf("seed sample was rejected on an empty cache: %+v", tc.seed)
			}
			if got := applyLatestOrder(m, tc.next); got != tc.accepted {
				t.Fatalf("accepted = %v, want %v (cache %+v, next %+v)", got, tc.accepted, tc.seed, tc.next)
			}
			v := latestOrderLatest(t, m)
			if v.Quality != tc.quality || !reflect.DeepEqual(v.Value, tc.value) {
				t.Fatalf("live cache = %+v, want quality %q value %#v", v, tc.quality, tc.value)
			}
			if _, outOfOrder := m.Diagnostics(); outOfOrder != tc.outOfOrder {
				t.Fatalf("out-of-order diagnostic = %d, want %d", outOfOrder, tc.outOfOrder)
			}
		})
	}
}

// TestLatestOrderingExpiredCacheAcceptsLateSample covers the one exception to
// strict ordering: a cache that outlived its stale window holds no current value
// and may be rebuilt by a late sample. While the cache is fresh the same sample
// stays rejected.
func TestLatestOrderingExpiredCacheAcceptsLateSample(t *testing.T) {
	base := latestOrderBase
	now, setClock := testClock(base)
	m := newLatestOrderManager(t, now, 2*time.Second)
	if !applyLatestOrder(m, latestOrderSample("p", qualityGood, 2.0, base, base)) {
		t.Fatal("seed sample rejected")
	}

	// Fresh cache: a late (older source time) sample must not rebuild it.
	setClock(base.Add(time.Second))
	late := latestOrderSample("p", qualityGood, 1.0, base.Add(-10*time.Second), base.Add(time.Second))
	if applyLatestOrder(m, late) {
		t.Fatal("late sample rebuilt a fresh cache")
	}
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 2.0 {
		t.Fatalf("fresh cache was overwritten: %+v", v)
	}

	// Expired cache by time: the late sample rebuilds it and becomes the new
	// ordering baseline, so subsequent source times are compared against it.
	setClock(base.Add(3 * time.Second))
	rebuild := latestOrderSample("p", qualityGood, 3.0, base.Add(-9*time.Second), base.Add(3*time.Second))
	if !applyLatestOrder(m, rebuild) {
		t.Fatal("late sample did not rebuild an expired cache")
	}
	if !applyLatestOrder(m, latestOrderSample("p", qualityGood, 4.0, base.Add(-8*time.Second), base.Add(4*time.Second))) {
		t.Fatal("sample newer than the rebuilt baseline was rejected")
	}
	if applyLatestOrder(m, latestOrderSample("p", qualityGood, 5.0, base.Add(-20*time.Second), base.Add(4*time.Second))) {
		t.Fatal("sample older than the rebuilt baseline overwrote the cache")
	}
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 4.0 {
		t.Fatalf("rebuilt cache = %+v, want good 4", v)
	}
	// Two ordering violations were observed (one rejected, one rebuilding) plus
	// the final rejected sample.
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 3 {
		t.Fatalf("out-of-order diagnostic = %d, want 3", outOfOrder)
	}
}

// TestLatestOrderingStaleVerdictRebuildsWithoutAge covers the quality-stale
// escape: the stale rule rewrites the receive time to the expiry instant, so the
// age check alone would keep the late sample out. An already stale entry holds
// no value and must still be rebuildable.
func TestLatestOrderingStaleVerdictRebuildsWithoutAge(t *testing.T) {
	base := latestOrderBase
	now, setClock := testClock(base)
	m := newLatestOrderManager(t, now, 2*time.Second)
	if !applyLatestOrder(m, latestOrderSample("p", qualityGood, 2.0, base, base)) {
		t.Fatal("seed sample rejected")
	}
	setClock(base.Add(3 * time.Second))
	if v := latestOrderLatest(t, m); v.Quality != qualityStale || v.Value != nil {
		t.Fatalf("cache did not expire: %+v", v)
	}
	// The stale entry's receive time is now the expiry instant, but its source
	// time is old, so this late sample is still older by sample time.
	late := latestOrderSample("p", qualityGood, 3.0, base.Add(-time.Minute), base.Add(3*time.Second))
	if !applyLatestOrder(m, late) {
		t.Fatal("stale cache did not accept a rebuilding sample")
	}
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 3.0 {
		t.Fatalf("stale cache rebuild = %+v, want good 3", v)
	}
}

// TestDeviceClockRollbackDoesNotFreezeLatest is the device-clock regression test:
// the device source clock steps backwards while receipts keep moving forward, so
// source-time ordering rejects the regressed samples and the live value is
// briefly frozen - but the stale window bounds the freeze and the next late
// sample rebuilds the cache, after which the regressed clock orders normally
// again. This is the documented policy that avoids a permanent freeze.
func TestDeviceClockRollbackDoesNotFreezeLatest(t *testing.T) {
	base := latestOrderBase
	now, setClock := testClock(base)
	m := newPublishManagerWithClock(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = 2 * time.Second
	m.mu.Unlock()

	publishGood := func(value float64, source, received time.Time) {
		t.Helper()
		m.publish("c", 1, "p", "opcua", modbus.Sample{Value: value, Received: received, SourceTime: source}, qualityGood, nil)
	}

	publishGood(1.0, base, base)
	setClock(base.Add(time.Second))
	publishGood(2.0, base.Add(time.Second), base.Add(time.Second))
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 2.0 {
		t.Fatalf("baseline sample: %+v", v)
	}

	// The device clock steps 30s backwards: both regressed samples are older by
	// source time and must not replace the cached newer value.
	setClock(base.Add(2 * time.Second))
	publishGood(3.0, base.Add(-30*time.Second), base.Add(2*time.Second))
	publishGood(3.1, base.Add(-29*time.Second), base.Add(2*time.Second))
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 2.0 {
		t.Fatalf("regressed source time overwrote the newer value: %+v", v)
	}
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 2 {
		t.Fatalf("out-of-order diagnostic = %d, want 2", outOfOrder)
	}

	// Silence past the stale window expires the cache; the next regressed sample
	// rebuilds it instead of freezing forever.
	setClock(base.Add(4 * time.Second))
	if v := latestOrderLatest(t, m); v.Quality != qualityStale || v.Value != nil {
		t.Fatalf("cache did not expire before rollback recovery: %+v", v)
	}
	publishGood(4.0, base.Add(-28*time.Second), base.Add(4*time.Second))
	v := latestOrderLatest(t, m)
	if v.Quality != qualityGood || v.Value != 4.0 {
		t.Fatalf("regressed sample did not rebuild the expired cache: %+v", v)
	}
	if v.SourceTime == nil || !v.SourceTime.Equal(base.Add(-28*time.Second)) {
		t.Fatalf("rebuilt cache source time = %v", v.SourceTime)
	}

	// The regressed device clock now orders normally again.
	setClock(base.Add(5 * time.Second))
	publishGood(5.0, base.Add(-27*time.Second), base.Add(5*time.Second))
	if v = latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 5.0 {
		t.Fatalf("regressed clock did not resume updating: %+v", v)
	}
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 3 {
		t.Fatalf("out-of-order diagnostic = %d, want 3", outOfOrder)
	}
}

// TestLatestOrderingDisabledSilenceUsesBoundedWindow proves the anti-freeze rule
// for points that disable the stale verdict (staleAfter<=0): a late sample is
// still rejected while the fallback ordering window is fresh, and the bounded
// window then lets it rebuild, so a device clock rollback cannot freeze the live
// value permanently.
func TestLatestOrderingDisabledSilenceUsesBoundedWindow(t *testing.T) {
	base := latestOrderBase
	now, setClock := testClock(base)
	m := newLatestOrderManager(t, now, 0) // stale verdict disabled
	if !applyLatestOrder(m, latestOrderSample("p", qualityGood, 2.0, base, base)) {
		t.Fatal("seed sample rejected")
	}

	setClock(base.Add(time.Second))
	late := latestOrderSample("p", qualityGood, 1.0, base.Add(-time.Minute), base.Add(time.Second))
	if applyLatestOrder(m, late) {
		t.Fatal("late sample rebuilt a fresh cache with the stale verdict disabled")
	}
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 2.0 {
		t.Fatalf("disabled threshold expired the cache: %+v", v)
	}

	// The disabled stale verdict must not disable the bounded ordering escape.
	setClock(base.Add(orderingRebuildWindow + time.Second))
	if !applyLatestOrder(m, latestOrderSample("p", qualityGood, 3.0, base.Add(-59*time.Second), base.Add(orderingRebuildWindow+time.Second))) {
		t.Fatal("bounded ordering window did not rebuild the cache")
	}
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 3.0 {
		t.Fatalf("bounded rebuild = %+v, want good 3", v)
	}
}

// TestPublishOrderingKeepsNewerValueAndArchivesLateSample covers the publish path
// end to end: a late bad verdict must not hide a newer good value, a newer bad
// verdict must replace it, a late good must not revive it, and the rejected
// sample is still archived for auditing.
func TestPublishOrderingKeepsNewerValueAndArchivesLateSample(t *testing.T) {
	base := latestOrderBase
	now, _ := testClock(base)
	m, sink := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = time.Hour
	m.mu.Unlock()

	publish := func(value float64, source, received time.Time, quality, driverQuality string) {
		t.Helper()
		m.publish("c", 1, "p", "opcua", modbus.Sample{Value: value, Received: received, SourceTime: source.UTC(), Quality: driverQuality}, quality, nil)
	}

	publish(2.0, base.Add(2*time.Second), base.Add(2*time.Second), qualityGood, qualityGood)
	if v := latestOrderLatest(t, m); v.Value != 2.0 || v.Quality != qualityGood {
		t.Fatalf("newer good: %+v", v)
	}

	// Older bad verdict arrives late: never hides the newer good value.
	publish(3.0, base.Add(time.Second), base.Add(3*time.Second), "", qualityBad)
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 2.0 {
		t.Fatalf("late bad verdict hid the newer value: %+v", v)
	}
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 1 {
		t.Fatalf("out-of-order diagnostic = %d, want 1", outOfOrder)
	}
	if event, ok := sink.last(); !ok || event.Quality != qualityBad || event.Value != nil {
		t.Fatalf("rejected sample was not archived: %+v (%v)", event, ok)
	}

	// Newer bad verdict replaces the good value.
	publish(3.0, base.Add(4*time.Second), base.Add(4*time.Second), "", qualityBad)
	if v := latestOrderLatest(t, m); v.Quality != qualityBad || v.Value != nil {
		t.Fatalf("newer bad verdict did not replace the value: %+v", v)
	}

	// Older good cannot revive the newer bad verdict.
	publish(1.0, base.Add(3*time.Second), base.Add(5*time.Second), qualityGood, qualityGood)
	if v := latestOrderLatest(t, m); v.Quality != qualityBad || v.Value != nil {
		t.Fatalf("late good revived a newer bad verdict: %+v", v)
	}
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 2 {
		t.Fatalf("out-of-order diagnostic = %d, want 2", outOfOrder)
	}

	// Newer good recovers the live value.
	publish(4.0, base.Add(6*time.Second), base.Add(6*time.Second), qualityGood, qualityGood)
	if v := latestOrderLatest(t, m); v.Quality != qualityGood || v.Value != 4.0 {
		t.Fatalf("newer good did not recover: %+v", v)
	}
}
