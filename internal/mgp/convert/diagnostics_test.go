package convert

import (
	"context"
	"strings"
	"testing"
)

func TestExportHTInteractionsOnlyAreReportedWithChildPaths(t *testing.T) {
	children := make([]any, 7)
	for i := range children {
		child := lineObject(12, 0, 0, 0, 10, 10) // IDs may repeat inside symbols.
		child["interactions"] = []any{map[string]any{"type": 3, "parameters": []any{"unconfirmed-target"}}}
		child["next_offset"] = 1000 + i
		children[i] = child
	}
	group := testObject(33, 77, 0)
	group["assembly_mode"] = 0
	group["children"] = children
	model, summaries, diagnostics, err := ExportHTDetailedContext(context.Background(), testGraph(group))
	if err != nil {
		t.Fatal(err)
	}
	if len(recordsOf(t, model)) != 9 {
		t.Fatal("static geometry was lost while reporting interactions")
	}
	paths := map[string]bool{}
	for _, d := range diagnostics {
		if d.Message != "动态、脚本、闪烁及交互未转换" {
			continue
		}
		if d.SourceObjectID != 12 || d.RootObjectID != "77" || d.EndOffset == nil {
			t.Fatalf("missing source identity: %+v", d)
		}
		if d.Unconverted["interactions"] == nil {
			t.Fatalf("source interaction was lost: %+v", d)
		}
		if !strings.HasPrefix(d.SourcePath, "objects/0/children/") {
			t.Fatalf("wrong nested source path: %s", d.SourcePath)
		}
		paths[d.SourcePath] = true
	}
	if len(paths) != 7 {
		t.Fatalf("diagnostics truncated or deduplicated different children: %v", paths)
	}
	if len(summaries) == 0 {
		t.Fatal("legacy summary missing")
	}
}

func TestExportHTDiagnosticPathsPrecedeZOrderSort(t *testing.T) {
	first := lineObject(19, 8, 0, 0, 10, 10)
	first["interactions"] = []any{map[string]any{"type": 1}}
	second := lineObject(20, 1, 0, 0, 10, 10)
	second["interactions"] = []any{map[string]any{"type": 1}}
	_, _, diagnostics, err := ExportHTDetailedContext(context.Background(), testGraph(first, second))
	if err != nil {
		t.Fatal(err)
	}
	paths := map[int]string{}
	for _, diagnostic := range diagnostics {
		if id, ok := diagnostic.SourceObjectID.(int); ok {
			paths[id] = diagnostic.SourcePath
		}
	}
	if paths[19] != "objects/0" || paths[20] != "objects/1" {
		t.Fatalf("paths depend on render order: %v", paths)
	}
}

func TestExportHTHiddenObjectStillReportsUnsupportedInteraction(t *testing.T) {
	object := lineObject(3, 0, 0, 0, 10, 10)
	object["visible"] = false
	object["interactions"] = []any{map[string]any{"type": 1}}
	_, _, diagnostics, err := ExportHTDetailedContext(context.Background(), testGraph(object))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, diagnostic := range diagnostics {
		if diagnostic.Unconverted["interactions"] != nil {
			found = true
		}
	}
	if !found {
		t.Fatal("hidden object interactions must not disappear from diagnostics")
	}
}

func TestExportHTSkippedGroupStillReportsEveryChild(t *testing.T) {
	child := lineObject(4, 0, 0, 0, 10, 10)
	child["interactions"] = []any{map[string]any{"type": 2}}
	group := testObject(33, 3, 0)
	group["visible"] = false
	group["children"] = []any{child}
	_, _, diagnostics, err := ExportHTDetailedContext(context.Background(), testGraph(group))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, diagnostic := range diagnostics {
		if diagnostic.SourcePath == "objects/0/children/0" && diagnostic.SourceObjectID == 4 && diagnostic.Unconverted["interactions"] != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("skipped subtree was lost: %+v", diagnostics)
	}
}
