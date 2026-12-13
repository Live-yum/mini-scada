package scada

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSpinBindingOnlyAcceptsOneBooleanRuleOnClosedNativePolyline(t *testing.T) {
	point := strings.Repeat("1", 32)
	scene := func(typ, closed, binding string) []byte {
		return []byte(fmt.Sprintf(`{"schemaVersion":1,"mode":"editable","canvas":{"width":200,"height":150},"layers":[{"id":"main"}],"assets":[],"objects":[{"id":"rotor","type":%q,"layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":50,"height":50,"closed":%s,"points":[{"x":0,"y":0},{"x":50,"y":0},{"x":50,"y":50}]},"style":{"fill":"#123456"},"bindings":[%s],"actions":[]}]}`, typ, closed, binding))
	}
	base := fmt.Sprintf(`"property":"spin","pointIds":[%q]`, point)
	if _, err := Validate(scene("polyline", "true", "{"+base+`,"op":"bool"}`)); err != nil {
		t.Fatalf("valid rotation: %v", err)
	}
	for _, c := range []struct{ typ, closed, opts string }{
		{"rect", "true", `,"op":"bool"`},
		{"polyline", "false", `,"op":"bool"`},
		{"polyline", "true", `,"op":"compare"`},
		{"polyline", "true", `,"op":"bool","params":{"speed":900}`},
		{"polyline", "true", `,"op":"bool","badPolicy":"hold"`},
	} {
		if _, err := Validate(scene(c.typ, c.closed, "{"+base+c.opts+"}")); err == nil {
			t.Fatalf("invalid spin accepted: %+v", c)
		}
	}
	op, _, required, err := manualParameters(manualBindingRequest{Property: "spin", Op: "bool", Params: json.RawMessage(`{}`)})
	if err != nil || op != "bool" || required != "bool" {
		t.Fatalf("manual spin: %q %q %v", op, required, err)
	}
	if !manualPropertySupported("spin", "polyline", json.RawMessage(`{"closed":true}`)) ||
		manualPropertySupported("spin", "polyline", json.RawMessage(`{"closed":false}`)) {
		t.Fatal("manual geometry guard changed")
	}
}
