package importer

import (
	"bytes"
	"context"
	"database/sql"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func fixturePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{R: 255, A: 255})
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func TestStoreImageAndTransaction(t *testing.T) {
	root := t.TempDir()
	data := fixturePNG(t)
	meta, e := StoreImage(root, data)
	if e != nil {
		t.Fatal(e)
	}
	if meta.Width != 2 || meta.Height != 2 || meta.MIME != "image/png" {
		t.Fatalf("bad metadata: %+v", meta)
	}
	if _, e = StoreImage(root, data); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, meta.Hash[:2], meta.Hash)
	if e = os.WriteFile(path, []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = StoreImage(root, data); e == nil {
		t.Fatal("accepted corrupt existing object")
	}
	db, e := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`CREATE TABLE screen_versions(id TEXT PRIMARY KEY);CREATE TABLE assets(sha256 TEXT PRIMARY KEY,mime TEXT,size_bytes INTEGER,storage_key TEXT UNIQUE,created_ms INTEGER);CREATE TABLE version_assets(version_id TEXT REFERENCES screen_versions(id),asset_hash TEXT REFERENCES assets(sha256),kind TEXT,PRIMARY KEY(version_id,asset_hash,kind));INSERT INTO screen_versions(id) VALUES('v1');`)
	if e != nil {
		t.Fatal(e)
	}
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	if e = RegisterImage(context.Background(), tx, meta, "missing", "image", 1); e == nil {
		t.Fatal("missing version accepted")
	}
	_ = tx.Rollback()
	var n int
	_ = db.QueryRow("SELECT count(*) FROM assets").Scan(&n)
	if n != 0 {
		t.Fatal("asset metadata survived rollback")
	}
	tx, e = db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	if e = RegisterImage(context.Background(), tx, meta, "v1", "image", 1); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT count(*) FROM version_assets").Scan(&n); e != nil || n != 1 {
		t.Fatalf("reference: %d %v", n, e)
	}
}
func TestRejectBrokenImages(t *testing.T) {
	data := fixturePNG(t)
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)-5] ^= 1
	for _, bad := range [][]byte{nil, []byte("<svg onload='evil'/ >"), data[:len(data)/2], corrupt} {
		if _, e := ValidateImage(bad); e == nil {
			t.Fatal("accepted invalid image")
		}
	}
}
