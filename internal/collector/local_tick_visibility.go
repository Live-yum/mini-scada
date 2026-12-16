// Diagnostic in the isolated synthetic checkout only. Never a stream contract.
package collector

import (
	"sync"
	"sync/atomic"
	"time"
)

type LocalTickVisibilityRow struct {
	Slot           uint8  `json:"slot"`
	Revision       uint64 `json:"revision"`
	ReceivedUS     int64  `json:"receivedUs"`
	CachePutUS     int64  `json:"cachePutUs"`
	BeforeUnlockUS int64  `json:"beforeUnlockUs"`
	AfterUnlockUS  int64  `json:"afterUnlockUs"`
}
type LocalTickVisibilityCapture struct {
	scope   map[string]uint8
	mu      sync.Mutex
	rows    []LocalTickVisibilityRow
	omitted int
}

var localTickVisibility atomic.Pointer[LocalTickVisibilityCapture]

func StartLocalTickVisibility(ids [5]string) *LocalTickVisibilityCapture {
	v := &LocalTickVisibilityCapture{scope: make(map[string]uint8, len(ids)), rows: make([]LocalTickVisibilityRow, 0, 4096)}
	for k, id := range ids {
		v.scope[id] = uint8(k)
	}
	if !localTickVisibility.CompareAndSwap(nil, v) {
		return nil
	}
	return v
}
func (v *LocalTickVisibilityCapture) Stop() {
	if v != nil {
		localTickVisibility.CompareAndSwap(v, nil)
	}
}
func (v *LocalTickVisibilityCapture) Report() ([]LocalTickVisibilityRow, int) {
	if v == nil {
		return nil, 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]LocalTickVisibilityRow(nil), v.rows...), v.omitted
}

type tickMark struct {
	enabled bool
	slot    uint8
	prior   uint64
}

func (t *LocalTickVisibilityCapture) beforeLocked(m *Manager, id string) tickMark {
	if t == nil {
		return tickMark{}
	}
	ix, ok := t.scope[id]
	if !ok {
		return tickMark{}
	}
	return tickMark{enabled: true, slot: ix, prior: m.latest[id].Revision}
}
func recordLocalPut(m *Manager, id string, mark tickMark) (LocalTickVisibilityRow, bool) {
	if !mark.enabled {
		return LocalTickVisibilityRow{}, false
	}
	v, ok := m.latest[id]
	if !ok || v.Revision <= mark.prior || v.ReceivedTime.IsZero() {
		return LocalTickVisibilityRow{}, false
	}
	return LocalTickVisibilityRow{Slot: mark.slot, Revision: v.Revision, ReceivedUS: v.ReceivedTime.UnixMicro(), CachePutUS: time.Now().UnixMicro()}, true
}
func (t *LocalTickVisibilityCapture) unlock(m *Manager, rows []LocalTickVisibilityRow) {
	if t == nil || len(rows) == 0 {
		m.mu.Unlock()
		return
	}
	before := time.Now().UnixMicro()
	m.mu.Unlock()
	after := time.Now().UnixMicro()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range rows {
		if len(t.rows) == cap(t.rows) {
			t.omitted++
			continue
		}
		r.BeforeUnlockUS, r.AfterUnlockUS = before, after
		t.rows = append(t.rows, r)
	}
}
