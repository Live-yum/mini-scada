// Package connectionlog owns the Mini SCADA connection-state log domain model
// and its storage queries.
//
// Transitions are recorded with a fixed vocabulary only; raw driver errors or
// payloads are never stored, so the log cannot leak credentials or message
// bodies. Unknown values read back from legacy or corrupted rows are rewritten
// to that vocabulary, and the table rolls over like the audit trail instead of
// growing forever.
//
// HTTP concerns (query parameter validation, status codes and the wire
// envelope) stay in internal/transport/http. The non-blocking writer goroutine
// stays in internal/transport because it is wired into the collector
// composition root; this package only provides the write transaction.
package connectionlog

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
)

// Rows is the connection-state log retention window: the table intentionally
// rolls over and never holds more than the newest 10,000 rows.
const Rows = 10000

// States is the fixed connection-state vocabulary. Anything outside this map is
// reported as "unknown".
var States = map[string]bool{
	"disabled": true, "disconnected": true, "connecting": true,
	"connected": true, "reconnecting": true, "error": true,
}

// Reasons is the fixed transition-reason vocabulary. Anything outside this map
// is reported as "other".
var Reasons = map[string]bool{
	"worker_started": true, "sample_ok": true, "read_error": true,
	"modbus_tcp_reply": true, "modbus_tcp_no_reply": true, "opcua_session_reply": true, "opcua_transport_unavailable": true,
	"mqtt_subscription_ready": true, "mqtt_subscription_unavailable": true,
	"configuration_changed": true, "server_shutdown": true, "sync_failed": true,
	"mqtt_point_limit": true,
	// 采集器逐连接配置隔离（B05/B06）使用的原因码：单连接坏配置/坏凭据不再
	// 让整次 reconcile 失败，这些原因码需要出现在连接事件面板中而不是折叠为 other。
	"configuration_invalid": true, "credentials_unavailable": true,
}

// Sanitize maps an incoming or stored (state, reason) pair onto the fixed
// vocabulary. Unknown values become unknown/other. Matching is case-sensitive,
// exactly like the vocabulary itself.
func Sanitize(state, reason string) (string, string) {
	if !States[state] {
		state = "unknown"
	}
	if !Reasons[reason] {
		reason = "other"
	}
	return state, reason
}

// ValidConnectionID reports whether s is a 32-character lowercase hex
// connection ID, the only shape the management API generates.
func ValidConnectionID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// ParseTime accepts epoch milliseconds or RFC3339 timestamps (any offset) and
// returns UTC milliseconds. The value 0 means "no filter" to List.
func ParseTime(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 0 {
		return v, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return 0, err
	}
	return t.UTC().UnixMilli(), nil
}

// Item is one sanitized connection event as returned by the list endpoint. ID is
// the decimal row ID; it stays a string because the historical JSON pagination
// cursor is a string.
type Item struct {
	ID           string
	ConnectionID string
	TimeMs       int64
	State        string
	Reason       string
}

// Query selects one page of connection events. Zero values mean "no filter" for
// ConnectionID/State/From/To/Before. Limit must be at least 1; the HTTP boundary
// validates the 1..100 public range before calling List.
type Query struct {
	ConnectionID string
	State        string
	From         int64
	To           int64
	Before       int64
	Limit        int
}

// List returns at most q.Limit events ordered newest first. Before is an
// exclusive cursor: zero starts at the newest row, a positive value returns rows
// strictly older than that ID. more reports whether older rows exist beyond the
// page.
//
// Every row is passed through Sanitize, so legacy or corrupted rows can never
// leak an unknown state or a raw reason string.
func List(ctx context.Context, db *sql.DB, q Query) (items []Item, more bool, err error) {
	limit := q.Limit
	if limit < 1 {
		limit = 1 // defensive; the HTTP boundary already validates 1..100
	}
	rows, err := db.QueryContext(ctx, "SELECT id,connection_id,time_ms,state,reason FROM connection_events"+
		" WHERE (?='' OR connection_id=?) AND (?='' OR state=?) AND (?=0 OR time_ms>=?) AND (?=0 OR time_ms<?)"+
		" AND (?=0 OR id<?) ORDER BY id DESC LIMIT ?",
		q.ConnectionID, q.ConnectionID, q.State, q.State, q.From, q.From, q.To, q.To, q.Before, q.Before, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items = make([]Item, 0, limit+1)
	for rows.Next() {
		var id, stamp int64
		var connectionID, state, reason string
		if err = rows.Scan(&id, &connectionID, &stamp, &state, &reason); err != nil {
			return nil, false, err
		}
		state, reason = Sanitize(state, reason)
		items = append(items, Item{ID: strconv.FormatInt(id, 10), ConnectionID: connectionID, TimeMs: stamp, State: state, Reason: reason})
	}
	if err = rows.Err(); err != nil {
		return nil, false, err
	}
	if len(items) > limit {
		items = items[:limit]
		more = true
	}
	return items, more, nil
}

func nowMs() int64 { return time.Now().UTC().UnixMilli() }

// Append inserts one sanitized transition and rolls the table over to the newest
// Rows rows in the same transaction. It is deliberately best-effort and called
// from the recorder goroutine: a missing row never affects collection.
func Append(ctx context.Context, db *sql.DB, connectionID, state, reason string) error {
	state, reason = Sanitize(state, reason)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO connection_events(connection_id,time_ms,state,reason) VALUES(?,?,?,?)", connectionID, nowMs(), state, reason); err != nil {
		return err
	}
	// Bound this table to the latest Rows rows, in the same transaction as
	// insertion. The log intentionally rolls over instead of growing forever.
	if _, err = tx.ExecContext(ctx, "DELETE FROM connection_events WHERE id <= (SELECT id FROM connection_events ORDER BY id DESC LIMIT 1 OFFSET ?)", Rows); err != nil {
		return err
	}
	return tx.Commit()
}
