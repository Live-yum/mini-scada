package convert

import (
	"context"
	"reflect"
	"testing"
)

func TestTextLayoutEvidenceUsesExactNestedTargetWithoutChangingHT(t *testing.T) {
	text := testObject(31, 2, 1)
	text["points"] = []any{0.0, 0.0, 27.5, 0.0, 27.5, 16.5, 0.0, 16.5}
	text["content"] = []byte("RUN\nSTOP")
	text["font_name"] = []byte("Arial")
	text["font_size"], text["font_unit"], text["font_style"] = 11, 1, 0
	text["color"] = []byte{255, 255, 255, 255}
	text["horizontal"], text["vertical"] = 1, 0
	text["auto_scale"], text["format_flags"], text["scale_ratio"] = 1, 0, 1.0
	text["next_offset"] = 1234
	other := testObject(31, 2, 2) // Repeated original ID is intentional.
	for field, value := range text {
		other[field] = value
	}
	other["auto_scale"] = 0
	group := testObject(33, 50, 0)
	group["assembly_mode"] = 0
	group["children"] = []any{text, other}
	graph := testGraph(group)
	model, summaries, diagnostics, err := ExportHTDetailedContext(context.Background(), graph)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]map[string]any{}
	for _, diagnostic := range diagnostics {
		record := diagnostic.Record()
		if record["sourceTextLayout"] != nil {
			byPath[diagnostic.SourcePath] = record
		}
	}
	if len(byPath) != 2 {
		t.Fatalf("text evidence missing: %v", byPath)
	}
	for path, wantHT := range map[string]int{"objects/0/children/0": 3, "objects/0/children/1": 4} {
		record := byPath[path]
		if record["object_id"] != 2 || !reflect.DeepEqual(record["htObjectIds"], []int{wantHT}) || record["sourceEndOffset"] != 1234 {
			t.Fatalf("source identity confused with target at %s: %v", path, record)
		}
		layout := record["sourceTextLayout"].(map[string]any)
		if layout["format_flags"] != 0 || layout["scale_ratio"] != 1.0 {
			t.Fatalf("layout values lost: %v", layout)
		}
		if _, fabricated := layout["auto_size"]; fabricated {
			t.Fatal("absent source fields must not be inferred")
		}
	}
	if byPath["objects/0/children/0"]["sourceTextLayout"].(map[string]any)["auto_scale"] != 1 ||
		byPath["objects/0/children/1"]["sourceTextLayout"].(map[string]any)["auto_scale"] != 0 {
		t.Fatal("different layouts with repeated MGP IDs were merged")
	}
	if stylesOf(t, recordsOf(t, model)[2])["text"] != "RUN\nSTOP" {
		t.Fatal("explicit line break was not preserved")
	}
	if value, ok := stylesOf(t, recordsOf(t, model)[2])["text.wrap"]; !ok || value != false {
		t.Fatal("evidenced source layout must disable native HT automatic wrapping")
	}
	if _, ok := stylesOf(t, recordsOf(t, model)[3])["text.wrap"]; ok {
		t.Fatal("unconfirmed source layout must not change HT wrapping")
	}
	firstAttributes := recordsOf(t, model)[2]["a"].(map[string]any)
	firstLayout := firstAttributes["mgp.textLayout"].(map[string]any)
	if firstLayout["auto_scale"] != 1 || firstLayout["scale_ratio"] != 1.0 {
		t.Fatalf("layout metadata lost from exported HT: %v", firstLayout)
	}
	// Compare all original HT fields, independently of newly retained metadata.
	delete(text, "auto_scale")
	delete(text, "format_flags")
	delete(text, "scale_ratio")
	delete(other, "auto_scale")
	delete(other, "format_flags")
	delete(other, "scale_ratio")
	withoutLayout, sameSummaries, sameDiagnostics, err := ExportHTDetailedContext(context.Background(), graph)
	if err != nil {
		t.Fatal(err)
	}
	oldModel, newModel := marshalValue(t, model), marshalValue(t, withoutLayout)
	stripMGPSourceMetadata(oldModel)
	stripMGPSourceMetadata(newModel)
	for _, raw := range oldModel.(map[string]any)["d"].([]any) {
		styles, _ := raw.(map[string]any)["s"].(map[string]any)
		delete(styles, "text.wrap")
	}
	if !reflect.DeepEqual(oldModel, newModel) || !reflect.DeepEqual(summaries, sameSummaries) || len(diagnostics) != len(sameDiagnostics) {
		t.Fatal("source layout metadata changed independent HT geometry or warning count")
	}
}

func TestHTNativeNoWrapRequiresExactSourceLayout(t *testing.T) {
	for _, tc := range []struct {
		name               string
		auto, flags, ratio any
		want               bool
	}{
		{"horizontal", 1, 0, 0.8, true},
		{"fractional auto", 1.2, 0, 0.8, false},
		{"fractional flags", 1, 0.5, 0.8, false},
		{"boolean", true, 0, 0.8, false},
		{"missing flags", 1, nil, 0.8, false},
		{"bad ratio", 1, 0, 0, false},
		{"vertical", 1, 2, 0.8, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &exporter{nextID: 1}
			object := map[string]any{"type": 31, "auto_scale": tc.auto, "format_flags": tc.flags, "scale_ratio": tc.ratio}
			e.add("ht.Text", nil, map[string]any{"text": "a\r\nb"}, 0, object)
			style := e.records[0].(map[string]any)["s"].(map[string]any)
			value, ok := style["text.wrap"]
			if ok != tc.want || (ok && value != false) || style["text"] != "a\r\nb" {
				t.Fatalf("style: %v", style)
			}
		})
	}
}
