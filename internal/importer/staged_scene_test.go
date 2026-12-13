package importer

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/staging"
)

func TestStagedSceneAuthorizationIntegrityAndLifecycle(t *testing.T) {
	router, db, dir := inlineStageRouter(t)
	batch, _ := stageImageHash(t, stageUpload(t, router, "scene.json", inlineHT(t, 12)))
	screen := batch.Data.Screens[0].ID
	path := fmt.Sprintf("/api/v1/imports/%s/screens/%s/scene", batch.Data.ID, screen)
	response := stageGet(router, path)
	var envelope struct {
		Data struct {
			Scene json.RawMessage `json:"scene"`
		} `json:"data"`
	}
	if response.Code != 200 || response.Header().Get("Cache-Control") != "private, no-store" || json.Unmarshal(response.Body.Bytes(), &envelope) != nil {
		t.Fatalf("scene response: %d %s", response.Code, response.Body)
	}
	if _, err := scada.Validate(envelope.Data.Scene); err != nil {
		t.Fatalf("invalid scene: %v", err)
	}
	unauth := httptest.NewRecorder()
	router.ServeHTTP(unauth, httptest.NewRequest("GET", path, nil))
	if unauth.Code != 401 {
		t.Fatalf("anonymous: %d", unauth.Code)
	}
	if got := stageGet(router, strings.Replace(path, batch.Data.ID, strings.Repeat("a", 32), 1)); got.Code != 404 {
		t.Fatalf("wrong batch: %d", got.Code)
	}
	if got := stageGet(router, strings.Replace(path, screen, strings.Repeat("b", 32), 1)); got.Code != 404 {
		t.Fatalf("wrong screen: %d", got.Code)
	}

	raceRouter := gin.New()
	registerStagedScenesWithReader(raceRouter.Group("/api/v1"), db, dir, func(root, id, screen, key string) ([]byte, *scada.Scene, error) {
		raw, scene, err := readStagedScene(root, id, screen, key)
		if _, updateErr := db.Exec(`UPDATE import_batches SET status='cancelled' WHERE id=?`, batch.Data.ID); updateErr != nil {
			t.Fatal(updateErr)
		}
		return raw, scene, err
	})
	if got := stageGet(raceRouter, path); got.Code != 404 {
		t.Fatalf("invalidated scene: %d", got.Code)
	}
	if _, err := db.Exec(`UPDATE import_batches SET status='staged' WHERE id=?`, batch.Data.ID); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"expectedVersion": batch.Data.Version, "screens": []any{map[string]any{"id": screen, "name": "scene", "slug": "scene"}}}
	if got := stagePost(router, "/api/v1/imports/"+batch.Data.ID+"/commit", body); got.Code != 200 {
		t.Fatalf("commit: %d %s", got.Code, got.Body)
	}
	if got := stageGet(router, path); got.Code != 404 {
		t.Fatalf("committed scene: %d", got.Code)
	}

	second := parseStage(t, stageUpload(t, router, "cancel.json", inlineHT(t, 13)))
	secondPath := fmt.Sprintf("/api/v1/imports/%s/screens/%s/scene", second.Data.ID, second.Data.Screens[0].ID)
	if got := stagePost(router, "/api/v1/imports/"+second.Data.ID+"/cancel", map[string]any{"expectedVersion": second.Data.Version}); got.Code != 200 {
		t.Fatalf("cancel: %d", got.Code)
	}
	if got := stageGet(router, secondPath); got.Code != 404 {
		t.Fatalf("cancelled scene: %d", got.Code)
	}

	third := parseStage(t, stageUpload(t, router, "tamper.json", inlineHT(t, 14)))
	thirdPath := fmt.Sprintf("/api/v1/imports/%s/screens/%s/scene", third.Data.ID, third.Data.Screens[0].ID)
	stageDir, err := staging.Root(dir)
	if err != nil {
		t.Fatal(err)
	}
	file, err := staging.Path(stageDir, third.Data.ID, third.Data.Screens[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Clean(file), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := stageGet(router, thirdPath); got.Code != 404 {
		t.Fatalf("tampered scene: %d", got.Code)
	}
}

func TestStagedSceneRejectsExcessConcurrency(t *testing.T) {
	router, _, _ := inlineStageRouter(t)
	stagedSceneLimiter.worker <- struct{}{}
	for i := 0; i < cap(stagedSceneLimiter.waiters); i++ {
		stagedSceneLimiter.waiters <- struct{}{}
	}
	defer func() {
		<-stagedSceneLimiter.worker
		for len(stagedSceneLimiter.waiters) > 0 {
			<-stagedSceneLimiter.waiters
		}
	}()
	path := fmt.Sprintf("/api/v1/imports/%s/screens/%s/scene", strings.Repeat("a", 32), strings.Repeat("b", 32))
	if got := stageGet(router, path); got.Code != 429 {
		t.Fatalf("expected busy: %d", got.Code)
	}
}
