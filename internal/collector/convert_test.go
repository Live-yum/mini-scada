package collector

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
)

func TestConvertScaleOffsetFloat(t *testing.T) {
	p := point{Type: "float64", Scale: "1.8", Offset: "32"}
	s, q, err := convertSample(p, modbus.Sample{Value: 100.0})
	if err != nil || q != "good" {
		t.Fatalf("%v %v", q, err)
	}
	if s.Value != 212.0 {
		t.Fatalf("value %v", s.Value)
	}
	p = point{Type: "float64", Scale: "1", Offset: "0"}
	s, q, err = convertSample(p, modbus.Sample{Value: 3.5})
	if err != nil || q != "good" || s.Value != 3.5 {
		t.Fatalf("identity: %v %v %v", s.Value, q, err)
	}
}

func TestConvertInt64ExactNoFloatTruncation(t *testing.T) {
	// 2^53+1 cannot survive a float64 round trip; scale 1 must keep it exact.
	p := point{Type: "int64", Scale: "1", Offset: "0"}
	s, q, err := convertSample(p, modbus.Sample{Value: "9007199254740993"})
	if err != nil || q != "good" {
		t.Fatalf("%v %v", q, err)
	}
	if s.Value != "9007199254740993" {
		t.Fatalf("value %v", s.Value)
	}
	// Scale 2 on 2^53+1 stays exact as well: 2^54+2.
	s, q, err = convertSample(point{Type: "int64", Scale: "2", Offset: "0"}, modbus.Sample{Value: "9007199254740993"})
	if err != nil || q != "good" {
		t.Fatalf("%v %v", q, err)
	}
	if s.Value != "18014398509481986" {
		t.Fatalf("scaled value %v", s.Value)
	}
	// Non-integral results are rejected, never truncated.
	p = point{Type: "int64", Scale: "0.5", Offset: "0"}
	if _, _, err = convertSample(p, modbus.Sample{Value: "7"}); err == nil {
		t.Fatal("non-integral conversion accepted")
	}
	// Result beyond int64 is rejected.
	p = point{Type: "int64", Scale: "2", Offset: "0"}
	if _, _, err = convertSample(p, modbus.Sample{Value: "9223372036854775807"}); err == nil {
		t.Fatal("int64 overflow accepted")
	}
}

func TestConvertInt32Range(t *testing.T) {
	p := point{Type: "int32", Scale: "2", Offset: "1"}
	s, q, err := convertSample(p, modbus.Sample{Value: int32(10)})
	if err != nil || q != "good" || s.Value != int32(21) {
		t.Fatalf("%v %v %v", s.Value, q, err)
	}
	if _, _, err = convertSample(point{Type: "int32", Scale: "1", Offset: "0"}, modbus.Sample{Value: int32(2147483647)}); err != nil {
		t.Fatalf("max int32 rejected: %v", err)
	}
	if _, _, err = convertSample(point{Type: "int32", Scale: "2", Offset: "0"}, modbus.Sample{Value: int32(2147483647)}); err == nil {
		t.Fatal("int32 overflow accepted")
	}
	if _, _, err = convertSample(point{Type: "int32", Scale: "1.5", Offset: "0"}, modbus.Sample{Value: int32(3)}); err == nil {
		t.Fatal("non-integral int32 accepted")
	}
}

func TestConvertNonFiniteRejected(t *testing.T) {
	for _, v := range []any{math.NaN(), math.Inf(1), math.Inf(-1), float32(math.NaN())} {
		if _, _, err := convertSample(point{Type: "float64"}, modbus.Sample{Value: v}); err == nil {
			t.Fatalf("non-finite %v accepted", v)
		}
	}
	s, _, err := convertSample(point{Type: "float64"}, modbus.Sample{Value: math.NaN()})
	if err == nil || s.RawQuality != "non_finite_value" {
		t.Fatalf("raw quality %q err %v", s.RawQuality, err)
	}
}

func TestConvertLimitsUncertain(t *testing.T) {
	p := point{Type: "float64", Limits: `{"min":-10,"max":10}`}
	s, q, err := convertSample(p, modbus.Sample{Value: 5.0})
	if err != nil || q != "good" {
		t.Fatalf("in range: %v %v", q, err)
	}
	s, q, err = convertSample(p, modbus.Sample{Value: 10.0})
	if err != nil || q != "good" || s.Value != 10.0 {
		t.Fatalf("boundary max: %v %v %v", s.Value, q, err)
	}
	s, q, err = convertSample(p, modbus.Sample{Value: 10.5})
	if err != nil || q != "uncertain" || s.Value != 10.5 {
		t.Fatalf("out of range must keep value as uncertain: %v %v %v", s.Value, q, err)
	}
	if !strings.Contains(s.RawQuality, "out_of_limits") {
		t.Fatalf("raw quality %q", s.RawQuality)
	}
	s, q, err = convertSample(p, modbus.Sample{Value: -10.5})
	if err != nil || q != "uncertain" || s.Value != -10.5 {
		t.Fatalf("below min: %v %v %v", s.Value, q, err)
	}
	// Open-ended bounds and decimal strings.
	p = point{Type: "float64", Limits: `{"min":"0"}`}
	if _, q, err = convertSample(p, modbus.Sample{Value: -0.1}); err != nil || q != "uncertain" {
		t.Fatalf("string bound: %v %v", q, err)
	}
	if _, _, err = convertSample(point{Type: "float64", Limits: `{"min":5,"max":1}`}, modbus.Sample{Value: 1.0}); err == nil {
		t.Fatal("inverted limits accepted")
	}
	if _, _, err = convertSample(point{Type: "float64", Limits: `{"x":1}`}, modbus.Sample{Value: 1.0}); err == nil {
		t.Fatal("unknown limits key accepted")
	}
}

func TestConvertInvertOnlyBool(t *testing.T) {
	p := point{Type: "bool", Invert: true}
	s, q, err := convertSample(p, modbus.Sample{Value: true})
	if err != nil || q != "good" || s.Value != false {
		t.Fatalf("%v %v %v", s.Value, q, err)
	}
	if _, _, err = convertSample(point{Type: "float64", Invert: true}, modbus.Sample{Value: 1.0}); err == nil {
		t.Fatal("invert accepted on non-bool")
	}
}

func TestConvertScaleNotApplicableToBoolText(t *testing.T) {
	if _, _, err := convertSample(point{Type: "bool", Scale: "2"}, modbus.Sample{Value: true}); err == nil {
		t.Fatal("scale accepted on bool")
	}
	if _, _, err := convertSample(point{Type: "text", Offset: "1"}, modbus.Sample{Value: "x"}); err == nil {
		t.Fatal("offset accepted on text")
	}
	if _, _, err := convertSample(point{Type: "text", Limits: `{"min":0}`}, modbus.Sample{Value: "x"}); err == nil {
		t.Fatal("limits accepted on text")
	}
}

func TestAnomalousTimeDetection(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if bad, _ := anomalousTime(now.Add(30*time.Second), now); bad {
		t.Fatal("small future skew flagged")
	}
	if bad, reason := anomalousTime(now.Add(2*time.Minute), now); !bad || reason != "source_time_future" {
		t.Fatalf("future not flagged: %v %q", bad, reason)
	}
	if bad, reason := anomalousTime(now.Add(-25*time.Hour), now); !bad || reason != "source_time_too_old" {
		t.Fatalf("old not flagged: %v %q", bad, reason)
	}
	if bad, _ := anomalousTime(now.Add(-time.Hour), now); bad {
		t.Fatal("normal past flagged")
	}
	if bad, _ := anomalousTime(time.Time{}, now); bad {
		t.Fatal("zero source time flagged")
	}
}

func TestStaleThreshold(t *testing.T) {
	cases := []struct {
		protocol string
		scanMS   int64
		silence  int64
		want     time.Duration
	}{
		{"modbus_tcp", 100, 60000, 3000 * time.Millisecond},
		{"modbus_tcp", 5000, 60000, 15000 * time.Millisecond},
		{"modbus_tcp", 0, 0, 3000 * time.Millisecond},
		{"simulator", 1000, 0, 3000 * time.Millisecond},
		{"mqtt", 1000, 60000, 60000 * time.Millisecond},
		{"mqtt", 1000, 5000, 5000 * time.Millisecond},
		{"mqtt", 1000, 0, 0},
	}
	for _, tc := range cases {
		if got := staleThreshold(tc.protocol, tc.scanMS, tc.silence); got != tc.want {
			t.Errorf("%s scan=%d silence=%d: got %v want %v", tc.protocol, tc.scanMS, tc.silence, got, tc.want)
		}
	}
}

func newPublishManager(t *testing.T) *Manager {
	t.Helper()
	return newPublishManagerWithClock(t, time.Now)
}

// newPublishManagerWithClock publishes into a manager whose receive clock and
// time-based quality transitions use the supplied clock, so ordering tests are
// deterministic instead of depending on the wall clock.
func newPublishManagerWithClock(t *testing.T, now func() time.Time) *Manager {
	t.Helper()
	m := NewWithClock(now)
	t.Cleanup(m.Close)
	m.mu.Lock()
	m.workers["c"] = worker{generation: 1, cancel: func() {}, sequence: map[string]uint64{}}
	m.mu.Unlock()
	return m
}

func TestBadQualityNeverFillsZero(t *testing.T) {
	m := newPublishManager(t)
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{Value: 5, Received: time.Now().UTC()}, "good", nil)
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{}, "", errBoom)
	v := m.Latest([]string{"p"})[0]
	if v.Quality != "bad" || v.Value != nil || v.RawQuality == "" {
		t.Fatalf("bad sample must null the value: %+v", v)
	}
	// A conversion failure is bad as well and must not fall back to zero.
	sample, _, err := convertSample(point{Type: "float64"}, modbus.Sample{Value: math.NaN()})
	m.publish("c", 1, "p", "simulator", sample, "", err)
	if v = m.Latest([]string{"p"})[0]; v.Quality != "bad" || v.Value != nil {
		t.Fatalf("non-finite sample: %+v", v)
	}
}

func TestOutOfOrderDoesNotOverwriteLatest(t *testing.T) {
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	m := newPublishManagerWithClock(t, func() time.Time { return base })
	src := func(offset time.Duration) time.Time {
		return base.Add(offset)
	}
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 2.0, Received: base.Add(time.Second), SourceTime: src(2 * time.Second)}, "good", nil)
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 1.0, Received: base.Add(2 * time.Second), SourceTime: src(time.Second)}, "good", nil)
	v := m.Latest([]string{"p"})[0]
	if v.Value != 2.0 {
		t.Fatalf("older source time overwrote latest: %+v", v)
	}
	if _, outOfOrder := m.Diagnostics(); outOfOrder != 1 {
		t.Fatalf("out-of-order diagnostic = %d", outOfOrder)
	}
	// Equal source time with a later receipt does update.
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 2.5, Received: base.Add(3 * time.Second), SourceTime: src(2 * time.Second)}, "good", nil)
	if v = m.Latest([]string{"p"})[0]; v.Value != 2.5 {
		t.Fatalf("equal source time update rejected: %+v", v)
	}
	// Newer source time updates again.
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 3.0, Received: base.Add(4 * time.Second), SourceTime: src(3 * time.Second)}, "good", nil)
	if v = m.Latest([]string{"p"})[0]; v.Value != 3.0 {
		t.Fatalf("newer sample rejected: %+v", v)
	}
}

func TestAnomalousTimeNotGoodAndNotOverwrite(t *testing.T) {
	m := newPublishManager(t)
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	future := base.Add(2 * time.Hour)
	// An anomalous sample never becomes the live value, even on a fresh point.
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 1.0, Received: base, SourceTime: future}, "good", nil)
	v := m.Latest([]string{"p"})[0]
	if v.Quality != "unknown" {
		t.Fatalf("anomalous sample entered latest: %+v", v)
	}
	// A normal sample becomes live; a further anomalous one cannot overwrite.
	normal := base.Add(time.Second)
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 2.0, Received: base.Add(time.Second), SourceTime: normal}, "good", nil)
	later := base.Add(3 * time.Hour)
	m.publish("c", 1, "p", "opcua", modbus.Sample{Value: 9.0, Received: base.Add(2 * time.Second), SourceTime: later}, "good", nil)
	if v = m.Latest([]string{"p"})[0]; v.Value != 2.0 || v.Quality != "good" {
		t.Fatalf("anomalous sample overwrote latest: %+v", v)
	}
	anomalies, _ := m.Diagnostics()
	if anomalies != 2 {
		t.Fatalf("anomaly diagnostics = %d", anomalies)
	}
}

func TestBadThenRecoveryUpdatesLatest(t *testing.T) {
	// A controlled clock keeps the failure and the recovery strictly ordered:
	// the recovery is received after the failed read, as in a real poll loop.
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	m := newPublishManagerWithClock(t, func() time.Time { return base.Add(time.Second) })
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{}, "", errBoom)
	m.publish("c", 1, "p", "modbus_tcp", modbus.Sample{Value: 7.0, Received: base.Add(2 * time.Second)}, "good", nil)
	v := m.Latest([]string{"p"})[0]
	if v.Quality != "good" || v.Value != 7.0 {
		t.Fatalf("recovery blocked: %+v", v)
	}
}

func TestConstantValueStaysGood(t *testing.T) {
	m := newPublishManager(t)
	m.mu.Lock()
	m.staleAfter["p"] = time.Minute
	m.mu.Unlock()
	now := time.Now().UTC()
	for i := 0; i < 3; i++ {
		m.publish("c", 1, "p", "mqtt", modbus.Sample{Value: 42.0, Received: now.Add(time.Duration(i) * time.Second)}, "good", nil)
	}
	v := m.Latest([]string{"p"})[0]
	if v.Quality != "good" || v.Value != 42.0 {
		t.Fatalf("constant subscription value judged unhealthy: %+v", v)
	}
}

var errBoom = errors.New("boom")
