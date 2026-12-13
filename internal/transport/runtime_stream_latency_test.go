package transport

import (
	"fmt"
	"time"
)

const streamLatencyCap = 30 * time.Second
const streamLatencyBuckets = int(streamLatencyCap/time.Millisecond) + 1

// Fixed memory even for hundreds of millions of transport observations.
type streamLatencyHistogram struct {
	buckets         [streamLatencyBuckets]uint64
	count, overflow uint64
}

func (h *streamLatencyHistogram) add(age time.Duration) {
	h.count++
	if age > streamLatencyCap {
		h.overflow++
		return
	}
	if age < 0 {
		age = 0
	}
	h.buckets[(age+time.Millisecond-1)/time.Millisecond]++
}
func (h *streamLatencyHistogram) merge(other *streamLatencyHistogram) {
	h.count += other.count
	h.overflow += other.overflow
	for i, n := range other.buckets {
		h.buckets[i] += n
	}
}
func (h *streamLatencyHistogram) p95() (time.Duration, bool) {
	if h.count == 0 {
		return 0, false
	}
	rank := h.count/100*95 + (h.count%100*95+99)/100
	var seen uint64
	for i, n := range h.buckets {
		seen += n
		if seen >= rank {
			return time.Duration(i) * time.Millisecond, true
		}
	}
	return streamLatencyCap, false
}
func configuredRuntimeStreamDuration(raw string) (time.Duration, error) {
	if raw == "" {
		return 12 * time.Second, nil
	}
	duration, err := time.ParseDuration(raw)
	if err != nil || duration < 12*time.Second || duration > 72*time.Hour {
		return 0, fmt.Errorf("stream duration must be between 12s and 72h")
	}
	return duration, nil
}
