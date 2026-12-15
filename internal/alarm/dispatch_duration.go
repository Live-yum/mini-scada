package alarm

import (
	"slices"
	"sync"
	"time"
)

// One window for the whole dispatcher, not one metric series per point.
// Only successful observations enter it; a retry belongs to the same work.
const dispatchWindow = 256

type dispatchDuration struct {
	wait, service time.Duration
}

type dispatchDurations struct {
	mu          sync.Mutex
	entries     [dispatchWindow]dispatchDuration
	next, count int
}

type DispatchTiming struct {
	Samples      int   `json:"samples"`
	Window       int   `json:"window"`
	QueueP95US   int64 `json:"queueP95Us"`
	ServiceP95US int64 `json:"serviceP95Us"`
	TotalP95US   int64 `json:"totalP95Us"`
	TotalMaxUS   int64 `json:"totalMaxUs"`
}

func (d *dispatchDurations) add(wait, service time.Duration) {
	d.mu.Lock()
	d.entries[d.next] = dispatchDuration{wait, service}
	d.next = (d.next + 1) % dispatchWindow
	if d.count < dispatchWindow {
		d.count++
	}
	d.mu.Unlock()
}

func (d *dispatchDurations) snapshot() DispatchTiming {
	// Copy under a separate lock, then sort privately on status reads. No
	// sorting, per-ID storage, extra goroutine or I/O on the dispatch path.
	d.mu.Lock()
	n, entries := d.count, d.entries
	d.mu.Unlock()
	out := DispatchTiming{Samples: n, Window: dispatchWindow}
	if n == 0 {
		return out
	}
	var wait, service, total [dispatchWindow]time.Duration
	for i, v := range entries[:n] {
		wait[i], service[i], total[i] = v.wait, v.service, v.wait+v.service
	}
	slices.Sort(wait[:n])
	slices.Sort(service[:n])
	slices.Sort(total[:n])
	rank := (95*n+99)/100 - 1
	us := func(v time.Duration) int64 {
		value := v.Microseconds()
		if v%time.Microsecond != 0 {
			value++
		}
		return value
	}
	out.QueueP95US = us(wait[rank])
	out.ServiceP95US = us(service[rank])
	out.TotalP95US = us(total[rank])
	out.TotalMaxUS = us(total[n-1])
	return out
}
