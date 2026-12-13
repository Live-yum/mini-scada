package importcommit

import "context"

// Batch is one import_batches row. The select helpers fill only the columns
// their historic query read (status/mode/version or status/version); the insert
// helper writes the eight columns a new staged batch always provided.
type Batch struct {
	ID               string
	Kind             string
	Mode             string
	ConflictPolicy   string
	Status           string
	ConverterVersion string
	Version          int
	CreatedMS        int64
	UpdatedMS        int64
}

// State is the (status, version) pair commit handlers re-check inside their
// transaction, so a concurrent stage/cancel/edit is detected before any screen
// row is written.
type State struct {
	Status  string
	Version int
}

// SelectBatch reads the pre-transaction status, mode and version of a batch.
// The importer distinguishes "not found" with errors.Is(err, sql.ErrNoRows) and
// keeps its 404/500/409 mapping.
func SelectBatch(ctx context.Context, db Reader, batchID string) (Batch, error) {
	var b Batch
	err := db.QueryRowContext(ctx, "SELECT status,mode,version FROM import_batches WHERE id=?", batchID).Scan(&b.Status, &b.Mode, &b.Version)
	return b, err
}

// SelectBatchState reads status and version from inside the commit transaction.
func SelectBatchState(ctx context.Context, db Reader, batchID string) (State, error) {
	var s State
	err := db.QueryRowContext(ctx, "SELECT status,version FROM import_batches WHERE id=?", batchID).Scan(&s.Status, &s.Version)
	return s, err
}

// CountStagedBatches counts the batches still waiting for commit/cancel. The
// upload and version-import paths use it to cap how many staged batches may
// exist at once.
func CountStagedBatches(ctx context.Context, db Reader) (int, error) {
	var count int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM import_batches WHERE status='staged'`).Scan(&count)
	return count, err
}

// InsertBatch writes one import_batches row (version and other defaults are left
// to the schema, exactly like the historic INSERT).
func InsertBatch(ctx context.Context, db Execer, b Batch) error {
	_, err := db.ExecContext(ctx, `INSERT INTO import_batches(id,kind,mode,conflict_policy,status,converter_version,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?)`, b.ID, b.Kind, b.Mode, b.ConflictPolicy, b.Status, b.ConverterVersion, b.CreatedMS, b.UpdatedMS)
	return err
}

// UpdateBatchCommitted marks a staged batch committed and bumps its version
// under the caller's expectedVersion. It returns the affected row count so the
// caller keeps its existing "must be exactly 1, otherwise 409" check.
func UpdateBatchCommitted(ctx context.Context, db Execer, updatedMS int64, batchID string, expectedVersion int) (int64, error) {
	result, err := db.ExecContext(ctx, `UPDATE import_batches SET status='committed',version=version+1,updated_ms=? WHERE id=? AND status='staged' AND version=?`, updatedMS, batchID, expectedVersion)
	if err != nil {
		return 0, err
	}
	return affected(result), nil
}

// UpdateBatchCancelled marks a staged batch cancelled and bumps its version
// under the caller's expectedVersion.
func UpdateBatchCancelled(ctx context.Context, db Execer, updatedMS int64, batchID string, expectedVersion int) (int64, error) {
	result, err := db.ExecContext(ctx, `UPDATE import_batches SET status='cancelled',version=version+1,updated_ms=? WHERE id=? AND status='staged' AND version=?`, updatedMS, batchID, expectedVersion)
	if err != nil {
		return 0, err
	}
	return affected(result), nil
}

// UpdateBatchVersion bumps only the version of a staged batch. The per-screen
// commit uses it to advance the optimistic-lock version between parts without
// changing the batch status.
func UpdateBatchVersion(ctx context.Context, db Execer, updatedMS int64, batchID string, expectedVersion int) (int64, error) {
	result, err := db.ExecContext(ctx, `UPDATE import_batches SET version=version+1,updated_ms=? WHERE id=? AND status='staged' AND version=?`, updatedMS, batchID, expectedVersion)
	if err != nil {
		return 0, err
	}
	return affected(result), nil
}

// BatchMeta is the batch row the mapping endpoints and the import report read:
// kind/mode/status decide whether the batch still accepts mapping edits, and
// version is the optimistic lock the request already carries.
type BatchMeta struct {
	Kind    string
	Mode    string
	Status  string
	Version int
}

// SelectBatchMeta reads kind, mode, status and version of one batch. A missing
// batch returns sql.ErrNoRows, which the mapping endpoint maps to its 404.
func SelectBatchMeta(ctx context.Context, db Reader, batchID string) (BatchMeta, error) {
	var m BatchMeta
	err := db.QueryRowContext(ctx, "SELECT kind,mode,status,version FROM import_batches WHERE id=?", batchID).Scan(&m.Kind, &m.Mode, &m.Status, &m.Version)
	return m, err
}

// UpdateBatchVersionEditable bumps the version of a staged editable MGP batch.
// Its WHERE list is the historic mapping guard (kind, mode, status and version),
// which is stricter than UpdateBatchVersion, so a mapping edit against any other
// batch kind/mode changes no row and the caller keeps its 409.
func UpdateBatchVersionEditable(ctx context.Context, db Execer, updatedMS int64, batchID string, expectedVersion int) (int64, error) {
	result, err := db.ExecContext(ctx, `UPDATE import_batches SET version=version+1,updated_ms=? WHERE id=? AND kind='MGP' AND mode='editable' AND status='staged' AND version=?`, updatedMS, batchID, expectedVersion)
	if err != nil {
		return 0, err
	}
	return affected(result), nil
}
