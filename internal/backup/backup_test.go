package backup

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateRestore(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "source.db")
	db, e := sql.Open("sqlite", dbPath)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE t(v TEXT); INSERT INTO t VALUES('payload')")
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	assets := filepath.Join(dir, "assets")
	originals := filepath.Join(dir, "import-originals")
	iot := filepath.Join(dir, "snapshot")
	if e = os.MkdirAll(assets, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(iot, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(originals, 0700); e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(assets, "image.txt"), []byte("asset"), 0600)
	_ = os.WriteFile(filepath.Join(originals, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), []byte("original-upload"), 0600)
	_ = os.WriteFile(filepath.Join(iot, "snapshot.txt"), []byte("history"), 0600)
	archive := filepath.Join(dir, "backup.zip")
	opts := Options{Database: dbPath, Assets: assets, Originals: originals, IoTDBSnapshot: iot, Output: archive, ConfirmStopped: true}
	if e = Create(context.Background(), opts); e != nil {
		t.Fatal(e)
	}
	if e = Create(context.Background(), opts); e == nil {
		t.Fatal("overwrote backup")
	}
	verified, e := Verify(context.Background(), archive)
	if e != nil || len(verified.Entries) != 4 {
		t.Fatalf("verify: %+v %v", verified, e)
	}
	dest := filepath.Join(dir, "restore")
	m, e := Restore(context.Background(), archive, dest, true)
	if e != nil {
		t.Fatal(e)
	}
	if !m.HasIoTDBSnapshot || len(m.Entries) != 4 {
		t.Fatalf("manifest: %+v", m)
	}
	copyDB, e := sql.Open("sqlite", filepath.Join(dest, "config.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer copyDB.Close()
	var value string
	if e = copyDB.QueryRow("SELECT v FROM t").Scan(&value); e != nil || value != "payload" {
		t.Fatal(value, e)
	}
	restoredOriginal, e := os.ReadFile(filepath.Join(dest, "import-originals", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	if e != nil || string(restoredOriginal) != "original-upload" {
		t.Fatalf("restored original: %q %v", restoredOriginal, e)
	}
	if _, e = Restore(context.Background(), archive, dest, true); e == nil {
		t.Fatal("overwrote restore")
	}
}
func TestRejectBadArchives(t *testing.T) {
	for _, test := range []struct {
		name     string
		entry    string
		mode     os.FileMode
		manifest Entry
	}{{"traversal", "../escape", 0600, Entry{Path: "../escape"}}, {"symlink", "assets/link", os.ModeSymlink | 0777, Entry{Path: "assets/link"}}, {"hash", "config.db", 0600, Entry{Path: "config.db", Size: 1, SHA256: "bad"}}} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "bad.zip")
			f, e := os.Create(file)
			if e != nil {
				t.Fatal(e)
			}
			z := zip.NewWriter(f)
			hdr := &zip.FileHeader{Name: test.entry, Method: zip.Store}
			hdr.SetMode(test.mode)
			w, e := z.CreateHeader(hdr)
			if e != nil {
				t.Fatal(e)
			}
			_, _ = w.Write([]byte("x"))
			w, e = z.Create("manifest.json")
			if e != nil {
				t.Fatal(e)
			}
			_ = json.NewEncoder(w).Encode(Manifest{Version: 1, Entries: []Entry{test.manifest}})
			_ = z.Close()
			_ = f.Close()
			dest := filepath.Join(dir, "restored")
			if _, e = Restore(context.Background(), file, dest, true); e == nil {
				t.Fatal("bad archive accepted")
			}
			if _, e = Verify(context.Background(), file); e == nil {
				t.Fatal("bad archive passed verify")
			}
			if _, e = os.Stat(dest); !os.IsNotExist(e) {
				t.Fatal("destination created on failure")
			}
		})
	}
}
