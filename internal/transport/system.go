package transport

import (
	"context"
	"database/sql"
	"mini-scada/internal/historian"
	mgpstatus "mini-scada/internal/mgp/status"
	"os"
	"time"

	"github.com/gin-gonic/gin"
)

type healthChecker interface{ Health(context.Context) error }

// A stuck SDK call consumes at most one probe slot. The SDK's socket timeout
// bounds I/O but its methods do not guarantee immediate context cancellation.
var healthProbeSlot = make(chan struct{}, 1)

type systemHistory struct {
	OutboxTiming         *historian.FlushTimingSnapshot `json:"outboxTiming,omitempty"`
	Status               string                         `json:"status"`
	QueueRows            int64                          `json:"queueRows"`
	QueueBytes           int64                          `json:"queueBytes"`
	OldestQueuedAt       *time.Time                     `json:"oldestQueuedAt"`
	DroppedFull          int64                          `json:"droppedFull"`
	PersistedOverflow    int64                          `json:"persistedOverflow"`
	PersistedStale       int64                          `json:"persistedStale"`
	PersistedReordered   int64                          `json:"persistedReordered"`
	PersistedWriteFailed int64                          `json:"persistedWriteFailed"`
	EventQueue           any                            `json:"eventQueue,omitempty"`
	LastWriteFailure     *historyWriteFailure           `json:"lastWriteFailure,omitempty"`
}
type systemDisk struct {
	Status         string  `json:"status"`
	AvailableBytes uint64  `json:"availableBytes,omitempty"`
	TotalBytes     uint64  `json:"totalBytes,omitempty"`
	UsedPercent    float64 `json:"usedPercent,omitempty"`
}

func systemSnapshot(ctx context.Context, db *sql.DB, checker healthChecker, dir string) (systemHistory, systemDisk, error) {
	h := systemHistory{Status: "unconfigured"}
	var oldest sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM history_stats WHERE key='queue_rows'),0),COALESCE((SELECT value FROM history_stats WHERE key='queue_bytes'),0),COALESCE((SELECT value FROM history_stats WHERE key='dropped_full'),0),COALESCE((SELECT value FROM history_stats WHERE key='event_queue_overflow'),0),COALESCE((SELECT value FROM history_stats WHERE key='event_stale'),0),COALESCE((SELECT value FROM history_stats WHERE key='event_reordered'),0),COALESCE((SELECT value FROM history_stats WHERE key='event_write_failed'),0),(SELECT created_ms FROM history_outbox ORDER BY id LIMIT 1)`).Scan(&h.QueueRows, &h.QueueBytes, &h.DroppedFull, &h.PersistedOverflow, &h.PersistedStale, &h.PersistedReordered, &h.PersistedWriteFailed, &oldest)
	if err != nil {
		return h, systemDisk{}, err
	}
	if oldest.Valid {
		t := time.UnixMilli(oldest.Int64).UTC()
		h.OldestQueuedAt = &t
	}
	if checker != nil {
		h.Status = "checking"
		select {
		case healthProbeSlot <- struct{}{}:
			func() {
				defer func() { <-healthProbeSlot }()
				h.Status = "unavailable"
				probe, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				if checker.Health(probe) == nil {
					h.Status = "available"
				}
			}()
		default:
		}
	}
	d := systemDisk{Status: "unavailable"}
	available, total, err := diskSpace(dir)
	if err == nil && total > 0 {
		used := 100 * (1 - float64(available)/float64(total))
		d = systemDisk{Status: "normal", AvailableBytes: available, TotalBytes: total, UsedPercent: used}
		if used >= 95 {
			d.Status = "critical"
		} else if used >= 90 {
			d.Status = "warning"
		}
	}
	return h, d, nil
}

// systemSettings is read-only; callers must register it on the authenticated group.
func (s *server) systemSettings(c *gin.Context) {
	dir := os.Getenv("MINISCADA_DATA")
	if dir == "" {
		dir = "data"
	}
	var checker healthChecker
	if s.history != nil && s.history.activeStore() != nil {
		checker = s.history.activeStore()
	}
	history, disk, err := systemSnapshot(c.Request.Context(), s.db, checker, dir)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "系统状态读取失败")
		return
	}
	if s.history != nil && s.history.hub != nil {
		v := s.history.hub.Stats()
		history.EventQueue = gin.H{"queued": v.Queued, "capacity": v.Capacity, "sessionOverflow": v.Overflow, "sessionStale": v.Stale, "sessionReordered": v.Reordered, "sessionWriteFailed": v.WriteFailed, "timing": s.history.hub.Timing()}
	}
	if s.history != nil {
		history.LastWriteFailure = s.history.lastFailure()
		if timing := s.history.queue.Timing; timing != nil {
			snapshot := timing.Snapshot()
			history.OutboxTiming = &snapshot
		}
	}
	systemDoc, systemVersion, systemErr := loadSystemSettings(c.Request.Context(), s.db)
	if systemErr != nil {
		systemDoc = defaultSystemSettings()
		systemVersion = 0
	}
	expectedTTL := int64(systemDoc.HistoryRetentionDays) * 24 * 60 * 60 * 1000
	ttl := s.ttlSnapshot(c.Request.Context(), expectedTTL)
	var mqtt gin.H
	if s.collector != nil {
		rateDropped, pointsOverLimit := s.collector.MQTTDiagnostics()
		mqtt = gin.H{"rateDropped": rateDropped, "pointsOverLimit": pointsOverLimit}
	}
	// Read-only visibility into the active IoTDB configuration. Secrets and the
	// password are never included. The running store wins after a hot swap, then a
	// persisted-but-not-applied connection (requires restart), then the environment.
	iotdb := gin.H{"configured": false, "source": "none"}
	if s.history != nil {
		if store := s.history.activeStore(); store != nil {
			host, port, user := store.Endpoint()
			iotdb = gin.H{"configured": true, "source": "runtime", "host": host, "port": port, "username": user, "hasPassword": true}
		}
	}
	if !iotdb["configured"].(bool) && systemDoc.IoTDB != nil {
		iotdb = gin.H{"configured": true, "source": "saved", "host": systemDoc.IoTDB.Host, "port": systemDoc.IoTDB.Port, "username": systemDoc.IoTDB.Username, "hasPassword": systemDoc.IoTDBPasswordCiphertext != ""}
	}
	if !iotdb["configured"].(bool) {
		if host, user := os.Getenv("MINISCADA_IOTDB_HOST"), os.Getenv("MINISCADA_IOTDB_USER"); host != "" && user != "" {
			port := os.Getenv("MINISCADA_IOTDB_PORT")
			if port == "" {
				port = "6667"
			}
			iotdb = gin.H{"configured": true, "source": "environment", "host": host, "port": port, "username": user, "hasPassword": os.Getenv("MINISCADA_IOTDB_PASSWORD") != ""}
		}
	}
	var alarms any
	if s.alarms != nil {
		stats := s.alarms.dispatch.Stats()
		alarms = gin.H{"queued": stats.Queued, "dropped": stats.Dropped, "writeFailures": stats.WriteFailures, "capacity": stats.Capacity, "timing": stats.Timing}
	}
	ok(c, gin.H{"history": history, "disk": disk, "ttl": ttl, "mqtt": mqtt, "alarms": alarms, "iotdb": iotdb, "assetGc": s.assetGCSnapshot(), "originalsGc": s.originalsGCSnapshot(), "mgp": mgpstatus.Detect(), "system": gin.H{"settings": settingsResponse(systemDoc), "version": systemVersion}})
}

// ttlSnapshot reports the read-only IoTDB retention diagnostic without ever
// modifying the database. It returns nil when no IoTDB store is configured, and
// an "unavailable" status when the query fails or times out.
func (s *server) ttlSnapshot(ctx context.Context, expectedTTL int64) any {
	if s.history == nil || s.history.activeStore() == nil {
		return nil
	}
	out := gin.H{"status": "unavailable", "targetPath": "root.miniscada.**", "expectedTTLms": expectedTTL}
	select {
	case healthProbeSlot <- struct{}{}:
		defer func() { <-healthProbeSlot }()
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		status, err := s.history.activeStore().TTLStatusFor(probe, expectedTTL)
		if err == nil {
			out = gin.H{"status": status.Status, "targetPath": status.TargetPath, "targetFound": status.TargetFound, "targetTTLms": status.TargetTTL, "expectedTTLms": status.ExpectedTTL, "ruleCount": status.RuleCount, "rules": status.Rules}
		}
	default:
	}
	return out
}
