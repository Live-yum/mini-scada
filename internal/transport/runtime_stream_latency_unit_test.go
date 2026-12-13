package transport

import (
	"testing"
	"time"
)

func TestTransportSoakDurationIsExplicit(t *testing.T) {
	for _, s := range []string{"", "24h", "72h"} {
		if _, e := configuredRuntimeStreamDuration(s); e != nil {
			t.Fatalf("%q: %v", s, e)
		}
	}
	for _, s := range []string{"24", "1s", "73h"} {
		if _, e := configuredRuntimeStreamDuration(s); e == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}
func TestTransportSoakHistogramCeilingAndOverflow(t *testing.T) {
	var a, b streamLatencyHistogram
	for i := 0; i < 19; i++ {
		a.add(1100 * time.Microsecond)
	}
	b.add(streamLatencyCap + time.Millisecond)
	a.merge(&b)
	if p, exact := a.p95(); !exact || p != 2*time.Millisecond || a.count != 20 || a.overflow != 1 {
		t.Fatalf("%v %t n=%d overflow=%d", p, exact, a.count, a.overflow)
	}
	a.add(streamLatencyCap + time.Second)
	if p, exact := a.p95(); exact || p != streamLatencyCap {
		t.Fatalf("overflow: %v %t", p, exact)
	}
}
