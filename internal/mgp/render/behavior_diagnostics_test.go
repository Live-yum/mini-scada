package render

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticRenderReportsListBasedDynamicsAndInteractions(t *testing.T) {
	graph, err := loadGraph(filepath.Join("..", "testdata", "golden", "fixture_line", "analyze.json"))
	if err != nil {
		t.Fatal(err)
	}
	object := graph["objects"].([]any)[0].(map[string]any)
	object["dynamics"] = []any{map[string]any{"type": 1}}
	object["interactions"] = []any{map[string]any{"type": 2}}
	_, warnings, err := RenderPNG(graph)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"动态、脚本、闪烁或 APC 状态未求值", "源交互未求值"} {
		found := false
		for _, warning := range warnings {
			if strings.Contains(warning, want) {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing %q: %v", want, warnings)
		}
	}
}

func TestStaticRenderReportsGroupFeatureLists(t *testing.T) {
	graph, err := loadGraph(filepath.Join("..", "testdata", "golden", "fixture_line", "analyze.json"))
	if err != nil {
		t.Fatal(err)
	}
	object := graph["objects"].([]any)[0].(map[string]any)
	group := map[string]any{"id": 7, "type": 33, "visible": 1, "assembly_mode": 0, "features": []any{map[string]any{"name": "unconfirmed"}}, "children": []any{object}}
	graph["objects"] = []any{group}
	_, warnings, err := RenderPNG(graph)
	if err != nil {
		t.Fatal(err)
	}
	for _, warning := range warnings {
		if strings.Contains(warning, "组合符号的动态关联或方案未求值") {
			return
		}
	}
	t.Fatalf("group feature list was silently treated as false: %v", warnings)
}
