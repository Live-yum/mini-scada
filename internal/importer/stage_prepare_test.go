package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mini-scada/internal/storage/staging"
)

func TestStagePrepareFinalSceneBatchLimit(t *testing.T) {
	const width, height = 120, 99
	scene := []byte(`{"schemaVersion":1,"mode":"editable","canvas":{"width":120,"height":99},"layers":[],"objects":[],"assets":[]}`)
	// Valid trailing JSON whitespace lets us exercise the exact byte limit
	// without building millions of objects or loosening a production setting.
	const half = 16 << 20
	padded := bytes.Repeat([]byte(" "), half+1)
	copy(padded, scene)
	item := func(raw []byte) ImportedScreen { return ImportedScreen{Result: Result{Scene: raw}} }
	got, err := prepareStageScenes(context.Background(), []ImportedScreen{item(padded[:half]), item(padded[:half])})
	if err != nil || len(got) != 2 {
		t.Fatalf("32 MiB must pass: %v", err)
	}
	for _, meta := range got {
		if meta.width != width || meta.height != height || meta.stagingKey != "" {
			t.Fatalf("unexpected prepared scene: %+v", meta)
		}
	}
	expectStatus := func(status int, code string, input ...ImportedScreen) {
		t.Helper()
		got, err := prepareStageScenes(context.Background(), input)
		se := asStageError(err)
		if got != nil || se == nil || se.Status != status || se.Code != code {
			t.Fatalf("want status %d/%s and no partial result; got %+v, %v", status, code, got, err)
		}
	}
	expectStatus(413, "LIMIT_EXCEEDED", item(padded[:half]), item(padded))
	invalid := bytes.Clone(padded)
	invalid[0] = '!'
	expectStatus(400, "IMPORT_INVALID", item(padded[:half]), item(invalid))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := prepareStageScenes(ctx, []ImportedScreen{item(scene)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preflight: %v", err)
	}
}

func TestStagePreparedMetadataAndTransactionalCleanup(t *testing.T) {
	router, db, root := stagedTestRouter(t)
	raw := twoScreenZip(t)
	out := parseStage(t, stageUpload(t, router, "valid.zip", raw))
	if len(out.Data.Screens) != 2 {
		t.Fatalf("screen count %d", len(out.Data.Screens))
	}
	checkSHA := func(raw []byte, got string) {
		t.Helper()
		want := sha256.Sum256(raw)
		if got != hex.EncodeToString(want[:]) {
			t.Fatalf("persisted digest does not match the staged bytes: %s", got)
		}
	}
	stagingRoot, err := staging.Root(root)
	if err != nil {
		t.Fatal(err)
	}
	originalRoot, err := staging.OriginalRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	uploaded, err := os.ReadFile(filepath.Join(originalRoot, out.Data.ID))
	if err != nil || !bytes.Equal(uploaded, raw) {
		t.Fatalf("immutable original read: %v", err)
	}
	var originalDigest string
	if err := db.QueryRow("SELECT sha256 FROM import_files WHERE batch_id=?", out.Data.ID).Scan(&originalDigest); err != nil {
		t.Fatal(err)
	}
	checkSHA(uploaded, originalDigest)
	for _, row := range out.Data.Screens {
		var width, height float64
		var key string
		if err := db.QueryRow("SELECT width,height,staging_key FROM import_screens WHERE id=?", row.ID).Scan(&width, &height, &key); err != nil {
			t.Fatal(err)
		}
		if width != 100 || height != 100 {
			t.Fatalf("persisted canvas %g×%g", width, height)
		}
		p, err := staging.Path(stagingRoot, out.Data.ID, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		checkSHA(payload, key)
	}
	// Make the second screen insert fail after the first insert and all
	// files have succeeded. The first batch must remain untouched.
	if _, err := db.Exec(`CREATE TRIGGER reject_second_stage_screen BEFORE INSERT ON import_screens
		WHEN NEW.source_path LIKE '%/b.json' BEGIN SELECT RAISE(ABORT, 'synthetic second insert failure'); END`); err != nil {
		t.Fatal(err)
	}
	rejected := stageUpload(t, router, "reject.zip", raw)
	if rejected.Code != 500 || !bytes.Contains(rejected.Body.Bytes(), []byte("保存画面暂存失败")) {
		t.Fatalf("forced stage failure %d: %s", rejected.Code, rejected.Body)
	}
	for _, tc := range []struct {
		table string
		want  int
	}{{"import_batches", 1}, {"import_files", 1}, {"import_screens", 2}} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + tc.table).Scan(&n); err != nil || n != tc.want {
			t.Fatalf("%s partial data after rollback: got %d, want %d (error %v)", tc.table, n, tc.want, err)
		}
	}
	for _, tc := range []struct {
		root string
		want int
	}{{originalRoot, 1}, {stagingRoot, 2}} {
		entries, err := os.ReadDir(tc.root)
		if err != nil || len(entries) != tc.want {
			t.Fatalf("staging files after rollback: got %d, want %d (error %v)", len(entries), tc.want, err)
		}
	}
}
