package scada

import (
	"strings"
	"testing"
)

func TestSignedFlowSceneReview(t *testing.T) {
	point := strings.Repeat("a", 32)
	base := `{"schemaVersion":1,"mode":"editable","canvas":{"width":100,"height":100},"layers":[{"id":"main"}],"assets":[],"objects":[{"id":"pipe","type":"polyline","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"points":[{"x":0,"y":0},{"x":20,"y":0}]},"style":{},"bindings":[{"property":"flow","op":"signedFlow","pointIds":["` + point + `"]}]}]}`
	if _, err := Validate([]byte(base)); err != nil {
		t.Fatal(err)
	}
	fixture := strings.Replace(base, `"op":"signedFlow"`, `"op":"signedFlow","params":{},"badPolicy":"placeholder"`, 1)
	if _, err := Validate([]byte(fixture)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to string }{
		{`"type":"polyline"`, `"type":"rect"`},
		{`"property":"flow"`, `"property":"visible"`},
		{`"op":"signedFlow"`, `"op":"signedFlow","params":{"hold":true}`},
		{`"op":"signedFlow"`, `"op":"signedFlow","params":null`},
		{`"op":"signedFlow"`, `"op":"signedFlow","badPolicy":"hold"`},
		{`"pointIds":["` + point + `"]`, `"pointIds":["` + point + `","` + strings.Repeat("b", 32) + `"]`},
	} {
		if _, err := Validate([]byte(strings.Replace(base, tc.from, tc.to, 1))); err == nil {
			t.Errorf("invalid binding accepted: %s", tc.to)
		}
	}
	op, _, required, err := manualParameters(manualBindingRequest{Property: "flow", Op: "signedFlow"})
	if err != nil || op != "signedFlow" || required != "number" {
		t.Fatalf("manual operation %q %q: %v", op, required, err)
	}
}
