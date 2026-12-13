package importcommit

import "context"

// StagedBatch is one row of the staged-batch list the import page polls.
type StagedBatch struct {
	ID        string
	Kind      string
	Mode      string
	Status    string
	Version   int
	CreatedMS int64
}

// ListStagedBatches lists the batches still waiting for commit or cancel,
// newest first. The caller passes limit+1 (the historic 101) to detect
// truncation, so this helper never decides the response shape itself.
func ListStagedBatches(ctx context.Context, db Reader, limit int) ([]StagedBatch, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,kind,mode,status,version,created_ms FROM import_batches WHERE status='staged' ORDER BY created_ms DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StagedBatch
	for rows.Next() {
		var b StagedBatch
		if err = rows.Scan(&b.ID, &b.Kind, &b.Mode, &b.Status, &b.Version, &b.CreatedMS); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BatchStatus is the batch detail header of the staged status endpoint. The
// created timestamp is kept as epoch milliseconds, exactly as stored.
type BatchStatus struct {
	Kind      string
	Mode      string
	Status    string
	Version   int
	CreatedMS int64
}

// SelectBatchStatus reads the detail header of one batch. A missing batch
// returns sql.ErrNoRows, which the importer maps to its existing 404.
func SelectBatchStatus(ctx context.Context, db Reader, batchID string) (BatchStatus, error) {
	var b BatchStatus
	err := db.QueryRowContext(ctx, "SELECT kind,mode,status,version,created_ms FROM import_batches WHERE id=?", batchID).Scan(&b.Kind, &b.Mode, &b.Status, &b.Version, &b.CreatedMS)
	return b, err
}

// StagedScreenStatus is one screen row of the batch detail. StagingKey is the
// digest the endpoint re-verifies before reading the staged scene.
type StagedScreenStatus struct {
	ID         string
	SourcePath string
	Name       string
	Status     string
	StagingKey string
}

// ListStagedScreenStatuses reads the screens of one batch in source-path order.
// The caller passes limit+1 (the historic 101) so an oversized batch is
// rejected without a separate count.
func ListStagedScreenStatuses(ctx context.Context, db Reader, batchID string, limit int) ([]StagedScreenStatus, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id,s.source_path,s.name,s.status,s.staging_key FROM import_screens s JOIN import_files f ON f.id=s.file_id WHERE f.batch_id=? ORDER BY s.source_path LIMIT ?`, batchID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StagedScreenStatus
	for rows.Next() {
		var s StagedScreenStatus
		if err = rows.Scan(&s.ID, &s.SourcePath, &s.Name, &s.Status, &s.StagingKey); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ScreenCandidateCount is one row of the import report's per-screen summary:
// the total candidates and how many are confirmed/pending.
type ScreenCandidateCount struct {
	ID         string
	Name       string
	SourcePath string
	Status     string
	Total      int
	Confirmed  int
	Pending    int
}

// ListScreenCandidateCounts groups the candidates of a batch per screen in
// source-path order. The three counts are the historic correlated subqueries,
// so a screen without candidates still appears with three zeroes.
func ListScreenCandidateCounts(ctx context.Context, db Reader, batchID string) ([]ScreenCandidateCount, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id,s.name,s.source_path,s.status,(SELECT count(*) FROM import_candidates c WHERE c.import_screen_id=s.id),(SELECT count(*) FROM import_candidates c WHERE c.import_screen_id=s.id AND c.status='confirmed'),(SELECT count(*) FROM import_candidates c WHERE c.import_screen_id=s.id AND c.status='pending') FROM import_screens s JOIN import_files f ON f.id=s.file_id WHERE f.batch_id=? ORDER BY s.source_path`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScreenCandidateCount
	for rows.Next() {
		var s ScreenCandidateCount
		if err = rows.Scan(&s.ID, &s.Name, &s.SourcePath, &s.Status, &s.Total, &s.Confirmed, &s.Pending); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PendingCandidate is one unresolved candidate of the import report. Coordinates
// are already COALESCEd to 0 by the query, matching the historic response.
type PendingCandidate struct {
	ID             string
	Name           string
	SourceObjectID string
	RawExpression  string
	Confidence     string
	X              float64
	Y              float64
	ScreenName     string
}

// ListPendingCandidates reads the still-pending candidates of a batch in
// source-path and candidate order. The caller passes limit+1 (the historic 501)
// and truncates at 500 itself.
func ListPendingCandidates(ctx context.Context, db Reader, batchID string, limit int) ([]PendingCandidate, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.id,c.name,COALESCE(c.source_object_id,''),COALESCE(c.raw_expression,''),c.confidence,COALESCE(c.x,0),COALESCE(c.y,0),s.name FROM import_candidates c JOIN import_screens s ON s.id=c.import_screen_id JOIN import_files f ON f.id=s.file_id WHERE f.batch_id=? AND c.status='pending' ORDER BY s.source_path,c.id LIMIT ?`, batchID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingCandidate
	for rows.Next() {
		var c PendingCandidate
		if err = rows.Scan(&c.ID, &c.Name, &c.SourceObjectID, &c.RawExpression, &c.Confidence, &c.X, &c.Y, &c.ScreenName); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SelectStagedScreenAssetState reads the staging digest and batch version that
// gate a staged image asset. The batch must still be staged and the screen still
// staged; any other state returns sql.ErrNoRows and the importer keeps its 404.
func SelectStagedScreenAssetState(ctx context.Context, db Reader, batchID, screenID string) (string, int64, error) {
	var stagingKey string
	var version int64
	err := db.QueryRowContext(ctx, `SELECT s.staging_key,b.version FROM import_screens s JOIN import_files f ON f.id=s.file_id JOIN import_batches b ON b.id=f.batch_id WHERE b.id=? AND s.id=? AND b.status='staged' AND s.status='staged'`, batchID, screenID).Scan(&stagingKey, &version)
	return stagingKey, version, err
}

// RetryScreen is the committed batch's failed screen that a retry copies into a
// new staged batch: the batch/file/screen literals the INSERTs record come from
// here. Width/Height are COALESCEd to 0 because the columns are NOT NULL.
type RetryScreen struct {
	Kind         string
	Mode         string
	BatchStatus  string
	ScreenStatus string
	FileID       string
	SourcePath   string
	Name         string
	StagingKey   string
	Width        float64
	Height       float64
}

// SelectRetryScreen reads the batch and screen a retry request targets. A screen
// that is not part of the batch returns sql.ErrNoRows, which the importer maps
// to its existing 404.
func SelectRetryScreen(ctx context.Context, db Reader, batchID, screenID string) (RetryScreen, error) {
	var r RetryScreen
	err := db.QueryRowContext(ctx, `SELECT b.kind,b.mode,b.status,s.status,COALESCE(s.file_id,''),COALESCE(s.source_path,''),COALESCE(s.name,''),COALESCE(s.staging_key,''),COALESCE(s.width,0),COALESCE(s.height,0) FROM import_batches b JOIN import_files f ON f.batch_id=b.id JOIN import_screens s ON s.file_id=f.id WHERE b.id=? AND s.id=?`, batchID, screenID).Scan(&r.Kind, &r.Mode, &r.BatchStatus, &r.ScreenStatus, &r.FileID, &r.SourcePath, &r.Name, &r.StagingKey, &r.Width, &r.Height)
	return r, err
}
