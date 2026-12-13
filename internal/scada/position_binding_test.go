package scada

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPositionBindingValidationAndRuntimeProjection(t *testing.T) {
	const good = `{"ranges":[{"min":0,"max":20,"dx":100,"dy":-2},{"min":20,"max":90,"dx":-100,"dy":2}]}`
	id := strings.Repeat("a", 32)
	scene := func(typ, op, params string) []byte {
		return []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"rect","type":"` + typ + `","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10},"style":{},"bindings":[{"property":"position","op":"` + op + `","pointIds":["` + id + `"],"params":` + params + `}]}]}`)
	}
	if _, err := Validate(scene("rect", "mapRange", good)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"ranges":[{"min":0,"max":20,"dx":1,"dy":null}]}`,
		`{"ranges":[{"min":0,"max":20,"dx":4097,"dy":0}]}`,
		`{"ranges":[{"min":0,"max":20,"dx":1,"dx":2,"dy":0}]}`,
		`{"ranges":[{"min":0,"max":20,"dx":1,"dy":0},{"min":19,"max":20,"dx":2,"dy":0}]}`,
		`{"ranges":[{"min":0,"max":20,"dy":0,"expr":"function"}]}`,
	} {
		if _, err := Validate(scene("rect", "mapRange", bad)); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if _, err := Validate(scene("group", "mapRange", good)); err == nil {
		t.Fatal("accepted group motion")
	}
	if _, err := Validate(scene("rect", "bool", good)); err == nil {
		t.Fatal("accepted wrong operator")
	}
	op, _, kind, err := manualParameters(manualBindingRequest{Property: "position", Op: "mapRange", Params: json.RawMessage(good)})
	if err != nil || op != "mapRange" || kind != "number" {
		t.Fatalf("manual: %s %s %v", op, kind, err)
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(good), &params); err != nil {
		t.Fatal(err)
	}
	if out := cleanRuntimeAnimationParams("position", params); out["ranges"] == nil {
		t.Fatalf("lost runtime params: %+v", out)
	}
	params["script"] = "x"
	if out := cleanRuntimeAnimationParams("position", params); len(out) != 1 || out["_unsupported"] != true {
		t.Fatalf("unsafe runtime params: %+v", out)
	}
}
