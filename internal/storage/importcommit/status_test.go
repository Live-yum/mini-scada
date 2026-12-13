package importcommit

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// extraBatchID is only used by these tests; it stays away from the shared
// fixture prefixes so a row from one test cannot be mistaken for another.
var extraBatchID = strings.Repeat("e", 30) + "11"

func TestStagedBatchAndScreenStatusReads(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	// A second staged batch is older; a committed batch must never be listed.
	if err := InsertBatch(ctx, db, Batch{ID: batch2ID, Kind: "ZIP", Mode: "appearance", ConflictPolicy: "rename", Status: "staged", CreatedMS: 5, UpdatedMS: 6}); err != nil {
		t.Fatal(err)
	}
	if err := InsertBatch(ctx, db, Batch{ID: extraBatchID, Kind: "HT", Mode: "editable", ConflictPolicy: "skip", Status: "committed", CreatedMS: 99, UpdatedMS: 100}); err != nil {
		t.Fatal(err)
	}
	batches, err := ListStagedBatches(ctx, db, 101)
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 2 || batches[0].ID != batchID || batches[1].ID != batch2ID {
		t.Fatalf("ListStagedBatches = %+v", batches)
	}
	if batches[0].Kind != "MGP" || batches[0].Mode != "editable" || batches[0].Status != "staged" || batches[0].Version != 1 || batches[0].CreatedMS != 10 {
		t.Fatalf("first staged batch = %+v", batches[0])
	}
	// The caller passes limit+1 (101) to detect truncation, so a smaller limit
	// simply returns that many rows without an error.
	if limited, err := ListStagedBatches(ctx, db, 1); err != nil || len(limited) != 1 || limited[0].ID != batchID {
		t.Fatalf("limited ListStagedBatches = %+v, %v", limited, err)
	}
	status, err := SelectBatchStatus(ctx, db, batchID)
	if err != nil || status.Kind != "MGP" || status.Mode != "editable" || status.Status != "staged" || status.Version != 1 || status.CreatedMS != 10 {
		t.Fatalf("SelectBatchStatus = %+v, %v", status, err)
	}
	if _, err := SelectBatchStatus(ctx, db, extraBatchID+"x"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing batch status error = %v, want sql.ErrNoRows", err)
	}
	// Screen rows keep source-path ordering and the staged digest.
	if err := InsertImportScreen(ctx, db, ImportScreen{ID: screen2ID, FileID: fileID, SourcePath: "source-2", Name: "画面二", Width: 10, Height: 10, StagingKey: "second-digest", Status: "staged"}); err != nil {
		t.Fatal(err)
	}
	screens, err := ListStagedScreenStatuses(ctx, db, batchID, 101)
	if err != nil {
		t.Fatal(err)
	}
	if len(screens) != 2 || screens[0].ID != screenID || screens[0].SourcePath != "source" || screens[0].Name != "画面一" || screens[0].Status != "staged" || screens[0].StagingKey != "staging-digest" {
		t.Fatalf("ListStagedScreenStatuses = %+v", screens)
	}
	if screens[1].ID != screen2ID || screens[1].StagingKey != "second-digest" {
		t.Fatalf("second screen row = %+v", screens[1])
	}
	if limited, err := ListStagedScreenStatuses(ctx, db, batchID, 1); err != nil || len(limited) != 1 || limited[0].ID != screenID {
		t.Fatalf("limited screen statuses = %+v, %v", limited, err)
	}
	if empty, err := ListStagedScreenStatuses(ctx, db, extraBatchID, 101); err != nil || len(empty) != 0 {
		t.Fatalf("empty batch screens = %+v, %v", empty, err)
	}
}

func TestImportReportReads(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	insertPointFixture(t, db)
	seedCandidate(t, db, candidateID, screenID, "候选一", "pending")
	seedCandidate(t, db, candidate2ID, screenID, "候选二", "confirmed")
	if err := InsertMapping(ctx, db, ConfirmedMapping{CandidateID: candidate2ID, ObjectID: "obj-2", Property: "text", PointID: pointID}, 3); err != nil {
		t.Fatal(err)
	}
	if err := InsertImportScreen(ctx, db, ImportScreen{ID: screen2ID, FileID: fileID, SourcePath: "source-2", Name: "画面二", Width: 10, Height: 10, StagingKey: "other", Status: "staged"}); err != nil {
		t.Fatal(err)
	}
	seedCandidate(t, db, thirdCandidateID, screen2ID, "候选三", "pending")
	mustExec(t, db, "UPDATE import_candidates SET raw_expression='POINT(\"X1\")' WHERE id=?", candidateID)
	counts, err := ListScreenCandidateCounts(ctx, db, batchID)
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 2 {
		t.Fatalf("screen candidate counts = %+v", counts)
	}
	if counts[0].ID != screenID || counts[0].Name != "画面一" || counts[0].SourcePath != "source" || counts[0].Status != "staged" || counts[0].Total != 2 || counts[0].Confirmed != 1 || counts[0].Pending != 1 {
		t.Fatalf("first screen counts = %+v", counts[0])
	}
	if counts[1].ID != screen2ID || counts[1].Total != 1 || counts[1].Confirmed != 0 || counts[1].Pending != 1 {
		t.Fatalf("second screen counts = %+v", counts[1])
	}
	pending, err := ListPendingCandidates(ctx, db, batchID, 501)
	if err != nil {
		t.Fatal(err)
	}
	// Pending candidates only, ordered by source path then candidate id; the
	// missing raw expression/coordinates read as empty/zero through COALESCE.
	if len(pending) != 2 || pending[0].ID != candidateID || pending[1].ID != thirdCandidateID {
		t.Fatalf("ListPendingCandidates = %+v", pending)
	}
	if pending[0].RawExpression != `POINT("X1")` || pending[0].X != 0 || pending[0].Y != 0 || pending[0].ScreenName != "画面一" {
		t.Fatalf("first pending candidate = %+v", pending[0])
	}
	if pending[1].RawExpression != "" || pending[1].ScreenName != "画面二" {
		t.Fatalf("second pending candidate = %+v", pending[1])
	}
	if limited, err := ListPendingCandidates(ctx, db, batchID, 1); err != nil || len(limited) != 1 {
		t.Fatalf("limited pending candidates = %+v, %v", limited, err)
	}
	if none, err := ListPendingCandidates(ctx, db, extraBatchID, 501); err != nil || len(none) != 0 {
		t.Fatalf("empty pending candidates = %+v, %v", none, err)
	}
}

func TestStagedAssetAndRetryReads(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	key, version, err := SelectStagedScreenAssetState(ctx, db, batchID, screenID)
	if err != nil || key != "staging-digest" || version != 1 {
		t.Fatalf("SelectStagedScreenAssetState = %q/%d, %v", key, version, err)
	}
	if _, _, err := SelectStagedScreenAssetState(ctx, db, batchID, screen2ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong screen asset state error = %v, want sql.ErrNoRows", err)
	}
	if _, _, err := SelectStagedScreenAssetState(ctx, db, batch2ID, screenID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong batch asset state error = %v, want sql.ErrNoRows", err)
	}
	retry, err := SelectRetryScreen(ctx, db, batchID, screenID)
	if err != nil || retry.Kind != "MGP" || retry.Mode != "editable" || retry.BatchStatus != "staged" || retry.ScreenStatus != "staged" || retry.FileID != fileID || retry.SourcePath != "source" || retry.Name != "画面一" || retry.StagingKey != "staging-digest" || retry.Width != 800 || retry.Height != 600 {
		t.Fatalf("SelectRetryScreen = %+v, %v", retry, err)
	}
	if _, err := SelectRetryScreen(ctx, db, batchID, screen2ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown retry screen error = %v, want sql.ErrNoRows", err)
	}
	// Asset state only accepts a staged batch and a staged screen.
	mustExec(t, db, "UPDATE import_screens SET status='committed' WHERE id=?", screenID)
	if _, _, err := SelectStagedScreenAssetState(ctx, db, batchID, screenID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("committed screen asset state error = %v, want sql.ErrNoRows", err)
	}
	mustExec(t, db, "UPDATE import_screens SET status='staged' WHERE id=?", screenID)
	mustExec(t, db, "UPDATE import_batches SET status='committed' WHERE id=?", batchID)
	if _, _, err := SelectStagedScreenAssetState(ctx, db, batchID, screenID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("committed batch asset state error = %v, want sql.ErrNoRows", err)
	}
	// The retry read is still available after commit: the handler decides which
	// batch/screen states may retry.
	mustExec(t, db, "UPDATE import_screens SET status='failed' WHERE id=?", screenID)
	if retry, err := SelectRetryScreen(ctx, db, batchID, screenID); err != nil || retry.BatchStatus != "committed" || retry.ScreenStatus != "failed" {
		t.Fatalf("committed retry read = %+v, %v", retry, err)
	}
}

func TestImportScreenCancelAndRetryState(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	// Cancel only matches a still-staged screen of the given batch.
	if n, err := UpdateImportScreenCancelled(ctx, db, screenID, batch2ID); err != nil || n != 0 {
		t.Fatalf("wrong batch cancel = %d, %v; want 0", n, err)
	}
	if n, err := UpdateImportScreenCancelled(ctx, db, screenID, batchID); err != nil || n != 1 {
		t.Fatalf("UpdateImportScreenCancelled = %d, %v; want 1", n, err)
	}
	if n, err := UpdateImportScreenCancelled(ctx, db, screenID, batchID); err != nil || n != 0 {
		t.Fatalf("repeat cancel = %d, %v; want 0", n, err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM import_screens WHERE id=? AND status='cancelled'", screenID); got != 1 {
		t.Fatalf("cancelled rows = %d", got)
	}
	// Retry only moves a failed screen; any other state is left untouched and
	// still reports no error.
	if err := InsertImportScreen(ctx, db, ImportScreen{ID: screen2ID, FileID: fileID, SourcePath: "source-2", Name: "画面二", Width: 10, Height: 10, StagingKey: "other", Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	if err := UpdateImportScreenRetried(ctx, db, screen2ID); err != nil {
		t.Fatal(err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM import_screens WHERE id=? AND status='retried'", screen2ID); got != 1 {
		t.Fatalf("retried rows = %d", got)
	}
	if err := UpdateImportScreenRetried(ctx, db, screen2ID); err != nil {
		t.Fatalf("repeat retry = %v", err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM import_screens WHERE id=? AND status='retried'", screen2ID); got != 1 {
		t.Fatalf("retried rows after repeat = %d", got)
	}
	if err := UpdateImportScreenRetried(ctx, db, screenID); err != nil || mustCount(t, db, "SELECT count(*) FROM import_screens WHERE id=? AND status='cancelled'", screenID) != 1 {
		t.Fatalf("retry changed a non-failed screen: %v", err)
	}
	// Both updates participate in the caller's transaction: a rollback restores
	// the previous screen status.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertImportScreen(ctx, tx, ImportScreen{ID: screen3ID, FileID: fileID, SourcePath: "source-3", Name: "画面三", Width: 10, Height: 10, StagingKey: "third", Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	if err := UpdateImportScreenRetried(ctx, tx, screen3ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM import_screens WHERE id=?", screen3ID); got != 0 {
		t.Fatalf("rolled back retried screen rows = %d", got)
	}
}

func TestOriginalFileAndScreenModeVersionReads(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	original, err := SelectOriginalFile(ctx, db, batchID)
	if err != nil || original.Name != "场景.mgp" || original.SizeBytes != 12 || original.StorageKey != "originals/"+batchID {
		t.Fatalf("SelectOriginalFile = %+v, %v", original, err)
	}
	// The download endpoint also serves a committed batch's retained original.
	mustExec(t, db, "UPDATE import_batches SET status='committed' WHERE id=?", batchID)
	if original, err = SelectOriginalFile(ctx, db, batchID); err != nil || original.Name != "场景.mgp" {
		t.Fatalf("committed SelectOriginalFile = %+v, %v", original, err)
	}
	// A batch without a retained file (or a terminal non-served status) reads as
	// sql.ErrNoRows so the handler keeps its 404.
	if err := InsertBatch(ctx, db, Batch{ID: batch2ID, Kind: "MGP", Mode: "editable", ConflictPolicy: "skip", Status: "staged", CreatedMS: 1, UpdatedMS: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := SelectOriginalFile(ctx, db, batch2ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("file-less batch original error = %v, want sql.ErrNoRows", err)
	}
	insertLiveScreen(t, db, liveScreenID, "live-screen", "既有画面")
	mode, version, err := SelectScreenModeVersion(ctx, db, liveScreenID)
	if err != nil || mode != "editable" || version != 1 {
		t.Fatalf("SelectScreenModeVersion = %q/%d, %v", mode, version, err)
	}
	if _, _, err := SelectScreenModeVersion(ctx, db, targetScreenID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing screen mode error = %v, want sql.ErrNoRows", err)
	}
}

func TestStatusReadsOnClosedDatabase(t *testing.T) {
	db := testDB(t)
	insertStagedBatch(t, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := ListStagedBatches(ctx, db, 101); err == nil {
		t.Fatal("ListStagedBatches on a closed database returned no error")
	}
	if _, err := SelectBatchStatus(ctx, db, batchID); err == nil {
		t.Fatal("SelectBatchStatus on a closed database returned no error")
	}
	if _, err := ListScreenCandidateCounts(ctx, db, batchID); err == nil {
		t.Fatal("ListScreenCandidateCounts on a closed database returned no error")
	}
	if _, _, err := SelectStagedScreenAssetState(ctx, db, batchID, screenID); err == nil {
		t.Fatal("SelectStagedScreenAssetState on a closed database returned no error")
	}
	if _, err := SelectOriginalFile(ctx, db, batchID); err == nil {
		t.Fatal("SelectOriginalFile on a closed database returned no error")
	}
	if err := UpdateImportScreenRetried(ctx, db, screenID); err == nil {
		t.Fatal("UpdateImportScreenRetried on a closed database returned no error")
	}
	if _, err := DeleteMappingsByCandidate(ctx, db, candidateID); err == nil {
		t.Fatal("DeleteMappingsByCandidate on a closed database returned no error")
	}
}
