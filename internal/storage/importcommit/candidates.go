package importcommit

import (
	"context"
	"database/sql"
)

// Candidate is one import_candidates row created while an MGP batch is staged.
// SourceObjectID is any because the converter's object_id may be a JSON number
// or string and the historic INSERT passed it through unchanged; X/Y are
// pointers because the converter may omit a position and the columns stay SQL
// NULL then.
type Candidate struct {
	ID             string
	ImportScreenID string
	SourceObjectID any
	Name           string
	X              *float64
	Y              *float64
	Source         string
	Confidence     string
	DetailsJSON    string
	Status         string
}

// InsertCandidate writes one import_candidates row inside the caller's staging
// transaction. An invalid details_json is rejected by the schema CHECK and the
// driver error is returned unchanged.
func InsertCandidate(ctx context.Context, db Execer, c Candidate) error {
	_, err := db.ExecContext(ctx, `INSERT INTO import_candidates(id,import_screen_id,source_object_id,name,x,y,source,confidence,details_json,status) VALUES(?,?,?,?,?,?,?,?,?,?)`, c.ID, c.ImportScreenID, c.SourceObjectID, c.Name, c.X, c.Y, c.Source, c.Confidence, c.DetailsJSON, c.Status)
	return err
}

// SelectStagedScreenVersion reads the batch version behind one staged screen.
// The candidate list endpoint uses it as an existence check; a screen from
// another batch, a non-staged batch or a non-staged screen returns
// sql.ErrNoRows, which the importer maps to its existing 404/500 split.
func SelectStagedScreenVersion(ctx context.Context, db Reader, screenID, batchID string) (int, error) {
	var version int
	err := db.QueryRowContext(ctx, `SELECT b.version FROM import_screens s JOIN import_files f ON f.id=s.file_id JOIN import_batches b ON b.id=f.batch_id WHERE s.id=? AND b.id=? AND b.status='staged' AND s.status='staged'`, screenID, batchID).Scan(&version)
	return version, err
}

// CandidateMapping is one candidate of the staged candidate list: the
// mapping columns are NULL when the candidate has not been confirmed yet.
type CandidateMapping struct {
	ID             string
	Name           string
	SourceObjectID string
	Source         string
	Confidence     string
	X              sql.NullFloat64
	Y              sql.NullFloat64
	ObjectID       sql.NullString
	Property       sql.NullString
	PointID        sql.NullString
}

// ImportCandidateRow is one candidate persisted for a committed import screen,
// kept after the staged batch is gone so the editor can still propose bindings.
type ImportCandidateRow struct {
	ID             string
	Name           string
	SourceObjectID string
	Source         string
	Confidence     string
	X              sql.NullFloat64
	Y              sql.NullFloat64
	Status         string
	DetailsJSON    string
}

// SelectCandidatesByTargetScreen lists every candidate extracted for the given
// live screen through a committed import, in candidate-id order.
func SelectCandidatesByTargetScreen(ctx context.Context, db Reader, screenID string, limit int) ([]ImportCandidateRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.id,c.name,COALESCE(CAST(c.source_object_id AS TEXT),''),c.source,c.confidence,c.x,c.y,c.status,c.details_json FROM import_candidates c WHERE c.import_screen_id IN (SELECT id FROM import_screens WHERE target_screen_id=?) ORDER BY c.id LIMIT ?`, screenID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportCandidateRow
	for rows.Next() {
		var c ImportCandidateRow
		if err = rows.Scan(&c.ID, &c.Name, &c.SourceObjectID, &c.Source, &c.Confidence, &c.X, &c.Y, &c.Status, &c.DetailsJSON); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SelectCandidateMappings reads one page of candidates for a staged screen in
// candidate-id order with the confirmed mapping, if any. The historic page size
// is 101 so one extra row signals "more" without a count query; the offset is
// caller-controlled and the importer still caps it at 10000.
func SelectCandidateMappings(ctx context.Context, db Reader, screenID string, offset int) ([]CandidateMapping, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.id,c.name,COALESCE(c.source_object_id,''),COALESCE(c.source,''),c.confidence,c.x,c.y,m.object_id,m.property,m.point_id FROM import_candidates c LEFT JOIN import_mappings m ON m.candidate_id=c.id WHERE c.import_screen_id=? ORDER BY c.id LIMIT 101 OFFSET ?`, screenID, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CandidateMapping
	for rows.Next() {
		var c CandidateMapping
		if err = rows.Scan(&c.ID, &c.Name, &c.SourceObjectID, &c.Source, &c.Confidence, &c.X, &c.Y, &c.ObjectID, &c.Property, &c.PointID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SelectCandidateStagedName reads the name of a candidate that still belongs to
// a staged batch and a staged screen. The name is the match target of the
// candidate-point search; a wrong batch or status returns sql.ErrNoRows, which
// the importer maps to its existing 404.
func SelectCandidateStagedName(ctx context.Context, db Reader, candidateID, batchID string) (string, error) {
	var name string
	err := db.QueryRowContext(ctx, `SELECT c.name FROM import_candidates c JOIN import_screens s ON s.id=c.import_screen_id JOIN import_files f ON f.id=s.file_id JOIN import_batches b ON b.id=f.batch_id WHERE c.id=? AND b.id=? AND b.status='staged' AND s.status='staged'`, candidateID, batchID).Scan(&name)
	return name, err
}

// UpdateCandidateStatusBumpVersion moves one candidate to status (confirmed or
// pending) and bumps its version. The mapping endpoints do not check the row
// count here, so only the driver error is returned.
func UpdateCandidateStatusBumpVersion(ctx context.Context, db Execer, status, candidateID string) error {
	_, err := db.ExecContext(ctx, `UPDATE import_candidates SET status=?,version=version+1 WHERE id=?`, status, candidateID)
	return err
}
