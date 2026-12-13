package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
	"mini-scada/internal/assets/lifecycle"
	"mini-scada/internal/storage/staging"
	_ "modernc.org/sqlite"
)

// importerLockFixture is one staged batch with one screen that references one
// real image file in the canonical asset root.
type importerLockFixture struct {
	engine *gin.Engine
	db     *sql.DB
	dir    string
	batch  string
	screen string
	image  assets.Image
}

func newImporterLockFixture(t *testing.T) importerLockFixture {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\uFEFF")); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root, err := staging.Root(dir)
	if err != nil {
		t.Fatal(err)
	}
	var imageData bytes.Buffer
	if err = png.Encode(&imageData, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	meta, err := assets.StoreImage(staging.AssetRoot(dir), imageData.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	batch := strings.Repeat("a", 32)
	fileID := strings.Repeat("b", 32)
	screenID := strings.Repeat("c", 32)
	raw := []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"l"}],"assets":[{"hash":"%s","mime":"%s","kind":"image"}],"objects":[{"id":"img","type":"image","layerId":"l","transform":[1,0,0,1,0,0],"geometry":{"width":2,"height":2,"assetHash":"%s"},"style":{},"bindings":[],"actions":[]}]}`, meta.Hash, meta.MIME, meta.Hash))
	sum := sha256.Sum256(raw)
	sceneHash := hex.EncodeToString(sum[:])
	path, err := staging.Path(root, batch, screenID)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,version,created_ms,updated_ms) VALUES(?,'MGP','editable','skip','staged',1,0,0)`, batch); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,'f','f','h',1,'x','staged')`, fileID, batch); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,'a','图片画面',100,100,?,'staged')`, screenID, fileID, sceneHash); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	registerStagedCommit(engine.Group("/api/v1"), db, dir)
	return importerLockFixture{engine: engine, db: db, dir: dir, batch: batch, screen: screenID, image: meta}
}

func (f importerLockFixture) perScreenBody() gin.H {
	return gin.H{"expectedVersion": 1, "screens": []gin.H{{"id": f.screen, "name": "图片画面", "slug": "lock-image-screen"}}}
}

func (f importerLockFixture) allOrNothingBody() gin.H {
	return gin.H{"expectedVersion": 1, "screens": []gin.H{{"id": f.screen, "name": "图片画面", "slug": "lock-image-screen"}}}
}

func acquireImporterLock(t *testing.T, root string) *lifecycle.Lock {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	lock, err := lifecycle.Acquire(ctx, root)
	if err != nil {
		t.Fatalf("acquire lifecycle lock: %v", err)
	}
	return lock
}

func (f importerLockFixture) screenCount(t *testing.T) int {
	t.Helper()
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM screens`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (f importerLockFixture) versionAssetCount(t *testing.T) int {
	t.Helper()
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM version_assets`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (f importerLockFixture) batchStatus(t *testing.T) string {
	t.Helper()
	var status string
	if err := f.db.QueryRow(`SELECT status FROM import_batches WHERE id=?`, f.batch).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

func postInBackground(engine *gin.Engine, path string, body any, done chan<- *httptest.ResponseRecorder) {
	go func() { done <- stagePost(engine, path, body) }()
}

// Per-screen commit: the GC holds the lock after its final reference check and
// deletes the staged screen's image. The commit must wait, re-verify inside the
// lock, fail that screen cleanly and register no version_assets row.
func TestPerScreenCommitRejectsImageDeletedInGarbageCollectorWindow(t *testing.T) {
	f := newImporterLockFixture(t)
	lock := acquireImporterLock(t, staging.AssetRoot(f.dir))
	done := make(chan *httptest.ResponseRecorder, 1)
	postInBackground(f.engine, "/api/v1/imports/"+f.batch+"/commit/per-screen", f.perScreenBody(), done)
	select {
	case res := <-done:
		t.Fatalf("per-screen commit did not wait for the lifecycle lock: %d %s", res.Code, res.Body)
	case <-time.After(150 * time.Millisecond):
	}
	if err := os.Remove(staging.AssetRoot(f.dir) + "/" + f.image.Key); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	var res *httptest.ResponseRecorder
	select {
	case res = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("per-screen commit did not resume after the lifecycle lock was released")
	}
	if res.Code != 200 {
		t.Fatalf("per-screen commit status %d: %s", res.Code, res.Body)
	}
	var payload struct {
		Data struct {
			Failed  int `json:"failed"`
			Screens []struct {
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"screens"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Failed != 1 || len(payload.Data.Screens) != 1 || payload.Data.Screens[0].Status != "failed" {
		t.Fatalf("per-screen failure shape: %s", res.Body)
	}
	if f.screenCount(t) != 0 || f.versionAssetCount(t) != 0 {
		t.Fatalf("failed commit left screen=%d version_assets=%d", f.screenCount(t), f.versionAssetCount(t))
	}
	// The per-screen strategy finalizes the batch even when one screen failed;
	// the failed screen itself must stay failed with no references.
	var screenStatus string
	if err := f.db.QueryRow(`SELECT status FROM import_screens WHERE id=?`, f.screen).Scan(&screenStatus); err != nil || screenStatus != "failed" {
		t.Fatalf("failed screen status: %q %v", screenStatus, err)
	}
}

// All-or-nothing commit: same window, the single transaction must never open
// with an unverified file and the batch stays staged.
func TestStagedCommitRejectsImageDeletedInGarbageCollectorWindow(t *testing.T) {
	f := newImporterLockFixture(t)
	lock := acquireImporterLock(t, staging.AssetRoot(f.dir))
	done := make(chan *httptest.ResponseRecorder, 1)
	postInBackground(f.engine, "/api/v1/imports/"+f.batch+"/commit", f.allOrNothingBody(), done)
	select {
	case res := <-done:
		t.Fatalf("all-or-nothing commit did not wait for the lifecycle lock: %d %s", res.Code, res.Body)
	case <-time.After(150 * time.Millisecond):
	}
	if err := os.Remove(staging.AssetRoot(f.dir) + "/" + f.image.Key); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	var res *httptest.ResponseRecorder
	select {
	case res = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("all-or-nothing commit did not resume after the lifecycle lock was released")
	}
	if res.Code < 400 || !strings.Contains(res.Body.String(), "暂存图片在提交前已不可用") {
		t.Fatalf("all-or-nothing commit accepted a deleted image: %d %s", res.Code, res.Body)
	}
	if f.screenCount(t) != 0 || f.versionAssetCount(t) != 0 {
		t.Fatalf("failed commit left screen=%d version_assets=%d", f.screenCount(t), f.versionAssetCount(t))
	}
	if f.batchStatus(t) != "staged" {
		t.Fatalf("batch status changed: %s", f.batchStatus(t))
	}
}

// A valid image behind the lock still commits and the registered reference is
// readable with the expected digest.
func TestStagedCommitWithImageRegistersReadableReference(t *testing.T) {
	f := newImporterLockFixture(t)
	res := stagePost(f.engine, "/api/v1/imports/"+f.batch+"/commit", f.allOrNothingBody())
	if res.Code != 200 {
		t.Fatalf("all-or-nothing commit: %d %s", res.Code, res.Body)
	}
	if f.screenCount(t) != 1 || f.versionAssetCount(t) != 1 {
		t.Fatalf("committed rows screen=%d version_assets=%d", f.screenCount(t), f.versionAssetCount(t))
	}
	var hash string
	if err := f.db.QueryRow(`SELECT asset_hash FROM version_assets`).Scan(&hash); err != nil || hash != f.image.Hash {
		t.Fatalf("registered reference: %q %v", hash, err)
	}
	if _, meta, err := assets.LoadImage(staging.AssetRoot(f.dir), hash); err != nil || meta.Hash != f.image.Hash {
		t.Fatalf("registered reference is not readable: %v", err)
	}
}
