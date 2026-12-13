package importcommit

import "context"

// ConfirmedMapping is one confirmed import_mappings row joined through its
// candidate to the staged screen whose scene the commit is applying.
type ConfirmedMapping struct {
	CandidateID string
	ObjectID    string
	Property    string
	PointID     string
}

// SelectConfirmedMappings reads the mappings confirmed for one import screen in
// candidate order. The commit asks for one row over the maximum so an oversized
// state is rejected instead of applied; an empty screen returns no rows and no
// error, which the commit treats as "apply the scene unchanged".
func SelectConfirmedMappings(ctx context.Context, db Reader, importScreenID string, limit int) ([]ConfirmedMapping, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.candidate_id,m.object_id,m.property,m.point_id FROM import_mappings m JOIN import_candidates c ON c.id=m.candidate_id WHERE c.import_screen_id=? ORDER BY m.candidate_id LIMIT ?`, importScreenID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ConfirmedMapping
	for rows.Next() {
		var m ConfirmedMapping
		if err = rows.Scan(&m.CandidateID, &m.ObjectID, &m.Property, &m.PointID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MappingCandidate is the staged screen the single-mapping endpoint resolves
// through a candidate: the staging digest is re-checked before the write so a
// concurrent restage is detected.
type MappingCandidate struct {
	ScreenID   string
	StagingKey string
	Mode       string
	Version    int
}

// SelectMappingCandidate resolves one candidate to its staged screen for the
// single-mapping endpoint. The historic join requires an MGP batch, a staged
// batch and a staged screen; any mismatch returns sql.ErrNoRows, which the
// importer maps to its existing 409.
func SelectMappingCandidate(ctx context.Context, db Reader, candidateID, batchID string) (MappingCandidate, error) {
	var m MappingCandidate
	err := db.QueryRowContext(ctx, `SELECT s.id,s.staging_key,b.mode,b.version FROM import_candidates c JOIN import_screens s ON s.id=c.import_screen_id JOIN import_files f ON f.id=s.file_id JOIN import_batches b ON b.id=f.batch_id WHERE c.id=? AND b.id=? AND b.kind='MGP' AND b.status='staged' AND s.status='staged'`, candidateID, batchID).Scan(&m.ScreenID, &m.StagingKey, &m.Mode, &m.Version)
	return m, err
}

// CandidateScreenState is the screen behind one batch-mapping action. The caller
// still rejects a screen that is no longer staged; the endpoint keeps that
// single 409 branch for missing candidates and non-staged screens alike.
type CandidateScreenState struct {
	ScreenID   string
	StagingKey string
	Status     string
}

// SelectCandidateScreenState resolves a batch-mapping candidate to its screen
// inside the batch. A candidate that is not part of the batch returns
// sql.ErrNoRows.
func SelectCandidateScreenState(ctx context.Context, db Reader, candidateID, batchID string) (CandidateScreenState, error) {
	var s CandidateScreenState
	err := db.QueryRowContext(ctx, `SELECT s.id,s.staging_key,s.status FROM import_candidates c JOIN import_screens s ON s.id=c.import_screen_id JOIN import_files f ON f.id=s.file_id WHERE c.id=? AND f.batch_id=?`, candidateID, batchID).Scan(&s.ScreenID, &s.StagingKey, &s.Status)
	return s, err
}

// SelectCandidateScreenStagingKey re-reads the staging digest of a candidate's
// staged screen inside the mapping transaction. A changed candidate, screen or
// batch returns sql.ErrNoRows, which the caller maps to its existing 409.
func SelectCandidateScreenStagingKey(ctx context.Context, db Reader, candidateID, screenID, batchID string) (string, error) {
	var stagingKey string
	err := db.QueryRowContext(ctx, `SELECT s.staging_key FROM import_candidates c JOIN import_screens s ON s.id=c.import_screen_id JOIN import_files f ON f.id=s.file_id WHERE c.id=? AND s.id=? AND f.batch_id=? AND s.status='staged'`, candidateID, screenID, batchID).Scan(&stagingKey)
	return stagingKey, err
}

// DeleteMappingsByCandidate removes the confirmed mapping of one candidate and
// returns the affected row count; the importer keeps requiring exactly one row
// so a candidate without a mapping is still reported as a conflict.
func DeleteMappingsByCandidate(ctx context.Context, db Execer, candidateID string) (int64, error) {
	result, err := db.ExecContext(ctx, `DELETE FROM import_mappings WHERE candidate_id=?`, candidateID)
	if err != nil {
		return 0, err
	}
	return affected(result), nil
}

// InsertMapping writes one confirmed import_mappings row. A duplicate
// (candidate_id,object_id,property), a missing point or any other constraint
// violation returns the driver error unchanged.
func InsertMapping(ctx context.Context, db Execer, m ConfirmedMapping, confirmedMS int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO import_mappings(candidate_id,object_id,property,point_id,confirmed_ms) VALUES(?,?,?,?,?)`, m.CandidateID, m.ObjectID, m.Property, m.PointID, confirmedMS)
	return err
}

// CountMappingsForBatch counts the confirmations currently stored in one batch.
// The mapping endpoints compare it with their 1000-mapping cap and the import
// report prints it unchanged.
func CountMappingsForBatch(ctx context.Context, db Reader, batchID string) (int, error) {
	var count int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM import_mappings m JOIN import_candidates c ON c.id=m.candidate_id JOIN import_screens s ON s.id=c.import_screen_id JOIN import_files f ON f.id=s.file_id WHERE f.batch_id=?`, batchID).Scan(&count)
	return count, err
}

// CountMappingConflicts counts the mappings that would collide with a new
// confirmation: the same candidate already mapped, or the same object property
// already mapped on the same screen. The caller rejects any non-zero count.
func CountMappingConflicts(ctx context.Context, db Reader, batchID, candidateID, screenID, objectID, property string) (int, error) {
	var count int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM import_mappings m JOIN import_candidates c ON c.id=m.candidate_id JOIN import_screens s ON s.id=c.import_screen_id JOIN import_files f ON f.id=s.file_id WHERE f.batch_id=? AND (m.candidate_id=? OR (s.id=? AND m.object_id=? AND m.property=?))`, batchID, candidateID, screenID, objectID, property).Scan(&count)
	return count, err
}
