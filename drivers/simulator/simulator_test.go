package simulator

import (
	"math"
	"sync"
	"testing"
	"time"
)

func mustParse(t *testing.T, raw, typ string) *Config {
	t.Helper()
	c, e := Parse([]byte(raw), typ)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func read(t *testing.T, c *Config, ms int64) any {
	t.Helper()
	s, e := c.Read(time.UnixMilli(ms))
	if e != nil {
		t.Fatal(e)
	}
	if s.Source != "simulator" || s.Quality != "good" || s.ReceivedTime.UnixMilli() != ms {
		t.Fatalf("bad sample metadata: %+v", s)
	}
	return s.Value
}

func TestDeterministicModes(t *testing.T) {
	constant := mustParse(t, `{"kind":"constant","value":42}`, "float64")
	if got := read(t, constant, 1700000000000); got != float64(42) {
		t.Fatal(got)
	}
	sine := mustParse(t, `{"kind":"sine","offset":10,"amplitude":3,"periodMs":1000,"epochMs":10000}`, "float64")
	for _, tc := range []struct {
		ms   int64
		want float64
	}{{10000, 10}, {10250, 13}, {10500, 10}, {10750, 7}, {11000, 10}, {9999, 10}} {
		if v := read(t, sine, tc.ms).(float64); math.Abs(v-tc.want) > 1e-9 {
			t.Fatalf("sine %d got %v", tc.ms, v)
		}
	}
	step := mustParse(t, `{"kind":"step","values":[2,4,8],"intervalMs":100,"epochMs":1000}`, "float64")
	for _, tc := range []struct {
		ms   int64
		want float64
	}{{999, 2}, {1000, 2}, {1099, 2}, {1100, 4}, {1200, 8}, {1300, 2}} {
		if got := read(t, step, tc.ms); got != tc.want {
			t.Fatalf("step %d got %v", tc.ms, got)
		}
	}
	boolean := mustParse(t, `{"kind":"bool","value":true,"toggleMs":100,"epochMs":1000}`, "bool")
	if read(t, boolean, 1099) != true || read(t, boolean, 1100) != false || read(t, boolean, 1200) != true {
		t.Fatal("boolean toggle boundary")
	}
}

func TestRandomRepeatabilityAndConcurrency(t *testing.T) {
	raw := `{"kind":"random","min":-4,"max":5,"seed":-123,"intervalMs":100,"epochMs":1000}`
	a, b := mustParse(t, raw, "float64"), mustParse(t, raw, "float64")
	first := read(t, a, 1050).(float64)
	if first < -4 || first >= 5 || read(t, b, 1099) != first {
		t.Fatal("same bucket must be reproducible and bounded")
	}
	if read(t, a, 1100) == first {
		t.Fatal("different buckets unexpectedly match")
	}
	other := mustParse(t, `{"kind":"random","min":-4,"max":5,"seed":-124,"intervalMs":100,"epochMs":1000}`, "float64")
	if read(t, other, 1050) == first {
		t.Fatal("different seeds unexpectedly match")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				s, e := a.Read(time.UnixMilli(1050))
				if e != nil || s.Value != first {
					t.Errorf("concurrent read: %+v %v", s, e)
					return
				}
			}
		}()
	}
	wg.Wait()
	copy := a.Canonical()
	copy[0] = 'x'
	if _, e := Parse(a.Canonical(), "float64"); e != nil {
		t.Fatal("canonical bytes were mutable")
	}
}

func TestRejectInvalidSources(t *testing.T) {
	cases := []struct{ raw, typ string }{
		{`{"kind":"constant","value":null}`, "float64"}, {`{"kind":"constant","value":1,"script":"bad"}`, "float64"}, {`{"kind":"constant","value":1} {}`, "float64"}, {`{"kind":"constant","value":1e30}`, "float64"}, {`{"kind":"constant","value":true}`, "bool"},
		{`{"kind":"sine","amplitude":-1,"periodMs":100}`, "float64"}, {`{"kind":"sine","amplitude":1,"periodMs":99}`, "float64"}, {`{"kind":"sine","amplitude":1,"periodMs":100,"epochMs":-1}`, "float64"},
		{`{"kind":"step","values":[],"intervalMs":100}`, "float64"}, {`{"kind":"random","min":2,"max":1,"seed":1,"intervalMs":100}`, "float64"}, {`{"kind":"random","min":1,"max":2,"intervalMs":100}`, "float64"},
		{`{"kind":"random","min":1,"max":2,"seed":9007199254740992,"intervalMs":100}`, "float64"},
		{`{"kind":"bool","value":false,"toggleMs":1}`, "bool"}, {`{"kind":"bool","value":false}`, "float64"}, {`{"kind":"unknown"}`, "float64"},
	}
	for _, tc := range cases {
		if _, e := Parse([]byte(tc.raw), tc.typ); e == nil {
			t.Errorf("accepted %s", tc.raw)
		}
	}
	if _, e := (&Config{}).Read(time.UnixMilli(1000)); e == nil {
		t.Fatal("uninitialized config accepted")
	}
	if _, e := mustParse(t, `{"kind":"constant","value":1}`, "float64").Read(time.Time{}); e == nil {
		t.Fatal("zero time accepted")
	}
}

func TestRampCycle(t *testing.T) {
	for kind, expected := range map[string][]float64{"increment": {-1, 1, 2, -1}, "decrement": {2, 0, -1, 2}} {
		cfg := mustParse(t, `{"kind":"`+kind+`","min":-1,"max":2,"step":2,"intervalMs":100,"epochMs":1000}`, "float64")
		for i, v := range expected {
			sample, err := cfg.Read(time.UnixMilli(int64(1000 + i*100)))
			if err != nil || sample.Value != v {
				t.Fatalf("%s bucket %d: %+v %v", kind, i, sample, err)
			}
		}
	}
}
