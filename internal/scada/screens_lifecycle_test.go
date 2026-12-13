package scada

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

const minimalScene = `{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"l1"}],"assets":[],"objects":[]}`

func lifecycleService(t *testing.T) (Service, *sql.DB) {
	t.Helper()
	db, e := sql.Open("sqlite", fmt.Sprintf("file:lifecycle-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano()))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	migration, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(migration), "\uFEFF")); e != nil {
		t.Fatal(e)
	}
	return Service{DB: db, AssetRoot: t.TempDir()}, db
}

func mustScreen(t *testing.T, s Service, name, slug string) Screen {
	t.Helper()
	item, e := s.Create(name, slug, "editable")
	if e != nil {
		t.Fatal(e)
	}
	return item
}

func saveMinimalDraft(t *testing.T, s Service, screen Screen) string {
	t.Helper()
	versionID, e := s.SaveDraft(screen.ID, screen.Version, []byte(minimalScene))
	if e != nil {
		t.Fatal(e)
	}
	return versionID
}

func TestScreenRenameSlugAndMoveRules(t *testing.T) {
	s, db := lifecycleService(t)
	item := mustScreen(t, s, "旧名称", "old-slug")
	if _, e := db.Exec("INSERT INTO folders(id,name,name_norm,created_ms,updated_ms) VALUES('f1','目录','目录',0,0)"); e != nil {
		t.Fatal(e)
	}
	other := mustScreen(t, s, "同名", "other")
	name := "新名称"
	updated, e := s.UpdateScreen(item.ID, item.Version, ScreenPatch{Name: &name})
	if e != nil || updated.Name != name || updated.Version != item.Version+1 {
		t.Fatalf("rename: %+v %v", updated, e)
	}
	conflict := "同名"
	if _, e = s.UpdateScreen(item.ID, updated.Version, ScreenPatch{Name: &conflict}); !errors.Is(e, ErrScreenNameTaken) {
		t.Fatalf("duplicate name: %v", e)
	}
	folder := "f1"
	moved, e := s.UpdateScreen(item.ID, updated.Version, ScreenPatch{FolderID: &folder})
	if e != nil || moved.Version != updated.Version+1 {
		t.Fatalf("move: %+v %v", moved, e)
	}
	missing := "ffffffffffffffffffffffffffffffff"
	if _, e = s.UpdateScreen(item.ID, moved.Version, ScreenPatch{FolderID: &missing}); !errors.Is(e, sql.ErrNoRows) {
		t.Fatalf("missing folder: %v", e)
	}
	if _, e = s.UpdateScreen(item.ID, item.Version, ScreenPatch{FolderID: &folder}); !errors.Is(e, ErrConflict) {
		t.Fatalf("stale version: %v", e)
	}
	_ = other
	mustScreen(t, s, "占位", "taken")
	slug := "new-slug"
	current, _ := s.GetScreen(item.ID)
	renamed, e := s.UpdateScreen(item.ID, current.Version, ScreenPatch{Slug: &slug})
	if e != nil || renamed.Slug != slug {
		t.Fatalf("slug: %+v %v", renamed, e)
	}
	sameSlug := "taken"
	current, _ = s.GetScreen(item.ID)
	if _, e = s.UpdateScreen(item.ID, current.Version, ScreenPatch{Slug: &sameSlug}); !errors.Is(e, ErrScreenSlugTaken) {
		t.Fatalf("slug taken: %v", e)
	}
	current, _ = s.GetScreen(item.ID)
	saveMinimalDraft(t, s, current)
	current, _ = s.GetScreen(item.ID)
	if e = s.Publish(item.ID, current.Version); e != nil {
		t.Fatal(e)
	}
	current, _ = s.GetScreen(item.ID)
	publishSlug := "another-slug"
	if _, e = s.UpdateScreen(item.ID, current.Version, ScreenPatch{Slug: &publishSlug}); !errors.Is(e, ErrScreenPublished) {
		t.Fatalf("published slug change: %v", e)
	}
}

func TestScreenDeleteRules(t *testing.T) {
	s, db := lifecycleService(t)
	target := mustScreen(t, s, "被引用", "target")
	source := mustScreen(t, s, "引用方", "source")
	versionID := saveMinimalDraft(t, s, source)
	if _, e := db.Exec("INSERT INTO version_links(version_id,object_id,target_screen_id) VALUES(?,?,?)", versionID, "object-1", target.ID); e != nil {
		t.Fatal(e)
	}
	current, _ := s.GetScreen(target.ID)
	if e := s.DeleteScreen(target.ID, current.Version); !errors.Is(e, ErrScreenReferenced) {
		t.Fatalf("referenced delete: %v", e)
	}
	current, _ = s.GetScreen(source.ID)
	if e := s.Publish(source.ID, current.Version); e != nil {
		t.Fatal(e)
	}
	current, _ = s.GetScreen(source.ID)
	if e := s.DeleteScreen(source.ID, current.Version); !errors.Is(e, ErrScreenPublished) {
		t.Fatalf("published delete: %v", e)
	}
	current, _ = s.GetScreen(source.ID)
	if e := s.Unpublish(source.ID, current.Version); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("DELETE FROM version_links WHERE target_screen_id=?", target.ID); e != nil {
		t.Fatal(e)
	}
	current, _ = s.GetScreen(target.ID)
	if e := s.DeleteScreen(target.ID, current.Version); e != nil {
		t.Fatal(e)
	}
	var versions int
	if e := db.QueryRow("SELECT count(*) FROM screen_versions WHERE screen_id=?", target.ID).Scan(&versions); e != nil || versions != 0 {
		t.Fatalf("versions after delete: %d %v", versions, e)
	}
	var screens int
	if e := db.QueryRow("SELECT count(*) FROM screens WHERE id=?", target.ID).Scan(&screens); e != nil || screens != 0 {
		t.Fatalf("screen after delete: %d %v", screens, e)
	}
}

func TestScreenDuplicateCopiesDraftAssetsBindingsAndLinks(t *testing.T) {
	s, db := lifecycleService(t)
	source := mustScreen(t, s, "源画面", "source")
	versionID := saveMinimalDraft(t, s, source)
	// The source version must reference a real, readable asset file: D03b
	// re-verifies it under the lifecycle lock before copying the references.
	_, stored := reviewPublishPNG(t, s.AssetRoot)
	assetHash := stored.Hash
	if _, e := db.Exec("INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,?,?,?,0)", stored.Hash, stored.MIME, stored.Size, stored.Key); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("INSERT INTO version_assets(version_id,asset_hash,kind) VALUES(?,?,'image')", versionID, assetHash); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)"); e != nil {
		t.Fatal(e)
	}
	pointID := strings.Repeat("cd", 16)
	if _, e := db.Exec("INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,0,0)", pointID, "c", "P", "P", "x", "{}", "float64"); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)", versionID, "object-1", "value", pointID); e != nil {
		t.Fatal(e)
	}
	linkTarget := mustScreen(t, s, "跳转目标", "jump")
	if _, e := db.Exec("INSERT INTO version_links(version_id,object_id,target_screen_id) VALUES(?,?,?)", versionID, "object-1", linkTarget.ID); e != nil {
		t.Fatal(e)
	}
	copyScreen, e := s.DuplicateScreen(source.ID, "副本", "copy", nil)
	if e != nil {
		t.Fatal(e)
	}
	if copyScreen.PublishedVersionID != "" || copyScreen.DraftVersionID == "" || copyScreen.Version != 1 {
		t.Fatalf("copy shape: %+v", copyScreen)
	}
	var scene string
	if e := db.QueryRow("SELECT scene_json FROM screen_versions WHERE id=?", copyScreen.DraftVersionID).Scan(&scene); e != nil || scene != minimalScene {
		t.Fatalf("copied scene: %q %v", scene, e)
	}
	for _, query := range []string{
		"SELECT count(*) FROM version_assets WHERE version_id=?",
		"SELECT count(*) FROM version_bindings WHERE version_id=?",
		"SELECT count(*) FROM version_links WHERE version_id=?",
	} {
		var n int
		if e := db.QueryRow(query, copyScreen.DraftVersionID).Scan(&n); e != nil || n != 1 {
			t.Fatalf("copy rows %q: %d %v", query, n, e)
		}
	}
	var sourceDraft string
	if e := db.QueryRow("SELECT draft_version_id FROM screens WHERE id=?", source.ID).Scan(&sourceDraft); e != nil || sourceDraft != versionID {
		t.Fatalf("source changed: %s %v", sourceDraft, e)
	}
	if _, e := s.DuplicateScreen(source.ID, "副本", "copy2", nil); !errors.Is(e, ErrScreenNameTaken) {
		t.Fatalf("duplicate name: %v", e)
	}
	if _, e := s.DuplicateScreen(source.ID, "另一个", "copy", nil); !errors.Is(e, ErrScreenSlugTaken) {
		t.Fatalf("duplicate slug: %v", e)
	}
}

func TestScreenLifecycleHTTPRoutes(t *testing.T) {
	s, db := lifecycleService(t)
	_ = s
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
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		encoded, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(encoded))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Auth", "yes")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	create := call("POST", "/screens", map[string]any{"name": "HTTP 画面", "slug": "http-screen", "mode": "editable"})
	if create.Code != 200 {
		t.Fatalf("create: %d %s", create.Code, create.Body)
	}
	var created struct {
		Data Screen `json:"data"`
	}
	if e := json.Unmarshal(create.Body.Bytes(), &created); e != nil {
		t.Fatal(e)
	}
	if res := call("PATCH", "/screens/"+created.Data.ID, map[string]any{"expectedVersion": created.Data.Version, "name": "改名"}); res.Code != 200 {
		t.Fatalf("patch: %d %s", res.Code, res.Body)
	}
	if res := call("PATCH", "/screens/"+created.Data.ID, map[string]any{"expectedVersion": 1, "name": "冲突"}); res.Code != 409 {
		t.Fatalf("stale patch: %d %s", res.Code, res.Body)
	}
	if _, e := s.SaveDraft(created.Data.ID, 2, []byte(minimalScene)); e != nil {
		t.Fatal(e)
	}
	if res := call("POST", "/screens/"+created.Data.ID+"/duplicate", map[string]any{"name": "副本", "slug": "http-copy"}); res.Code != 200 {
		t.Fatalf("duplicate: %d %s", res.Code, res.Body)
	}
	if res := call("DELETE", "/screens/"+created.Data.ID, map[string]any{"expectedVersion": 3}); res.Code != 200 {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	if res := call("GET", "/screens/ffffffffffffffffffffffffffffffff/versions/ffffffffffffffffffffffffffffffff", nil); res.Code != 404 {
		t.Fatalf("missing version detail: %d %s", res.Code, res.Body)
	}
}
