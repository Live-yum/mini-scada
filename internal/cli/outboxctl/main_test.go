package outboxctl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "含空格 #队列?.db")
	// '?' is not a valid filename on Windows; the other characters exercise URI escaping.
	path = strings.ReplaceAll(path, "?", "_")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY,point_id TEXT,time_ms INTEGER,received_ms INTEGER,sample_json TEXT,bytes INTEGER,created_ms INTEGER);
		INSERT INTO history_outbox VALUES(1,'point-a',1000,1100,'{"value":"old"}',15,1200),(2,'point-b',5000,5100,'{"value":2}',11,5200),(3,'point-c',2000,2100,'{"value":3}',11,2200)`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInspectAndExportIsReadOnly(t *testing.T) {
	path := fixture(t)
	db, err := openReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`DELETE FROM history_outbox`); err == nil {
		t.Fatal("read-only database permitted deletion")
	}
	export := filepath.Join(t.TempDir(), "out.jsonl")
	r, err := inspect(context.Background(), db, 3000, export)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rows != 3 || r.CandidateRows != 2 || r.CandidateBytes != 26 || r.HeadID.Int64 != 1 || r.HeadTime.Int64 != 1000 || r.Oldest.Int64 != 1000 || r.Newest.Int64 != 5000 {
		t.Fatalf("report: %+v", r)
	}
	data, err := os.ReadFile(export)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	if r.ExportHash != hex.EncodeToString(hash[:]) {
		t.Fatal("digest does not match export")
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("export lines: %d", len(lines))
	}
	for i, line := range lines {
		var row exportRow
		if err := json.Unmarshal(line, &row); err != nil {
			t.Fatal(err)
		}
		if row.ID != []int64{1, 3}[i] || !json.Valid([]byte(row.SampleJSON)) {
			t.Fatalf("unexpected row: %+v", row)
		}
	}
	var remaining int
	if err := db.QueryRow("SELECT count(*) FROM history_outbox").Scan(&remaining); err != nil || remaining != 3 {
		t.Fatalf("source changed: %d %v", remaining, err)
	}
	if _, err = inspect(context.Background(), db, 3000, export); err == nil {
		t.Fatal("overwrote existing file")
	}
	data2, _ := os.ReadFile(export)
	if !bytes.Equal(data, data2) {
		t.Fatal("existing file changed")
	}
}

func TestMissingAndInvalidInputs(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.db")
	if _, err := openReadOnly(missing); err == nil {
		t.Fatal("missing database accepted")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("missing database was created")
	}
	if err := run(fixture(t), "no timezone", "", &bytes.Buffer{}); err == nil {
		t.Fatal("invalid cutoff accepted")
	}
	if err := run(fixture(t), "1970-01-01T00:00:00.0005Z", "", &bytes.Buffer{}); err == nil {
		t.Fatal("sub-millisecond cutoff accepted")
	}
	var out bytes.Buffer
	if err := run(fixture(t), time.UnixMilli(3000).UTC().Format(time.RFC3339), "", &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "候选 2 条") || !strings.Contains(out.String(), "队列内容未删除") {
		t.Fatal(out.String())
	}
}
