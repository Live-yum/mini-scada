package transport

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/collector"
)

// Test-only write-return recorder for a single already-authorized loopback display.
type pixelWireRecord struct {
	Ordinal         int       `json:"wireOrdinal"`
	Seq             uint64    `json:"seq"`
	Op              string    `json:"op"`
	ReturnUS        int64     `json:"returnUs"`
	Marks           [5]int64  `json:"markerReceivedMs"`
	MarkerReceiptUS [5]int64  `json:"markerReceivedUs"`
	MarkerRevisions [5]uint64 `json:"markerRevisions"`
	Tick            tickPhase `json:"tick"`
	Write           tickWrite `json:"write"`
}
type pixelWireDiagnostic struct {
	output       string
	streamID     string
	scope        int
	upgradeBytes int
	markerIDs    [5]string
	t0           time.Time
	records      []pixelWireRecord
	omitted      int
	failedWrites int
	cache        *collector.LocalTickVisibilityCapture
	lastTick     tickPhase
	ticks        []tickPhase
	omittedTicks int
}

func pixelWireLocal(a string) bool {
	h, _, err := net.SplitHostPort(a)
	return err == nil && net.ParseIP(h).IsLoopback()
}
func newPixelWireDiagnostic(c *gin.Context, ids []string, streamID string, upgradeBytes int) *pixelWireDiagnostic {
	dst := os.Getenv("SCADA_PIXEL_WIRE_GO")
	if upgradeBytes < 100 || upgradeBytes > 1024 || dst == "" || !filepath.IsAbs(dst) || !pixelWireLocal(c.Request.RemoteAddr) {
		return nil
	}
	local, ok := c.Request.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || !pixelWireLocal(local.String()) {
		return nil
	}
	declared := strings.Split(c.Query("__pixel_diag_markers"), ",")
	if len(declared) != 5 {
		return nil
	}
	var m [5]string
	for i, id := range declared {
		if !streamPointID.MatchString(id) || slices.Contains(m[:i], id) {
			return nil
		}
		if _, ok := slices.BinarySearch(ids, id); !ok {
			return nil
		}
		m[i] = id
	}
	return &pixelWireDiagnostic{output: dst, streamID: streamID, scope: len(ids), upgradeBytes: upgradeBytes, markerIDs: m, t0: time.Now(), records: make([]pixelWireRecord, 0, 2048), cache: collector.StartLocalTickVisibility(m), ticks: make([]tickPhase, 0, 2048)}
}
func pixelWireReceive(w any) int64 {
	var t any
	switch v := w.(type) {
	case *collector.Sample:
		if v != nil {
			t = v.ReceivedTime
		}
	case collector.Sample:
		t = v.ReceivedTime
	case gin.H:
		t = v["receivedTime"]
	}
	switch v := t.(type) {
	case string:
		x, e := time.Parse(time.RFC3339Nano, v)
		if e == nil {
			return x.UnixMilli()
		}
	case time.Time:
		if !v.IsZero() {
			return v.UnixMilli()
		}
	case *time.Time:
		if v != nil && !v.IsZero() {
			return v.UnixMilli()
		}
	}
	return 0
}
func (d *pixelWireDiagnostic) note(message any, seq uint64, items []streamItem, success bool, phase tickWrite) {
	// This is the first timestamp after the unchanged Gorilla WriteJSON returns.
	at := d.t0.UnixMicro() + time.Since(d.t0).Microseconds()
	if !success {
		d.failedWrites++
		return
	}
	if len(d.records) == cap(d.records) {
		d.omitted++
		return
	}
	h, ok := message.(gin.H)
	if !ok {
		d.omitted++
		return
	}
	op, _ := h["op"].(string)
	row := pixelWireRecord{Ordinal: len(d.records) + 1, Seq: seq, Op: op, ReturnUS: at, Write: phase}
	if op == "delta" {
		row.Tick = d.lastTick
	}
	if op == "snapshot" || op == "delta" {
		for i, id := range d.markerIDs {
			j, ok := slices.BinarySearchFunc(items, id, func(item streamItem, id string) int { return strings.Compare(item.id, id) })
			if ok {
				row.Marks[i] = pixelWireReceive(items[j].wire)
				if projected, ok := items[j].wire.(*collector.Sample); ok {
					row.MarkerReceiptUS[i] = projected.ReceivedTime.UnixMicro()
					row.MarkerRevisions[i] = projected.Revision
				}
			}
		}
	}
	d.records = append(d.records, row)
}
func (d *pixelWireDiagnostic) saveTick(t tickPhase) {
	if len(d.ticks) == cap(d.ticks) {
		d.omittedTicks++
		return
	}
	d.lastTick = t
	d.ticks = append(d.ticks, t)
}
func (d *pixelWireDiagnostic) flush() {
	if d == nil {
		return
	}
	d.cache.Stop()
	cache, omitCache := d.cache.Report()
	f, e := os.OpenFile(d.output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return
	}
	defer f.Close()
	_ = json.NewEncoder(f).Encode(struct {
		StreamID     string                             `json:"streamId"`
		Scope        int                                `json:"scope"`
		Omitted      int                                `json:"omitted"`
		FailedWrites int                                `json:"failedWrites"`
		UpgradeBytes int                                `json:"upgradeBytes"`
		Rows         []pixelWireRecord                  `json:"rows"`
		Ticks        []tickPhase                        `json:"ticks"`
		OmittedTicks int                                `json:"omittedTicks"`
		Cache        []collector.LocalTickVisibilityRow `json:"cacheVisibility"`
		OmittedCache int                                `json:"omittedCache"`
	}{d.streamID, d.scope, d.omitted, d.failedWrites, d.upgradeBytes, d.records, d.ticks, d.omittedTicks, cache, omitCache})
}
