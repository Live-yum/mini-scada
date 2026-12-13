package scada

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

type sceneContractCase struct {
	Name  string
	Valid bool
	Scene json.RawMessage
}

func sceneContractCases(t *testing.T) []sceneContractCase {
	t.Helper()
	raw, err := os.ReadFile("../../schemas/testdata/scene-document-v1-samples.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []sceneContractCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no scene contract cases")
	}
	return cases
}

func TestSceneDocumentV1Contract(t *testing.T) {
	raw, err := os.ReadFile("../../schemas/scene-document.v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			SchemaVersion struct{ Const int }    `json:"schemaVersion"`
			Objects       struct{ MaxItems int } `json:"objects"`
		}
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Properties.SchemaVersion.Const != SceneSchemaVersion || schema.Properties.Objects.MaxItems != MaxSceneObjects {
		t.Fatal("scene schema version or structural object limit disagrees with Go validation")
	}
	for _, tc := range sceneContractCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			_, err := Validate(tc.Scene)
			if (err == nil) != tc.Valid {
				t.Fatalf("expected valid=%t; validation error: %v", tc.Valid, err)
			}
		})
	}
}

func TestSceneDocumentDraftRoundTripAndUnsupportedVersion(t *testing.T) {
	var importRaw, futureRaw json.RawMessage
	for _, tc := range sceneContractCases(t) {
		switch tc.Name {
		case "import-metadata":
			importRaw = tc.Scene
		case "future-version":
			futureRaw = tc.Scene
		}
	}
	if len(importRaw) == 0 || len(futureRaw) == 0 {
		t.Fatal("required contract fixtures are missing")
	}
	service, _ := lifecycleService(t)
	screen, err := service.Create("导入兼容", "scene-contract", "hybrid")
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.SaveDraft(screen.ID, screen.Version, importRaw)
	if err != nil {
		t.Fatal(err)
	}
	// Preserve raw compatibility fields, bindings and source provenance; typed
	// Go validation must not become a serialize-through-whitelist save.
	actual, beforeID, beforeVersion, err := service.DraftVersion(screen.ID)
	if err != nil || beforeID != id || !bytes.Equal(actual, importRaw) {
		t.Fatalf("draft did not round-trip verbatim: id=%q err=%v", beforeID, err)
	}
	if _, err := service.SaveDraft(screen.ID, beforeVersion, futureRaw); err == nil {
		t.Fatal("unsupported version replaced accepted draft")
	}
	actual, afterID, afterVersion, err := service.DraftVersion(screen.ID)
	if err != nil || afterID != beforeID || afterVersion != beforeVersion || !bytes.Equal(actual, importRaw) {
		t.Fatalf("unsupported version changed persisted draft: id=%q version=%d err=%v", afterID, afterVersion, err)
	}
}

func TestSceneDocumentVersionIsLiteralIntegerOnTheWire(t *testing.T) {
	// JSON Schema's integer type is mathematical. Go also requires the
	// version token to use integer syntax, not decimal or exponent notation.
	for _, version := range []string{"1.0", "1e0", "\"1\"", "null"} {
		raw := []byte(`{"mode":"editable","canvas":{"width":10,"height":10},"schemaVersion":` + version + `}`)
		if _, err := Validate(raw); err == nil {
			t.Errorf("unexpectedly accepted schemaVersion token %s", version)
		}
	}
}
