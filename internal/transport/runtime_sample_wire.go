package transport

import (
	"mini-scada/internal/collector"
	"time"
)

const runtimeCompactEncoding = "compact-v1"

// The negotiated format retains every original field. Short keys avoid
// repeating long names; lastGoodTime identical to receivedTime is a flag.
// Keeping the fields typed avoids interface boxing for every cell.
type runtimeCompactSample struct {
	ID              string     `json:"i"`
	Value           any        `json:"v"`
	Quality         string     `json:"q"`
	Received        *time.Time `json:"t"`
	Source          string     `json:"s"`
	ConnectionState string     `json:"c,omitempty"`
	SourceTime      *time.Time `json:"u,omitempty"`
	RawQuality      string     `json:"r,omitempty"`
	LastGood        *time.Time `json:"l,omitempty"`
	SameLastGood    bool       `json:"g,omitempty"`
}

type runtimeSampleWire struct {
	compact bool
	rows    []runtimeCompactSample
	output  []any
}

// A connection is the scratch owner. Its synchronous send returns before
// the zero-copy pointers into the current collector projection can be reused.
func (w *runtimeSampleWire) project(items []streamItem) []any {
	if w.output == nil {
		w.output = make([]any, 0, len(items))
	}
	clear(w.output)
	w.output = w.output[:0]
	if w.compact {
		clear(w.rows)
		if cap(w.rows) < len(items) {
			w.rows = make([]runtimeCompactSample, len(items))
		} else {
			w.rows = w.rows[:len(items)]
		}
	}
	for i, item := range items {
		sample, ok := item.wire.(*collector.Sample)
		if !w.compact || !ok || sample == nil {
			w.output = append(w.output, item.wire)
			continue
		}
		row := &w.rows[i]
		*row = runtimeCompactSample{
			ID: sample.PointID, Value: sample.Value, Quality: sample.Quality, Received: &sample.ReceivedTime,
			Source: sample.Source, ConnectionState: sample.ConnectionState, SourceTime: sample.SourceTime,
			RawQuality: sample.RawQuality, LastGood: sample.LastGoodTime,
		}
		if row.LastGood != nil && *row.LastGood == sample.ReceivedTime {
			// Time.Equal could merge timestamps with different RFC3339 offsets.
			row.LastGood = nil
			row.SameLastGood = true
		}
		w.output = append(w.output, row)
	}
	return w.output
}
