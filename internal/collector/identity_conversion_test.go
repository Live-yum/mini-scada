package collector

import (
	"math"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
)

// Spelling the identity as 1.0 / 0.0 intentionally selects the exact
// decimal path. Compare metadata and concrete types, not just printed values.
func TestIdentityConversionAgreesWithDecimalPath(t *testing.T) {
	when := time.Date(2025, 4, 5, 6, 7, 8, 123456789, time.UTC)
	compare := func(typ string, value any) {
		t.Helper()
		source := modbus.Sample{Value: value, Quality: "uncertain", RawQuality: "device_warning", Received: when, SourceTime: when.Add(-time.Millisecond)}
		reference, q, err := convertSample(point{Type: typ, Scale: "1.0", Offset: "0.0", Limits: "{}"}, source)
		if err != nil {
			t.Fatalf("reference %s(%v): %v", typ, value, err)
		}
		for _, cfg := range []point{{Type: typ}, {Type: typ, Scale: "1", Offset: "0", Limits: "{}"}} {
			got, quality, err := convertSample(cfg, source)
			if err != nil || q != quality || !reflect.DeepEqual(reference, got) {
				t.Fatalf("%s(%v) got %+v / %s / %v, want %+v / %s", typ, value, got, quality, err, reference, q)
			}
			switch x := reference.Value.(type) {
			case float64:
				if math.Float64bits(got.Value.(float64)) != math.Float64bits(x) {
					t.Fatal("float64 sign or precision changed")
				}
			case float32:
				if math.Float32bits(got.Value.(float32)) != math.Float32bits(x) {
					t.Fatal("float32 sign or precision changed")
				}
			}
		}
	}
	for _, v := range []float64{math.Copysign(0, -1), 0, 1, -1, .1, math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64} {
		compare("float64", v)
	}
	for _, v := range []float32{float32(math.Copysign(0, -1)), 0, 1, -1, .1, math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32} {
		compare("float32", v)
	}
	for _, v := range []int32{0, 1, -1, math.MinInt32, math.MaxInt32} {
		compare("int32", v)
	}
	for _, v := range []int64{0, 1, -1, math.MinInt64, math.MaxInt64, 1<<53 + 1} {
		compare("int64", v)
	}
	random := rand.New(rand.NewSource(17))
	for i := 0; i < 512; i++ {
		f := math.Float64frombits(random.Uint64())
		if !math.IsNaN(f) && !math.IsInf(f, 0) {
			compare("float64", f)
		}
		g := math.Float32frombits(random.Uint32())
		if !math.IsNaN(float64(g)) && !math.IsInf(float64(g), 0) {
			compare("float32", g)
		}
		compare("int32", int32(random.Uint32()))
		compare("int64", int64(random.Uint64()))
	}
}

func TestIdentityConversionStillValidatesSettingsAndTypes(t *testing.T) {
	for _, tc := range []struct {
		cfg    point
		value  any
		reason string
	}{
		{point{Type: "float64"}, math.NaN(), "non_finite_value"},
		{point{Type: "float32"}, float32(math.Inf(1)), "non_finite_value"},
		{point{Type: "int32", Invert: true}, int32(1), "invert_requires_bool"},
		{point{Type: "int32", Scale: "bad"}, int32(1), "invalid_scale"},
		{point{Type: "float64", Offset: "bad"}, 1.0, "invalid_offset"},
		{point{Type: "int64", Limits: "bad"}, int64(1), "invalid_limits"},
		{point{Type: "int32"}, 1.5, "conversion_not_integral"},
		{point{Type: "float32"}, math.MaxFloat64, "conversion_out_of_range"},
		{point{Type: "float64"}, nil, "value_type_mismatch"},
	} {
		got, _, err := convertSample(tc.cfg, modbus.Sample{Value: tc.value})
		if err == nil || got.RawQuality != tc.reason {
			t.Fatalf("want %s, got %v %+v", tc.reason, err, got)
		}
	}
	limited, q, err := convertSample(point{Type: "float64", Limits: `{"max":1}`}, modbus.Sample{Value: 2.0})
	if err != nil || q != "uncertain" || limited.Value != 2.0 || limited.RawQuality != "out_of_limits" {
		t.Fatalf("limit bypassed: %+v %s %v", limited, q, err)
	}
	converted, q, err := convertSample(point{Type: "int64"}, modbus.Sample{Value: "9007199254740993"})
	if err != nil || q != "good" || converted.Value != "9007199254740993" {
		t.Fatalf("int64 precision: %+v %s %v", converted, q, err)
	}
}

func BenchmarkIdentityConversion(b *testing.B) {
	for _, cfg := range []point{
		{Type: "float64", Scale: "1.0", Offset: "0.0", Limits: "{}"},
		{Type: "float64", Scale: "1", Offset: "0", Limits: "{}"},
	} {
		b.Run("scale_"+cfg.Scale, func(b *testing.B) {
			s := modbus.Sample{Value: 12.25}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				out, q, err := convertSample(cfg, s)
				if err != nil || out.Value != s.Value || q != "good" {
					b.Fatal("conversion changed")
				}
			}
		})
	}
}
