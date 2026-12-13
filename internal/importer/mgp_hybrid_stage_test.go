package importer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mini-scada/internal/scada"
	"mini-scada/internal/storage/staging"
)

func TestStageMGPHybridPreviewNameDoesNotDuplicateBackground(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ENGINE", "go")
	t.Setenv("MINISCADA_MGP_ISOLATION", "inproc")
	router, db, dataDir := stagedTestRouter(t)
	source, err := os.ReadFile(filepath.Join("..", "mgp", "testdata", "fixtures", "fixture_text.mgp"))
	if err != nil {
		t.Fatal(err)
	}
	for i, filename := range []string{"fixture_text.mgp", "mgp-preview.png.mgp"} {
		batch := parseStage(t, stageUploadMode(t, router, filename, source, "hybrid"))
		if len(batch.Data.Screens) != 1 {
			t.Fatalf("%s: expected one staged screen, got %d", filename, len(batch.Data.Screens))
		}
		stagedID := batch.Data.Screens[0].ID
		commit := stagePost(router, "/api/v1/imports/"+batch.Data.ID+"/commit", map[string]any{
			"expectedVersion": batch.Data.Version,
			"screens":         []any{map[string]any{"id": stagedID, "name": filename, "slug": []string{"normal-hybrid", "preview-name-hybrid"}[i]}},
		})
		if commit.Code != 200 {
			t.Fatalf("%s commit: HTTP %d", filename, commit.Code)
		}
		var screenID string
		if err = db.QueryRow("SELECT target_screen_id FROM import_screens WHERE id=?", stagedID).Scan(&screenID); err != nil {
			t.Fatal(err)
		}
		svc := scada.Service{DB: db, AssetRoot: staging.AssetRoot(dataDir)}
		raw, _, version, err := svc.DraftVersion(screenID)
		if err != nil {
			t.Fatal(err)
		}
		var scene struct {
			Layers []struct {
				ID      string `json:"id"`
				Visible bool   `json:"visible"`
			} `json:"layers"`
			Objects []struct {
				ID, Type, LayerID string
				Locked            bool
			} `json:"objects"`
		}
		if err = json.Unmarshal(raw, &scene); err != nil {
			t.Fatal(err)
		}
		previews, texts := 0, 0
		for _, object := range scene.Objects {
			if strings.HasPrefix(object.ID, "png-background-") {
				previews++
				if object.Type != "image" || !object.Locked || len(scene.Layers) < 2 || object.LayerID != scene.Layers[0].ID || !scene.Layers[0].Visible {
					t.Fatalf("%s: expected locked preview in the visible bottom layer", filename)
				}
			} else if object.Type == "text" && !object.Locked {
				texts++
			}
		}
		if previews != 1 || texts == 0 {
			t.Fatalf("%s: expected exactly one preview and separately retained text, got previews=%d text=%d", filename, previews, texts)
		}
		if _, err = svc.PublishChecked(screenID, version, true); err != nil {
			t.Fatalf("%s publish: %v", filename, err)
		}
	}
}
