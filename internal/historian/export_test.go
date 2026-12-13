package historian

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	_ "modernc.org/sqlite"
	"strings"
	"testing"
	"time"
)

type fakeHistory struct {
	samples   []Sample
	truncated bool
	err       error
}

func (f fakeHistory) Query(_ context.Context, _, _ string, _, _ int64, limit int) ([]Sample, bool, error) {
	if f.err != nil {
		return nil, false, f.err
	}
	if len(f.samples) > limit {
		return f.samples[:limit], true, nil
	}
	return f.samples, f.truncated, nil
}
func TestHistoryCSV(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	id := "0123456789abcdef0123456789abcdef"
	_, e = db.Exec(`CREATE TABLE points(id TEXT PRIMARY KEY,name TEXT,unit TEXT,type TEXT); INSERT INTO points VALUES(?,?,?,?)`, id, " =cmd(1)", "@unit", "text")
	if e != nil {
		t.Fatal(e)
	}
	req := historyRequest{PointIDs: []string{id}, Start: time.UnixMilli(1000), End: time.UnixMilli(3000), Limit: 1}
	sample := Sample{TimeMS: 1500, SourceMS: 1500, ReceivedMS: 1600, Value: "+HYPERLINK(\"bad\")", Quality: "good", RawQuality: "\tbad"}
	b, e := exportCSV(context.Background(), db, fakeHistory{samples: []Sample{sample}}, req)
	if e != nil {
		t.Fatal(e)
	}
	if !strings.HasPrefix(string(b), "\xef\xbb\xbf") {
		t.Fatal("missing UTF-8 BOM")
	}
	rows, e := csv.NewReader(strings.NewReader(string(b[3:]))).ReadAll()
	if e != nil {
		t.Fatal(e)
	}
	if len(rows) != 2 || rows[1][1] != "' =cmd(1)" || rows[1][2] != "'@unit" || rows[1][8] != "'\tbad" || rows[1][9] != "'+HYPERLINK(\"bad\")" {
		t.Fatalf("unsafe CSV: %#v", rows)
	}
	if _, e = exportCSV(context.Background(), db, fakeHistory{samples: []Sample{sample}, truncated: true}, req); !errors.Is(e, errExportLimit) {
		t.Fatalf("silent truncation: %v", e)
	}
	if _, e = exportCSV(context.Background(), db, fakeHistory{err: errors.New("offline")}, req); !errors.Is(e, errExportHistory) {
		t.Fatalf("offline: %v", e)
	}
}
