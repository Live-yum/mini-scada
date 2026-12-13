package importcommit

import "context"

// ImportFile is one import_files row created while a batch is staged.
type ImportFile struct {
	ID           string
	BatchID      string
	Name         string
	RelativePath string
	SHA256       string
	SizeBytes    int64
	StorageKey   string
	Status       string
}

// InsertImportFile writes one import_files row.
func InsertImportFile(ctx context.Context, db Execer, f ImportFile) error {
	_, err := db.ExecContext(ctx, `INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,?,?,?,?,?,?)`, f.ID, f.BatchID, f.Name, f.RelativePath, f.SHA256, f.SizeBytes, f.StorageKey, f.Status)
	return err
}

// ImportScreen is one import_screens row: the staged scene metadata that a
// commit turns into a live screen plus an immutable version.
type ImportScreen struct {
	ID         string
	FileID     string
	SourcePath string
	Name       string
	Width      float64
	Height     float64
	StagingKey string
	Status     string
}

// InsertImportScreen writes one import_screens row.
func InsertImportScreen(ctx context.Context, db Execer, s ImportScreen) error {
	_, err := db.ExecContext(ctx, `INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,?,?,?,?,?,?)`, s.ID, s.FileID, s.SourcePath, s.Name, s.Width, s.Height, s.StagingKey, s.Status)
	return err
}

// SelectStagedScreenStagingKey reads the staging digest of a screen that still
// belongs to the staged batch. The join through import_files keeps a screen from
// another batch invisible even if its ID were guessed; a wrong status or batch
// returns sql.ErrNoRows, which the importer maps to its existing 400/409.
func SelectStagedScreenStagingKey(ctx context.Context, db Reader, screenID, batchID string) (string, error) {
	var stagingKey string
	err := db.QueryRowContext(ctx, `SELECT s.staging_key FROM import_screens s JOIN import_files f ON f.id=s.file_id WHERE s.id=? AND f.batch_id=? AND s.status='staged'`, screenID, batchID).Scan(&stagingKey)
	return stagingKey, err
}

// SelectCleanupScreenIDs lists the screens whose staged file may be removed once
// the batch is terminal. Failed screens keep their staged file so an explicit
// retry can copy it into a new batch; every other state is cleaned up. The
// historic cleanup was best effort and ignored per-row scan errors, so this
// helper returns the readable IDs without failing the response.
func SelectCleanupScreenIDs(ctx context.Context, db Reader, batchID string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id FROM import_screens s JOIN import_files f ON f.id=s.file_id WHERE f.batch_id=? AND s.status<>'failed'`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// UpdateImportScreenSkipped marks one still-staged screen skipped: the conflict
// policy asked to leave the target alone without failing the rest of the batch.
func UpdateImportScreenSkipped(ctx context.Context, db Execer, screenID string) error {
	_, err := db.ExecContext(ctx, "UPDATE import_screens SET status='skipped' WHERE id=? AND status='staged'", screenID)
	return err
}

// UpdateImportScreenFailed marks one still-staged screen failed so the
// per-screen strategy can continue with the remaining screens.
func UpdateImportScreenFailed(ctx context.Context, db Execer, screenID string) error {
	_, err := db.ExecContext(ctx, "UPDATE import_screens SET status='failed' WHERE id=? AND status='staged'", screenID)
	return err
}

// UpdateImportScreenCommitted links the staged screen to the live screen and
// version the commit created.
func UpdateImportScreenCommitted(ctx context.Context, db Execer, targetScreenID, versionID, importScreenID string) error {
	_, err := db.ExecContext(ctx, `UPDATE import_screens SET status='committed',target_screen_id=?,version_id=? WHERE id=?`, targetScreenID, versionID, importScreenID)
	return err
}

// UpdateImportScreensSkippedByBatch marks every screen of a batch that is still
// staged as skipped, so a final commit leaves no screen in limbo.
func UpdateImportScreensSkippedByBatch(ctx context.Context, db Execer, batchID string) error {
	_, err := db.ExecContext(ctx, `UPDATE import_screens SET status='skipped' WHERE file_id IN (SELECT id FROM import_files WHERE batch_id=?) AND status='staged'`, batchID)
	return err
}

// UpdateImportScreenCancelled marks one still-staged screen of a batch cancelled.
// The batch scope is part of the condition so a screen ID from another batch is
// never touched; the caller keeps its "affected must be 1, otherwise 409" check.
func UpdateImportScreenCancelled(ctx context.Context, db Execer, screenID, batchID string) (int64, error) {
	result, err := db.ExecContext(ctx, `UPDATE import_screens SET status='cancelled' WHERE id=? AND status='staged' AND file_id IN (SELECT id FROM import_files WHERE batch_id=?)`, screenID, batchID)
	if err != nil {
		return 0, err
	}
	return affected(result), nil
}

// UpdateImportScreenRetried marks the failed screen that a retry copied into a
// new staged batch. A screen that is no longer failed is left untouched.
func UpdateImportScreenRetried(ctx context.Context, db Execer, screenID string) error {
	_, err := db.ExecContext(ctx, "UPDATE import_screens SET status='retried' WHERE id=? AND status='failed'", screenID)
	return err
}

// OriginalFile is the retained original upload of a batch: the download
// endpoint reads the name, stored size and storage key before streaming it.
type OriginalFile struct {
	Name       string
	SizeBytes  int64
	StorageKey string
}

// SelectOriginalFile reads the original file row of a staged or committed batch.
// A batch without a retained original (or an unknown batch) returns
// sql.ErrNoRows, which the download endpoint maps to its 404.
func SelectOriginalFile(ctx context.Context, db Reader, batchID string) (OriginalFile, error) {
	var f OriginalFile
	err := db.QueryRowContext(ctx, `SELECT f.name,f.size_bytes,f.storage_key FROM import_files f JOIN import_batches b ON b.id=f.batch_id WHERE f.batch_id=? AND b.status IN ('staged','committed')`, batchID).Scan(&f.Name, &f.SizeBytes, &f.StorageKey)
	return f, err
}
