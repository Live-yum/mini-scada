package scada

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/png"
	"mini-scada/internal/assets"
	"mini-scada/internal/assets/lifecycle"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// reviewPublishPNGSize returns a valid PNG payload of the requested square size
// and its stored metadata. Distinct sizes produce distinct content hashes.
func reviewPublishPNGSize(t *testing.T, root string, size int) ([]byte, assets.Image) {
	t.Helper()
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewNRGBA(image.Rect(0, 0, size, size))); err != nil {
		t.Fatal(err)
	}
	meta, err := assets.StoreImage(root, raw.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return raw.Bytes(), meta
}

func reviewPublishPNG(t *testing.T, root string) ([]byte, assets.Image) {
	t.Helper()
	return reviewPublishPNGSize(t, root, 2)
}

// reviewPublishScene declares exactly one image and one image object.
func reviewPublishScene(hash string) []byte {
	return []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"l"}],"assets":[{"hash":"%s","mime":"image/png","kind":"image"}],"objects":[{"id":"img","type":"image","layerId":"l","transform":[1,0,0,1,0,0],"geometry":{"width":2,"height":2,"assetHash":"%s"},"style":{},"bindings":[],"actions":[]}]}`, hash, hash))
}

func reviewAssetPath(root string, meta assets.Image) string {
	return filepath.Join(root, meta.Hash[:2], meta.Hash)
}

// reviewPublishWithAsset stores a draft containing one valid image reference and
// returns the screen plus the stored image.
func reviewPublishWithAsset(t *testing.T) (Service, *sql.DB, Screen, assets.Image) {
	t.Helper()
	service, db := lifecycleService(t)
	screen := mustScreen(t, service, "素材发布", "asset-publish")
	_, meta := reviewPublishPNG(t, service.AssetRoot)
	scene := reviewPublishScene(meta.Hash)
	if _, err := Validate(scene); err != nil {
		t.Fatalf("fixture scene invalid: %v", err)
	}
	if _, err := service.SaveDraft(screen.ID, screen.Version, scene); err != nil {
		t.Fatalf("save draft with stored image: %v", err)
	}
	return service, db, screen, meta
}

// A published version must survive a failed publish unchanged: the published
// pointer, the screen revision and the still-active view tokens.
func assertPublishedUnchanged(t *testing.T, db *sql.DB, screenID, wantPublished string, wantVersion int, tokenID string) {
	t.Helper()
	var published sql.NullString
	var version int
	if err := db.QueryRow(`SELECT published_version_id,version FROM screens WHERE id=?`, screenID).Scan(&published, &version); err != nil {
		t.Fatal(err)
	}
	if published.String != wantPublished || version != wantVersion {
		t.Fatalf("failed publish changed screen: published=%q version=%d, want published=%q version=%d", published.String, version, wantPublished, wantVersion)
	}
	if tokenID != "" {
		var revoked sql.NullInt64
		if err := db.QueryRow(`SELECT revoked_ms FROM view_tokens WHERE id=?`, tokenID).Scan(&revoked); err != nil {
			t.Fatal(err)
		}
		if revoked.Valid {
			t.Fatalf("failed publish revoked token %s", tokenID)
		}
	}
}

func TestPublishCheckedRejectsMissingAssetFile(t *testing.T) {
	service, db, screen, meta := reviewPublishWithAsset(t)
	if _, err := service.PublishChecked(screen.ID, screen.Version+1, true); err != nil {
		t.Fatalf("seed publish: %v", err)
	}
	var published string
	if err := db.QueryRow(`SELECT published_version_id FROM screens WHERE id=?`, screen.ID).Scan(&published); err != nil || published == "" {
		t.Fatalf("seed publish pointer: %q %v", published, err)
	}
	tokenID := strings.Repeat("1a", 16)
	if _, err := db.Exec(`INSERT INTO view_tokens(id,screen_id,version_id,token_hash,created_ms) VALUES(?,?,?,?,0)`, tokenID, screen.ID, published, strings.Repeat("2b", 32)); err != nil {
		t.Fatal(err)
	}
	// Save a new draft while the file still exists, then delete the file before publishing.
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.SaveDraft(screen.ID, current.Version, reviewPublishScene(meta.Hash)); err != nil {
		t.Fatal(err)
	}
	current, _ = service.GetScreen(screen.ID)
	if err := os.Remove(reviewAssetPath(service.AssetRoot, meta)); err != nil {
		t.Fatal(err)
	}
	warnings, err := service.PublishChecked(screen.ID, current.Version, true)
	if err == nil {
		t.Fatalf("publish with missing asset file succeeded, warnings=%d", len(warnings))
	}
	if !strings.Contains(err.Error(), "发布拒绝") || !strings.Contains(err.Error(), "资源") {
		t.Fatalf("missing asset error is not operator facing: %q", err.Error())
	}
	if strings.Contains(err.Error(), service.AssetRoot) || strings.Contains(err.Error(), "C:") {
		t.Fatalf("publish error leaks local path: %q", err.Error())
	}
	assertPublishedUnchanged(t, db, screen.ID, published, current.Version, tokenID)
}

func TestPublishCheckedRejectsTamperedAssetFile(t *testing.T) {
	service, db, screen, meta := reviewPublishWithAsset(t)
	current, _ := service.GetScreen(screen.ID)
	path := reviewAssetPath(service.AssetRoot, meta)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-8] ^= 0xff
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	warnings, err := service.PublishChecked(screen.ID, current.Version, true)
	if err == nil {
		t.Fatalf("publish with tampered asset file succeeded, warnings=%d", len(warnings))
	}
	if !strings.Contains(err.Error(), "发布拒绝") {
		t.Fatalf("tampered asset error is not operator facing: %q", err.Error())
	}
	assertPublishedUnchanged(t, db, screen.ID, "", current.Version, "")
}

func TestPublishCheckedRejectsAssetMetadataMismatch(t *testing.T) {
	cases := []struct {
		name   string
		tamper func(t *testing.T, service Service, screen Screen, meta assets.Image) []byte
	}{
		{"assets table mime", func(t *testing.T, service Service, screen Screen, meta assets.Image) []byte {
			if _, err := service.DB.Exec(`UPDATE assets SET mime='image/jpeg' WHERE sha256=?`, meta.Hash); err != nil {
				t.Fatal(err)
			}
			return reviewPublishScene(meta.Hash)
		}},
		{"assets table size", func(t *testing.T, service Service, screen Screen, meta assets.Image) []byte {
			if _, err := service.DB.Exec(`UPDATE assets SET size_bytes=size_bytes+1 WHERE sha256=?`, meta.Hash); err != nil {
				t.Fatal(err)
			}
			return reviewPublishScene(meta.Hash)
		}},
		{"version asset kind", func(t *testing.T, service Service, screen Screen, meta assets.Image) []byte {
			if _, err := service.DB.Exec(`UPDATE version_assets SET kind='preview' WHERE asset_hash=?`, meta.Hash); err != nil {
				t.Fatal(err)
			}
			return reviewPublishScene(meta.Hash)
		}},
		{"scene declares jpeg", func(t *testing.T, service Service, screen Screen, meta assets.Image) []byte {
			scene := strings.Replace(string(reviewPublishScene(meta.Hash)), `"mime":"image/png"`, `"mime":"image/jpeg"`, 1)
			var versionID string
			if err := service.DB.QueryRow(`SELECT draft_version_id FROM screens WHERE id=?`, screen.ID).Scan(&versionID); err != nil {
				t.Fatal(err)
			}
			if _, err := service.DB.Exec(`UPDATE screen_versions SET scene_json=? WHERE id=?`, scene, versionID); err != nil {
				t.Fatal(err)
			}
			return []byte(scene)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service, db, screen, meta := reviewPublishWithAsset(t)
			scene := tc.tamper(t, service, screen, meta)
			_ = scene
			current, _ := service.GetScreen(screen.ID)
			if _, err := service.PublishChecked(screen.ID, current.Version, true); err == nil {
				t.Fatalf("publish succeeded despite %s mismatch", tc.name)
			} else if !strings.Contains(err.Error(), "发布拒绝") {
				t.Fatalf("%s mismatch error is not operator facing: %q", tc.name, err.Error())
			}
			assertPublishedUnchanged(t, db, screen.ID, "", current.Version, "")
		})
	}
}

func TestPublishCheckedRejectsUndeclaredVersionAsset(t *testing.T) {
	service, db, screen, meta := reviewPublishWithAsset(t)
	_, extra := reviewPublishPNGSize(t, service.AssetRoot, 3)
	if _, err := db.Exec(`INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,?,?,?,0)`, extra.Hash, extra.MIME, extra.Size, extra.Key); err != nil {
		t.Fatal(err)
	}
	var versionID string
	if err := db.QueryRow(`SELECT draft_version_id FROM screens WHERE id=?`, screen.ID).Scan(&versionID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO version_assets(version_id,asset_hash,kind) VALUES(?,?,'image')`, versionID, extra.Hash); err != nil {
		t.Fatal(err)
	}
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err == nil {
		t.Fatal("publish succeeded with an extra version image not declared by the scene")
	}
	assertPublishedUnchanged(t, db, screen.ID, "", current.Version, "")
	_ = meta
}

func TestPublishCheckedRejectsSymlinkedAssetFile(t *testing.T) {
	service, db, screen, meta := reviewPublishWithAsset(t)
	path := reviewAssetPath(service.AssetRoot, meta)
	backup := filepath.Join(t.TempDir(), "backup")
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(backup, path); err != nil {
		t.Skipf("symlink creation is not permitted in this environment: %v", err)
	}
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err == nil {
		t.Fatal("publish succeeded with a symlinked asset file")
	}
	assertPublishedUnchanged(t, db, screen.ID, "", current.Version, "")
}

func TestPublishCheckedRejectsSymlinkedAssetDirectory(t *testing.T) {
	service, db, screen, meta := reviewPublishWithAsset(t)
	dir := filepath.Join(service.AssetRoot, meta.Hash[:2])
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, filepath.Join(outside, "stash")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "stash"), dir); err != nil {
		t.Skipf("symlink creation is not permitted in this environment: %v", err)
	}
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err == nil {
		t.Fatal("publish succeeded with a symlinked asset directory")
	}
	assertPublishedUnchanged(t, db, screen.ID, "", current.Version, "")
}

// A valid image publishes and the published runtime asset route serves exactly
// the verified bytes.
func TestPublishCheckedAcceptsValidAssetAndRuntimeServesIt(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MINISCADA_DATA", dataDir)
	service, db := lifecycleService(t)
	service.AssetRoot = filepath.Join(dataDir, "assets")
	screen := mustScreen(t, service, "正常图片", "asset-valid")
	pngData, meta := reviewPublishPNG(t, service.AssetRoot)
	if _, err := service.SaveDraft(screen.ID, screen.Version, reviewPublishScene(meta.Hash)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PublishChecked(screen.ID, 2, true); err != nil {
		t.Fatalf("valid image publish: %v", err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterRuntimePublic(router.Group("/api/v1"), db)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/runtime/"+screen.Slug+"/assets/"+meta.Hash, nil))
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), pngData) {
		t.Fatalf("runtime asset: %d %d bytes", w.Code, w.Body.Len())
	}
}

// A file replaced by a directory is not a regular file, so the publish must
// fail even though the path still exists. This covers the same rejection branch
// as a symlink on systems where symlink creation needs extra privileges.
func TestPublishCheckedRejectsNonRegularAssetFile(t *testing.T) {
	service, db, screen, meta := reviewPublishWithAsset(t)
	path := reviewAssetPath(service.AssetRoot, meta)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err == nil {
		t.Fatal("publish succeeded with a non-regular asset file")
	}
	assertPublishedUnchanged(t, db, screen.ID, "", current.Version, "")
}

// The verification and the published-pointer switch must not run while another
// process/goroutine (here: the online GC) holds the asset lifecycle lock: a
// publish started while the lock is held waits, then verifies the file and
// switches only after the lock is released.
func TestPublishCheckedWaitsForAssetLifecycleLock(t *testing.T) {
	service, db, screen, meta := reviewPublishWithAsset(t)
	current, _ := service.GetScreen(screen.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	holder, err := lifecycle.Acquire(ctx, service.AssetRoot)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, publishErr := service.PublishChecked(screen.ID, current.Version, true)
		done <- publishErr
	}()
	select {
	case publishErr := <-done:
		t.Fatalf("publish did not wait for the held lifecycle lock: %v", publishErr)
	case <-time.After(150 * time.Millisecond):
	}
	if err := holder.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case publishErr := <-done:
		if publishErr != nil {
			t.Fatalf("publish after lock release: %v", publishErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("publish did not resume after the lifecycle lock was released")
	}
	var published string
	if err := db.QueryRow(`SELECT COALESCE(published_version_id,'') FROM screens WHERE id=?`, screen.ID).Scan(&published); err != nil || published == "" {
		t.Fatalf("publish did not switch after lock release: %q %v", published, err)
	}
	_ = meta
}

// Version-referenced preview images are part of the publish contract too: an
// image-less scene with a tampered preview file must not publish.
func TestPublishCheckedRejectsTamperedPreviewFile(t *testing.T) {
	service, db := lifecycleService(t)
	screen := mustScreen(t, service, "预览画面", "asset-preview")
	pngData, preview := reviewPublishPNGSize(t, service.AssetRoot, 4)
	if _, err := service.SaveDraftWithPreviews(screen.ID, screen.Version, []byte(minimalScene), []assets.Image{preview}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PublishChecked(screen.ID, 2, true); err != nil {
		t.Fatalf("valid preview publish: %v", err)
	}
	var published string
	if err := db.QueryRow(`SELECT COALESCE(published_version_id,'') FROM screens WHERE id=?`, screen.ID).Scan(&published); err != nil || published == "" {
		t.Fatalf("seed preview publish pointer: %q %v", published, err)
	}
	current, _ := service.GetScreen(screen.ID)
	if _, err := service.SaveDraftWithPreviews(screen.ID, current.Version, []byte(minimalScene), []assets.Image{preview}); err != nil {
		t.Fatal(err)
	}
	current, _ = service.GetScreen(screen.ID)
	path := reviewAssetPath(service.AssetRoot, preview)
	tampered := append([]byte(nil), pngData...)
	tampered[len(tampered)-8] ^= 0xff
	if err := os.WriteFile(path, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PublishChecked(screen.ID, current.Version, true); err == nil {
		t.Fatal("publish succeeded with a tampered preview file")
	}
	assertPublishedUnchanged(t, db, screen.ID, published, current.Version, "")
}

// HTTP: a fatal asset failure is a 400 validation error with operator-facing
// guidance and no local path, and the publish pointer stays unchanged.
func TestPublishHTTPRejectsMissingAssetFile(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MINISCADA_DATA", dataDir)
	service, db := lifecycleService(t)
	service.AssetRoot = filepath.Join(dataDir, "assets")
	screen := mustScreen(t, service, "HTTP 素材", "asset-http")
	_, meta := reviewPublishPNG(t, service.AssetRoot)
	if _, err := service.SaveDraft(screen.ID, screen.Version, reviewPublishScene(meta.Hash)); err != nil {
		t.Fatal(err)
	}
	current, _ := service.GetScreen(screen.ID)
	if err := os.Remove(reviewAssetPath(service.AssetRoot, meta)); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterAdmin(router.Group("/api/v1"), db)
	body := strings.NewReader("{\"expectedVersion\":" + fmt.Sprint(current.Version) + ",\"confirmWarnings\":true}")
	req := httptest.NewRequest("POST", "/api/v1/screens/"+screen.ID+"/publish", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "发布拒绝") || !strings.Contains(w.Body.String(), "VALIDATION_ERROR") {
		t.Fatalf("missing asset publish over HTTP: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), dataDir) {
		t.Fatalf("HTTP publish error leaks local path: %s", w.Body)
	}
	assertPublishedUnchanged(t, db, screen.ID, "", current.Version, "")
}
