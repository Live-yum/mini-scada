package transport

import (
	"time"

	"mini-scada/internal/collector"
)

const runtimeIndexedEncoding = "indexed-v1"

// indexed-v1 is negotiated only for dense published display streams. It repeats
// the exact server roster on authoritative snapshots; deltas reference sorted
// published slots. JSON retains scalar values as-is. Native UTC receipts use
// exact nanosecond offsets from one integer second. Less common timestamps and
// opaque records retain the existing JSON bytes/fields, not rounded times.
type indexedSampleMeta [4]string // quality, source, raw quality, connection state
type indexedTimeOverride struct {
	Index int        `json:"i"`
	Time  *time.Time `json:"t"`
}
type indexedRuntimeFrame struct {
	Epoch      int64                 `json:"b"`
	Roster     []string              `json:"r,omitempty"`
	Indices    []uint16              `json:"i"`
	Values     []any                 `json:"v"`
	Receipts   []int64               `json:"t"`
	Tags       []uint16              `json:"a,omitempty"`
	Meta       []indexedSampleMeta   `json:"m"`
	LastGood   []indexedTimeOverride `json:"l,omitempty"`
	SourceTime []indexedTimeOverride `json:"s,omitempty"`
	Opaque     []any                 `json:"o,omitempty"`
}
type indexedRuntimeWire struct {
	ids      []string
	slots    map[string]uint16
	tagIndex map[indexedSampleMeta]uint16
	frame    indexedRuntimeFrame
}

func newIndexedRuntimeWire(ids []string) *indexedRuntimeWire {
	w := &indexedRuntimeWire{ids: ids, slots: make(map[string]uint16, len(ids)), tagIndex: make(map[indexedSampleMeta]uint16)}
	for i, id := range ids {
		w.slots[id] = uint16(i)
	}
	n := len(ids)
	w.frame = indexedRuntimeFrame{Indices: make([]uint16, 0, n), Values: make([]any, 0, n), Receipts: make([]int64, 0, n), Tags: make([]uint16, 0, n), Meta: make([]indexedSampleMeta, 0, 4)}
	return w
}
func (w *indexedRuntimeWire) project(items []streamItem, full bool) []indexedRuntimeFrame {
	f := &w.frame
	f.Roster = nil
	if full {
		f.Roster = w.ids
	}
	clear(f.Values)
	clear(f.Opaque)
	clear(f.LastGood)
	clear(f.SourceTime)
	f.Indices = f.Indices[:0]
	f.Values = f.Values[:0]
	f.Receipts = f.Receipts[:0]
	f.Tags = f.Tags[:0]
	f.Meta = f.Meta[:0]
	f.LastGood = f.LastGood[:0]
	f.SourceTime = f.SourceTime[:0]
	f.Opaque = f.Opaque[:0]
	clear(w.tagIndex)
	var lastMeta indexedSampleMeta
	var lastTag uint16
	hasEpoch := false
	f.Epoch = 0
	for _, item := range items {
		sample, ok := item.wire.(*collector.Sample)
		slot, inScope := w.slots[item.id]
		if !ok || sample == nil || !inScope || sample.PointID != item.id ||
			sample.ReceivedTime.Location() != time.UTC || sample.ReceivedTime.Year() < 1 || sample.ReceivedTime.Year() > 9999 {
			f.Opaque = append(f.Opaque, item.wire)
			continue
		}
		sec := sample.ReceivedTime.Unix()
		if !hasEpoch {
			f.Epoch = sec
			hasEpoch = true
		}
		deltaSec := sec - f.Epoch
		if deltaSec < -86400 || deltaSec > 86400 {
			f.Opaque = append(f.Opaque, item.wire)
			continue
		}
		n := len(f.Indices)
		f.Indices = append(f.Indices, slot)
		f.Values = append(f.Values, sample.Value)
		f.Receipts = append(f.Receipts, deltaSec*1_000_000_000+int64(sample.ReceivedTime.Nanosecond()))
		m := indexedSampleMeta{sample.Quality, sample.Source, sample.RawQuality, sample.ConnectionState}
		if n == 0 || m != lastMeta {
			tag, exists := w.tagIndex[m]
			if !exists {
				tag = uint16(len(f.Meta))
				w.tagIndex[m] = tag
				f.Meta = append(f.Meta, m)
			}
			lastTag = tag
			lastMeta = m
		}
		f.Tags = append(f.Tags, lastTag)
		// Omitting an override means last good is byte-equivalent to receipt.
		// An explicit null override represents absence. Preserve other offsets.
		if sample.LastGoodTime == nil || *sample.LastGoodTime != sample.ReceivedTime {
			f.LastGood = append(f.LastGood, indexedTimeOverride{n, sample.LastGoodTime})
		}
		if sample.SourceTime != nil {
			f.SourceTime = append(f.SourceTime, indexedTimeOverride{n, sample.SourceTime})
		}
	}
	if len(f.Meta) <= 1 {
		// Keep the connection-owned capacity; omit this one repeated column from JSON.
		copy := *f
		copy.Tags = nil
		return []indexedRuntimeFrame{copy}
	}
	return []indexedRuntimeFrame{*f}
}
