package audit

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// fixture opens a private in-memory database migrated with the real schema so
// the audit queries are exercised against production SQL.
func fixture(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSafeID(t *testing.T) {
	const valid = "0123456789abcdef0123456789abcdef"
	cases := map[string]string{
		valid:                               valid,
		"":                                  "",
		"secret":                            "",
		"0123456789abcdef0123456789abcde":   "",
		"0123456789abcdef0123456789abcdef0": "",
		"0123456789ABCDEF0123456789abcdef":  "",
		"0123456789abcdef0123456789abcdeg":  "",
	}
	for in, want := range cases {
		if got := SafeID(in); got != want {
			t.Errorf("SafeID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSanitizeFixedVocabulary(t *testing.T) {
	const valid = "0123456789abcdef0123456789abcdef"
	cases := []struct {
		action, objectType, id, outcome                 string
		wantAction, wantObjectType, wantID, wantOutcome string
	}{
		{"point_batch", "point", "", "success", "point_batch", "point", "", "success"},
		{"audit_export", "admin", "", "failed", "audit_export", "admin", "", "failed"},
		{"point_batch", "point", valid, "success", "point_batch", "point", valid, "success"},
		// Unknown pair, unknown outcome, and a leaked path all collapse.
		{"password=secret", "secret", "secret", "secret", "other", "other", "", "unknown"},
		// A known action with the wrong object type is still unknown.
		{"point_batch", "screen", "", "success", "other", "other", "", "success"},
		// A 32-character non-hex object is dropped even when the action is known.
		{"point_batch", "point", "0123456789abcdef0123456789abcdeZ", "success", "point_batch", "point", "", "success"},
	}
	for _, c := range cases {
		action, objectType, id, outcome := Sanitize(c.action, c.objectType, c.id, c.outcome)
		if action != c.wantAction || objectType != c.wantObjectType || id != c.wantID || outcome != c.wantOutcome {
			t.Errorf("Sanitize(%q,%q,%q,%q) = %q,%q,%q,%q", c.action, c.objectType, c.id, c.outcome, action, objectType, id, outcome)
		}
	}
}

func TestAppendRetentionAndFixedFields(t *testing.T) {
	db := fixture(t)
	_, err := db.Exec(`WITH RECURSIVE seq(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM seq WHERE x<10002) INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome,details_json) SELECT x,'password=secret','secret','secret','secret','{"password":"secret"}' FROM seq`)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().UTC().UnixMilli()
	if err = Append(context.Background(), db, Action{"point_batch", "point"}, "", "success"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = db.QueryRow(`SELECT count(*) FROM audit_logs`).Scan(&n); err != nil || n != Rows {
		t.Fatalf("retention: %d %v", n, err)
	}
	var stamp int64
	var action, objectType, objectID, outcome, details string
	if err = db.QueryRow(`SELECT time_ms,action,object_type,object_id,outcome,details_json FROM audit_logs ORDER BY id DESC LIMIT 1`).Scan(&stamp, &action, &objectType, &objectID, &outcome, &details); err != nil {
		t.Fatal(err)
	}
	if action != "point_batch" || objectType != "point" || objectID != "" || outcome != "success" || details != "{}" {
		t.Fatalf("appended row: %q %q %q %q %q", action, objectType, objectID, outcome, details)
	}
	if stamp < before || stamp > time.Now().UTC().UnixMilli() {
		t.Fatalf("appended timestamp %d outside call window (before %d)", stamp, before)
	}
}

func TestListPaginationAndRedaction(t *testing.T) {
	db := fixture(t)
	_, err := db.Exec(`INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome) VALUES
	 (1,'point_batch','point','0123456789abcdef0123456789abcdef','success'),
	 (2,'secret','secret','secret','secret'),
	 (3,'password_change','admin','0123456789abcdef0123456789abcdef','failed'),
	 (4,'=cmd','x','short','bogus'),
	 (5,'point_batch','point','','success')`)
	if err != nil {
		t.Fatal(err)
	}
	items, more, err := List(context.Background(), db, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !more || len(items) != 2 {
		t.Fatalf("first page: %d %v", len(items), more)
	}
	if items[0].ID != "5" || items[0].TimeMs != 5 || items[0].Action != "point_batch" || items[0].ObjectType != "point" || items[0].ObjectID != "" || items[0].Outcome != "success" {
		t.Fatalf("newest item: %+v", items[0])
	}
	if items[1].ID != "4" || items[1].Action != "other" || items[1].ObjectType != "other" || items[1].ObjectID != "" || items[1].Outcome != "unknown" {
		t.Fatalf("legacy item sanitized: %+v", items[1])
	}
	// The cursor is exclusive and pages strictly older rows.
	items, more, err = List(context.Background(), db, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !more || len(items) != 2 || items[0].ID != "3" || items[1].ID != "2" {
		t.Fatalf("cursor page: %v %v", items, more)
	}
	if items[0].Action != "password_change" || items[0].ObjectType != "admin" || items[0].Outcome != "failed" || items[0].ObjectID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("known item: %+v", items[0])
	}
	// The last page reports no older rows without adding a phantom cursor.
	items, more, err = List(context.Background(), db, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if more || len(items) != 2 || items[0].ID != "2" || items[1].ID != "1" {
		t.Fatalf("last page: %v %v", items, more)
	}
	// A full page without older rows does not claim more, and sanitizes too.
	items, more, err = List(context.Background(), db, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if more || len(items) != 5 {
		t.Fatalf("all page: %d %v", len(items), more)
	}
	if last := items[len(items)-1]; last.ID != "1" || last.ObjectID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("oldest item: %+v", last)
	}
}

func TestListDatabaseError(t *testing.T) {
	db := fixture(t)
	db.Close()
	if _, _, err := List(context.Background(), db, 0, 10); err == nil {
		t.Fatal("expected an error from a closed database")
	}
}

func TestExportRowsTruncatesAndSanitizes(t *testing.T) {
	db := fixture(t)
	_, err := db.Exec(`WITH RECURSIVE seq(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM seq WHERE x<10001) INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome) SELECT x,'point_batch','point','','success' FROM seq`)
	if err != nil {
		t.Fatal(err)
	}
	// Newest row is hostile legacy data; older rows fill the export window.
	if _, err = db.Exec(`INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome,details_json) VALUES(-4,'=secret','secret','secret','secret','{"password":"secret"}')`); err != nil {
		t.Fatal(err)
	}
	records, truncated, err := ExportRows(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || len(records) != Rows {
		t.Fatalf("export window: %d %v", len(records), truncated)
	}
	if got, want := strings.Join(records[0], "|"), "10002|-4|other|other||unknown"; got != want {
		t.Fatalf("legacy row: %q, want %q", got, want)
	}
	if got, want := strings.Join(records[1], "|"), "10001|10001|point_batch|point||success"; got != want {
		t.Fatalf("known row: %q, want %q", got, want)
	}
	// Oversized legacy text is dropped in SQL before it is materialised in Go.
	if _, err = db.Exec(`INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome) VALUES(1,?,'point',?,'success')`, strings.Repeat("a", 129), strings.Repeat("b", 33)); err != nil {
		t.Fatal(err)
	}
	records, _, err = ExportRows(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(records[0], "|"), "10003|1|other|other||success"; got != want {
		t.Fatalf("oversized row: %q, want %q", got, want)
	}
}

func TestExportRowsDatabaseError(t *testing.T) {
	db := fixture(t)
	db.Close()
	if _, _, err := ExportRows(context.Background(), db); err == nil {
		t.Fatal("expected an error from a closed database")
	}
}
