package transport

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

type countingPreviewDB struct {
	*sql.DB
	calls int
}

func (db *countingPreviewDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	db.calls++
	return db.DB.QueryContext(ctx, query, args...)
}

func openPointConflictFixture(t testing.TB) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
	CREATE TABLE points(code TEXT NOT NULL COLLATE NOCASE UNIQUE, connection_id TEXT NOT NULL, source_key TEXT NOT NULL, archived INTEGER NOT NULL);
	CREATE UNIQUE INDEX active_source ON points(connection_id, source_key) WHERE archived=0;
	INSERT INTO points VALUES ('old-code','c','archived-address',1),('active','c','used-address',0);
	`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPointImportConflictBatchesKeepPreviewSemantics(t *testing.T) {
	db := &countingPreviewDB{DB: openPointConflictFixture(t)}
	r := func(code, conn, source string) importPoint {
		return importPoint{Status: "ready", Code: code, ConnectionID: conn, SourceKey: source}
	}
	report := pointImportReport{Rows: []importPoint{
		r("OLD-CODE", "c", "new-address"),     // archived code remains reserved
		r("first", "c", "archived-address"),   // archived source is reusable
		r("bad-src", "c", "used-address"),     // current source remains reserved
		r("bad-src", "other", "used-address"), // source conflict does not reserve its code
		r("FIRST", "other", "fresh"),          // file-local code comparison is case-insensitive
		r("second", "c", "archived-address"),  // file-local duplicate address
		{Status: "error", Code: "third", Line: 12, Column: "type"},
		r("third", "c", "third-address"), // an invalid row doesn't reserve its code
	}}
	for i := 0; i < pointImportConflictBatchSize; i++ {
		key := fmt.Sprintf("filler-%d", i)
		report.Rows = append(report.Rows, r(key, "c", key))
	}
	report.Rows = append(report.Rows, r("first", "other", "end"))
	if err := markPointImportConflicts(context.Background(), db, &report); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"conflict", "ready", "conflict", "ready", "conflict", "conflict", "error", "ready"} {
		if report.Rows[i].Status != want {
			t.Errorf("row %d status: got %q want %q", i, report.Rows[i].Status, want)
		}
	}
	if report.Rows[len(report.Rows)-1].Status != "conflict" || report.Conflicts != 5 || db.calls != 2 {
		t.Fatalf("last=%v conflicts=%d queries=%d", report.Rows[len(report.Rows)-1], report.Conflicts, db.calls)
	}
}

func BenchmarkPointImportConflictLookup(b *testing.B) {
	db := openPointConflictFixture(b)
	const count = 10000
	candidates := make([]importPoint, count)
	for i := range candidates {
		key := fmt.Sprintf("point-%d", i)
		candidates[i] = importPoint{Status: "ready", Code: key, ConnectionID: "c", SourceKey: key}
	}
	ctx := context.Background()
	b.Run("row-by-row", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			for _, row := range candidates {
				var exists bool
				if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM points WHERE code=? COLLATE NOCASE OR (connection_id=? AND source_key=? AND archived=0))", row.Code, row.ConnectionID, row.SourceKey).Scan(&exists); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
	b.Run("batched", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			report := pointImportReport{Rows: candidates}
			if err := markPointImportConflicts(ctx, db, &report); err != nil {
				b.Fatal(err)
			}
		}
	})
}
