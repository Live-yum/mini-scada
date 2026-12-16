package scada

import "testing"

// Isolate the cost of runtime schema projection from decoding and network I/O.
// Template objects are immutable and already decoded, identical across runs.
func BenchmarkCleanRuntimeHundredThousandObjects(b *testing.B) {
	objects := make([]any, 100_000)
	for i := range objects {
		o := map[string]any{
			"id": "e", "layerId": "l", "type": "rect",
			"transform":       []any{float64(1), float64(0), float64(0), float64(1), float64(i % 400), float64(i / 400)},
			"geometry":        map[string]any{"width": float64(4), "height": float64(3)},
			"style":           map[string]any{"fill": "#ddeeff"},
			"privateMetadata": map[string]any{"source": "not on the published wire"},
		}
		if i%10 == 0 {
			o["bindings"] = []any{map[string]any{"property": "fill", "op": "enumColor", "pointIds": []any{"11111111111111111111111111111111"}, "params": map[string]any{"trueColor": "#112233", "falseColor": "#aabbcc"}}}
		}
		objects[i] = o
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := cleanRuntime(objects).([]any)
		if len(out) != len(objects) {
			b.Fatal("lost an object")
		}
		if _, ok := out[len(out)-1].(map[string]any)["privateMetadata"]; ok {
			b.Fatal("redaction changed")
		}
	}
}
