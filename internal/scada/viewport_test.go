package scada

import (
	"encoding/json"
	"fmt"
	"testing"
)

func viewportScene(options string) []byte {
	return []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":1916,"height":976%s},"mode":"editable","layers":[],"objects":[],"assets":[]}`, options))
}

func TestCanvasViewportValidation(t *testing.T) {
	if _, err := Validate(viewportScene("")); err != nil {
		t.Fatalf("legacy canvas must remain valid: %v", err)
	}
	for _, fit := range []string{"none", "contain", "cover", "width", "height"} {
		for _, align := range []string{"top-left", "center"} {
			for _, overflow := range []string{"auto", "hidden"} {
				raw := viewportScene(fmt.Sprintf(`,"fit":%q,"align":%q,"overflow":%q`, fit, align, overflow))
				scene, err := Validate(raw)
				if err != nil || scene.Canvas.Fit != fit || scene.Canvas.Align != align || scene.Canvas.Overflow != overflow {
					t.Fatalf("viewport %s/%s/%s did not survive validation: %v", fit, align, overflow, err)
				}
				var document map[string]any
				if err := json.Unmarshal(raw, &document); err != nil {
					t.Fatal(err)
				}
				canvas := cleanRuntime(document["canvas"]).(map[string]any)
				if canvas["fit"] != fit || canvas["align"] != align || canvas["overflow"] != overflow {
					t.Fatalf("authorized runtime lost canvas configuration: %#v", canvas)
				}
			}
		}
	}
}

func TestCanvasViewportRejectsUnknownSettings(t *testing.T) {
	for _, options := range []string{`,"fit":"stretch"`, `,"fit":42`, `,"align":"bottom"`, `,"overflow":"scroll-anywhere"`, `,"overflow":{}`, `,"fit":null`, `,"align":""`, `,"overflow":null`} {
		if _, err := Validate(viewportScene(options)); err == nil {
			t.Errorf("unsupported viewport was silently accepted: %s", options)
		}
	}
}
