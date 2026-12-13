package scada

import (
	"fmt"
	"testing"
)

func TestCanvasSideLimit(t *testing.T) {
	for _, size := range [][2]int{{50000, 50000}, {50001, 100}, {100, 50001}} {
		raw := fmt.Sprintf(`{"schemaVersion":1,"mode":"editable","canvas":{"width":%d,"height":%d},"layers":[{"id":"main","visible":true}],"objects":[],"assets":[]}`, size[0], size[1])
		_, err := Validate([]byte(raw))
		if (err == nil) != (size[0] <= 50000 && size[1] <= 50000) {
			t.Errorf("size %v: %v", size, err)
		}
	}
}
