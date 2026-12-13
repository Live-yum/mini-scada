package transport

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// overviewConnectionScanLimit bounds the in-memory join between persisted
	// connections and collector runtime state. Counts that come from SQL stay
	// exact even when the scan is truncated; truncation is reported explicitly.
	overviewConnectionScanLimit = 10000
	overviewAttentionLimit      = 50
	// readinessConnectionScanLimit bounds the enabled-connection scan of the
	// readiness probe. The probe must stay cheap on every orchestrator poll, so
	// it reports "unknown" instead of pretending when the configured fleet
	// exceeds this bound.
	readinessConnectionScanLimit = 10000
	// collectorStartupGrace is how long connecting/reconnecting connections are
	// considered normal after process start. A connection that is still not
	// connected after the grace is a real degradation.
	collectorStartupGrace = 60 * time.Second
)

type overviewAttentionItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Description string `json:"description"`
	State       string `json:"state"`
}

type overviewConnectionRow struct {
	id, name, protocol, description string
}

// overview is the operations dashboard aggregate. Counts are SQL aggregates so
// they describe every row, not the first page of a list. Runtime state and
// dependency health are joined explicitly; a failed query, an unavailable
// dependency or a truncated state scan is reported as such instead of being
// rendered as a confident zero.
func (s *server) overview(c *gin.Context) {
	ctx := c.Request.Context()
	now := time.Now().UTC().UnixMilli()

	var totalConnections, enabledConnections, totalPoints int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM connections`).Scan(&totalConnections); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
		return
	}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM connections WHERE enabled=1`).Scan(&enabledConnections); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
		return
	}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM points WHERE archived=0`).Scan(&totalPoints); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
		return
	}

	byProtocol := make([]gin.H, 0, 6)
	rows, err := s.db.QueryContext(ctx, `SELECT protocol,count(*) FROM connections GROUP BY protocol ORDER BY protocol`)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
		return
	}
	for rows.Next() {
		var protocol string
		var count int
		if rows.Scan(&protocol, &count) != nil {
			rows.Close()
			fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
			return
		}
		byProtocol = append(byProtocol, gin.H{"protocol": protocol, "count": count})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
		return
	}
	rows.Close()

	collectorRunning := s.collector != nil
	states := map[string]string{}
	if collectorRunning {
		states = s.collector.States()
	}

	rows, err = s.db.QueryContext(ctx, `SELECT id,name,protocol,COALESCE(description,'') FROM connections WHERE enabled=1 ORDER BY name,id LIMIT `+strconv.Itoa(overviewConnectionScanLimit+1))
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
		return
	}
	enabledRows := make([]overviewConnectionRow, 0, 64)
	for rows.Next() {
		var item overviewConnectionRow
		if rows.Scan(&item.id, &item.name, &item.protocol, &item.description) != nil {
			rows.Close()
			fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
			return
		}
		enabledRows = append(enabledRows, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		fail(c, 500, "INTERNAL_ERROR", "读取概览失败")
		return
	}
	rows.Close()
	truncated := len(enabledRows) > overviewConnectionScanLimit
	if truncated {
		enabledRows = enabledRows[:overviewConnectionScanLimit]
	}

	connected, connecting, abnormal, unknown, idle := 0, 0, 0, 0, 0
	attentionTotal := 0
	attention := make([]overviewAttentionItem, 0, overviewAttentionLimit)
	for _, item := range enabledRows {
		state := states[item.id]
		if state == "" {
			// No collector worker state for an enabled connection means there is
			// no collection task to judge (for example a connection without
			// points). It is reported as idle, not as connecting or a fault, and
			// readinessCollector deliberately ignores the same connections, so
			// the overview and /health/ready cannot contradict each other. When
			// the collector itself is stopped the state is genuinely unknown.
			if collectorRunning {
				state = "idle"
			} else {
				state = "unknown"
			}
		}
		switch state {
		case "connected":
			connected++
		case "connecting", "reconnecting":
			connecting++
		case "error", "disconnected":
			abnormal++
		case "idle":
			idle++
		default:
			unknown++
		}
		if state != "connected" && state != "idle" {
			attentionTotal++
			if len(attention) < overviewAttentionLimit {
				attention = append(attention, overviewAttentionItem{ID: item.id, Name: item.name, Protocol: item.protocol, Description: item.description, State: state})
			}
		}
	}

	historyStatus, historyDetail := "unconfigured", ""
	legacyHistorian := "unconfigured"
	if s.history != nil {
		if store := s.history.activeStore(); store != nil {
			legacyHistorian = "configured"
			historyStatus = "unknown"
			select {
			case healthProbeSlot <- struct{}{}:
				func() {
					defer func() { <-healthProbeSlot }()
					probe, cancel := context.WithTimeout(ctx, 2*time.Second)
					defer cancel()
					if err := store.Health(probe); err != nil {
						historyStatus = "unavailable"
						historyDetail = "历史数据库不可达"
					} else {
						historyStatus = "available"
					}
				}()
			default:
				historyDetail = "历史探测繁忙，状态未知"
			}
		}
	}

	queueKnown := true
	var queued, queuedBytes, dropped int64
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM history_stats WHERE key='queue_rows'`).Scan(&queued); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			queued = 0
		} else if fallback := s.db.QueryRowContext(ctx, `SELECT count(*) FROM history_outbox`).Scan(&queued); fallback != nil {
			queueKnown = false
		}
	}
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM history_stats WHERE key='queue_bytes'`).Scan(&queuedBytes); err != nil && !errors.Is(err, sql.ErrNoRows) {
		queueKnown = false
	}
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM history_stats WHERE key='dropped_full'`).Scan(&dropped); err != nil && !errors.Is(err, sql.ErrNoRows) {
		queueKnown = false
	}
	var oldest sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT created_ms FROM history_outbox ORDER BY id LIMIT 1`).Scan(&oldest); err == nil && oldest.Valid {
		// oldest is reported as milliseconds since the Unix epoch.
	}

	var overflow, failed int64
	var memoryQueued, memoryCapacity int
	if s.history != nil && s.history.hub != nil {
		v := s.history.hub.Stats()
		overflow = int64(v.Overflow)
		failed = int64(v.WriteFailed)
		memoryQueued, memoryCapacity = v.Queued, v.Capacity
	}

	warnings := make([]string, 0, 4)
	if truncated {
		warnings = append(warnings, "连接数量超过运行态汇总上限，分类计数不完整")
	}
	if historyStatus == "unavailable" {
		warnings = append(warnings, "历史数据库不可达")
	} else if historyStatus == "unknown" {
		warnings = append(warnings, "历史数据库状态未能探测")
	}
	if !queueKnown {
		warnings = append(warnings, "历史队列统计不可用")
	}
	if !collectorRunning {
		warnings = append(warnings, "采集器未启动")
	}

	collectorStatus := "stopped"
	if collectorRunning {
		collectorStatus = "running"
	}
	ok(c, gin.H{
		"generatedAt":             now,
		"connections":             totalConnections,
		"points":                  totalPoints,
		"collector":               collectorStatus,
		"historian":               legacyHistorian,
		"history":                 gin.H{"status": historyStatus, "checkedAt": now, "detail": historyDetail},
		"historyQueued":           queued,
		"historyQueuedBytes":      queuedBytes,
		"historyOldestMs":         oldest.Int64,
		"historyDropped":          dropped,
		"historyEventOverflow":    overflow,
		"historyEventWriteFailed": failed,
		"historyMemoryQueued":     memoryQueued,
		"historyMemoryCapacity":   memoryCapacity,
		"historyQueueKnown":       queueKnown,
		"connectionSummary": gin.H{
			"total":      totalConnections,
			"enabled":    enabledConnections,
			"disabled":   totalConnections - enabledConnections,
			"connected":  connected,
			"connecting": connecting,
			"abnormal":   abnormal,
			"unknown":    unknown,
			"idle":       idle,
			"scanned":    len(enabledRows),
			"truncated":  truncated,
			"partial":    truncated,
			"byProtocol": byProtocol,
		},
		"attention": gin.H{"items": attention, "total": attentionTotal, "truncated": attentionTotal > len(attention)},
		"warnings":  warnings,
	})
}

// readinessCollector reports the collector dependency from its real runtime
// state, not merely from the manager pointer. It joins the enabled connections
// with collector.States() through the pure collectorReadiness function so a
// fleet where every connection is in error cannot report ready. The query is
// bounded and any inability to inspect the enabled set is reported as unknown
// (which the readiness envelope degrades) instead of a confident ok.
func (s *server) readinessCollector(ctx context.Context) (string, string) {
	if s.collector == nil {
		return "unavailable", "采集器未启动"
	}
	if s.db == nil {
		return "unknown", "连接运行态不可用"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM connections WHERE enabled=1 ORDER BY id LIMIT `+strconv.Itoa(readinessConnectionScanLimit+1))
	if err != nil {
		return "unknown", "连接运行态不可用"
	}
	enabledIDs := make([]string, 0, 64)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return "unknown", "连接运行态不可用"
		}
		enabledIDs = append(enabledIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "unknown", "连接运行态不可用"
	}
	rows.Close()
	if len(enabledIDs) > readinessConnectionScanLimit {
		return "unknown", "启用连接过多，运行态未完整评估"
	}
	return collectorReadiness(s.collector.States(), enabledIDs, s.startedAt, time.Now().UTC())
}

// collectorReadiness derives the collector readiness status from the runtime
// connection states joined with the enabled connection IDs. It is pure so the
// full matrix is unit-testable without a running collector:
//
//   - an enabled connection in error/disconnected is a fault and degrades
//     readiness immediately;
//   - connecting/reconnecting is expected only during the startup grace; after
//     it has elapsed those connections are a degradation too;
//   - an enabled connection with no worker state (for example a connection with
//     no points, or one not reconciled yet) is not a health signal and never
//     degrades readiness by itself; the overview reports the same connections as
//     idle (not attention), keeping both operational surfaces consistent;
//   - an unexpected state value can only come from a collector bug, so it is
//     reported instead of being rendered as ready;
//   - a zero startedAt means the startup window is unknown (a server value built
//     before the field existed, or a test), so the grace is treated as elapsed.
//
// The detail text carries counts only: connection IDs, addresses and error text
// stay out of the public readiness envelope.
func collectorReadiness(states map[string]string, enabledIDs []string, startedAt, now time.Time) (string, string) {
	graceElapsed := startedAt.IsZero() || !now.Before(startedAt.Add(collectorStartupGrace))
	abnormal, connecting := 0, 0
	for _, id := range enabledIDs {
		switch states[id] {
		case "", "connected":
			// No worker state (for example a connection without points) is not
			// evidence of a fault, and connected is healthy.
		case "error", "disconnected":
			abnormal++
		case "connecting", "reconnecting":
			if graceElapsed {
				connecting++
			}
		default:
			abnormal++
		}
	}
	switch {
	case abnormal > 0 && connecting > 0:
		return "degraded", fmt.Sprintf("%d 个连接异常，%d 个连接仍在连接", abnormal, connecting)
	case abnormal > 0:
		return "degraded", fmt.Sprintf("%d 个连接异常", abnormal)
	case connecting > 0:
		return "degraded", fmt.Sprintf("%d 个连接仍在连接", connecting)
	default:
		return "ok", ""
	}
}

// readinessHistorian reports the optional historian dependency. An unconfigured
// historian is not a degradation; a configured but unreachable one is.
func (s *server) readinessHistorian(ctx context.Context) (string, string) {
	if s.history == nil {
		return "not-configured", ""
	}
	store := s.history.activeStore()
	if store == nil {
		return "not-configured", ""
	}
	select {
	case healthProbeSlot <- struct{}{}:
		defer func() { <-healthProbeSlot }()
		if err := store.Health(ctx); err != nil {
			return "unavailable", "历史数据库不可达"
		}
		return "ok", ""
	default:
		return "unknown", "历史探测繁忙"
	}
}
