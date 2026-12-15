package alarm

import (
	"testing"
	"time"
)

func TestDispatchTimingRanksWindowAndAllocation(t *testing.T) {
	var d dispatchDurations
	if got := d.snapshot(); got != (DispatchTiming{Window: dispatchWindow}) {
		t.Fatalf("before first commit: %+v", got)
	}
	d.add(time.Second, time.Second)
	for i := 1; i <= dispatchWindow; i++ {
		d.add(time.Duration(i)*time.Microsecond, time.Duration(dispatchWindow-i)*time.Microsecond+time.Nanosecond)
	}
	// The old two-second observation must be gone. Queue and service are
	// anticorrelated: adding the two P95s would not give total latency.
	got := d.snapshot()
	want := DispatchTiming{Samples: 256, Window: 256, QueueP95US: 244, ServiceP95US: 244, TotalP95US: 257, TotalMaxUS: 257}
	if got != want {
		t.Fatalf("window: %+v want %+v", got, want)
	}
	if alloc := testing.AllocsPerRun(1000, func() { d.add(time.Millisecond, time.Microsecond) }); alloc != 0 {
		t.Fatalf("record allocated %.2f", alloc)
	}
}

func BenchmarkRecordDispatchDuration(b *testing.B) {
	var d dispatchDurations
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		d.add(time.Duration(i&1023), time.Millisecond)
	}
}
