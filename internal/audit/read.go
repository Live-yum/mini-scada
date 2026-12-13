package audit

import (
	"context"
	"database/sql"
	"strconv"
)

// Item is one redacted audit row as returned by the list endpoint.
type Item struct {
	ID         string
	TimeMs     int64
	Action     string
	ObjectType string
	ObjectID   string
	Outcome    string
}

// List returns at most limit rows ordered newest first. before is an exclusive
// cursor: zero starts at the newest row, a positive value returns rows strictly
// older than that ID. more reports whether older rows exist beyond the page.
//
// Every row is passed through Sanitize, so legacy or corrupted rows can never
// leak an unknown action, an outcome outside success/failed, or a non-ID object.
func List(ctx context.Context, db *sql.DB, before int64, limit int) (items []Item, more bool, err error) {
	return ListScope(ctx, db, before, limit, "", "")
}

// ListScope applies the same exact scope before cursor pagination.
func ListScope(ctx context.Context, db *sql.DB, before int64, limit int, objectID, outcomeFilter string) (items []Item, more bool, err error) {
	rows, err := db.QueryContext(ctx, `SELECT id,time_ms,action,object_type,object_id,outcome FROM audit_logs WHERE (?=0 OR id<?) AND (?='' OR object_id=?) AND (?='' OR outcome=?) ORDER BY id DESC LIMIT ?`, before, before, objectID, objectID, outcomeFilter, outcomeFilter, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items = make([]Item, 0, limit+1)
	for rows.Next() {
		var id, stamp int64
		var action, objectType, outcome string
		var objectID sql.NullString
		if err = rows.Scan(&id, &stamp, &action, &objectType, &objectID, &outcome); err != nil {
			return nil, false, err
		}
		// Only return the known, non-sensitive vocabulary, including for old or
		// imported rows that were not created by this process.
		action, objectType, safeID, outcome := Sanitize(action, objectType, objectID.String, outcome)
		items = append(items, Item{ID: strconv.FormatInt(id, 10), TimeMs: stamp, Action: action, ObjectType: objectType, ObjectID: safeID, Outcome: outcome})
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

// ExportRows returns the newest Rows rows as CSV field slices (header excluded).
// truncated reports that older rows exist beyond the export window. Text fields
// from legacy rows are length-bounded in SQL before being materialised in Go.
func ExportRows(ctx context.Context, db *sql.DB) (records [][]string, truncated bool, err error) {
	rows, err := db.QueryContext(ctx, `SELECT id,time_ms,CASE WHEN length(action)<=128 THEN action ELSE '' END,CASE WHEN length(object_type)<=128 THEN object_type ELSE '' END,CASE WHEN length(object_id)=32 THEN object_id ELSE '' END,CASE WHEN length(outcome)<=128 THEN outcome ELSE '' END FROM audit_logs ORDER BY id DESC LIMIT ?`, Rows+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	records = make([][]string, 0, Rows)
	for rows.Next() {
		if len(records) == Rows {
			truncated = true
			break
		}
		var id, stamp int64
		var action, objectType, outcome string
		var objectID sql.NullString
		if err = rows.Scan(&id, &stamp, &action, &objectType, &objectID, &outcome); err != nil {
			return nil, false, err
		}
		action, objectType, safeID, outcome := Sanitize(action, objectType, objectID.String, outcome)
		records = append(records, []string{strconv.FormatInt(id, 10), strconv.FormatInt(stamp, 10), action, objectType, safeID, outcome})
	}
	if err = rows.Err(); err != nil {
		return nil, false, err
	}
	return records, truncated, nil
}
