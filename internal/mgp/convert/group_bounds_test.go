package convert

import "testing"

func TestSourceGroupBoundsRequireIdentityAndConsistentCorners(t *testing.T) {
	object := map[string]any{"bounds": []any{374.0, 111.0, 99.25, 21.0, 374.0, 111.0, 473.25, 111.0, 473.25, 132.0, 374.0, 132.0}}
	got := sourceGroupBounds(object, [6]float64{1, 0, 0, 1, 0, 0})
	if got["x"] != 374 || got["width"] != 99.25 || got["height"] != 21 {
		t.Fatalf("bounds=%v", got)
	}
	if sourceGroupBounds(object, [6]float64{0, 1, -1, 0, 0, 0}) != nil {
		t.Fatal("unverified rotation accepted")
	}
	object["bounds"].([]any)[8] = 500.0
	if sourceGroupBounds(object, [6]float64{1, 0, 0, 1, 0, 0}) != nil {
		t.Fatal("inconsistent source corners accepted")
	}
}
