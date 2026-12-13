package importer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mini-scada/internal/mgp"
)

func TestMGPTextLayoutRequiresCompleteSourceEvidence(t *testing.T) {
	ht := []byte(`{"v":"1","d":[{"c":"ht.Text","i":101,"p":{"position":{"x":14,"y":8},"width":27.5,"height":16.5},"s":{"text":"RUN\nSTOP","text.font":"14.667px Arial","text.align":"center"},"a":{"mgp.id":2,"mgp.type":31}},{"c":"ht.Text","i":102,"p":{"position":{"x":60,"y":8},"width":27.5,"height":16.5},"s":{"text":"OTHER"},"a":{"mgp.id":2,"mgp.type":31}}]}`)
	before, err := ConvertHT(ht, 100, 50, "editable")
	if err != nil {
		t.Fatal(err)
	}
	var original map[string]any
	if err := json.Unmarshal(before.Scene, &original); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, sourceType, layout, htIDs, path string
		want                                  bool
	}{
		{"confirmed anchor", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":1}`, `[101]`, "objects/0/children/0", true},
		{"not auto scale", `31`, `{"auto_scale":0,"format_flags":0,"scale_ratio":1}`, `[101]`, "objects/0", false},
		{"vertical", `31`, `{"auto_scale":1,"format_flags":2,"scale_ratio":1}`, `[101]`, "objects/0", false},
		{"scaled anchor", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":0.8}`, `[101]`, "objects/0", true},
		{"zero scale", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":0}`, `[101]`, "objects/0", false},
		{"negative scale", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":-1}`, `[101]`, "objects/0", false},
		{"excessive scale", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":101}`, `[101]`, "objects/0", false},
		{"null scale", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":null}`, `[101]`, "objects/0", false},
		{"missing auto scale", `31`, `{"format_flags":0,"scale_ratio":1}`, `[101]`, "objects/0", false},
		{"null flags", `31`, `{"auto_scale":1,"format_flags":null,"scale_ratio":1}`, `[101]`, "objects/0", false},
		{"missing ratio", `31`, `{"auto_scale":1,"format_flags":0}`, `[101]`, "objects/0", false},
		{"string auto scale", `31`, `{"auto_scale":"1","format_flags":0,"scale_ratio":1}`, `[101]`, "objects/0", false},
		{"boolean auto scale", `31`, `{"auto_scale":true,"format_flags":0,"scale_ratio":1}`, `[101]`, "objects/0", false},
		{"button", `34`, `{"auto_scale":1,"format_flags":0,"scale_ratio":1}`, `[101]`, "objects/0", false},
		{"multiple generated targets", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":1}`, `[101,102]`, "objects/0", false},
		{"no generated target", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":1}`, `[]`, "objects/0", false},
		{"missing generated target", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":1}`, `[999]`, "objects/0", false},
		{"no source path", `31`, `{"auto_scale":1,"format_flags":0,"scale_ratio":1}`, `[101]`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawDetails, err := json.Marshal(map[string]any{"sourceType": json.RawMessage(tc.sourceType), "sourcePath": tc.path, "object_id": 2, "sourceTextLayout": json.RawMessage(tc.layout), "htObjectIds": json.RawMessage(tc.htIDs)})
			if err != nil {
				t.Fatal(err)
			}
			details, err := mgpDiagnosticDetails(rawDetails, mgpManifest{SourceSHA256: "validated-source", ConverterVersion: mgp.ConverterVersion})
			if err != nil {
				t.Fatal(err)
			}
			diagnostics := []Diagnostic{{Code: "MODEL_WARNING", Details: details}}
			raw, err := applyMGPTextLayout(before.Scene, diagnostics)
			if err != nil {
				t.Fatal(err)
			}
			var document map[string]any
			if err := json.Unmarshal(raw, &document); err != nil {
				t.Fatal(err)
			}
			objects := document["objects"].([]any)
			first := objects[0].(map[string]any)
			style := first["style"].(map[string]any)
			if (style["textWrap"] == "none") != tc.want {
				t.Fatalf("unexpected mapping: style=%v want=%v", style, tc.want)
			}
			if first["geometry"].(map[string]any)["text"] != "RUN\nSTOP" {
				t.Fatal("explicit newline changed")
			}
			// Scaling is stored as a text style: geometry, matrix and other
			// objects stay editable and unchanged.
			delete(style, "textWrap")
			if tc.name == "scaled anchor" {
				if style["textScaleX"] != 0.8 {
					t.Fatalf("source horizontal scale lost: %v", style)
				}
				delete(style, "textScaleX")
			}
			if !reflect.DeepEqual(document, original) {
				t.Fatal("mapping changed more than the exact target's textWrap")
			}
			var updated struct {
				Mapping struct{ Status, TextWrap string } `json:"textLayoutMapping"`
			}
			if err := json.Unmarshal(diagnostics[0].Details, &updated); err != nil {
				t.Fatal(err)
			}
			if (updated.Mapping.Status == "applied") != tc.want || (!tc.want && updated.Mapping.Status != "unconfirmed") {
				t.Fatalf("mapping status not reviewable: %s", diagnostics[0].Details)
			}
		})
	}
	// A direct/old HT import has no MGP source layout and must not be guessed.
	after, err := applyMGPTextLayout(before.Scene, before.Diagnostics)
	if err != nil || !reflect.DeepEqual(after, before.Scene) {
		t.Fatalf("plain HT import changed without source evidence: %v", err)
	}
}

func TestMGPTextLayoutSurvivesAllModeImportArtifacts(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ISOLATION", "inproc")
	data, err := os.ReadFile(filepath.Join("..", "mgp", "testdata", "fixtures", "fixture_text.mgp"))
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"editable", "appearance", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			out, err := runMGPWithGo(context.Background(), data, mode, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			var scene struct {
				Objects []struct {
					Type  string
					Style map[string]any
				}
			}
			if err := json.Unmarshal(out.Result.Scene, &scene); err != nil {
				t.Fatal(err)
			}
			texts := 0
			for _, object := range scene.Objects {
				if object.Type == "text" {
					texts++
					if object.Style["textWrap"] != "none" {
						t.Fatalf("%s lost confirmed source layout: %v", mode, object.Style)
					}
				}
			}
			if texts != 1 {
				t.Fatalf("%s generated %d text objects", mode, texts)
			}
		})
	}
}

func TestMGPTopAnchorLineHeightRequiresNarrowSourceEvidence(t *testing.T) {
	base := map[string]any{"auto_scale": 1, "format_flags": 0, "scale_ratio": 1, "font_unit": 1, "font_style": 0, "auto_size": 0, "vertical": 0, "trimming": 1}
	tests := []struct {
		name, family, text, field string
		value                     any
		want                      bool
	}{
		{"measured top anchor", "宋体", "测试站运行界面", "", nil, true},
		{"other font", "Arial", "TEST", "", nil, false},
		{"multiline", "宋体", "第一行\n第二行", "", nil, false},
		{"middle", "宋体", "文本", "vertical", 1, false},
		{"pixel unit", "宋体", "文本", "font_unit", 0, false},
		{"bold", "宋体", "文本", "font_style", 1, false},
		{"auto size", "宋体", "文本", "auto_size", 1, false},
		{"other trimming", "宋体", "文本", "trimming", 2, false},
		{"missing font style", "宋体", "文本", "font_style", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			layout := map[string]any{}
			for key, value := range base {
				layout[key] = value
			}
			if tc.field != "" {
				if tc.value == nil {
					delete(layout, tc.field)
				} else {
					layout[tc.field] = tc.value
				}
			}
			object := map[string]any{"id": "source-text", "type": "text", "geometry": map[string]any{"text": tc.text, "width": 300, "height": 50}, "transform": []int{1, 0, 0, 1, 777, 8}, "style": map[string]any{"fontFamily": tc.family, "fontSize": 40}}
			input, _ := json.Marshal(map[string]any{"objects": []any{object}})
			details, _ := json.Marshal(map[string]any{"sourceType": 31, "sourcePath": "objects/0", "targetObjectIds": []string{"source-text"}, "sourceTextLayout": layout})
			diagnostics := []Diagnostic{{Code: "MODEL_WARNING", Details: details}}
			result, err := applyMGPTextLayout(input, diagnostics)
			if err != nil {
				t.Fatal(err)
			}
			var document struct {
				Objects []struct {
					Geometry  map[string]any
					Transform []float64
					Style     map[string]any
				}
			}
			if err := json.Unmarshal(result, &document); err != nil {
				t.Fatal(err)
			}
			got := document.Objects[0]
			if (got.Style["textLineHeight"] == float64(1)) != tc.want {
				t.Fatalf("unexpected line-height mapping: %v", got.Style)
			}
			if got.Geometry["text"] != tc.text || got.Geometry["width"] != float64(300) || got.Transform[4] != 777 {
				t.Fatalf("source geometry changed: %+v", got)
			}
		})
	}
}

func TestMGPContactHeaderKeepsTwoSourceLinesWithMeasuredSpacing(t *testing.T) {
	layout := json.RawMessage(`{"auto_scale":1,"format_flags":0,"scale_ratio":1,"font_unit":1,"font_style":0,"auto_size":0,"vertical":0,"trimming":1}`)
	cases := []struct {
		name, text string
		fontSize   float64
		want       bool
	}{
		{"confirmed source", "接触器通断\r\n（暂时没有）", 12, true},
		{"other size", "接触器通断\r\n（暂时没有）", 16, false},
		{"three lines", "一\r\n二\r\n三", 12, false},
		{"different newline", "一\n二", 12, false},
		{"empty line", "一\r\n", 12, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			object := map[string]any{"id": "text", "type": "text", "geometry": map[string]any{"text": tc.text, "width": 78.140625, "height": 28.875}, "transform": []float64{1, 0, 0, 1, 675.441162, 70}, "style": map[string]any{"fontFamily": "宋体", "fontSize": tc.fontSize}}
			input, _ := json.Marshal(map[string]any{"objects": []any{object}})
			details, _ := json.Marshal(map[string]any{"sourceType": 31, "sourcePath": "objects/38", "targetObjectIds": []string{"text"}, "sourceTextLayout": layout})
			diagnostics := []Diagnostic{{Code: "MODEL_WARNING", Details: details}}
			raw, err := applyMGPTextLayout(input, diagnostics)
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Objects []struct {
					Geometry  map[string]any
					Transform []float64
					Style     map[string]any
				}
			}
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			got := result.Objects[0]
			if (got.Style["textLineHeight"] == 292.0/256.0) != tc.want {
				t.Fatalf("unexpected line height: %v", got.Style)
			}
			if got.Geometry["text"] != tc.text || got.Geometry["height"] != 28.875 || got.Transform[5] != 70 {
				t.Fatalf("source text or geometry changed: %+v", got)
			}
		})
	}
}

func TestMGPValueAnchorInsetRequiresMeasuredSourceLayout(t *testing.T) {
	base := map[string]any{"auto_scale": 1, "format_flags": 0, "scale_ratio": 1, "font_unit": 1, "font_style": 0, "auto_size": 0, "horizontal": 2, "vertical": 1, "trimming": 1}
	tests := []struct {
		name, family, text, field string
		value                     any
		fontSize                  float64
		want                      bool
	}{
		{"observed value", "Arial", "888888.88", "", nil, 14.667, true},
		{"case insensitive family", "arial", "12.4", "", nil, 14.667, true},
		{"different family", "宋体", "888888.88", "", nil, 14.667, false},
		{"different size", "Arial", "888888.88", "", nil, 16, false},
		{"center aligned", "Arial", "888888.88", "horizontal", 1, 14.667, false},
		{"top aligned", "Arial", "888888.88", "vertical", 0, 14.667, false},
		{"scaled", "Arial", "888888.88", "scale_ratio", 0.8, 14.667, false},
		{"multiline", "Arial", "88\r\n88", "", nil, 14.667, false},
		{"missing style", "Arial", "888888.88", "font_style", nil, 14.667, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			layout := map[string]any{}
			for key, value := range base {
				layout[key] = value
			}
			if tc.field != "" {
				if tc.value == nil {
					delete(layout, tc.field)
				} else {
					layout[tc.field] = tc.value
				}
			}
			object := map[string]any{"id": "value", "type": "text", "geometry": map[string]any{"text": tc.text, "width": 76.288574, "height": 18.21875}, "transform": []float64{1, 0, 0, 1, 374, 112.75}, "style": map[string]any{"fontFamily": tc.family, "fontSize": tc.fontSize, "textAlign": "right"}}
			input, _ := json.Marshal(map[string]any{"objects": []any{object}})
			details, _ := json.Marshal(map[string]any{"sourceType": 31, "sourcePath": "objects/115/children/1", "targetObjectIds": []string{"value"}, "sourceTextLayout": layout})
			diagnostics := []Diagnostic{{Code: "MODEL_WARNING", Details: details}}
			raw, err := applyMGPTextLayout(input, diagnostics)
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Objects []struct {
					Geometry  map[string]any
					Transform []float64
					Style     map[string]any
				}
			}
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			got := result.Objects[0]
			if (got.Style["textAnchorInset"] == 1.0/6.0) != tc.want {
				t.Fatalf("unexpected anchor inset: %v", got.Style)
			}
			if got.Style["textAlign"] != "right" || got.Geometry["text"] != tc.text || got.Transform[4] != 374 {
				t.Fatalf("source alignment or geometry changed: %+v", got)
			}
		})
	}
}
