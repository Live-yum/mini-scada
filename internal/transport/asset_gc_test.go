package transport

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"mini-scada/internal/assets"
	"mini-scada/internal/assets/lifecycle"
)

func newAssetGCTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	migrations, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migrations), "\uFEFF")); err != nil {
		t.Fatal(err)
	}
	return db
}

func writeGCAsset(t *testing.T, root, hash string, size int, mod time.Time) {
	t.Helper()
	dir := filepath.Join(root, hash[:2])
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, hash)
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestCollectOrphanAssetsReferencedAndGrace(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := t.TempDir()
	now := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	recent := now.Add(-2 * time.Hour)
	referenced := strings.Repeat("a", 64)
	orphanOld := strings.Repeat("b", 64)
	orphanRecent := strings.Repeat("c", 64)
	missing := strings.Repeat("d", 64)
	writeGCAsset(t, root, referenced, 11, old)
	writeGCAsset(t, root, orphanOld, 12, old)
	writeGCAsset(t, root, orphanRecent, 13, recent)
	for hash, created := range map[string]int64{referenced: old.UnixMilli(), orphanOld: old.UnixMilli(), orphanRecent: recent.UnixMilli(), missing: old.UnixMilli()} {
		if _, err := db.Exec(`INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,'image/png',10,?,?)`, hash, hash, created); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('s1','s','s','s','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES('v1','s1',1,'{}','x',0,'')`); err != nil {
		t.Fatal(err)
	}
	for _, hash := range []string{referenced, missing} {
		if _, err := db.Exec(`INSERT INTO version_assets(version_id,asset_hash,kind) VALUES('v1',?,'image')`, hash); err != nil {
			t.Fatal(err)
		}
	}
	report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "applied" || report.Files != 3 || report.Referenced != 1 {
		t.Fatalf("report: %+v", report)
	}
	if report.Candidates != 1 || report.Deleted != 1 || report.CandidateBytes != 12 || report.DeletedBytes != 12 {
		t.Fatalf("candidates: %+v", report)
	}
	if report.MissingReferenced != 1 {
		t.Fatalf("missing referenced: %+v", report)
	}
	for _, hash := range []string{referenced, orphanRecent} {
		if _, err := os.Stat(filepath.Join(root, hash[:2], hash)); err != nil {
			t.Fatalf("kept asset missing %s: %v", hash, err)
		}
	}
	for _, hash := range []string{orphanOld} {
		if _, err := os.Stat(filepath.Join(root, hash[:2], hash)); !os.IsNotExist(err) {
			t.Fatalf("orphan not deleted %s: %v", hash, err)
		}
	}
	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM assets`).Scan(&rows); err != nil || rows != 4 {
		t.Fatalf("asset rows must be retained: %d %v", rows, err)
	}
}

func TestCollectOrphanAssetsEmptyAndNothingToDelete(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := t.TempDir()
	now := time.Now()
	report, err := collectOrphanAssets(context.Background(), db, filepath.Join(root, "missing"), time.Hour, now)
	if err != nil || report.Status != "empty" {
		t.Fatalf("missing root: %+v %v", report, err)
	}
	referenced := strings.Repeat("e", 64)
	writeGCAsset(t, root, referenced, 5, now.Add(-2*time.Hour))
	if _, err = db.Exec(`INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,'image/png',5,?,?)`, referenced, referenced, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('s1','s','s','s','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES('v1','s1',1,'{}','x',0,'')`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO version_assets(version_id,asset_hash,kind) VALUES('v1',?,'image')`, referenced); err != nil {
		t.Fatal(err)
	}
	report, err = collectOrphanAssets(context.Background(), db, root, time.Hour, now)
	if err != nil || report.Status != "nothing-to-delete" || report.Referenced != 1 || report.Deleted != 0 {
		t.Fatalf("referenced-only: %+v %v", report, err)
	}
}

func TestCollectOrphanAssetsProtectsActiveStagedScreens(t *testing.T) {
	db := newAssetGCTestDB(t)
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, "assets")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	hash := strings.Repeat("f", 64)
	writeGCAsset(t, root, hash, 10, old)
	if _, err := db.Exec(`INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,'image/png',10,?,?)`, hash, hash, old.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	batch := strings.Repeat("1", 32)
	fileID := strings.Repeat("2", 32)
	screen := strings.Repeat("3", 32)
	if _, err := db.Exec(`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,version,created_ms,updated_ms) VALUES(?,'ZIP','editable','skip','staged',1,0,0)`, batch); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?, 'a','a',? ,1,'k','staged')`, fileID, batch, strings.Repeat("4", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,'a','a',100,100,?,'staged')`, screen, fileID, strings.Repeat("5", 64)); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(dataDir, "staging", "imports")
	if err := os.MkdirAll(staging, 0700); err != nil {
		t.Fatal(err)
	}
	scene := `{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"` + hash + `","mime":"image/png","kind":"image"}],"objects":[]}`
	if err := os.WriteFile(filepath.Join(staging, batch+"-"+screen+".json"), []byte(scene), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Referenced != 1 || report.Deleted != 0 {
		t.Fatalf("active staged asset was not protected: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, hash[:2], hash)); err != nil {
		t.Fatalf("staged asset missing: %v", err)
	}
	// Cancelling the batch releases the protection; the old orphan is then removed.
	if _, err := db.Exec(`UPDATE import_batches SET status='cancelled' WHERE id=?`, batch); err != nil {
		t.Fatal(err)
	}
	report, err = collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 1 {
		t.Fatalf("cancelled staged asset not collected: %+v", report)
	}
}

func TestCollectOrphanAssetsSkipsReferenceAddedBeforeFinalCheck(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := t.TempDir()
	now := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	hash := strings.Repeat("9", 64)
	writeGCAsset(t, root, hash, 10, old)
	if _, err := db.Exec(`INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,'image/png',10,?,?)`, hash, hash, old.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('s1','s','s','s','editable',0,0); INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES('v1','s1',1,'{}','x',0,'')`); err != nil {
		t.Fatal(err)
	}
	oldHook := assetGCBeforeRecheck
	assetGCBeforeRecheck = func(candidate string) {
		if candidate == hash {
			_, _ = db.Exec(`INSERT INTO version_assets(version_id,asset_hash,kind) VALUES('v1',?,'image')`, hash)
		}
	}
	defer func() { assetGCBeforeRecheck = oldHook }()
	report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 0 || report.Skipped != 1 {
		t.Fatalf("new reference interleaving not protected: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(root, hash[:2], hash)); err != nil {
		t.Fatalf("asset deleted despite new reference: %v", err)
	}
}

// assetGCTestPNG builds a valid, deterministic PNG so the simulated reference
// writer can run the real assets.LoadImage verification (type, size, digest).
func assetGCTestPNG(t *testing.T, seed uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: seed, G: 1, B: 1, A: 255})
	img.Set(1, 0, color.RGBA{R: 2, G: seed, B: 2, A: 255})
	img.Set(0, 1, color.RGBA{R: 3, G: 2, B: seed, A: 255})
	img.Set(1, 1, color.RGBA{R: seed, G: seed, B: 4, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// storeGCStoredOlderThan stores a real image through the production store and
// ages the file so the collector treats it as an orphan candidate.
func storeGCStoredOlderThan(t *testing.T, root string, payload []byte, mod time.Time) assets.Image {
	t.Helper()
	meta, err := assets.StoreImage(root, payload)
	if err != nil {
		t.Fatalf("store asset: %v", err)
	}
	path := filepath.Join(root, meta.Hash[:2], meta.Hash)
	if err = os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
	return meta
}

func insertGCTestVersion(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('s1','s','s','s','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES('v1','s1',1,'{}','x',0,'')`); err != nil {
		t.Fatal(err)
	}
}

// commitAssetReferenceLikeProduction simulates the reference writer side the
// D03b task adds to SaveDraftWithPreviews/DuplicateScreen/RestoreDraft and the
// import commit: take the lifecycle lock, re-verify the canonical file
// (existence, type, size, digest), then commit the version_assets row in one
// short transaction while still holding the lock. A nil error means a reference
// was persisted and the file must remain readable afterwards.
func commitAssetReferenceLikeProduction(db *sql.DB, root, versionID string, expected assets.Image) error {
	return lifecycle.WithLock(context.Background(), root, func() error {
		return commitVerifiedAssetReference(db, root, versionID, expected)
	})
}

// commitVerifiedAssetReference is the writer's real critical section. The
// caller must already hold the lifecycle lock (the lock is not reentrant, so
// this helper never takes it itself).
func commitVerifiedAssetReference(db *sql.DB, root, versionID string, expected assets.Image) error {
	data, meta, err := assets.LoadImage(root, expected.Hash)
	if err != nil {
		return fmt.Errorf("reference writer: verify asset: %w", err)
	}
	if meta.Hash != expected.Hash || int64(len(data)) != expected.Size {
		return errors.New("reference writer: asset metadata changed")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,?,?,?,?) ON CONFLICT(sha256) DO NOTHING`, meta.Hash, meta.MIME, meta.Size, meta.Key, time.Now().UTC().UnixMilli()); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO version_assets(version_id,asset_hash,kind) VALUES(?,?,'image')`, versionID, meta.Hash); err != nil {
		return err
	}
	return tx.Commit()
}

func countGCRefs(t *testing.T, db *sql.DB, hash string) int {
	t.Helper()
	var refs int
	if err := db.QueryRow(`SELECT count(*) FROM version_assets WHERE asset_hash=?`, hash).Scan(&refs); err != nil {
		t.Fatal(err)
	}
	return refs
}

// TestCollectOrphanAssetsKeepsReferenceCommittedBeforeFinalCheck proves a
// reference committed by the real writer protocol between the collector's
// initial snapshot and its final per-file check is not deleted. The committed
// reference must also be readable with the expected digest.
func TestCollectOrphanAssetsKeepsReferenceCommittedBeforeFinalCheck(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := filepath.Join(t.TempDir(), "assets")
	now := time.Now()
	payload := assetGCTestPNG(t, 11)
	meta := storeGCStoredOlderThan(t, root, payload, now.Add(-48*time.Hour))
	insertGCTestVersion(t, db)
	oldHook := assetGCBeforeRecheck
	assetGCBeforeRecheck = func(hash string) {
		if hash != meta.Hash {
			return
		}
		if err := commitAssetReferenceLikeProduction(db, root, "v1", meta); err != nil {
			t.Errorf("reference commit: %v", err)
		}
	}
	defer func() { assetGCBeforeRecheck = oldHook }()

	report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 0 || report.Skipped != 1 {
		t.Fatalf("new reference not protected: %+v", report)
	}
	if got := countGCRefs(t, db, meta.Hash); got != 1 {
		t.Fatalf("reference writer did not commit: refs=%d", got)
	}
	data, checked, err := assets.LoadImage(root, meta.Hash)
	if err != nil {
		t.Fatalf("referenced asset no longer readable: %v", err)
	}
	if !bytes.Equal(data, payload) || checked.Hash != meta.Hash {
		t.Fatalf("referenced asset content/digest mismatch: %s", checked.Hash)
	}
}

// TestCollectOrphanAssetsBlocksWriterDuringFinalCheck proves the other side of
// the interleaving: while the collector owns the lifecycle lock for its final
// check-to-delete window, a writer cannot persist a reference. It waits, then
// the file is already gone, so the writer fails closed instead of creating a
// dangling version_assets row.
func TestCollectOrphanAssetsBlocksWriterDuringFinalCheck(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := filepath.Join(t.TempDir(), "assets")
	now := time.Now()
	meta := storeGCStoredOlderThan(t, root, assetGCTestPNG(t, 12), now.Add(-48*time.Hour))
	insertGCTestVersion(t, db)
	locked := make(chan struct{})
	proceed := make(chan struct{})
	oldHook := assetGCWhileLocked
	assetGCWhileLocked = func(hash string) {
		if hash != meta.Hash {
			return
		}
		close(locked)
		<-proceed
	}
	defer func() { assetGCWhileLocked = oldHook }()

	type gcResult struct {
		report assetGCReport
		err    error
	}
	gcDone := make(chan gcResult, 1)
	go func() {
		report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
		gcDone <- gcResult{report: report, err: err}
	}()
	select {
	case <-locked:
	case <-time.After(10 * time.Second):
		t.Fatal("collector never took the lifecycle lock")
	}
	writerErr := make(chan error, 1)
	go func() {
		writerErr <- commitAssetReferenceLikeProduction(db, root, "v1", meta)
	}()
	close(proceed)
	result := <-gcDone
	if result.err != nil {
		t.Fatalf("collect: %v", result.err)
	}
	if result.report.Deleted != 1 {
		t.Fatalf("orphan not deleted: %+v", result.report)
	}
	if err := <-writerErr; err == nil {
		t.Fatal("reference writer succeeded against a file the collector deleted")
	}
	if got := countGCRefs(t, db, meta.Hash); got != 0 {
		t.Fatalf("dangling reference persisted: refs=%d", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, meta.Hash[:2], meta.Hash)); !os.IsNotExist(statErr) {
		t.Fatalf("orphan still exists: %v", statErr)
	}
}

// TestCollectOrphanAssetsWaitsForWriterHoldingLock proves the collector never
// deletes while a writer holds the lifecycle lock, and a reference committed by
// that writer is honoured.
func TestCollectOrphanAssetsWaitsForWriterHoldingLock(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := filepath.Join(t.TempDir(), "assets")
	now := time.Now()
	payload := assetGCTestPNG(t, 13)
	meta := storeGCStoredOlderThan(t, root, payload, now.Add(-48*time.Hour))
	insertGCTestVersion(t, db)
	writerLocked := make(chan struct{})
	allowCommit := make(chan struct{})
	writerDone := make(chan error, 1)
	go func() {
		writerDone <- lifecycle.WithLock(context.Background(), root, func() error {
			close(writerLocked)
			<-allowCommit
			return commitVerifiedAssetReference(db, root, "v1", meta)
		})
	}()
	<-writerLocked
	type gcResult struct {
		report assetGCReport
		err    error
	}
	gcDone := make(chan gcResult, 1)
	go func() {
		report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
		gcDone <- gcResult{report: report, err: err}
	}()
	select {
	case result := <-gcDone:
		t.Fatalf("collector did not wait for the lifecycle lock: %+v", result)
	case <-time.After(300 * time.Millisecond):
	}
	close(allowCommit)
	if err := <-writerDone; err != nil {
		t.Fatalf("reference writer: %v", err)
	}
	result := <-gcDone
	if result.err != nil {
		t.Fatalf("collect: %v", result.err)
	}
	if result.report.Deleted != 0 || result.report.Skipped != 1 {
		t.Fatalf("committed reference lost: %+v", result.report)
	}
	data, _, err := assets.LoadImage(root, meta.Hash)
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("referenced asset unreadable after GC: %v", err)
	}
}

// TestCollectOrphanAssetsReusesOldHashSafely covers hash reuse: after a
// collector run removed the unreferenced file, the writer re-stores the same
// image (same hash) under the lifecycle lock, registers it, and the file is
// readable with the original digest; a later collector run keeps it.
func TestCollectOrphanAssetsReusesOldHashSafely(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := filepath.Join(t.TempDir(), "assets")
	now := time.Now()
	payload := assetGCTestPNG(t, 14)
	meta := storeGCStoredOlderThan(t, root, payload, now.Add(-48*time.Hour))
	insertGCTestVersion(t, db)
	first, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil || first.Deleted != 1 {
		t.Fatalf("first collect: %+v %v", first, err)
	}
	// The writer reuses the same content hash under the lock: verification
	// fails because the collector removed the file, so the writer re-stores the
	// identical bytes before committing the reference.
	err = lifecycle.WithLock(context.Background(), root, func() error {
		if _, _, loadErr := assets.LoadImage(root, meta.Hash); loadErr == nil {
			t.Error("file should have been deleted before reuse")
		}
		if _, storeErr := assets.StoreImage(root, payload); storeErr != nil {
			return storeErr
		}
		return commitVerifiedAssetReference(db, root, "v1", meta)
	})
	if err != nil {
		t.Fatalf("reuse commit: %v", err)
	}
	data, checked, err := assets.LoadImage(root, meta.Hash)
	if err != nil || !bytes.Equal(data, payload) || checked.Hash != meta.Hash {
		t.Fatalf("reused asset unreadable/digest mismatch: %v", err)
	}
	// Age the re-stored file again: the reference must still protect it.
	path := filepath.Join(root, meta.Hash[:2], meta.Hash)
	if err = os.Chtimes(path, now.Add(-48*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	second, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if second.Deleted != 0 || second.Referenced != 1 {
		t.Fatalf("reused referenced hash deleted: %+v", second)
	}
}

// TestCollectOrphanAssetsSkipsWhenLifecycleLockBusy proves fail-closed
// behaviour: when the lock cannot be taken the collector skips the candidate,
// and it removes the file on a later run once the lock is free.
func TestCollectOrphanAssetsSkipsWhenLifecycleLockBusy(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := filepath.Join(t.TempDir(), "assets")
	now := time.Now()
	meta := storeGCStoredOlderThan(t, root, assetGCTestPNG(t, 15), now.Add(-48*time.Hour))
	held, err := lifecycle.Acquire(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	previous := assetGCLockWait
	assetGCLockWait = 200 * time.Millisecond
	defer func() { assetGCLockWait = previous }()
	report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatalf("busy-lock collector should skip, not fail: %v", err)
	}
	if report.Deleted != 0 || report.Skipped != 1 {
		t.Fatalf("deleted without the lifecycle lock: %+v", report)
	}
	if _, statErr := os.Stat(filepath.Join(root, meta.Hash[:2], meta.Hash)); statErr != nil {
		t.Fatalf("file deleted without the lifecycle lock: %v", statErr)
	}
	if err = held.Release(); err != nil {
		t.Fatal(err)
	}
	report, err = collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 1 {
		t.Fatalf("free lock should collect the orphan: %+v", report)
	}
}

// TestCollectOrphanAssetsCancellationReleasesLock proves a cancelled run does
// not leave a permanent lock and does not delete the candidate.
func TestCollectOrphanAssetsCancellationReleasesLock(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := filepath.Join(t.TempDir(), "assets")
	now := time.Now()
	meta := storeGCStoredOlderThan(t, root, assetGCTestPNG(t, 16), now.Add(-48*time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	oldHook := assetGCWhileLocked
	assetGCWhileLocked = func(hash string) {
		if hash == meta.Hash {
			cancel()
		}
	}
	defer func() { assetGCWhileLocked = oldHook }()
	if _, err := collectOrphanAssets(ctx, db, root, 24*time.Hour, now); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled collect error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, meta.Hash[:2], meta.Hash)); statErr != nil {
		t.Fatalf("cancelled collector deleted a file: %v", statErr)
	}
	lock, err := lifecycle.Acquire(context.Background(), root)
	if err != nil {
		t.Fatalf("cancelled collector leaked the lifecycle lock: %v", err)
	}
	_ = lock.Release()
}

// TestCollectOrphanAssetsReferenceFailureReleasesLock proves a failed writer
// transaction releases the lock and does not protect the orphan from a later
// collector run.
func TestCollectOrphanAssetsReferenceFailureReleasesLock(t *testing.T) {
	db := newAssetGCTestDB(t)
	root := filepath.Join(t.TempDir(), "assets")
	now := time.Now()
	meta := storeGCStoredOlderThan(t, root, assetGCTestPNG(t, 17), now.Add(-48*time.Hour))
	insertGCTestVersion(t, db)
	sentinel := errors.New("simulated commit failure")
	err := lifecycle.WithLock(context.Background(), root, func() error {
		data, _, loadErr := assets.LoadImage(root, meta.Hash)
		if loadErr != nil {
			return loadErr
		}
		if !bytes.Equal(data, assetGCTestPNG(t, 17)) {
			return errors.New("unexpected bytes")
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("failed writer error = %v", err)
	}
	report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 1 {
		t.Fatalf("unreferenced orphan not collected after failed writer: %+v", report)
	}
}

// TestCollectOrphanAssetsHonorsStagedReferenceAddedBeforeFinalCheck covers the
// staged-import side of the same window: a staged scene whose JSON and staged
// rows become visible after the collector's coarse "active staged batch" check
// but before its final per-file check must still protect the hash, because the
// final reference read happens inside the lifecycle lock and re-reads staged
// scenes from disk.
func TestCollectOrphanAssetsHonorsStagedReferenceAddedBeforeFinalCheck(t *testing.T) {
	db := newAssetGCTestDB(t)
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, "assets")
	now := time.Now()
	payload := assetGCTestPNG(t, 18)
	meta := storeGCStoredOlderThan(t, root, payload, now.Add(-48*time.Hour))
	batch := strings.Repeat("1", 32)
	fileID := strings.Repeat("2", 32)
	screen := strings.Repeat("3", 32)
	oldHook := assetGCBeforeRecheck
	assetGCBeforeRecheck = func(hash string) {
		if hash != meta.Hash {
			return
		}
		staging := filepath.Join(dataDir, "staging", "imports")
		if err := os.MkdirAll(staging, 0700); err != nil {
			t.Errorf("staging dir: %v", err)
			return
		}
		scene := `{"schemaVersion":1,"canvas":{"width":2,"height":2},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"` + meta.Hash + `","mime":"image/png","kind":"image"}],"objects":[]}`
		if err := os.WriteFile(filepath.Join(staging, batch+"-"+screen+".json"), []byte(scene), 0600); err != nil {
			t.Errorf("staged scene: %v", err)
			return
		}
		tx, err := db.Begin()
		if err != nil {
			t.Errorf("begin staged rows: %v", err)
			return
		}
		defer tx.Rollback()
		if _, err = tx.Exec(`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,version,created_ms,updated_ms) VALUES(?,'ZIP','editable','skip','staged',1,0,0)`, batch); err != nil {
			t.Errorf("staged batch: %v", err)
			return
		}
		if _, err = tx.Exec(`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,'a','a',?,1,'k','staged')`, fileID, batch, strings.Repeat("4", 64)); err != nil {
			t.Errorf("staged file: %v", err)
			return
		}
		if _, err = tx.Exec(`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,'a','a',100,100,?,'staged')`, screen, fileID, strings.Repeat("5", 64)); err != nil {
			t.Errorf("staged screen: %v", err)
			return
		}
		if err = tx.Commit(); err != nil {
			t.Errorf("commit staged rows: %v", err)
		}
	}
	defer func() { assetGCBeforeRecheck = oldHook }()

	report, err := collectOrphanAssets(context.Background(), db, root, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Deleted != 0 || report.Skipped != 1 {
		t.Fatalf("staged reference added before final check was not protected: %+v", report)
	}
	data, checked, err := assets.LoadImage(root, meta.Hash)
	if err != nil || !bytes.Equal(data, payload) || checked.Hash != meta.Hash {
		t.Fatalf("staged asset unreadable after GC: %v", err)
	}
}
