package importcommit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// seedCandidate writes one staged candidate through the repository, the same
// way the upload path does, so later reads exercise a real import_candidates row.
func seedCandidate(t *testing.T, db *sql.DB, id, screenID, name, status string) {
	t.Helper()
	if err := InsertCandidate(context.Background(), db, Candidate{ID: id, ImportScreenID: screenID, Name: name, Confidence: "unknown", DetailsJSON: "{}", Status: status}); err != nil {
		t.Fatalf("insert candidate %s: %v", id, err)
	}
}

func TestInsertCandidateKeepsNullColumnsAndCheck(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	// The converter may omit the source object, coordinates and details: they
	// stay SQL NULL exactly like the historic upload INSERT.
	if err := InsertCandidate(ctx, db, Candidate{ID: candidateID, ImportScreenID: screenID, Name: "候选一", Confidence: "unknown", DetailsJSON: "{}", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	var sourceNull, xNull, yNull bool
	var details, status string
	var version int
	if err := db.QueryRow("SELECT source_object_id IS NULL,x IS NULL,y IS NULL,details_json,status,version FROM import_candidates WHERE id=?", candidateID).Scan(&sourceNull, &xNull, &yNull, &details, &status, &version); err != nil {
		t.Fatalf("read null candidate: %v", err)
	}
	if !sourceNull || !xNull || !yNull || details != "{}" || status != "pending" || version != 1 {
		t.Fatalf("candidate columns = sourceNull:%v xNull:%v yNull:%v details:%q status:%q version:%d", sourceNull, xNull, yNull, details, status, version)
	}
	// A converter-provided object id may be a JSON number; coordinates are
	// stored as REAL when present.
	xValue, yValue := 12.5, -3.0
	candidate := Candidate{ID: candidate2ID, ImportScreenID: screenID, SourceObjectID: "obj-42", Name: "候选二", X: &xValue, Y: &yValue, Source: "src", Confidence: "exact", DetailsJSON: "[1]", Status: "pending"}
	if err := InsertCandidate(ctx, db, candidate); err != nil {
		t.Fatal(err)
	}
	var object string
	var storedX, storedY float64
	if err := db.QueryRow("SELECT source_object_id,x,y FROM import_candidates WHERE id=?", candidate2ID).Scan(&object, &storedX, &storedY); err != nil || object != "obj-42" || storedX != xValue || storedY != yValue {
		t.Fatalf("candidate values = %q/%v/%v, %v", object, storedX, storedY, err)
	}
	// Primary-key conflicts and the details_json CHECK keep failing the insert.
	if err := InsertCandidate(ctx, db, Candidate{ID: candidateID, ImportScreenID: screenID, Name: "重复", Confidence: "unknown", DetailsJSON: "{}", Status: "pending"}); err == nil {
		t.Fatal("duplicate candidate id was accepted")
	}
	if err := InsertCandidate(ctx, db, Candidate{ID: thirdCandidateID, ImportScreenID: screenID, Name: "坏JSON", Confidence: "unknown", DetailsJSON: "not-json", Status: "pending"}); err == nil {
		t.Fatal("invalid details_json was accepted")
	}
	// A candidate row rolled back with its staging transaction leaves no row.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertCandidate(ctx, tx, Candidate{ID: strings.Repeat("a", 30) + "05", ImportScreenID: screenID, Name: "回滚", Confidence: "unknown", DetailsJSON: "{}", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := mustCount(t, db, "SELECT count(*) FROM import_candidates"); got != 2 {
		t.Fatalf("candidates after rollback = %d, want 2", got)
	}
}

func TestCandidateReadsRequireStagedBatch(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	seedCandidate(t, db, candidateID, screenID, "候选一", "pending")
	if version, err := SelectStagedScreenVersion(ctx, db, screenID, batchID); err != nil || version != 1 {
		t.Fatalf("SelectStagedScreenVersion = %d, %v; want 1", version, err)
	}
	if name, err := SelectCandidateStagedName(ctx, db, candidateID, batchID); err != nil || name != "候选一" {
		t.Fatalf("SelectCandidateStagedName = %q, %v", name, err)
	}
	// Wrong batch, committed batch and committed screen are all invisible and
	// keep returning sql.ErrNoRows for the caller's existing 404.
	if _, err := SelectCandidateStagedName(ctx, db, candidateID, batch2ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong batch name error = %v, want sql.ErrNoRows", err)
	}
	mustExec(t, db, "UPDATE import_screens SET status='committed' WHERE id=?", screenID)
	if _, err := SelectCandidateStagedName(ctx, db, candidateID, batchID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("committed screen name error = %v, want sql.ErrNoRows", err)
	}
	if _, err := SelectStagedScreenVersion(ctx, db, screenID, batchID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("committed screen version error = %v, want sql.ErrNoRows", err)
	}
	mustExec(t, db, "UPDATE import_screens SET status='staged' WHERE id=?", screenID)
	mustExec(t, db, "UPDATE import_batches SET status='committed' WHERE id=?", batchID)
	if _, err := SelectStagedScreenVersion(ctx, db, screenID, batchID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("committed batch version error = %v, want sql.ErrNoRows", err)
	}
}

func TestSelectCandidateMappingsJoinsOptionalMapping(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	insertPointFixture(t, db)
	// A second staged screen in the same batch keeps per-screen filtering honest.
	if err := InsertImportScreen(ctx, db, ImportScreen{ID: screen2ID, FileID: fileID, SourcePath: "source-2", Name: "画面二", Width: 10, Height: 10, StagingKey: "other", Status: "staged"}); err != nil {
		t.Fatal(err)
	}
	seedCandidate(t, db, candidateID, screenID, "候选一", "pending")
	seedCandidate(t, db, candidate2ID, screenID, "候选二", "confirmed")
	seedCandidate(t, db, thirdCandidateID, screen2ID, "候选三", "pending")
	if err := InsertMapping(ctx, db, ConfirmedMapping{CandidateID: candidate2ID, ObjectID: "obj-2", Property: "visible", PointID: pointID}, 2); err != nil {
		t.Fatal(err)
	}
	rows, err := SelectCandidateMappings(ctx, db, screenID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != candidateID || rows[1].ID != candidate2ID {
		t.Fatalf("SelectCandidateMappings = %+v", rows)
	}
	// The unconfirmed candidate keeps every mapping column NULL and an empty
	// source; the confirmed one carries the joined mapping.
	if rows[0].ObjectID.Valid || rows[0].Property.Valid || rows[0].PointID.Valid || rows[0].Source != "" || rows[0].X.Valid || rows[0].Y.Valid {
		t.Fatalf("unmapped candidate row = %+v", rows[0])
	}
	if !rows[1].ObjectID.Valid || rows[1].ObjectID.String != "obj-2" || rows[1].Property.String != "visible" || rows[1].PointID.String != pointID {
		t.Fatalf("mapped candidate row = %+v", rows[1])
	}
	offsetRows, err := SelectCandidateMappings(ctx, db, screenID, 1)
	if err != nil || len(offsetRows) != 1 || offsetRows[0].ID != candidate2ID {
		t.Fatalf("offset SelectCandidateMappings = %+v, %v", offsetRows, err)
	}
	// The page size stays 101 so the handler can detect one extra row itself.
	for i := 0; i < 102; i++ {
		seedCandidate(t, db, fmt.Sprintf("%032x", i), screen2ID, fmt.Sprintf("候选-%d", i), "pending")
	}
	page, err := SelectCandidateMappings(ctx, db, screen2ID, 0)
	if err != nil || len(page) != 101 {
		t.Fatalf("page length = %d, %v; want 101", len(page), err)
	}
	// screen2ID holds the second candidate of this test plus the 102 seeded ones.
	tail, err := SelectCandidateMappings(ctx, db, screen2ID, 101)
	if err != nil || len(tail) != 2 {
		t.Fatalf("tail length = %d, %v; want 2", len(tail), err)
	}
	last, err := SelectCandidateMappings(ctx, db, screen2ID, 102)
	if err != nil || len(last) != 1 {
		t.Fatalf("last page length = %d, %v; want 1", len(last), err)
	}
	if empty, err := SelectCandidateMappings(ctx, db, targetScreenID, 0); err != nil || len(empty) != 0 {
		t.Fatalf("unknown screen rows = %+v, %v; want empty", empty, err)
	}
}

func TestMappingWritesCountsAndConflicts(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	insertPointFixture(t, db)
	seedCandidate(t, db, candidateID, screenID, "候选一", "pending")
	seedCandidate(t, db, candidate2ID, screenID, "候选二", "pending")
	if err := InsertMapping(ctx, db, ConfirmedMapping{CandidateID: candidateID, ObjectID: "obj-1", Property: "text", PointID: pointID}, 10); err != nil {
		t.Fatal(err)
	}
	if count, err := CountMappingsForBatch(ctx, db, batchID); err != nil || count != 1 {
		t.Fatalf("CountMappingsForBatch = %d, %v; want 1", count, err)
	}
	if count, err := CountMappingsForBatch(ctx, db, batch2ID); err != nil || count != 0 {
		t.Fatalf("other batch mappings = %d, %v; want 0", count, err)
	}
	// Conflicts are per candidate or per screen object+property, exactly like
	// the historic self-collision check.
	if count, err := CountMappingConflicts(ctx, db, batchID, candidateID, screenID, "obj-9", "text"); err != nil || count != 1 {
		t.Fatalf("same candidate conflict = %d, %v; want 1", count, err)
	}
	if count, err := CountMappingConflicts(ctx, db, batchID, candidate2ID, screenID, "obj-1", "text"); err != nil || count != 1 {
		t.Fatalf("same target conflict = %d, %v; want 1", count, err)
	}
	if count, err := CountMappingConflicts(ctx, db, batchID, candidate2ID, screenID, "obj-2", "text"); err != nil || count != 0 {
		t.Fatalf("free target conflict = %d, %v; want 0", count, err)
	}
	// The primary key still rejects a second mapping for the same triple, and a
	// missing point is still a foreign-key error.
	if err := InsertMapping(ctx, db, ConfirmedMapping{CandidateID: candidateID, ObjectID: "obj-1", Property: "text", PointID: pointID}, 11); err == nil {
		t.Fatal("duplicate import_mapping was accepted")
	}
	if err := InsertMapping(ctx, db, ConfirmedMapping{CandidateID: candidate2ID, ObjectID: "obj-2", Property: "text", PointID: targetScreenID}, 12); err == nil {
		t.Fatal("mapping to missing point was accepted")
	}
	// Revoke reports the affected row count the handler still requires to be 1.
	if n, err := DeleteMappingsByCandidate(ctx, db, candidateID); err != nil || n != 1 {
		t.Fatalf("DeleteMappingsByCandidate = %d, %v; want 1", n, err)
	}
	if n, err := DeleteMappingsByCandidate(ctx, db, candidateID); err != nil || n != 0 {
		t.Fatalf("second DeleteMappingsByCandidate = %d, %v; want 0", n, err)
	}
	// Candidate status updates bump the version and accept both mapping states.
	if err := UpdateCandidateStatusBumpVersion(ctx, db, "confirmed", candidateID); err != nil {
		t.Fatal(err)
	}
	var status string
	var version int
	if err := db.QueryRow("SELECT status,version FROM import_candidates WHERE id=?", candidateID).Scan(&status, &version); err != nil || status != "confirmed" || version != 2 {
		t.Fatalf("candidate after confirm = %q/%d, %v", status, version, err)
	}
	// A mapping write rolled back with its transaction leaves no row.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := InsertMapping(ctx, tx, ConfirmedMapping{CandidateID: candidate2ID, ObjectID: "obj-2", Property: "text", PointID: pointID}, 20); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if count, err := CountMappingsForBatch(ctx, db, batchID); err != nil || count != 0 {
		t.Fatalf("mappings after rollback = %d, %v; want 0", count, err)
	}
}

func TestMappingCandidateResolution(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	seedCandidate(t, db, candidateID, screenID, "候选一", "pending")
	candidate, err := SelectMappingCandidate(ctx, db, candidateID, batchID)
	if err != nil || candidate.ScreenID != screenID || candidate.StagingKey != "staging-digest" || candidate.Mode != "editable" || candidate.Version != 1 {
		t.Fatalf("SelectMappingCandidate = %+v, %v", candidate, err)
	}
	if _, err := SelectMappingCandidate(ctx, db, candidateID, batch2ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong batch error = %v, want sql.ErrNoRows", err)
	}
	state, err := SelectCandidateScreenState(ctx, db, candidateID, batchID)
	if err != nil || state.ScreenID != screenID || state.StagingKey != "staging-digest" || state.Status != "staged" {
		t.Fatalf("SelectCandidateScreenState = %+v, %v", state, err)
	}
	if _, err := SelectCandidateScreenState(ctx, db, candidateID, batch2ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("candidate outside batch error = %v, want sql.ErrNoRows", err)
	}
	if key, err := SelectCandidateScreenStagingKey(ctx, db, candidateID, screenID, batchID); err != nil || key != "staging-digest" {
		t.Fatalf("SelectCandidateScreenStagingKey = %q, %v", key, err)
	}
	if _, err := SelectCandidateScreenStagingKey(ctx, db, candidateID, screen2ID, batchID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong screen staging error = %v, want sql.ErrNoRows", err)
	}
	// The mapping endpoint only accepts an MGP batch; another kind is invisible.
	if err := InsertBatch(ctx, db, Batch{ID: batch2ID, Kind: "ZIP", Mode: "appearance", ConflictPolicy: "skip", Status: "staged", CreatedMS: 1, UpdatedMS: 2}); err != nil {
		t.Fatal(err)
	}
	if err := InsertImportFile(ctx, db, ImportFile{ID: file2ID, BatchID: batch2ID, Name: "f", RelativePath: "upload", SHA256: "h", SizeBytes: 1, StorageKey: "k", Status: "staged"}); err != nil {
		t.Fatal(err)
	}
	if err := InsertImportScreen(ctx, db, ImportScreen{ID: screen3ID, FileID: file2ID, SourcePath: "z", Name: "画面三", Width: 1, Height: 1, StagingKey: "k", Status: "staged"}); err != nil {
		t.Fatal(err)
	}
	seedCandidate(t, db, candidate2ID, screen3ID, "候选二", "pending")
	if _, err := SelectMappingCandidate(ctx, db, candidate2ID, batch2ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("non-MGP batch mapping error = %v, want sql.ErrNoRows", err)
	}
}

func TestBatchMetaAndEditableVersionUpdate(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	insertStagedBatch(t, db)
	meta, err := SelectBatchMeta(ctx, db, batchID)
	if err != nil || meta.Kind != "MGP" || meta.Mode != "editable" || meta.Status != "staged" || meta.Version != 1 {
		t.Fatalf("SelectBatchMeta = %+v, %v", meta, err)
	}
	if _, err := SelectBatchMeta(ctx, db, targetScreenID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing batch meta error = %v, want sql.ErrNoRows", err)
	}
	// The mapping guard requires kind/mode/status/version; a stale version or a
	// different batch kind changes nothing.
	if n, err := UpdateBatchVersionEditable(ctx, db, 100, batchID, 2); err != nil || n != 0 {
		t.Fatalf("stale editable version = %d, %v; want 0", n, err)
	}
	if err := InsertBatch(ctx, db, Batch{ID: batch2ID, Kind: "ZIP", Mode: "appearance", ConflictPolicy: "skip", Status: "staged", CreatedMS: 1, UpdatedMS: 2}); err != nil {
		t.Fatal(err)
	}
	if n, err := UpdateBatchVersionEditable(ctx, db, 100, batch2ID, 1); err != nil || n != 0 {
		t.Fatalf("non-editable mapping guard = %d, %v; want 0", n, err)
	}
	if n, err := UpdateBatchVersionEditable(ctx, db, 100, batchID, 1); err != nil || n != 1 {
		t.Fatalf("UpdateBatchVersionEditable = %d, %v; want 1", n, err)
	}
	meta, err = SelectBatchMeta(ctx, db, batchID)
	if err != nil || meta.Version != 2 || meta.Status != "staged" {
		t.Fatalf("batch after editable bump = %+v, %v", meta, err)
	}
	// A rolled back mapping version bump leaves the optimistic lock untouched.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := UpdateBatchVersionEditable(ctx, tx, 200, batchID, 2); err != nil || n != 1 {
		t.Fatalf("transactional UpdateBatchVersionEditable = %d, %v", n, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if meta, err = SelectBatchMeta(ctx, db, batchID); err != nil || meta.Version != 2 {
		t.Fatalf("batch after rollback = %+v, %v; want version 2", meta, err)
	}
}
