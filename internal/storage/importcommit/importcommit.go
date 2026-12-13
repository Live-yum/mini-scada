// Package importcommit is the repository for the importer's own SQL. It owns the
// statements against import_batches, import_files, import_screens,
// import_candidates, import_mappings, screens, screen_versions, version_bindings
// and version_links that the staged-batch, all-or-nothing commit, per-screen
// commit, overwrite, mapping edit, staging status/report and version-import flows
// need. Reads against tables owned by other domains (points, folders) stay in
// the importer as an explicit cross-domain boundary
// (internal/importer/crossdomain.go) instead of being folded in here.
//
// The split does not change storage semantics. Callers keep their transaction
// boundary: every write takes the same *sql.Tx handle the importer already
// commits or rolls back, so a failed screen, batch commit or version import
// still leaves no partial row behind. Reads accept either *sql.DB or *sql.Tx.
// Column lists, WHERE clauses, NULL handling (an empty folder ID is still
// written as SQL NULL), optimistic-lock row-count checks and returned errors are
// unchanged; the repository never wraps a driver error, so the importer's
// existing error classification and public messages stay exactly the same.
package importcommit

import (
	"context"
	"database/sql"
)

// Execer is satisfied by both *sql.DB and *sql.Tx. Commit paths pass their
// transaction so the repository participates in the caller's rollback.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Reader is satisfied by both *sql.DB and *sql.Tx.
type Reader interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// nullableID maps the importer's empty-folder convention to the SQL NULL stored
// in screens.folder_id; root screens have always been written as NULL rather
// than an empty string.
func nullableID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// affected returns the row count of an UPDATE. The importer has always ignored
// the RowsAffected error and only compared the count with its expected value, so
// the repository keeps exactly that behaviour.
func affected(result sql.Result) int64 {
	count, _ := result.RowsAffected()
	return count
}
