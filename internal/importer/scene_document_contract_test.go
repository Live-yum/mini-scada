package importer

import (
	"encoding/json"
	"testing"

	"mini-scada/internal/scada"
)

func TestSceneDocumentFromHTRetainsUnsupportedSource(t *testing.T) {
	// An unknown vendor class is an explicit placeholder with a diagnostic.
	// Its original data is preserved as inert metadata for review/export.
	raw := []byte(`{"v":"7.0","d":[{"c":"vendor.Unknown","i":"tag","p":{"width":80,"height":40,"vendorOption":{"code":123}}}]}`)
	result, err := ConvertHT(raw, 320, 200, "editable")
	if err != nil {
		t.Fatal(err)
	}
	scene, err := scada.Validate(result.Scene)
	if err != nil {
		t.Fatal(err)
	}
	if scene.SchemaVersion != scada.SceneSchemaVersion || len(scene.Objects) != 1 || scene.Objects[0].Type != "placeholder" {
		t.Fatalf("unexpected converted document: %s", result.Scene)
	}
	var ext struct {
		Objects []struct {
			SourceRef struct {
				Format   string
				ObjectID string
			}
			Compat struct {
				Source struct {
					P struct{ VendorOption struct{ Code int } }
				}
			}
		}
	}
	if err := json.Unmarshal(result.Scene, &ext); err != nil {
		t.Fatal(err)
	}
	if len(ext.Objects) != 1 || ext.Objects[0].SourceRef.Format != "HT" || ext.Objects[0].SourceRef.ObjectID != "tag" || ext.Objects[0].Compat.Source.P.VendorOption.Code != 123 {
		t.Fatalf("missing inert provenance: %s", result.Scene)
	}
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == "UNSUPPORTED_OBJECT" {
			return
		}
	}
	t.Fatal("unsupported source class must yield an explicit diagnostic")
}
