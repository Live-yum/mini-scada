package collector

import (
	"strings"
	"time"
)

// Quality levels are ordered by display severity. Merging always keeps the worse
// level, so a conversion or limit verdict can never promote a bad source status
// and a source status can never hide a conversion error.
const (
	qualityGood      = "good"
	qualityUncertain = "uncertain"
	qualityBad       = "bad"
	qualityStale     = "stale"
	qualityUnknown   = "unknown"
)

// qualitySeverity orders the platform vocabulary from best to worst. Unknown is
// the worst display class: an unrecognized driver status is reported instead of
// being guessed into a live value.
var qualitySeverity = map[string]int{
	qualityGood:      0,
	qualityUncertain: 1,
	qualityBad:       2,
	qualityStale:     3,
	qualityUnknown:   4,
}

// normalizeQuality maps a quality string onto the platform vocabulary. Empty
// means good because a driver that reports no status only hands back a value
// after a successful read. An unrecognized status is never shown as current data
// and maps to unknown, the worst class.
func normalizeQuality(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "", qualityGood:
		return qualityGood
	case qualityUncertain:
		return qualityUncertain
	case qualityBad:
		return qualityBad
	case qualityStale:
		return qualityStale
	default:
		return qualityUnknown
	}
}

// mergeQuality returns the worst of the supplied qualities using the display
// severity order good < uncertain < bad < stale < unknown. It is the single rule
// combining source status, conversion result, limit verdict and time verdict.
func mergeQuality(qualities ...string) string {
	worst := qualityGood
	for _, q := range qualities {
		normalized := normalizeQuality(q)
		if qualitySeverity[normalized] > qualitySeverity[worst] {
			worst = normalized
		}
	}
	return worst
}

// qualityHoldsValue reports whether a sample may carry its current value. Only
// levels better than bad are displayable data; bad, stale and unknown always
// publish nil so an invalid value is never mistaken for a current reading.
func qualityHoldsValue(q string) bool {
	return qualitySeverity[normalizeQuality(q)] < qualitySeverity[qualityBad]
}

// sanitizeSample enforces the package-wide quality invariant before a sample
// becomes the live value or a history event: normalize the vocabulary and clear
// the value for every class that must not carry one. RawQuality and LastGoodTime
// are deliberately preserved as the diagnostic context of the cleared value.
func sanitizeSample(s *Sample) {
	s.Quality = normalizeQuality(s.Quality)
	if !qualityHoldsValue(s.Quality) {
		s.Value = nil
	}
}

// nowUTC returns the manager clock in UTC. Tests inject a deterministic clock
// through newManager; production managers always use time.Now.
func (m *Manager) nowUTC() time.Time {
	if m.now == nil {
		return time.Now().UTC()
	}
	return m.now().UTC()
}

// staleSampleLocked decides whether one cached sample has exceeded its point's
// staleAfter window and returns the stale projection. Only qualities that can
// still be shown as the current value are expired: bad/unknown already carry no
// value, so they must not be rewritten as stale. A zero (or negative) threshold
// disables the verdict for that point, e.g. MQTT silence detection turned off.
// The stale sample keeps LastGoodTime and nil value.
func (m *Manager) staleSampleLocked(id string, v Sample, now time.Time) (Sample, bool) {
	if !qualityHoldsValue(v.Quality) {
		return v, false
	}
	threshold := m.staleAfter[id]
	if threshold <= 0 {
		return v, false
	}
	// OPC UA change subscriptions use an internal read-only verification anchor:
	// a successful node read proves the pipeline still delivers this point even
	// though the value did not change and no new sample was received. The anchor
	// stays internal on purpose - rewriting the sample's source/receive time would
	// fabricate a timestamp that never existed.
	anchor := v.ReceivedTime
	if verified, ok := m.subscriptionVerified[id]; ok && verified.After(anchor) {
		anchor = verified
	}
	if now.Sub(anchor) <= threshold {
		return v, false
	}
	v.Quality = qualityStale
	v.FreshnessExpired = true
	v.Value = nil
	v.RawQuality = "sample_timeout"
	v.ReceivedTime = now.UTC()
	v.ConnectionState = m.connState[m.pointConnection[id]]
	v.duplicate = false
	return v, true
}

// expireLatestLocked applies the stale verdict to one cached sample, updates the
// cache and records the quality change under the point's history policy. The
// background loop and Latest both use it so every read path agrees. Caller holds
// m.mu and passes the current entry read under that same lock. The returned
// sample includes any revision change, so the reader need not look it up again.
func (m *Manager) expireLatestLocked(id string, v Sample, now time.Time) (Sample, bool) {
	stale, changed := m.staleSampleLocked(id, v, now)
	if !changed {
		return v, false
	}
	// 过期降级同样是一次真实的缓存内容替换（good/uncertain→stale、value 清空），
	// 必须推进修订号，实时推送才能把 stale 的下发一次，而不是每个 tick 重复。
	stale.Revision = v.Revision + 1
	m.latest[id] = stale
	if m.alarmObservation != nil {
		m.alarmObservation(stale)
	}
	conn := m.pointConnection[id]
	if w, ok := m.workers[conn]; ok {
		m.emitHistoryLocked(conn, id, w, stale)
	}
	return stale, true
}
