package scada

import (
	"fmt"
	"testing"
)

func pivotScene(pivot string) []byte {
	return []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"a","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],%s"geometry":{"width":10,"height":10},"style":{},"bindings":[],"actions":[]}]}`, pivot))
}

func TestObjectPivotValidationAndPreservation(t *testing.T) {
	scene, err := Validate(pivotScene(`"pivot":[0,0.5],`))
	if err != nil {
		t.Fatal(err)
	}
	if len(scene.Objects) != 1 || len(scene.Objects[0].Pivot) != 2 || scene.Objects[0].Pivot[0] != 0 || scene.Objects[0].Pivot[1] != 0.5 {
		t.Fatalf("pivot not preserved: %+v", scene.Objects[0].Pivot)
	}
	if _, err = Validate(pivotScene("")); err != nil {
		t.Fatalf("objects without pivot must stay valid: %v", err)
	}
	for _, bad := range []string{`"pivot":[2,0.5],`, `"pivot":[0.5],`, `"pivot":["0.5",0.5],`, `"pivot":[0.5,1.5],`} {
		if _, err = Validate(pivotScene(bad)); err == nil {
			t.Fatalf("accepted invalid pivot %s", bad)
		}
	}
}
