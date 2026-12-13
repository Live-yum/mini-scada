package importer

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
	_ "modernc.org/sqlite"
)

// The isolated directory is intentionally retained after the test because
// cleanup of test directories was blocked in this environment.
func inlineStageRouter(t *testing.T) (*gin.Engine, *sql.DB, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "miniscada-inline-stage-test-")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, "test.db"))+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	schema, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	group := r.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Auth") != "yes" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	RegisterStaged(group, db, dir)
	return r, db, dir
}

func inlineHT(t *testing.T, red uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: red, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
	data, err := json.Marshal(map[string]any{"v": "1", "d": []any{map[string]any{"c": "ht.Node", "i": 1, "p": map[string]any{"position": map[string]any{"x": 10, "y": 10}, "width": 6, "height": 4, "image": url}, "s": map[string]any{}}}})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func stageImageHash(t *testing.T, response *httptest.ResponseRecorder) (stagedReply, string) {
	t.Helper()
	batch := parseStage(t, response)
	var envelope struct {
		Data struct {
			Screens []struct {
				Scene struct {
					Assets []struct {
						Hash string `json:"hash"`
					} `json:"assets"`
					Objects []struct {
						Type string `json:"type"`
					} `json:"objects"`
				} `json:"scene"`
			} `json:"screens"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Data.Screens) != 1 || len(envelope.Data.Screens[0].Scene.Assets) != 1 || envelope.Data.Screens[0].Scene.Objects[0].Type != "image" {
		t.Fatalf("image not converted: %s", response.Body.String())
	}
	return batch, envelope.Data.Screens[0].Scene.Assets[0].Hash
}

func TestStagedInlineImagePreviewAndAtomicCommit(t *testing.T) {
	r, db, dir := inlineStageRouter(t)
	batch, hash := stageImageHash(t, stageUpload(t, r, "inline.json", inlineHT(t, 42)))
	path := fmt.Sprintf("/api/v1/imports/%s/screens/%s/assets/%s", batch.Data.ID, batch.Data.Screens[0].ID, hash)
	response := stageGet(r, path)
	if response.Code != 200 || response.Header().Get("Content-Type") != "image/png" || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("preview: %d %s", response.Code, response.Body.String())
	}
	if got := stageGet(r, strings.Replace(path, batch.Data.ID, strings.Repeat("a", 32), 1)); got.Code != 404 {
		t.Fatalf("other batch: %d", got.Code)
	}
	unauth := httptest.NewRecorder()
	r.ServeHTTP(unauth, httptest.NewRequest("GET", path, nil))
	if unauth.Code != 401 {
		t.Fatalf("anonymous: %d", unauth.Code)
	}

	// A batch invalidated while the file is loading cannot return stale bytes.
	raceRouter := gin.New()
	group := raceRouter.Group("/api/v1")
	registerStagedAssetsWithLoader(group, db, dir, func(root, key string) ([]byte, assets.Image, error) {
		data, meta, err := assets.LoadImage(root, key)
		if _, e := db.Exec(`UPDATE import_batches SET status='cancelled' WHERE id=?`, batch.Data.ID); e != nil {
			t.Fatal(e)
		}
		return data, meta, err
	})
	if got := stageGet(raceRouter, path); got.Code != 404 {
		t.Fatalf("invalidated preview: %d", got.Code)
	}
	if _, err := db.Exec(`UPDATE import_batches SET status='staged' WHERE id=?`, batch.Data.ID); err != nil {
		t.Fatal(err)
	}

	commitPath := "/api/v1/imports/" + batch.Data.ID + "/commit"
	body := map[string]any{"expectedVersion": batch.Data.Version, "screens": []any{map[string]any{"id": batch.Data.Screens[0].ID, "name": "inline", "slug": "inline"}}}
	if _, err := db.Exec(`CREATE TRIGGER fail_version_asset BEFORE INSERT ON version_assets BEGIN SELECT RAISE(ABORT,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if got := stagePost(r, commitPath, body); got.Code != 500 {
		t.Fatalf("expected rollback: %d %s", got.Code, got.Body)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM screens`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial screen: %d %v", count, err)
	}
	if _, err := db.Exec(`DROP TRIGGER fail_version_asset`); err != nil {
		t.Fatal(err)
	}
	if got := stagePost(r, commitPath, body); got.Code != 200 {
		t.Fatalf("commit: %d %s", got.Code, got.Body)
	}
	if err := db.QueryRow(`SELECT count(*) FROM version_assets WHERE asset_hash=? AND kind='image'`, hash).Scan(&count); err != nil || count != 1 {
		t.Fatalf("version asset: %d %v", count, err)
	}
	if got := stageGet(r, path); got.Code != 404 {
		t.Fatalf("committed batch still accessible: %d", got.Code)
	}
}

func TestStagedInlineImageTamperingPreventsCommit(t *testing.T) {
	r, db, dir := inlineStageRouter(t)
	batch, hash := stageImageHash(t, stageUpload(t, r, "inline.json", inlineHT(t, 83)))
	path := filepath.Join(dir, "assets", hash[:2], hash)
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	preview := fmt.Sprintf("/api/v1/imports/%s/screens/%s/assets/%s", batch.Data.ID, batch.Data.Screens[0].ID, hash)
	if got := stageGet(r, preview); got.Code != 404 {
		t.Fatalf("tampered preview: %d", got.Code)
	}
	body := map[string]any{"expectedVersion": batch.Data.Version, "screens": []any{map[string]any{"id": batch.Data.Screens[0].ID, "name": "tampered", "slug": "tampered"}}}
	if got := stagePost(r, "/api/v1/imports/"+batch.Data.ID+"/commit", body); got.Code != 400 {
		t.Fatalf("tampered commit: %d %s", got.Code, got.Body)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM screens`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial screen: %d %v", count, err)
	}
}
