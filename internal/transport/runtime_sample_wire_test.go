package transport

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mini-scada/internal/collector"
)

func expandCompactRuntimeSampleForTest(raw map[string]any) map[string]any {
	keys := map[string]string{"i": "pointId", "v": "value", "q": "quality", "t": "receivedTime", "s": "source",
		"c": "connectionState", "u": "sourceTime", "r": "rawQuality", "l": "lastGoodTime"}
	out := make(map[string]any, len(keys))
	for wire, expanded := range keys {
		if v, ok := raw[wire]; ok {
			out[expanded] = v
		}
	}
	if raw["g"] == true {
		out["lastGoodTime"] = raw["t"]
	}
	return out
}

func TestCompactRuntimeSamplePreservesAllWireFieldsAndLegacyMaps(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 123456789, time.UTC)
	otherOffset := now.In(time.FixedZone("offset", 3600))
	sourceTime := now.Add(-time.Minute)
	samples := []collector.Sample{
		{PointID: "a", Value: 5.25, Quality: "good", Source: "simulator", ConnectionState: "connected", ReceivedTime: now, LastGoodTime: &now},
		{PointID: "b", Value: nil, Quality: "stale", Source: "opcua", ReceivedTime: now, LastGoodTime: &otherOffset, SourceTime: &sourceTime, RawQuality: "waiting"},
		{PointID: "c", Value: "文本<>&", Quality: "uncertain", Source: "mqtt", ReceivedTime: now},
		{PointID: "d", Value: false, Quality: "good", Source: "simulator", ReceivedTime: now},
	}
	items := []streamItem{{wire: map[string]any{"pointId": "legacy", "value": nil, "quality": "unknown"}}}
	for i := range samples {
		items = append(items, streamItem{wire: &samples[i]})
	}
	var legacy, compact []any
	encode := func(input []any, output *[]any) {
		t.Helper()
		body, err := json.Marshal(input)
		if err == nil {
			err = json.Unmarshal(body, output)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	w := &runtimeSampleWire{compact: false}
	encode(w.project(items), &legacy)
	w.compact = true
	encode(w.project(items), &compact)
	if !reflect.DeepEqual(legacy[0], compact[0]) {
		t.Fatal("unknown/compatibility map changed")
	}
	for i, item := range compact[1:] {
		row, ok := item.(map[string]any)
		if !ok || row["i"] == nil {
			t.Fatalf("invalid compact row %d: %#v", i, item)
		}
		if want, got := legacy[i+1], expandCompactRuntimeSampleForTest(row); !reflect.DeepEqual(want, got) {
			t.Fatalf("row %d: %v != %v", i, got, want)
		}
	}
	if compact[1].(map[string]any)["g"] != true {
		t.Fatal("identical last-good timestamp was not folded")
	}
	if compact[2].(map[string]any)["g"] == true {
		t.Fatal("equal instants with different wire offsets were folded")
	}

	encode(w.project(items[:1]), &compact)
	if len(compact) != 1 || !reflect.DeepEqual(compact[0], legacy[0]) {
		t.Fatal("reused buffer leaked old entries")
	}
}

func TestRuntimeSampleWireEmptySnapshotUsesAnArray(t *testing.T) {
	for _, compact := range []bool{false, true} {
		w := runtimeSampleWire{compact: compact}
		raw, err := json.Marshal(w.project(nil))
		if err != nil || string(raw) != "[]" {
			t.Fatalf("empty snapshot must be an array: %s %v", raw, err)
		}
	}
}

func BenchmarkPublishedRuntimeSampleWire(b *testing.B) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 123456789, time.UTC)
	samples := make([]collector.Sample, 20_000)
	items := make([]streamItem, len(samples))
	for i := range samples {
		sample := &samples[i]
		*sample = collector.Sample{PointID: fmt.Sprintf("%032x", i), Value: 4, Quality: "good", Source: "simulator", ConnectionState: "connected", ReceivedTime: now.Add(time.Duration(i) * time.Nanosecond)}
		sample.LastGoodTime = &sample.ReceivedTime
		items[i].wire = sample
	}
	for _, test := range []struct {
		name    string
		compact bool
	}{{"objects", false}, {"compact", true}} {
		b.Run(test.name, func(b *testing.B) {
			var size int
			w := runtimeSampleWire{compact: test.compact}
			b.ReportAllocs()
			for b.Loop() {
				data, err := json.Marshal(w.project(items))
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
			}
			b.ReportMetric(float64(size), "json_bytes/frame")
		})
	}
}
