package collector

import (
	"math/rand/v2"
	"time"
)

// Local to one subscription worker. A session open or an initial data change
// is not sufficient: a server may accept the connection but still reject
// namespace resolution or the rest of a multi-block verification read.
// The OPC UA driver iterates every verified node in order on one goroutine,
// then joins that goroutine before returning control to the retry loop.
type opcSessionRetry struct {
	base        time.Duration
	consecutive int
	verified    bool
}

func (r *opcSessionRetry) observed(index, count int) {
	if r.verified {
		return
	}
	if index == 0 {
		r.consecutive = 0
	}
	if count <= 0 || index < 0 || index >= count || index != r.consecutive {
		r.consecutive = 0
		return
	}
	r.consecutive++
	if r.consecutive == count {
		r.verified = true
	}
}

func (r *opcSessionRetry) next() time.Duration {
	// Use an independent delay in each window, even at saturation. Keep the
	// existing one second minimum and thirty second maximum. Once recovered,
	// a new outage must not inherit the previous outage's retry debt.
	if r.verified || r.base == 0 {
		r.base = time.Second
	} else {
		r.base = min(24*time.Second, 2*r.base)
	}
	r.verified = false
	r.consecutive = 0
	return r.base + time.Duration(rand.Int64N(int64(r.base/4)+1))
}
