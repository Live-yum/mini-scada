package transport

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedOriginal(t *testing.T, db interface {
	Exec(string, ...any) (interface{ LastInsertId() (int64, error) }, error)
}, root, batch string, size int, mod time.Time) {
}

func TestCollectExpiredOriginalsPolicy(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := t.TempDir()
	now := time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	recent := now.Add(-2 * time.Hour)
	ids := map[string]string{
		"cancelled": strings.Repeat("a", 32),
		"committed": strings.Repeat("b", 32),
		"staged":    strings.Repeat("c", 32),
		"failed":    strings.Repeat("d", 32),
		"recent":    strings.Repeat("e", 32),
		"orphan":    strings.Repeat("f", 32),
		"missing":   strings.Repeat("1", 32),
	}
	write := func(batch, content string, mod time.Time) {
		path := filepath.Join(root, batch)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write(ids["cancelled"], "cancelled-old", old)
	write(ids["committed"], "committed-old", old)
	write(ids["staged"], "staged-old", old)
	write(ids["failed"], "failed-old", old)
	write(ids["recent"], "recent", recent)
	write(ids["orphan"], "orphan-old", old)
	for _, key := range []string{"cancelled", "committed", "staged", "failed", "recent"} {
		batch := ids[key]
		status := key
		info, err := os.Stat(filepath.Join(root, batch))
		if err != nil {
			t.Fatal(err)
		}
		stamp := old.UnixMilli()
		if key == "recent" {
			status = "committed"
			stamp = recent.UnixMilli()
		}
		if _, err = db.Exec("INSERT INTO import_batches(id,kind,mode,conflict_policy,status,created_ms,updated_ms) VALUES(?,'ZIP','editable','skip',?,?,?)", batch, status, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,?,?,?,?,?,'stored')", batch+"-file", batch, "x.zip", "x.zip", "sha", info.Size(), "originals/"+batch); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("INSERT INTO import_batches(id,kind,mode,conflict_policy,status,created_ms,updated_ms) VALUES(?,'ZIP','editable','skip','committed',?,?)", ids["missing"], old.UnixMilli(), old.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,?,?,?,?,?,'stored')", ids["missing"]+"-file", ids["missing"], "x.zip", "x.zip", "sha", 10, "originals/"+ids["missing"]); err != nil {
		t.Fatal(err)
	}
	report, err := collectExpiredOriginals(context.Background(), db, root, 30*24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 3 || report.Candidates != 3 || report.Missing != 1 || report.Referenced != 5 {
		t.Fatalf("report: %+v", report)
	}
	for _, key := range []string{"staged", "failed", "recent"} {
		if _, err = os.Stat(filepath.Join(root, ids[key])); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	for _, key := range []string{"cancelled", "committed", "orphan"} {
		if _, err = os.Stat(filepath.Join(root, ids[key])); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", key, err)
		}
	}
	empty, err := collectExpiredOriginals(context.Background(), db, root, 30*24*time.Hour, now)
	if err != nil || empty.Deleted != 0 {
		t.Fatalf("second run: %+v %v", empty, err)
	}
}
