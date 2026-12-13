package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mini-scada/internal/scada"
	"mini-scada/internal/storage/staging"
)

// Verify the worker artifact's details survive actual stage/SQLite/commit and
// remain readable after staged files are cleaned. No real device is involved.
func TestMGPDiagnosticDetailsPersistThroughCommit(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ENGINE", "go")
	t.Setenv("MINISCADA_MGP_ISOLATION", "inproc")
	router, db, dataDir := stagedTestRouter(t)
	source, err := os.ReadFile(filepath.Join("..", "mgp", "testdata", "fixtures", "fixture_text.mgp"))
	if err != nil {
		t.Fatal(err)
	}
	batch := parseStage(t, stageUpload(t, router, "fixture_text.mgp", source))
	sourceSum := sha256.Sum256(source)
	wantSHA := hex.EncodeToString(sourceSum[:])
	checkDetails := func(items []Diagnostic) {
		t.Helper()
		foundObject, foundInventory, foundTextLayout := false, false, false
		for _, diagnostic := range items {
			var details map[string]any
			if len(diagnostic.Details) == 0 {
				continue
			}
			if err := json.Unmarshal(diagnostic.Details, &details); err != nil {
				t.Fatal(err)
			}
			if diagnostic.Code == "MGP_SOURCE_INVENTORY" {
				if details["sourceSha256"] != wantSHA || details["sourceInventory"] == nil || details["capabilities"] == nil {
					t.Fatalf("inventory lost: %v", details)
				}
				foundInventory = true
			}
			if diagnostic.Code == "MODEL_WARNING" && details["sourcePath"] == "objects/0" {
				if details["sourceSha256"] != wantSHA || details["sourceEndOffset"] == nil {
					t.Fatalf("source context lost: %v", details)
				}
				targets, ok := details["targetObjectIds"].([]any)
				if !ok || len(targets) != 1 || targets[0] != sceneID("n:2") {
					t.Fatalf("exact target mapping lost: %v", details)
				}
				foundObject = true
				if layout, ok := details["sourceTextLayout"].(map[string]any); ok {
					mapping, _ := details["textLayoutMapping"].(map[string]any)
					if layout["auto_scale"] != float64(1) || layout["format_flags"] != float64(0) || layout["scale_ratio"] != float64(1) || mapping["status"] != "applied" || mapping["textWrap"] != "none" {
						t.Fatalf("confirmed source text layout lost: %v", details)
					}
					foundTextLayout = true
				}
			}
		}
		if !foundObject || !foundInventory || !foundTextLayout {
			t.Fatalf("persistent details missing: object=%v inventory=%v textLayout=%v", foundObject, foundInventory, foundTextLayout)
		}
	}
	status := stageGet(router, "/api/v1/imports/"+batch.Data.ID)
	var response struct {
		Data struct {
			Screens []struct {
				Diagnostics []Diagnostic `json:"diagnostics"`
			} `json:"screens"`
		} `json:"data"`
	}
	if status.Code != 200 || json.Unmarshal(status.Body.Bytes(), &response) != nil || len(response.Data.Screens) != 1 {
		t.Fatalf("status: %d %s", status.Code, status.Body)
	}
	checkDetails(response.Data.Screens[0].Diagnostics)
	importScreenID := batch.Data.Screens[0].ID
	commit := stagePost(router, "/api/v1/imports/"+batch.Data.ID+"/commit", map[string]any{"expectedVersion": batch.Data.Version, "screens": []any{map[string]any{"id": importScreenID, "name": "MGP 诊断持久化", "slug": "mgp-diagnostics"}}})
	if commit.Code != 200 {
		t.Fatalf("commit: %d %s", commit.Code, commit.Body)
	}
	var screenID string
	if err := db.QueryRow(`SELECT target_screen_id FROM import_screens WHERE id=?`, importScreenID).Scan(&screenID); err != nil {
		t.Fatal(err)
	}
	list := stageGet(router, "/api/v1/screens/"+screenID+"/import-diagnostics")
	var saved struct {
		Data struct {
			Items []Diagnostic `json:"items"`
		} `json:"data"`
	}
	if list.Code != 200 || json.Unmarshal(list.Body.Bytes(), &saved) != nil {
		t.Fatalf("committed diagnostics: %d %s", list.Code, list.Body)
	}
	checkDetails(saved.Data.Items)
	service := scada.Service{DB: db, AssetRoot: staging.AssetRoot(dataDir)}
	raw, _, version, err := service.DraftVersion(screenID)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Objects []struct {
			ID, Type string
			Style    map[string]any
		}
		Compat struct {
			MGPImport struct {
				SourceSHA256   string `json:"sourceSha256"`
				RequiresReview bool   `json:"requiresReview"`
			} `json:"mgpImport"`
		} `json:"compat"`
	}
	if json.Unmarshal(raw, &document) != nil || document.Compat.MGPImport.SourceSHA256 != wantSHA || !document.Compat.MGPImport.RequiresReview {
		t.Fatal("source review marker was lost during commit")
	}
	confirmedText := false
	for _, object := range document.Objects {
		if object.ID == sceneID("n:2") && object.Type == "text" {
			if object.Style["textWrap"] != "none" {
				t.Fatal("textWrap was lost during stage/commit")
			}
			confirmedText = true
		}
	}
	if !confirmedText {
		t.Fatal("source text was lost during stage/commit")
	}
	warnings, err := service.PublishChecked(screenID, version, false)
	if !errors.Is(err, scada.ErrPublishWarnings) {
		t.Fatalf("publish without review: %v", err)
	}
	for _, warning := range warnings {
		if warning.Code == scada.PublishWarningMGPSourceReview {
			return
		}
	}
	t.Fatalf("MGP-specific publish warning missing: %+v", warnings)
}

func TestMGPTargetDetailsDoNotConfuseSourceAndHTIDs(t *testing.T) {
	manifest := mgpManifest{SourceSHA256: "validated-source", ConverterVersion: "test"}
	details, err := mgpDiagnosticDetails([]byte(`{"object_id":12,"sourcePath":"objects/0/children/0","htObjectIds":[3,4],"unconverted":{"interactions":[{"type":3}]},"executable":false}`), manifest)
	if err != nil {
		t.Fatal(err)
	}
	var value struct {
		Targets      []string        `json:"targetObjectIds"`
		SourceID     int             `json:"object_id"`
		SourceSHA256 string          `json:"sourceSha256"`
		Unconverted  json.RawMessage `json:"unconverted"`
		Executable   bool            `json:"executable"`
	}
	if json.Unmarshal(details, &value) != nil || value.SourceID != 12 || len(value.Targets) != 2 || value.Targets[0] != sceneID("n:3") || value.Targets[1] != sceneID("n:4") || value.SourceSHA256 != manifest.SourceSHA256 || len(value.Unconverted) == 0 || value.Executable {
		t.Fatalf("incorrect target mapping: %s", details)
	}
	if _, err := mgpDiagnosticDetails([]byte(`{"htObjectIds":[3.5]}`), manifest); err == nil {
		t.Fatal("invalid generated target accepted")
	}
}

func TestDiagnosticRawSourceIDsRemainReadable(t *testing.T) {
	router, db, _ := stagedTestRouter(t)
	raw := []byte(`{"v":"1","d":[{"c":"ht.Unrecognised","i":2},{"c":"ht.Unrecognised","i":"图元-A"}]}`)
	batch := parseStage(t, stageUpload(t, router, "raw-source-ids.json", raw))
	rows, err := db.Query(`SELECT source_object_id FROM import_diagnostics WHERE batch_id=? AND code='UNSUPPORTED_OBJECT'`, batch.Data.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		got[id] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got["2"] || !got["图元-A"] {
		t.Fatalf("source IDs became encoded byte slices: %v", got)
	}
}
