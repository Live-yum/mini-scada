package scada

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPublishCheckHTTPReturnsExactDraftWithoutPublishingOrNotifying(t *testing.T) {
	t.Setenv("MINISCADA_DATA", t.TempDir())
	service, _ := publishTestService(t)
	screen, err := service.Create("待审核画面", "check-draft", "editable")
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.SaveDraft(screen.ID, 1, sceneJSON(t, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Publish(screen.ID, 2); err != nil {
		t.Fatal(err)
	}
	tokenID := strings.Repeat("2c", 16)
	if _, err := service.DB.Exec(`INSERT INTO view_tokens(id,screen_id,version_id,token_hash,created_ms) VALUES(?,?,?,?,0)`, tokenID, screen.ID, published, strings.Repeat("3d", 32)); err != nil {
		t.Fatal(err)
	}
	objects := `[{"id":"check-placeholder","type":"placeholder","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]}]`
	draft, err := service.SaveDraft(screen.ID, 3, sceneJSON(t, objects, ""))
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	notifications := 0
	RegisterAdmin(router.Group("/api/v1"), service.DB, func(string) { notifications++ })
	get := func(query string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/screens/"+screen.ID+"/publish-check"+query, nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	w := get("?expectedVersion=4")
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("preflight response = %d %s", w.Code, w.Body)
	}
	var result struct {
		Data PublishCheck `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Data.ScreenVersion != 4 || result.Data.DraftVersionID != draft || len(result.Data.Warnings) != 1 || result.Data.Warnings[0].Code != "PLACEHOLDER_OBJECT" || result.Data.Warnings[0].ObjectID != "check-placeholder" {
		t.Fatalf("unexpected exact draft review: %+v", result.Data)
	}
	if notifications != 0 {
		t.Fatal("checking must not send a runtime publication notification")
	}
	assertPublishedUnchanged(t, service.DB, screen.ID, published, 4, tokenID)
	for _, q := range []string{"", "?expectedVersion=0", "?expectedVersion=abc"} {
		if invalid := get(q); invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), "VALIDATION_ERROR") {
			t.Fatalf("invalid version %q = %d %s", q, invalid.Code, invalid.Body)
		}
	}
	if stale := get("?expectedVersion=3"); stale.Code != http.StatusConflict {
		t.Fatalf("old draft version = %d %s", stale.Code, stale.Body)
	}
	if w = publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 4}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "PUBLISH_WARNINGS") {
		t.Fatalf("preflight bypassed explicit confirmation: %d %s", w.Code, w.Body)
	}
	assertPublishedUnchanged(t, service.DB, screen.ID, published, 4, tokenID)
	if w = publishHTTP(t, router, screen.ID, map[string]any{"expectedVersion": 4, "confirmWarnings": true}); w.Code != http.StatusOK {
		t.Fatalf("confirmed publish = %d %s", w.Code, w.Body)
	}
	if notifications != 1 || publishedOf(t, service.DB, screen.ID) != draft {
		t.Fatal("confirmed publish should notify once and update the pointer")
	}
}

func TestPublishCheckValidatesAssetFilesWithoutChangingCurrentPublication(t *testing.T) {
	service, db, screen, meta := reviewPublishWithAsset(t)
	if _, err := service.PublishChecked(screen.ID, screen.Version+1, true); err != nil {
		t.Fatal(err)
	}
	current, err := service.GetScreen(screen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if check, err := service.CheckDraftPublication(context.Background(), screen.ID, current.Version); err != nil || check.DraftVersionID != current.DraftVersionID {
		t.Fatalf("valid existing assets = %+v %v", check, err)
	}
	if err := os.Remove(reviewAssetPath(service.AssetRoot, meta)); err != nil {
		t.Fatal(err)
	}
	if result, err := service.CheckDraftPublication(context.Background(), screen.ID, current.Version); err == nil || !strings.Contains(err.Error(), "发布拒绝") || strings.Contains(err.Error(), service.AssetRoot) {
		t.Fatalf("asset check should reject without exposing storage paths: %+v %v", result, err)
	}
	assertPublishedUnchanged(t, db, screen.ID, current.PublishedVersionID, current.Version, "")
}

func TestPublishAssetPresenceChecksFirstMissingDeclaration(t *testing.T) {
	images := make([]versionImage, 0, 259)
	assets := make([]SceneAsset, 259)
	for i := range assets {
		hash := fmt.Sprintf("%064x", i)
		assets[i] = SceneAsset{Hash: hash, Kind: "image", MIME: "image/png"}
		images = append(images, versionImage{hash: hash, kind: "image", mime: "image/png"})
	}
	if err := checkDeclaredPublishAssets(assets, images); err != nil {
		t.Fatal(err)
	}
	missing := append([]versionImage(nil), images[:11]...)
	missing = append(missing, images[12:258]...)
	if err := checkDeclaredPublishAssets(assets, missing); err == nil || !strings.Contains(err.Error(), assets[11].Hash) {
		t.Fatalf("must identify the first missing declaration, got %v", err)
	}
	if err := checkDeclaredPublishAssets(nil, images); err != nil {
		t.Fatalf("preview-only refs need no matching image declarations: %v", err)
	}
}
