package mgp

import (
	"context"
	"errors"
	"testing"
)

func TestInventoryIncludesHiddenSubtreesAndPaths(t *testing.T) {
	graph := Graph{"template_name": "site-template", "objects": []any{
		map[string]any{"id": 1, "type": 33, "visible": false, "children": []any{
			map[string]any{"id": 1, "type": 22, "interactions": []any{map[string]any{"type": 3}}, "dash_style": 2, "next_offset": 155},
		}},
	}}
	report, err := InspectGraphContext(context.Background(), graph)
	if err != nil {
		t.Fatal(err)
	}
	if report.TopLevelObjects != 1 || report.RecursiveObjects != 2 || report.MaxDepth != 1 {
		t.Fatalf("wrong recursive counts: %+v", report)
	}
	if report.FeatureCounts["hidden"] != 1 || report.FeatureCounts["interactions"] != 1 || report.FeatureCounts["dash"] != 1 {
		t.Fatalf("missing features: %v", report.FeatureCounts)
	}
	if report.Objects[1].Path != "objects/0/children/0" || report.Objects[1].EndOffset != 155 {
		t.Fatalf("wrong source location: %+v", report.Objects[1])
	}
}

func TestInventoryCancellationAndDepthBound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := InspectGraphContext(ctx, Graph{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel = %v", err)
	}
	cyclic := map[string]any{"id": 1, "type": 33}
	cyclic["children"] = []any{cyclic}
	if _, err := InspectGraphContext(context.Background(), Graph{"objects": []any{cyclic}}); err == nil {
		t.Fatal("cyclic/malformed nesting accepted")
	}
}

func TestInventorySymbolRelationsKeepScopeAndAmbiguity(t *testing.T) {
	group := func(id int) map[string]any {
		return map[string]any{"id": id, "type": 33, "name": "模拟量设定值", "library_name": "ZTB_HGB_设定值", "features": []any{
			map[string]any{"name": "FCColor", "value": "do-not-publish", "relations": []any{
				map[string]any{"id": 5, "parent_id": id, "kind": 2, "parameter": "FC"},
				map[string]any{"id": 2, "parent_id": id, "kind": 1, "parameter": "Tag"},
				map[string]any{"id": 99, "parent_id": id, "kind": 3},
				map[string]any{"id": id, "parent_id": id, "kind": 1},
			}},
		}, "children": []any{
			map[string]any{"id": 5, "type": 23, "visible": false},
			map[string]any{"id": 2, "type": 31},
			map[string]any{"id": 2, "type": 33, "children": []any{map[string]any{"id": 5, "type": 31}}},
		}}
	}
	report, err := InspectGraphContext(context.Background(), Graph{"objects": []any{group(1397), group(999)}})
	if err != nil {
		t.Fatal(err)
	}
	root := report.Objects[0]
	if root.Name != "模拟量设定值" || root.LibraryName != "ZTB_HGB_设定值" || len(root.Relations) != 4 {
		t.Fatalf("symbol metadata: %+v", root)
	}
	if root.Relations[0].CandidateCount != 2 || root.Relations[0].CandidatePaths[0] != "objects/0/children/0" || root.Relations[0].CandidatePaths[1] != "objects/0/children/2/children/0" {
		t.Fatalf("cross-group or missing candidates: %+v", root.Relations[0])
	}
	if root.Relations[1].CandidateCount != 2 || root.Relations[2].CandidateCount != 0 {
		t.Fatalf("ambiguous or missing candidates: %+v", root.Relations)
	}
	if root.Relations[3].CandidateCount != 1 || root.Relations[3].CandidatePaths[0] != "objects/0" {
		t.Fatalf("self reference missing: %+v", root.Relations[3])
	}
	if report.Objects[1].ParentPath != "objects/0" || report.Objects[1].Features[0] != "hidden" {
		t.Fatalf("hidden child context lost: %+v", report.Objects[1])
	}
}
