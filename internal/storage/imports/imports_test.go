package imports

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

const (
	batchID   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	batch2ID  = "dddddddddddddddddddddddddddddddd"
	fileID    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	screenID  = "cccccccccccccccccccccccccccccccc"
	file2ID   = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	screen2ID = "ffffffffffffffffffffffffffffffff"
)

// testDB opens a real SQLite database with the production schema (including
// the import_diagnostics foreign keys and CHECK constraints) in a temporary
// file, so repository tests exercise the same SQL semantics as the service.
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

// insertBatch creates one staged import batch with a file and a screen so
// diagnostics can reference every nullable column.
func insertBatch(t *testing.T, db *sql.DB, id, file, screen string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,converter_version,created_ms,updated_ms) VALUES(?,'MGP','editable','skip','staged','v1',0,0)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,'f','upload','h',1,'originals/'+?,'staged')`, file, id, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,'source','画面',100,100,'staging','staged')`, screen, file); err != nil {
		t.Fatal(err)
	}
}

func countDiagnostics(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM import_diagnostics`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestInsertAndListBatch(t *testing.T) {
	db := testDB(t)
	insertBatch(t, db, batchID, fileID, screenID)
	insertBatch(t, db, batch2ID, file2ID, screen2ID)
	ctx := context.Background()
	// Batch-level finding: file and screen stay NULL.
	if err := Insert(ctx, db, Diagnostic{BatchID: batchID, Severity: "info", Code: "SOURCE_RETAINED", Message: "原始上传文件已保留"}); err != nil {
		t.Fatal(err)
	}
	// Screen-level finding with a source object and explicit details.
	if err := Insert(ctx, db, Diagnostic{BatchID: batchID, FileID: Ref(fileID), ImportScreenID: Ref(screenID), SourceObjectID: Ref("obj-1"), Severity: "warning", Code: "MGP_POINT_ISSUE", Message: "候选点存在未解析内容", DetailsJSON: `{"raw":1}`}); err != nil {
		t.Fatal(err)
	}
	// Other batch stays isolated.
	if err := Insert(ctx, db, Diagnostic{BatchID: batch2ID, Severity: "error", Code: "COMMIT_FAILED", Message: "失败"}); err != nil {
		t.Fatal(err)
	}
	list, err := ListBatch(ctx, db, batchID, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("len(list) = %d, want 2", len(list))
	}
	first := list[0]
	if first.BatchID != batchID || first.FileID != nil || first.ImportScreenID != nil || first.SourceObjectID != nil || first.Severity != "info" || first.Code != "SOURCE_RETAINED" || first.DetailsJSON != "{}" {
		t.Fatalf("unexpected batch diagnostic: %+v", first)
	}
	second := list[1]
	if second.FileID == nil || *second.FileID != fileID || second.ImportScreenID == nil || *second.ImportScreenID != screenID || second.SourceObjectID == nil || *second.SourceObjectID != "obj-1" {
		t.Fatalf("unexpected screen diagnostic: %+v", second)
	}
	if second.DetailsJSON != `{"raw":1}` || second.Severity != "warning" || second.Code != "MGP_POINT_ISSUE" {
		t.Fatalf("details/severity/code = %q/%q/%q", second.DetailsJSON, second.Severity, second.Code)
	}
}

func TestInsertKeepsDefaultDetailsJSON(t *testing.T) {
	db := testDB(t)
	insertBatch(t, db, batchID, fileID, screenID)
	if err := Insert(context.Background(), db, Diagnostic{BatchID: batchID, Severity: "info", Code: "X", Message: "m"}); err != nil {
		t.Fatal(err)
	}
	var details string
	if err := db.QueryRow(`SELECT details_json FROM import_diagnostics WHERE batch_id=?`, batchID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if details != "{}" {
		t.Fatalf("details_json = %q, want {}", details)
	}
}

func TestInsertRejectsInvalidSeverity(t *testing.T) {
	db := testDB(t)
	insertBatch(t, db, batchID, fileID, screenID)
	if err := Insert(context.Background(), db, Diagnostic{BatchID: batchID, Severity: "fatal", Code: "X", Message: "m"}); err == nil {
		t.Fatal("invalid severity was accepted; schema CHECK semantics changed")
	}
	if got := countDiagnostics(t, db); got != 0 {
		t.Fatalf("rows after rejected insert = %d, want 0", got)
	}
}

func TestInsertRejectsInvalidDetailsJSON(t *testing.T) {
	db := testDB(t)
	insertBatch(t, db, batchID, fileID, screenID)
	if err := Insert(context.Background(), db, Diagnostic{BatchID: batchID, Severity: "info", Code: "X", Message: "m", DetailsJSON: "not-json"}); err == nil {
		t.Fatal("invalid details_json was accepted; json_valid CHECK semantics changed")
	}
}

func TestInsertRollbackLeavesNoDiagnostic(t *testing.T) {
	db := testDB(t)
	insertBatch(t, db, batchID, fileID, screenID)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = Insert(ctx, tx, Diagnostic{BatchID: batchID, ImportScreenID: Ref(screenID), Severity: "warning", Code: "ROLLED_BACK", Message: "m"}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := countDiagnostics(t, db); got != 0 {
		t.Fatalf("diagnostics after rollback = %d, want 0", got)
	}
	list, err := ListBatch(ctx, db, batchID, 100)
	if err != nil || len(list) != 0 {
		t.Fatalf("ListBatch after rollback = %v, %v; want empty", list, err)
	}
}

func TestInsertCommitIsVisible(t *testing.T) {
	db := testDB(t)
	insertBatch(t, db, batchID, fileID, screenID)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = Insert(ctx, tx, Diagnostic{BatchID: batchID, Severity: "info", Code: "COMMITTED", Message: "m"}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	list, err := ListBatch(ctx, db, batchID, 100)
	if err != nil || len(list) != 1 || list[0].Code != "COMMITTED" {
		t.Fatalf("ListBatch after commit = %v, %v", list, err)
	}
}

func TestListBatchLimit(t *testing.T) {
	db := testDB(t)
	insertBatch(t, db, batchID, fileID, screenID)
	ctx := context.Background()
	for _, code := range []string{"A", "B", "C"} {
		if err := Insert(ctx, db, Diagnostic{BatchID: batchID, Severity: "info", Code: code, Message: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := ListBatch(ctx, db, batchID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Code != "A" || list[1].Code != "B" {
		t.Fatalf("ListBatch limit = %v, want A,B", list)
	}
}

func TestCountsBySeverityCode(t *testing.T) {
	db := testDB(t)
	insertBatch(t, db, batchID, fileID, screenID)
	ctx := context.Background()
	for _, d := range []Diagnostic{
		{BatchID: batchID, Severity: "warning", Code: "A", Message: "m"},
		{BatchID: batchID, Severity: "warning", Code: "A", Message: "m"},
		{BatchID: batchID, Severity: "warning", Code: "A", Message: "m"},
		{BatchID: batchID, Severity: "info", Code: "B", Message: "m"},
		{BatchID: batchID, Severity: "error", Code: "C", Message: "m"},
	} {
		if err := Insert(ctx, db, d); err != nil {
			t.Fatal(err)
		}
	}
	counts, err := CountsBySeverityCode(ctx, db, batchID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, c := range counts {
		got[c.Severity+"/"+c.Code] = c.Count
	}
	if got["warning/A"] != 3 || got["info/B"] != 1 || got["error/C"] != 1 {
		t.Fatalf("counts = %v", got)
	}
	for i := 1; i < len(counts); i++ {
		if counts[i-1].Count < counts[i].Count {
			t.Fatalf("counts are not ordered largest first: %v", counts)
		}
	}
}
