package collector

import (
	"errors"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
	"mini-scada/drivers/opcua"
)

// These deterministic tests pin the D01 freshness contract without a network:
// a healthy OPC UA change subscription is kept fresh by successful read-only
// node verifications (an internal anchor only), never by rewriting the cached
// sample's source or receive timestamp.

func subscriptionTestPoint() point {
	return point{ID: "p", Type: "float64", Scale: "1", Offset: "0"}
}

func subscriptionVerifySample(value any, valueType string, received time.Time) opcua.Sample {
	return opcua.Sample{Value: value, ValueType: valueType, Received: received, Quality: qualityGood}
}

func TestSubscriptionVerificationKeepsConstantValueGood(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, sink := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = subscriptionStaleThreshold(time.Second)
	m.mu.Unlock()
	p := subscriptionTestPoint()

	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 42.5, Received: base}, qualityGood, nil)
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityGood || v.Value != 42.5 || !v.ReceivedTime.Equal(base) {
		t.Fatalf("initial good sample: %+v", v)
	}
	// Two successful read-only verifications of the unchanged value.
	for i := 1; i <= 2; i++ {
		setClock(base.Add(time.Duration(i) * time.Second))
		m.verifySubscriptionPoint("c", 1, p, opcua.VerificationResult{Index: 0, Sample: subscriptionVerifySample(42.5, "float64", base.Add(time.Duration(i)*time.Second))})
	}

	// 3.5s after the real sample but only 1.5s after the last verification: the
	// cache must stay good and the verification must not have rewritten any
	// sample timestamp.
	setClock(base.Add(3500 * time.Millisecond))
	v := m.Latest([]string{"p"})[0]
	if v.Quality != qualityGood || v.Value != 42.5 {
		t.Fatalf("verification did not keep the constant value good: %+v", v)
	}
	if !v.ReceivedTime.Equal(base) {
		t.Fatalf("verification rewrote the receive time: %+v", v)
	}
	if v.LastGoodTime == nil || !v.LastGoodTime.Equal(base) {
		t.Fatalf("verification rewrote lastGoodTime: %+v", v)
	}
	if v.ConnectionState != "connected" {
		t.Fatalf("successful verification did not report connected: %+v", v)
	}
	if got := sink.count(); got != 1 {
		t.Fatalf("unchanged verification created %d history events, want 1", got)
	}

	// Without further verification the old window applies again: 4s after the
	// last verification the value expires, which is the actual link-dead signal.
	setClock(base.Add(6 * time.Second))
	v = m.Latest([]string{"p"})[0]
	if v.Quality != qualityStale || v.Value != nil {
		t.Fatalf("silent subscription after verification gap did not expire: %+v", v)
	}
	if v.LastGoodTime == nil || !v.LastGoodTime.Equal(base) {
		t.Fatalf("stale sample lost lastGoodTime: %+v", v)
	}
}

func TestSubscriptionVerificationFailureMarksBadThenRecovers(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, sink := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = subscriptionStaleThreshold(time.Second)
	m.mu.Unlock()
	p := subscriptionTestPoint()
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 42.5, Received: base}, qualityGood, nil)

	// A node-level read failure of one point is authoritative bad data, not a
	// link failure: the connection itself stays connected.
	setClock(base.Add(time.Second))
	m.verifySubscriptionPoint("c", 1, p, opcua.VerificationResult{Index: 0,
		Sample: opcua.Sample{Received: base.Add(time.Second), RawQuality: "BadNodeIdUnknown", Quality: qualityBad},
		Err:    errors.New("node read failed"),
	})
	v := m.Latest([]string{"p"})[0]
	if v.Quality != qualityBad || v.Value != nil {
		t.Fatalf("failed verification did not mark bad: %+v", v)
	}
	if v.RawQuality == "" {
		t.Fatalf("failed verification lost its raw reason: %+v", v)
	}
	if state, _ := m.State("c"); state != "connected" {
		t.Fatalf("node-level verification failure flattened the link state: %q", state)
	}
	if event, ok := sink.last(); !ok || event.Quality != qualityBad || event.Value != nil {
		t.Fatalf("failed verification history: %+v (%v)", event, ok)
	}

	// The next successful read recovers a real snapshot (new receive time) with
	// the unchanged device value.
	recoveredAt := base.Add(2 * time.Second)
	setClock(recoveredAt)
	m.verifySubscriptionPoint("c", 1, p, opcua.VerificationResult{Index: 0, Sample: subscriptionVerifySample(42.5, "float64", recoveredAt)})
	v = m.Latest([]string{"p"})[0]
	if v.Quality != qualityGood || v.Value != 42.5 {
		t.Fatalf("verification recovery: %+v", v)
	}
	if !v.ReceivedTime.Equal(recoveredAt) || v.LastGoodTime == nil || !v.LastGoodTime.Equal(recoveredAt) {
		t.Fatalf("recovery did not publish a real snapshot: %+v", v)
	}
	if event, ok := sink.last(); !ok || event.Quality != qualityGood || event.Value != 42.5 {
		t.Fatalf("recovery history: %+v (%v)", event, ok)
	}
}

func TestSubscriptionVerificationPublishesChangedValueAsSnapshot(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, sink := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = subscriptionStaleThreshold(time.Second)
	m.mu.Unlock()
	p := subscriptionTestPoint()
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 42.5, Received: base}, qualityGood, nil)

	// A missed DataChange notification is caught up by the verification read.
	changedAt := base.Add(time.Second)
	setClock(changedAt)
	m.verifySubscriptionPoint("c", 1, p, opcua.VerificationResult{Index: 0, Sample: subscriptionVerifySample(43.5, "float64", changedAt)})
	v := m.Latest([]string{"p"})[0]
	if v.Quality != qualityGood || v.Value != 43.5 || !v.ReceivedTime.Equal(changedAt) {
		t.Fatalf("verification did not publish the changed value: %+v", v)
	}
	if event, ok := sink.last(); !ok || event.Quality != qualityGood || event.Value != 43.5 {
		t.Fatalf("changed value history: %+v (%v)", event, ok)
	}
}

func TestSubscriptionVerificationIgnoresOldGeneration(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	now, setClock := testClock(base)
	m, _ := newQualityManager(t, now)
	m.mu.Lock()
	m.staleAfter["p"] = subscriptionStaleThreshold(time.Second)
	// A configuration change replaced the worker: generation 2 is current.
	m.workers["c"] = worker{generation: 2, cancel: func() {}, sequence: map[string]uint64{}, historyTypes: map[string]string{"p": "float64"}, historyModes: map[string]string{"p": "all"}}
	m.mu.Unlock()
	p := subscriptionTestPoint()
	m.publish("c", 2, "p", "opcua", modbus.Sample{Value: 42.5, Received: base}, qualityGood, nil)

	// A late verification of the retired generation must not refresh the anchor.
	setClock(base.Add(time.Second))
	m.verifySubscriptionPoint("c", 1, p, opcua.VerificationResult{Index: 0, Sample: subscriptionVerifySample(42.5, "float64", base.Add(time.Second))})
	m.mu.Lock()
	_, anchored := m.subscriptionVerified["p"]
	m.mu.Unlock()
	if anchored {
		t.Fatal("old generation verification refreshed the freshness anchor")
	}
	setClock(base.Add(4 * time.Second))
	if v := m.Latest([]string{"p"})[0]; v.Quality != qualityStale {
		t.Fatalf("old generation verification kept the new generation fresh: %+v", v)
	}
}
