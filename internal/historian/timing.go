package historian

import (
	"slices"
	"sync"
	"time"
)

// Timing is sampled only on the existing diagnostics request. Fixed windows
// belong to a hub or queue, never to a point, connection or remote address.
const timingSize = 256

// A monotonic offset avoids retaining a time.Time in every queued event.
var eventEpoch = time.Now()

type TimingSummary struct {
	Samples int   `json:"samples"`
	Window  int   `json:"window"`
	P95US   int64 `json:"p95Us"`
	MaxUS   int64 `json:"maxUs"`
}

type timingWindow struct {
	values      [timingSize]time.Duration
	next, count int
}

// Called under the owning stage's lock, not per-event locks.
func (w *timingWindow) add(v time.Duration) {
	if v < 0 {
		return
	}
	w.values[w.next] = v
	w.next = (w.next + 1) % timingSize
	if w.count < timingSize {
		w.count++
	}
}

// Sort a private copy after releasing the producer lock.
func (w timingWindow) summary() TimingSummary {
	out := TimingSummary{Window: timingSize, Samples: w.count}
	if w.count == 0 {
		return out
	}
	a := w.values[:w.count]
	slices.Sort(a)
	ceilUS := func(v time.Duration) int64 {
		n := v.Microseconds()
		if v%time.Microsecond != 0 {
			n++
		}
		return n
	}
	out.P95US = ceilUS(a[(95*len(a)+99)/100-1])
	out.MaxUS = ceilUS(a[len(a)-1])
	return out
}

type eventTiming struct {
	mu                     sync.Mutex
	source, queue, sampler timingWindow
	sourceSkipped          uint64
}

type EventTimingSnapshot struct {
	SourceToReceive TimingSummary `json:"sourceToReceive"`
	SourceSkipped   uint64        `json:"sourceSkipped"`
	Wait            TimingSummary `json:"wait"`
	Sampler         TimingSummary `json:"sampler"`
}

func (t *eventTiming) record(items []eventItem, at time.Duration, sampled bool, service time.Duration) {
	t.mu.Lock()
	for i := range items {
		v := &items[i]
		t.queue.add(at - v.enqueued)
		s := &v.event.Sample
		// Source and receive stamps are wall clocks. Never invent missing age,
		// wrap an invalid subtraction, or clamp future stamps to a fast zero.
		if s.SourceKind != 1 || s.SourceMS <= 0 || s.ReceivedMS < s.SourceMS || s.ReceivedMS-s.SourceMS > int64((1<<63-1)/time.Millisecond) {
			t.sourceSkipped++
			continue
		}
		t.source.add(time.Duration(s.ReceivedMS-s.SourceMS) * time.Millisecond)
	}
	if sampled {
		t.sampler.add(service)
	}
	t.mu.Unlock()
}

func (h *EventHub) Timing() EventTimingSnapshot {
	t := &h.timing
	t.mu.Lock()
	source, skipped, queue, sampler := t.source, t.sourceSkipped, t.queue, t.sampler
	t.mu.Unlock()
	return EventTimingSnapshot{SourceToReceive: source.summary(), SourceSkipped: skipped, Wait: queue.summary(), Sampler: sampler.summary()}
}

// FlushTiming is shared by the value copies of one queue. An empty poll
// enters neither phase. A failed write does not manufacture an ack sample.
type FlushTiming struct {
	mu        sync.Mutex
	sink, ack timingWindow
}

type FlushTimingSnapshot struct {
	Sink TimingSummary `json:"sink"`
	Ack  TimingSummary `json:"ack"`
}

func (t *FlushTiming) record(sink, ack, end time.Time) {
	t.mu.Lock()
	if !sink.IsZero() {
		until := ack
		if ack.IsZero() {
			until = end
		}
		t.sink.add(until.Sub(sink))
	}
	if !ack.IsZero() {
		t.ack.add(end.Sub(ack))
	}
	t.mu.Unlock()
}

func (t *FlushTiming) Snapshot() FlushTimingSnapshot {
	t.mu.Lock()
	sink, ack := t.sink, t.ack
	t.mu.Unlock()
	return FlushTimingSnapshot{Sink: sink.summary(), Ack: ack.summary()}
}
