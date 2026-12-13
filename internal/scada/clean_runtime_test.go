package scada

import "testing"

func TestCleanRuntimePreservesPolylineStyleFields(t *testing.T) {
	input := map[string]any{
		"style": map[string]any{
			"stroke":      "#123456",
			"pipeBand":    true,
			"startArrow":  "circle",
			"endArrow":    "triangle",
			"dashPattern": []any{8.0, 4.0},
			"script":      "alert(1)",
		},
	}
	output, ok := cleanRuntime(input).(map[string]any)
	if !ok {
		t.Fatal("unexpected cleanRuntime output")
	}
	style, ok := output["style"].(map[string]any)
	if !ok {
		t.Fatal("style missing")
	}
	if style["pipeBand"] != true {
		t.Fatal("missing pipe band")
	}
	if style["startArrow"] != "circle" || style["endArrow"] != "triangle" {
		t.Fatalf("arrows: %+v", style)
	}
	dash, ok := style["dashPattern"].([]any)
	if !ok || len(dash) != 2 || dash[0] != 8.0 || dash[1] != 4.0 {
		t.Fatalf("dash: %+v", style["dashPattern"])
	}
	if _, leaked := style["script"]; leaked {
		t.Fatalf("unknown style leaked: %+v", style)
	}
}
