// Package imports is the import-diagnostics repository. It owns the SQL
// against the import_diagnostics table so importer handlers no longer build the
// INSERT/SELECT statements themselves.
//
// The split does not change storage semantics: callers still pass their own
// *sql.Tx when diagnostics must commit or roll back together with the staged
// batch/screen they describe, nullable columns stay NULL when their pointer is
// nil, and the default details_json stays '{}'.
package imports

import (
	"context"
	"database/sql"
)

// Diagnostic is one import_diagnostics row.
//
// FileID, ImportScreenID and SourceObjectID are pointers because the table
// allows NULL for all three: batch-level findings have no screen, and action
// findings have no file. An empty DetailsJSON means the column default '{}'.
type Diagnostic struct {
	BatchID        string
	FileID         *string
	ImportScreenID *string
	SourceObjectID *string
	Severity       string
	Code           string
	Message        string
	DetailsJSON    string
}

// Execer is satisfied by both *sql.DB and *sql.Tx. Diagnostics written during a
// staged batch use the transaction so a rolled-back batch leaves no orphan
// finding; independent bookkeeping may use the database handle.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Queryer is satisfied by both *sql.DB and *sql.Tx.
type Queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Ref returns a pointer to value for a nullable diagnostic column.
func Ref(value string) *string {
	return &value
}

// Insert writes one diagnostic row. The severity values are the table's
// CHECK values (info/warning/error); an invalid one is rejected by SQLite and
// returned to the caller unchanged.
func Insert(ctx context.Context, exec Execer, d Diagnostic) error {
	details := d.DetailsJSON
	if details == "" {
		details = "{}"
	}
	_, err := exec.ExecContext(ctx, "INSERT INTO import_diagnostics(batch_id,file_id,import_screen_id,source_object_id,severity,code,message,details_json) VALUES(?,?,?,?,?,?,?,?)",
		d.BatchID, nullable(d.FileID), nullable(d.ImportScreenID), nullable(d.SourceObjectID), d.Severity, d.Code, d.Message, details)
	return err
}

// nullable converts a pointer column value to the database argument form.
func nullable(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// ListBatch returns up to limit diagnostics for a batch in insertion (id)
// order. It is the read used by the staged status endpoint, which passes
// limit+1 to detect truncation before rejecting oversized reports.
func ListBatch(ctx context.Context, db Queryer, batchID string, limit int) ([]Diagnostic, error) {
	rows, err := db.QueryContext(ctx, "SELECT batch_id,file_id,import_screen_id,source_object_id,severity,code,message,details_json FROM import_diagnostics WHERE batch_id=? ORDER BY id LIMIT ?", batchID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Diagnostic
	for rows.Next() {
		var d Diagnostic
		var fileID, screenID, objectID, details sql.NullString
		if err = rows.Scan(&d.BatchID, &fileID, &screenID, &objectID, &d.Severity, &d.Code, &d.Message, &details); err != nil {
			return nil, err
		}
		if fileID.Valid {
			d.FileID = Ref(fileID.String)
		}
		if screenID.Valid {
			d.ImportScreenID = Ref(screenID.String)
		}
		if objectID.Valid {
			d.SourceObjectID = Ref(objectID.String)
		}
		if details.Valid {
			d.DetailsJSON = details.String
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListByTargetScreen returns the diagnostics of every import screen that was
// committed onto the given live screen, newest first. The editor's import
// diagnostics panel reads it after a single-screen import, independent of the
// staged batch's lifetime.
func ListByTargetScreen(ctx context.Context, db Queryer, screenID string, limit int) ([]Diagnostic, error) {
	rows, err := db.QueryContext(ctx, "SELECT batch_id,file_id,import_screen_id,source_object_id,severity,code,message,details_json FROM import_diagnostics WHERE import_screen_id IN (SELECT id FROM import_screens WHERE target_screen_id=?) ORDER BY id DESC LIMIT ?", screenID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Diagnostic
	for rows.Next() {
		var d Diagnostic
		var fileID, screenID, objectID, details sql.NullString
		if err = rows.Scan(&d.BatchID, &fileID, &screenID, &objectID, &d.Severity, &d.Code, &d.Message, &details); err != nil {
			return nil, err
		}
		if fileID.Valid {
			d.FileID = Ref(fileID.String)
		}
		if screenID.Valid {
			d.ImportScreenID = Ref(screenID.String)
		}
		if objectID.Valid {
			d.SourceObjectID = Ref(objectID.String)
		}
		if details.Valid {
			d.DetailsJSON = details.String
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Count summarizes diagnostics with the same severity and code.
type Count struct {
	Severity string
	Code     string
	Count    int
}

// CountsBySeverityCode groups a batch's diagnostics by severity and code,
// largest groups first. It backs the import report's diagnostics summary and
// keeps the historic GROUP BY/ORDER BY shape.
func CountsBySeverityCode(ctx context.Context, db Queryer, batchID string) ([]Count, error) {
	rows, err := db.QueryContext(ctx, "SELECT severity,code,count(*) FROM import_diagnostics WHERE batch_id=? GROUP BY severity,code ORDER BY count(*) DESC", batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Count
	for rows.Next() {
		var c Count
		if err = rows.Scan(&c.Severity, &c.Code, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
