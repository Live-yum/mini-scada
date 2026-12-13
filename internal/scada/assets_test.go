package scada

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"mini-scada/internal/assets"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestAssetVersionAuthorizationAndMissingFile(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MINISCADA_DATA", dataDir)
	db, e := sql.Open("sqlite", "file:assets-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	service := Service{DB: db, AssetRoot: filepath.Join(dataDir, "assets")}
	screen, e := service.Create("屏幕", "screen", "editable")
	if e != nil {
		t.Fatal(e)
	}
	other, e := service.Create("其他", "other", "editable")
	if e != nil {
		t.Fatal(e)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Auth") != "yes" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	})
	RegisterAdmin(group, db)
	RegisterRuntimePublic(group, db)
	var imageData bytes.Buffer
	if e = png.Encode(&imageData, image.NewNRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, _ := form.CreateFormFile("file", "not-a-path.png")
	_, _ = file.Write(imageData.Bytes())
	_ = form.Close()
	req := httptest.NewRequest("POST", "/api/v1/screens/"+screen.ID+"/assets", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Test-Auth", "yes")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != 200 {
		t.Fatalf("upload: %d %s", res.Code, res.Body)
	}
	var uploaded struct {
		Data struct {
			Hash string `json:"hash"`
		} `json:"data"`
	}
	if e = json.Unmarshal(res.Body.Bytes(), &uploaded); e != nil {
		t.Fatal(e)
	}
	hash := uploaded.Data.Hash
	get := func(path string, auth bool) int {
		r := httptest.NewRequest("GET", path, nil)
		if auth {
			r.Header.Set("X-Test-Auth", "yes")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w.Code
	}
	draftPath := "/api/v1/screens/" + screen.ID + "/assets/" + hash
	runtimePath := "/api/v1/runtime/screen/assets/" + hash
	if code := get(draftPath, false); code != 401 {
		t.Fatalf("anonymous %d", code)
	}
	if code := get(draftPath, true); code != 404 {
		t.Fatalf("unreferenced %d", code)
	}
	scene := []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"l"}],"assets":[{"hash":"%s","mime":"image/png","kind":"image"}],"objects":[{"id":"img","type":"image","layerId":"l","transform":[1,0,0,1,0,0],"geometry":{"width":2,"height":2,"assetHash":"%s"},"style":{},"bindings":[],"actions":[]}]}`, hash, hash))
	firstVersion, e := service.SaveDraft(screen.ID, 1, scene)
	if e != nil {
		t.Fatal(e)
	}
	if code := get(draftPath+"?version="+firstVersion, true); code != 200 {
		t.Fatalf("matching draft version %d", code)
	}
	if code := get(draftPath+"?version="+strings.Repeat("0", 32), true); code != 404 {
		t.Fatalf("mismatched draft version %d", code)
	}
	if code := get(draftPath, true); code != 200 {
		t.Fatalf("draft %d", code)
	}
	if code := get("/api/v1/screens/"+other.ID+"/assets/"+hash, true); code != 404 {
		t.Fatalf("other screen %d", code)
	}
	if code := get(runtimePath, true); code != 404 {
		t.Fatalf("unpublished %d", code)
	}
	if e = service.Publish(screen.ID, 2); e != nil {
		t.Fatal(e)
	}
	if code := get(runtimePath, true); code != 200 {
		t.Fatalf("published %d", code)
	}
	if code := get(runtimePath+"?version="+firstVersion, true); code != 200 {
		t.Fatalf("matching published version %d", code)
	}
	if code := get(runtimePath+"?version="+strings.Repeat("0", 32), true); code != 404 {
		t.Fatalf("mismatched published version %d", code)
	}
	for _, path := range []string{draftPath, runtimePath} {
		for _, query := range []string{"?version=", "?version", "?version=" + firstVersion + "&version=" + firstVersion, "?version=invalid"} {
			if code := get(path+query, true); code != http.StatusBadRequest {
				t.Fatalf("invalid version query %q: %d", query, code)
			}
		}
	}
	blank := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"l"}],"objects":[]}`)
	if _, e = service.SaveDraft(screen.ID, 3, blank); e != nil {
		t.Fatal(e)
	}
	if code := get(draftPath, true); code != 404 {
		t.Fatalf("new draft %d", code)
	}
	if code := get(draftPath+"?version="+firstVersion, true); code != 404 {
		t.Fatalf("superseded draft version %d", code)
	}
	if code := get(runtimePath, true); code != 200 {
		t.Fatalf("published snapshot changed %d", code)
	}
	if e = os.Remove(filepath.Join(dataDir, "assets", hash[:2], hash)); e != nil {
		t.Fatal(e)
	}
	if _, e = service.SaveDraft(screen.ID, 4, scene); e == nil {
		t.Fatal("missing file accepted")
	}
	var version int
	_ = db.QueryRow("SELECT version FROM screens WHERE id=?", screen.ID).Scan(&version)
	if version != 4 {
		t.Fatalf("failed save changed version to %d", version)
	}
}

// A valid image in both versions must not escape after the selected version
// changes while the server is reading the file.
func TestAssetVersionSwitchDuringFileRead(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MINISCADA_DATA", dataDir)
	db, err := sql.Open("sqlite", "file:asset-switch?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	service := Service{DB: db, AssetRoot: filepath.Join(dataDir, "assets")}
	screen, err := service.Create("屏幕", "switch", "editable")
	if err != nil {
		t.Fatal(err)
	}
	var img bytes.Buffer
	if err = png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	meta, err := assets.StoreImage(service.AssetRoot, img.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	scene := []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"l"}],"assets":[{"hash":"%s","mime":"image/png","kind":"image"}],"objects":[{"id":"img","type":"image","layerId":"l","transform":[1,0,0,1,0,0],"geometry":{"width":2,"height":2,"assetHash":"%s"},"style":{},"bindings":[],"actions":[]}]}`, meta.Hash, meta.Hash))
	published, err := service.SaveDraft(screen.ID, 1, scene)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Publish(screen.ID, 2); err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDraft(screen.ID, 3, scene)
	if err != nil {
		t.Fatal(err)
	}
	var onLoad func()
	router := gin.New()
	registerAdminWithImageLoader(router.Group("/api/v1"), db, func(root, hash string) ([]byte, assets.Image, error) {
		data, image, err := assets.LoadImage(root, hash)
		if onLoad != nil {
			onLoad()
		}
		return data, image, err
	})
	for _, tc := range []struct {
		name, column, from, to, path string
		explicit, restore            bool
	}{
		{"draft explicit", "draft_version_id", draft, published, "/screens/" + screen.ID, true, false},
		{"draft implicit", "draft_version_id", draft, published, "/screens/" + screen.ID, false, false},
		{"published explicit", "published_version_id", published, draft, "/runtime/switch", true, false},
		{"published implicit", "published_version_id", published, draft, "/runtime/switch", false, false},
		{"draft switched back", "draft_version_id", draft, published, "/screens/" + screen.ID, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			onLoad = func() {
				if _, err := db.Exec("UPDATE screens SET "+tc.column+"=?,version=version+1 WHERE id=?", tc.to, screen.ID); err != nil {
					t.Fatal(err)
				}
				if tc.restore {
					if _, err := db.Exec("UPDATE screens SET "+tc.column+"=?,version=version+1 WHERE id=?", tc.from, screen.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			path := "/api/v1" + tc.path + "/assets/" + meta.Hash
			if tc.explicit {
				path += "?version=" + tc.from
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
			if response.Code != http.StatusNotFound {
				t.Fatalf("status %d: %s", response.Code, response.Body.String())
			}
			if bytes.Equal(response.Body.Bytes(), img.Bytes()) {
				t.Fatal("image was served after version changed")
			}
			if _, err := db.Exec("UPDATE screens SET "+tc.column+"=?,version=version+1 WHERE id=?", tc.from, screen.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
