package importer

// This file is the importer's explicit boundary to the points and folders
// domains, which are owned by other backend packages. The importer owns the
// import staging/commit tables (through internal/storage/importcommit) and must
// not grow SQL against tables other domains own. The reads below are required by
// import business rules:
//
//   - staging commit handlers validate that an optional target folder exists;
//   - a mapping confirmation checks the selected point's live type to build the
//     same binding op the editor would;
//   - an import commit records a warning when an action references a missing
//     point (no runtime reference is fabricated) or an archived point (the
//     binding is kept so restoring the point repairs the action);
//   - the candidate-match endpoint ranks live points by name/code/address/alias
//     so the operator sees the same candidates the editor suggests.
//
// They stay here, deliberately, as cross-domain read adapters over the same
// *sql.DB/*sql.Tx the handlers already hold, instead of being folded into
// importcommit: importcommit must not own points/folders SQL, and the importer
// keeps its existing error and status-code mapping for these reads. When
// points/folders repositories land, only this file changes.

import (
	"context"
	"database/sql"
)

// folderExists reports whether the target folder still exists. The historic
// check mapped both a query failure and "not exactly one row" to the same 400
// ("目标目录不存在"), so callers only need the boolean plus error.
func folderExists(ctx context.Context, db *sql.DB, folderID string) (bool, error) {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM folders WHERE id=?", folderID).Scan(&count); err != nil {
		return false, err
	}
	return count == 1, nil
}

// pointType reads the type of a live (non-archived) point for the mapping
// compatibility check. A missing or archived point returns sql.ErrNoRows.
func pointType(ctx context.Context, tx *sql.Tx, pointID string) (string, error) {
	var typ string
	err := tx.QueryRowContext(ctx, "SELECT type FROM points WHERE id=? AND archived=0", pointID).Scan(&typ)
	return typ, err
}

// pointArchived reads the archived flag of an action's referenced point. A
// missing point returns sql.ErrNoRows, which the commit reports as a warning
// diagnostic instead of failing the import.
func pointArchived(ctx context.Context, tx *sql.Tx, pointID string) (int, error) {
	var archived int
	err := tx.QueryRowContext(ctx, "SELECT archived FROM points WHERE id=?", pointID).Scan(&archived)
	return archived, err
}

// candidatePointRow is one live point and its optional alias used by the
// candidate-match ranking. Alias is nullable because point_aliases is a LEFT
// JOIN and a point may have no alias row.
type candidatePointRow struct {
	ID           string
	Code         string
	Name         string
	ConnectionID string
	Connection   string
	Device       string
	Address      string
	Type         string
	Enabled      bool
	Alias        sql.NullString
}

// loadCandidatePoints reads the live points (and at most one alias row each)
// that candidate matching ranks. The historic query caps the result at 200001
// rows so the handler can reject an oversized point set with 413; the
// connection filter keeps the empty-string-or-connection predicate form, so an
// empty filter reads every live point.
func loadCandidatePoints(ctx context.Context, db *sql.DB, connection string) ([]candidatePointRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT p.id,p.code,p.name,p.connection_id,c.name,p.device_label,p.source_key,p.type,p.enabled,a.alias FROM points p JOIN connections c ON c.id=p.connection_id LEFT JOIN point_aliases a ON a.point_id=p.id WHERE p.archived=0 AND (?='' OR p.connection_id=?) ORDER BY p.id LIMIT 200001`, connection, connection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []candidatePointRow
	for rows.Next() {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		var row candidatePointRow
		var enabled int
		if err = rows.Scan(&row.ID, &row.Code, &row.Name, &row.ConnectionID, &row.Connection, &row.Device, &row.Address, &row.Type, &enabled, &row.Alias); err != nil {
			return nil, err
		}
		row.Enabled = enabled != 0
		out = append(out, row)
	}
	return out, rows.Err()
}
