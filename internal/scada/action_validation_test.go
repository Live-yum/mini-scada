package scada

import (
	"strings"
	"testing"
)

const actionPoint = "11111111111111111111111111111111"
const actionTarget = "22222222222222222222222222222222"

func sceneWithActions(actions string) []byte {
	return []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"obj-1","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10},"style":{},"bindings":[],"actions":` + actions + `}]}`)
}

func TestActionConstraints(t *testing.T) {
	navigate := `{"type":"navigate","trigger":"click","targetScreenId":"` + actionTarget + `"}`
	back := `{"type":"back","trigger":"dblclick"}`
	history := `{"type":"history","trigger":"click","pointId":"` + actionPoint + `"}`
	cases := []struct {
		name    string
		actions string
		wantErr string
	}{
		{"navigate click alone", "[" + navigate + "]", ""},
		{"navigate click plus back dblclick", "[" + navigate + "," + back + "]", ""},
		{"popup requires point", `[{"type":"popup","trigger":"click"}]`, "invalid action point"},
		{"history requires point", `[{"type":"history","trigger":"click"}]`, "invalid action point"},
		{"popup cannot carry target", `[{"type":"popup","trigger":"click","pointId":"` + actionPoint + `","targetScreenId":"` + actionTarget + `"}]`, "target screen"},
		{"navigate cannot carry point", `[{"type":"navigate","trigger":"click","targetScreenId":"` + actionTarget + `","pointId":"` + actionPoint + `"}]`, "cannot carry a point"},
		{"back cannot carry fields", `[{"type":"back","trigger":"click","pointId":"` + actionPoint + `"}]`, "cannot carry"},
		{"unsupported trigger", `[{"type":"back","trigger":"hover"}]`, "unsupported action trigger"},
		{"ambiguous same trigger", "[" + history + "," + navigate + "]", "ambiguous"},
		{"duplicate identical", "[" + navigate + "," + navigate + "]", "ambiguous"},
		{"too many actions", "[" + navigate + "," + back + ",{\"type\":\"back\",\"trigger\":\"click\"}]", "too many actions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Validate(sceneWithActions(tc.actions))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
