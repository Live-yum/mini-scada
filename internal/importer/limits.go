package importer

import "sync/atomic"

// Limits holds the operator-tunable ingest bounds. Defaults match the compiled
// constants so behaviour is unchanged until settings explicitly lower them;
// raising beyond the hard safety ceilings is rejected by the caller.
type Limits struct {
	MaxArchiveBytes int64
	MaxJSONBytes    int64
	MaxEntries      int
}

// DefaultLimits are the safe defaults used when no settings are stored.
func DefaultLimits() Limits {
	return Limits{MaxArchiveBytes: MaxArchive, MaxJSONBytes: MaxJSON, MaxEntries: maxEntries}
}

var currentLimits atomic.Value

func init() {
	currentLimits.Store(DefaultLimits())
}

// CurrentLimits returns the bounds used by the next import request.
func CurrentLimits() Limits {
	return currentLimits.Load().(Limits)
}

// SetLimits clamps to the hard ceilings and stores the bounds atomically so new
// requests observe them without a restart. Values <= 0 fall back to defaults.
func SetLimits(limits Limits) Limits {
	defaults := DefaultLimits()
	if limits.MaxArchiveBytes <= 0 {
		limits.MaxArchiveBytes = defaults.MaxArchiveBytes
	}
	if limits.MaxJSONBytes <= 0 {
		limits.MaxJSONBytes = defaults.MaxJSONBytes
	}
	if limits.MaxEntries <= 0 {
		limits.MaxEntries = defaults.MaxEntries
	}
	if limits.MaxArchiveBytes > MaxArchive {
		limits.MaxArchiveBytes = MaxArchive
	}
	if limits.MaxJSONBytes > MaxJSON {
		limits.MaxJSONBytes = MaxJSON
	}
	if limits.MaxEntries > maxEntries {
		limits.MaxEntries = maxEntries
	}
	currentLimits.Store(limits)
	return limits
}
