package importcommit

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

var (
	batchID        = strings.Repeat("a", 32)
	batch2ID       = strings.Repeat("b", 32)
	fileID         = strings.Repeat("c", 32)
	file2ID        = strings.Repeat("d", 32)
	screenID       = strings.Repeat("e", 32)
	screen2ID      = strings.Repeat("f", 32)
	screen3ID      = strings.Repeat("1", 32)
	folderID       = strings.Repeat("2", 32)
	liveScreenID   = strings.Repeat("3", 32)
	liveScreen2ID  = strings.Repeat("4", 32)
	versionID      = strings.Repeat("5", 32)
	targetScreenID = strings.Repeat("6", 32)
	connID         = strings.Repeat("0", 32)
	pointID        = strings.Repeat("7", 32)
	candidateID    = strings.Repeat("8", 32)
	candidate2ID   = strings.Repeat("9", 32)
)

// testDB opens a real SQLite database with the production schema (including
// foreign keys and CHECK constraints) in a temporary file, so repository tests
// exercise the same SQL semantics as the service.
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "test.db"))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile("../../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	return db
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func mustCount(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var count int
	if err := db.QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return count
}

// insertStagedBatch writes the batch/file/screen rows an upload would have
// created, through the repository insert helpers themselves.
func insertStagedBatch(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	if err := InsertBatch(ctx, db, Batch{ID: batchID, Kind: "MGP", Mode: "editable", ConflictPolicy: "skip", Status: "staged", ConverterVersion: "v1", CreatedMS: 10, UpdatedMS: 20}); err != nil {
		t.Fatal(err)
	}
	if err := InsertImportFile(ctx, db, ImportFile{ID: fileID, BatchID: batchID, Name: "场景.mgp", RelativePath: "upload", SHA256: "sha", SizeBytes: 12, StorageKey: "originals/" + batchID, Status: "staged"}); err != nil {
		t.Fatal(err)
	}
	if err := InsertImportScreen(ctx, db, ImportScreen{ID: screenID, FileID: fileID, SourcePath: "source", Name: "画面一", Width: 800, Height: 600, StagingKey: "staging-digest", Status: "staged"}); err != nil {
		t.Fatal(err)
	}
}

func insertLiveScreen(t *testing.T, db *sql.DB, id, slug, name string) {
	t.Helper()
	if err := InsertScreen(context.Background(), db, Screen{ID: id, Name: name, NameNorm: name, Slug: slug, Mode: "editable", CreatedMS: 30, UpdatedMS: 30}); err != nil {
		t.Fatal(err)
	}
}

func TestBatchInsertSelectAndCount(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := InsertBatch(ctx, db, Batch{ID: batchID, Kind: "ZIP", Mode: "editable", ConflictPolicy: "skip", Status: "staged", ConverterVersion: "", CreatedMS: 10, UpdatedMS: 20}); err != nil {
		t.Fatal(err)
	}
	batch, err := SelectBatch(ctx, db, batchID)
	if err != nil {
		t.Fatal(err)
	}
	// Version stays at the schema default 1: the historic INSERT did not list it.
	if batch.Status != "staged" || batch.Mode != "editable" || batch.Version != 1 {
		t.Fatalf("SelectBatch = %+v", batch)
	}
	state, err := SelectBatchState(ctx, db, batchID)
	if err != nil || state.Status != "staged" || state.Version != 1 {
		t.Fatalf("SelectBatchState = %+v, %v", state, err)
	}
	if count, err := CountStagedBatches(ctx, db); err != nil || count != 1 {
		t.Fatalf("CountStagedBatches = %d, %v; want 1", count, err)
	}
	if err := InsertBatch(ctx, db, Batch{ID: batch2ID, Kind: "MGP", Mode: "appearance", ConflictPolicy: "rename", Status: "committed", ConverterVersion: "v2", CreatedMS: 1, UpdatedMS: 2}); err != nil {
		t.Fatal(err)
	}
	if count, err := CountStagedBatches(ctx, db); err != nil || count != 1 {
		t.Fatalf("CountStagedBatches after committed row = %d, %v; want 1", count, err)
	}
	if _, err := SelectBatch(ctx, db, targetScreenID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("SelectBatch missing row error = %v, want sql.ErrNoRows", err)
	}
}

func TestBatchUpdatesKeepOptimisticLock(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	// The per-screen part bump only advances version while the batch is staged.
	if n, err := UpdateBatchVersion(ctx, db, 100, batchID, 2); err != nil || n != 0 {
		t.Fatalf("UpdateBatchVersion wrong version = %d, %v; want 0, nil", n, err)
	}
	if n, err := UpdateBatchVersion(ctx, db, 100, batchID, 1); err != nil || n != 1 {
		t.Fatalf("UpdateBatchVersion = %d, %v; want 1, nil", n, err)
	}
	batch, err := SelectBatch(ctx, db, batchID)
	if err != nil || batch.Version != 2 || batch.Status != "staged" {
		t.Fatalf("after version bump = %+v, %v", batch, err)
	}
	// Commit re-checks the version it read; a stale expectation changes nothing.
	if n, err := UpdateBatchCommitted(ctx, db, 50, batchID, 1); err != nil || n != 0 {
		t.Fatalf("UpdateBatchCommitted stale version = %d, %v; want 0, nil", n, err)
	}
	if n, err := UpdateBatchCommitted(ctx, db, 50, batchID, 2); err != nil || n != 1 {
		t.Fatalf("UpdateBatchCommitted = %d, %v; want 1, nil", n, err)
	}
	batch, err = SelectBatch(ctx, db, batchID)
	if err != nil || batch.Status != "committed" || batch.Version != 3 {
		t.Fatalf("after commit = %+v, %v; want committed/3", batch, err)
	}
	var updatedMS int64
	if err := db.QueryRow("SELECT updated_ms FROM import_batches WHERE id=?", batchID).Scan(&updatedMS); err != nil || updatedMS != 50 {
		t.Fatalf("updated_ms = %d, %v; want 50", updatedMS, err)
	}
	// A committed batch can no longer be cancelled by a stale or fresh version.
	if n, err := UpdateBatchCancelled(ctx, db, 60, batchID, 3); err != nil || n != 0 {
		t.Fatalf("UpdateBatchCancelled on committed = %d, %v; want 0, nil", n, err)
	}
	if err := InsertBatch(ctx, db, Batch{ID: batch2ID, Kind: "MGP", Mode: "editable", ConflictPolicy: "skip", Status: "staged", CreatedMS: 1, UpdatedMS: 2}); err != nil {
		t.Fatal(err)
	}
	if n, err := UpdateBatchCancelled(ctx, db, 70, batch2ID, 1); err != nil || n != 1 {
		t.Fatalf("UpdateBatchCancelled = %d, %v; want 1, nil", n, err)
	}
	batch, err = SelectBatch(ctx, db, batch2ID)
	if err != nil || batch.Status != "cancelled" || batch.Version != 2 {
		t.Fatalf("after cancel = %+v, %v; want cancelled/2", batch, err)
	}
}

func TestBatchUpdateRollback(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := UpdateBatchCommitted(ctx, tx, 99, batchID, 1); err != nil || n != 1 {
		t.Fatalf("UpdateBatchCommitted in tx = %d, %v", n, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	batch, err := SelectBatch(ctx, db, batchID)
	if err != nil || batch.Status != "staged" || batch.Version != 1 {
		t.Fatalf("after rollback = %+v, %v; want staged/1", batch, err)
	}
}

func TestStagedRowsAndStagingKey(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	key, err := SelectStagedScreenStagingKey(ctx, db, screenID, batchID)
	if err != nil || key != "staging-digest" {
		t.Fatalf("SelectStagedScreenStagingKey = %q, %v", key, err)
	}
	// Wrong batch and wrong status are both invisible, exactly like the historic
	// join, and return sql.ErrNoRows for the caller's 400/409 branches.
	if _, err := SelectStagedScreenStagingKey(ctx, db, screenID, batch2ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong batch error = %v, want sql.ErrNoRows", err)
	}
	mustExec(t, db, "UPDATE import_screens SET status='committed' WHERE id=?", screenID)
	if _, err := SelectStagedScreenStagingKey(ctx, db, screenID, batchID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("committed screen error = %v, want sql.ErrNoRows", err)
	}
	// The staged metadata unique keys are still enforced.
	if err := InsertImportFile(ctx, db, ImportFile{ID: file2ID, BatchID: batchID, Name: "again", RelativePath: "upload", SHA256: "sha", SizeBytes: 1, StorageKey: "k", Status: "staged"}); err == nil {
		t.Fatal("duplicate (batch_id,relative_path) import_file was accepted")
	}
	mustExec(t, db, "UPDATE import_screens SET status='staged' WHERE id=?", screenID)
	if err := InsertImportScreen(ctx, db, ImportScreen{ID: screen2ID, FileID: fileID, SourcePath: "source", Name: "重复", Width: 1, Height: 1, StagingKey: "k", Status: "staged"}); err == nil {
		t.Fatal("duplicate (file_id,source_path) import_screen was accepted")
	}
}

func TestImportScreenStateUpdates(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	if err := UpdateImportScreenSkipped(ctx, db, screenID); err != nil {
		t.Fatal(err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM import_screens WHERE id=? AND status='skipped'", screenID); got != 1 {
		t.Fatalf("skipped rows = %d", got)
	}
	// The status guard keeps a second transition a no-op, not an error.
	if err := UpdateImportScreenSkipped(ctx, db, screenID); err != nil {
		t.Fatalf("repeat skip = %v", err)
	}
	if err := UpdateImportScreenFailed(ctx, db, screenID); err != nil {
		t.Fatalf("failed transition after skip = %v", err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM import_screens WHERE id=? AND status='skipped'", screenID); got != 1 {
		t.Fatalf("failed update changed a non-staged row: skipped=%d", got)
	}

	// Commit links the staged screen to an existing live screen and version.
	insertLiveScreen(t, db, liveScreenID, "live-one", "既有画面")
	if err := InsertScreenVersion(ctx, db, ScreenVersion{ID: versionID, ScreenID: liveScreenID, Revision: 1, SceneJSON: `{"objects":[]}`, SceneSHA256: "sha", CreatedMS: 1, Note: "import"}); err != nil {
		t.Fatal(err)
	}
	if err := UpdateImportScreenCommitted(ctx, db, liveScreenID, versionID, screenID); err != nil {
		t.Fatal(err)
	}
	var target, version string
	if err := db.QueryRow("SELECT target_screen_id,version_id FROM import_screens WHERE id=?", screenID).Scan(&target, &version); err != nil || target != liveScreenID || version != versionID {
		t.Fatalf("committed link = %q/%q, %v", target, version, err)
	}
	// A commit link to a missing screen still fails on the foreign key.
	if err := UpdateImportScreenCommitted(ctx, db, targetScreenID, versionID, screenID); err == nil {
		t.Fatal("missing target screen was accepted by the foreign key")
	}
}

func TestSkipStagedScreensAndCleanupIDs(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := InsertBatch(ctx, db, Batch{ID: batch2ID, Kind: "MGP", Mode: "editable", ConflictPolicy: "skip", Status: "staged", CreatedMS: 1, UpdatedMS: 2}); err != nil {
		t.Fatal(err)
	}
	if err := InsertImportFile(ctx, db, ImportFile{ID: file2ID, BatchID: batch2ID, Name: "f", RelativePath: "upload", SHA256: "sha", SizeBytes: 1, StorageKey: "k", Status: "staged"}); err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{screenID: "committed", screen2ID: "staged", screen3ID: "failed"}
	for id, status := range statuses {
		if err := InsertImportScreen(ctx, db, ImportScreen{ID: id, FileID: file2ID, SourcePath: id, Name: id, Width: 1, Height: 1, StagingKey: "k", Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	if err := UpdateImportScreensSkippedByBatch(ctx, db, batch2ID); err != nil {
		t.Fatal(err)
	}
	if err := UpdateImportScreensSkippedByBatch(ctx, db, batch2ID); err != nil {
		t.Fatalf("repeat batch skip = %v", err)
	}
	var staged int
	if err := db.QueryRow("SELECT count(*) FROM import_screens WHERE file_id=? AND status='staged'", file2ID).Scan(&staged); err != nil || staged != 0 {
		t.Fatalf("staged rows after batch skip = %d, %v", staged, err)
	}
	ids, err := SelectCleanupScreenIDs(ctx, db, batch2ID)
	if err != nil {
		t.Fatal(err)
	}
	// Failed screens keep their staged file; committed and skipped do not.
	// The historic query had no ORDER BY, so compare as a set.
	got := map[string]bool{}
	for _, id := range ids {
		got[id] = true
	}
	if len(ids) != 2 || !got[screenID] || !got[screen2ID] || got[screen3ID] {
		t.Fatalf("SelectCleanupScreenIDs = %v", ids)
	}
	if ids, err := SelectCleanupScreenIDs(ctx, db, batchID); err != nil || len(ids) != 0 {
		t.Fatalf("cleanup for empty batch = %v, %v; want empty", ids, err)
	}
}
