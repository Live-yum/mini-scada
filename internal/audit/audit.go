// Package audit owns the Mini SCADA audit-trail domain model and its storage
// queries.
//
// Two invariants make the trail safe to expose: the action vocabulary is a fixed
// allow-list (legacy or corrupted rows are reported as "other"/"other") and
// object IDs/outcomes are sanitised before they leave the database. Both live
// here so every reader shares one implementation.
//
// HTTP concerns (status codes, headers, pagination parameters, the single-export
// gate) stay in internal/transport/http, and the middleware that records audited
// operations stays in internal/transport because it is coupled to the gin router
// and the route templates.
package audit

import (
	"context"
	"database/sql"
	"time"
)

// Rows is the audit retention window: the table intentionally rolls over and
// never holds more than the newest 10,000 rows.
const Rows = 10000

// Action is one fixed (action, object type) vocabulary entry.
type Action struct {
	Action     string
	ObjectType string
}

// Actions is the only audited action vocabulary, keyed by the literal route
// template. No request body, raw URL, response text, or credentials are ever
// copied into audit storage.
var Actions = map[string]Action{
	"POST /api/v1/component-templates":                     {"component_template_create", "component_template"},
	"PUT /api/v1/component-templates/:id/archived":         {"component_template_archive", "component_template"},
	"POST /api/v1/auth/password":                           {"password_change", "admin"},
	"POST /api/v1/audit/export":                            {"audit_export", "admin"},
	"PATCH /api/v1/settings":                               {"settings_update", "settings"},
	"POST /api/v1/settings/test":                           {"settings_test", "settings"},
	"POST /api/v1/system/collector/resync":                 {"collector_resync", "collector"},
	"POST /api/v1/backups":                                 {"backup_create", "backup"},
	"POST /api/v1/backups/:id/restore":                     {"backup_restore", "backup"},
	"POST /api/v1/connections":                             {"connection_create", "connection"},
	"PATCH /api/v1/connections/:id":                        {"connection_edit", "connection"},
	"PUT /api/v1/connections/:id/credentials":              {"connection_credentials", "connection"},
	"DELETE /api/v1/connections/:id":                       {"connection_delete", "connection"},
	"POST /api/v1/connections/:id/simulated-points":        {"simulator_create", "connection"},
	"POST /api/v1/connections/:id/import-points":           {"opcua_point_import", "connection"},
	"POST /api/v1/connections/:id/start":                   {"connection_start", "connection"},
	"POST /api/v1/connections/:id/stop":                    {"connection_stop", "connection"},
	"POST /api/v1/connections/:id/restart":                 {"connection_restart", "connection"},
	"POST /api/v1/connections/:id/test":                    {"connection_test", "connection"},
	"POST /api/v1/connections/:id/duplicate":               {"connection_duplicate", "connection"},
	"POST /api/v1/points":                                  {"point_create", "point"},
	"PATCH /api/v1/points/:id":                             {"point_edit", "point"},
	"DELETE /api/v1/points/:id":                            {"point_archive", "point"},
	"POST /api/v1/points/batch":                            {"point_batch", "point"},
	"POST /api/v1/point-imports/preview":                   {"point_import_preview", "import"},
	"POST /api/v1/point-imports/:id/commit":                {"point_import_commit", "import"},
	"POST /api/v1/screens":                                 {"screen_create", "screen"},
	"POST /api/v1/trend-groups":                            {"trend_group_create", "trend_group"},
	"PUT /api/v1/trend-groups/:id":                         {"trend_group_update", "trend_group"},
	"DELETE /api/v1/trend-groups/:id":                      {"trend_group_delete", "trend_group"},
	"PATCH /api/v1/screens/:id":                            {"screen_edit", "screen"},
	"DELETE /api/v1/screens/:id":                           {"screen_delete", "screen"},
	"POST /api/v1/screens/:id/duplicate":                   {"screen_duplicate", "screen"},
	"POST /api/v1/screens/folders":                         {"folder_create", "folder"},
	"PATCH /api/v1/screens/folders/:id":                    {"folder_edit", "folder"},
	"DELETE /api/v1/screens/folders/:id":                   {"folder_delete", "folder"},
	"POST /api/v1/screens/:id/tokens":                      {"view_token_create", "screen"},
	"DELETE /api/v1/screens/:id/tokens/:tokenId":           {"view_token_revoke", "screen"},
	"PUT /api/v1/screens/:id/draft":                        {"screen_save", "screen"},
	"POST /api/v1/screens/:id/publish":                     {"screen_publish", "screen"},
	"POST /api/v1/screens/:id/unpublish":                   {"screen_unpublish", "screen"},
	"POST /api/v1/screens/:id/versions/:versionId/restore": {"screen_restore", "screen"},
	"POST /api/v1/screens/:id/assets":                      {"asset_add", "screen"},
	"POST /api/v1/screens/:id/bindings":                    {"screen_binding_add", "screen"},
	"POST /api/v1/screens/:id/bindings/remove":             {"screen_binding_remove", "screen"},
	"POST /api/v1/screens/:id/import-zip":                  {"screen_import_zip", "screen"},
	"POST /api/v1/screens/:id/import":                      {"screen_import_draft", "screen"},
	"POST /api/v1/screens/import-batch":                    {"screen_import_batch", "screen"},
	"POST /api/v1/connection-imports/commit":               {"connection_import_commit", "connection"},
	"POST /api/v1/imports/stage":                           {"screen_import_stage", "import"},
	"POST /api/v1/imports":                                 {"screen_import_stage", "import"},
	"POST /api/v1/imports/version":                         {"screen_version_import", "import"},
	"POST /api/v1/imports/:id/mappings":                    {"screen_import_mapping", "import"},
	"POST /api/v1/imports/:id/mappings/batch":              {"screen_import_mapping", "import"},
	"POST /api/v1/imports/:id/commit":                      {"screen_import_commit", "import"},
	"POST /api/v1/imports/:id/commit/per-screen":           {"screen_import_commit", "import"},
	"POST /api/v1/imports/:id/cancel":                      {"screen_import_cancel", "import"},
	"DELETE /api/v1/import-tasks/:id":                      {"screen_import_cancel", "import"},
	"POST /api/v1/imports/:id/screens/:screen/cancel":      {"screen_import_screen_cancel", "import"},
	"POST /api/v1/imports/:id/screens/:screen/retry":       {"screen_import_screen_retry", "import"},

	"POST /api/v1/alarms/rules":                               {"alarm_rule_create", "alarm_rule"},
	"PUT /api/v1/alarms/rules/:id/enabled":                    {"alarm_rule_set_enabled", "alarm_rule"},
	"POST /api/v1/alarms/rules/:id/activations/:sequence/ack": {"alarm_acknowledge", "alarm_rule"},
}

// SafeID returns s only when it is a 32-character lowercase hex object ID.
// Anything else (a route path that is not an ID, a legacy row, a corrupted
// value) becomes the empty string so it cannot leak into list/export output.
func SafeID(s string) string {
	if len(s) != 32 {
		return ""
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return ""
		}
	}
	return s
}

// Sanitize maps a stored row onto the fixed vocabulary. Audit output is a fixed
// vocabulary even for legacy or corrupted rows: an unknown action pair becomes
// other/other, an unknown outcome becomes "unknown", and a non-ID object is
// dropped.
func Sanitize(action, objectType, id, outcome string) (string, string, string, string) {
	known := false
	for _, a := range Actions {
		if action == a.Action && objectType == a.ObjectType {
			known = true
			break
		}
	}
	if !known {
		action, objectType = "other", "other"
	}
	if outcome != "success" && outcome != "failed" {
		outcome = "unknown"
	}
	return action, objectType, SafeID(id), outcome
}

func nowMs() int64 { return time.Now().UTC().UnixMilli() }

// Append inserts one fixed-vocabulary audit row and rolls the table over to the
// newest Rows rows in the same transaction. It is deliberately best-effort and
// separate from the operation transaction: a missing audit row does not imply
// the operation did not occur.
func Append(ctx context.Context, db *sql.DB, action Action, id, outcome string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome,details_json) VALUES(?,?,?,?,?,'{}')`, nowMs(), action.Action, action.ObjectType, id, outcome)
	if err != nil {
		return err
	}
	// Bound this table to the latest Rows rows, in the same transaction as
	// insertion. The audit trail intentionally rolls over instead of growing forever.
	_, err = tx.ExecContext(ctx, `DELETE FROM audit_logs WHERE id <= (SELECT id FROM audit_logs ORDER BY id DESC LIMIT 1 OFFSET ?)`, Rows)
	if err != nil {
		return err
	}
	return tx.Commit()
}
