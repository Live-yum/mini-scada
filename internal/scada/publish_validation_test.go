package scada

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func publishTestService(t *testing.T) (Service, *gin.Engine) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	m, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(m), "\uFEFF")); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterAdmin(router.Group("/api/v1"), db)
	return Service{DB: db}, router
}

func sceneJSON(t *testing.T, objects string, assets string) []byte {
	t.Helper()
	if objects == "" {
		objects = "[]"
	}
	if assets == "" {
		assets = "[]"
	}
	raw := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":` + assets + `,"objects":` + objects + `}`)
	if _, err := Validate(raw); err != nil {
		t.Fatalf("fixture scene invalid: %v", err)
	}
	return raw
}

func publishHTTP(t *testing.T, router *gin.Engine, id string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/v1/screens/"+id+"/publish", strings.NewReader(string(encoded)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func publishedOf(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var published sql.NullString
	if err := db.QueryRow(`SELECT published_version_id FROM screens WHERE id=?`, id).Scan(&published); err != nil {
		t.Fatal(err)
	}
	return published.String
}

func TestPublishRequiresWarningConfirmation(t *testing.T) {
	service, router := publishTestService(t)
	screen, err := service.Create("警告画面", "publish-warnings", "editable")
	if err != nil {
		t.Fatal(err)
	}
	objects := `[{"id":"placeholder-1","type":"placeholder","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]},` +
		`{"id":"unbound-1","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10},"style":{},"bindings":[],"actions":[]}]`
	if _, err = service.SaveDraft(screen.ID, 1, sceneJSON(t, objects, "")); err != nil {
		t.Fatal(err)
	}
	w := publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 2})
	if w.Code != 409 || !strings.Contains(w.Body.String(), "PUBLISH_WARNINGS") || !strings.Contains(w.Body.String(), "PLACEHOLDER_OBJECT") || !strings.Contains(w.Body.String(), "UNBOUND_OBJECT") {
		t.Fatalf("unconfirmed publish: %d %s", w.Code, w.Body)
	}
	if publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatal("warning draft was published without confirmation")
	}
	w = publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 2, "confirmWarnings": true})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "PLACEHOLDER_OBJECT") {
		t.Fatalf("confirmed publish: %d %s", w.Code, w.Body)
	}
	if publishedOf(t, service.DB, screen.ID) == "" {
		t.Fatal("confirmed draft was not published")
	}
}

// insertDraftBypassingSave stores a version directly, as staged imports do, so
// fatal publish checks can be exercised for data that never went through SaveDraft.
func insertDraftBypassingSave(t *testing.T, service Service, screenID string, scene []byte) {
	t.Helper()
	versionID := strings.Repeat("e", 32)
	if _, err := service.DB.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES(?,?,1,?,?,0,'test')`, versionID, screenID, string(scene), strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.DB.Exec(`UPDATE screens SET draft_version_id=? WHERE id=?`, versionID, screenID); err != nil {
		t.Fatal(err)
	}
}

func TestPublishRejectsMissingAssets(t *testing.T) {
	service, router := publishTestService(t)
	screen, err := service.Create("资源缺失画面", "publish-missing-asset", "editable")
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("a", 64)
	assets := `[{"hash":"` + hash + `","mime":"image/png","kind":"image"}]`
	objects := `[{"id":"img-1","type":"image","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":2,"height":2,"assetHash":"` + hash + `"},"style":{},"bindings":[],"actions":[]}]`
	insertDraftBypassingSave(t, service, screen.ID, sceneJSON(t, objects, assets))
	w := publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 1, "confirmWarnings": true})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "发布拒绝") {
		t.Fatalf("missing asset publish: %d %s", w.Code, w.Body)
	}
	if publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatal("draft with missing assets was published")
	}
}

func TestPublishRejectsMissingNavigateTarget(t *testing.T) {
	service, router := publishTestService(t)
	screen, err := service.Create("跳转失效画面", "publish-missing-target", "editable")
	if err != nil {
		t.Fatal(err)
	}
	target := strings.Repeat("0", 32)
	objects := `[{"id":"nav-1","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10},"style":{},"bindings":[],"actions":[{"type":"navigate","targetScreenId":"` + target + `"}]}]`
	insertDraftBypassingSave(t, service, screen.ID, sceneJSON(t, objects, ""))
	w := publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 1, "confirmWarnings": true})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "发布拒绝") {
		t.Fatalf("missing navigate target publish: %d %s", w.Code, w.Body)
	}
	if publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatal("draft with missing navigate target was published")
	}
}

func TestPublishWarnsUnpublishedNavigateTarget(t *testing.T) {
	service, router := publishTestService(t)
	target, err := service.Create("未发布目标", "publish-target", "editable")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveDraft(target.ID, 1, sceneJSON(t, "", "")); err != nil {
		t.Fatal(err)
	}
	source, err := service.Create("跳转来源", "publish-source", "editable")
	if err != nil {
		t.Fatal(err)
	}
	objects := `[{"id":"nav-1","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10},"style":{},"bindings":[],"actions":[{"type":"navigate","targetScreenId":"` + target.ID + `"}]}]`
	if _, err = service.SaveDraft(source.ID, 1, sceneJSON(t, objects, "")); err != nil {
		t.Fatal(err)
	}
	w := publishHTTP(t, router, source.ID, map[string]any{"expectedVersion": 2, "confirmWarnings": true})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "UNPUBLISHED_NAVIGATE_TARGET") {
		t.Fatalf("navigate warning publish: %d %s", w.Code, w.Body)
	}
}
