package importer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mini-scada/internal/mgp/convert"
	"mini-scada/internal/mgp/parse"
)

func mgpFixtureGraph(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "mgp", "testdata", "fixtures", name+".mgp"))
	if err != nil {
		t.Fatal(err)
	}
	graph, err := parse.Analyze(raw)
	if err != nil {
		t.Fatal(err)
	}
	return graph
}

func importedMGPFixture(t *testing.T, graph map[string]any) (Result, []map[string]any) {
	t.Helper()
	model, _, err := convert.ExportHT(graph)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ConvertHT(raw, 0, 0, "editable")
	if err != nil {
		t.Fatal(err)
	}
	var scene struct {
		Objects []map[string]any `json:"objects"`
	}
	if err := json.Unmarshal(result.Scene, &scene); err != nil {
		t.Fatal(err)
	}
	return result, scene.Objects
}

// This starts at the actual Go MGP parser and exporter. The alpha/dash values
// are synthetic.
func TestMGPAlphaAndDashSurviveHTSceneImport(t *testing.T) {
	graph := mgpFixtureGraph(t, "fixture_rect")
	object := graph["objects"].([]any)[0].(map[string]any)
	fill := append([]byte(nil), object["fill_style"].([]byte)...)
	copy(fill[28:32], []byte{30, 20, 10, 128})
	pen := append([]byte(nil), object["pen_style"].([]byte)...)
	copy(pen[28:32], []byte{60, 50, 40, 64})
	object["fill_style"], object["pen_style"] = fill, pen
	object["dash_style"], object["dash_size"], object["pen_width"] = 2, 2, 3
	_, objects := importedMGPFixture(t, graph)
	style := objects[1]["style"].(map[string]any)
	if style["fill"] != "#0a141e80" || style["stroke"] != "#28323c40" {
		t.Fatalf("alpha colours lost: %v", style)
	}
	if !reflect.DeepEqual(style["dashPattern"], []any{6.0, 6.0}) {
		t.Fatalf("MGP dash lost: %v", style)
	}
}

func TestMGPTextAlphaSurvivesHTSceneImport(t *testing.T) {
	graph := mgpFixtureGraph(t, "fixture_text")
	object := graph["objects"].([]any)[0].(map[string]any)
	object["color"] = []byte{3, 2, 1, 128}
	_, objects := importedMGPFixture(t, graph)
	if objects[1]["style"].(map[string]any)["fill"] != "#01020380" {
		t.Fatalf("text alpha lost: %v", objects[1])
	}
}

func TestHTUnmappedGradientAndInvalidDashAreDiagnosed(t *testing.T) {
	raw := []byte(`{"v":"1","d":[{"c":"ht.Shape","i":1,"p":{"points":{"__a":[{"x":0,"y":0},{"x":50,"y":0},{"x":50,"y":50}]},"closePath":true},"s":{"shape.background":"#ffffff","shape.gradient":"radial.center","shape.gradient.color":"#000000","shape.border.pattern":[-1,3],"shape.border.color":"url(https://invalid.example/a)"}}]}`)
	result, err := ConvertHT(raw, 100, 100, "editable")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "SHAPE_STYLE_APPROXIMATE" {
		t.Fatalf("missing style diagnostic: %+v", result.Diagnostics)
	}
	for _, key := range []string{"shape.gradient", "shape.gradient.color", "shape.border.pattern", "shape.border.color"} {
		if !strings.Contains(result.Diagnostics[0].Message, key) {
			t.Fatalf("missing unconverted key %s: %+v", key, result.Diagnostics)
		}
	}
	var scene struct {
		Objects []struct {
			Style  map[string]any `json:"style"`
			Compat map[string]any `json:"compat"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(result.Scene, &scene); err != nil {
		t.Fatal(err)
	}
	if scene.Objects[0].Style["stroke"] != nil || scene.Objects[0].Style["dashPattern"] != nil {
		t.Fatal("unsafe/invalid style reached runtime model")
	}
	if scene.Objects[0].Compat["source"] == nil {
		t.Fatal("unsupported source fields lost")
	}
}

func TestSceneColorAndDashBounds(t *testing.T) {
	for _, value := range []string{"rgba(256,0,0,1)", "rgba(0,0,0,1.1)", "rgba(0,0,0,-1)", "rgba(0,0,0,NaN)", "rgba(0,0,0,0);color:red", "var(--paint)", "url(x)"} {
		if _, valid := sceneColor(value); valid {
			t.Fatalf("unsafe colour accepted: %s", value)
		}
	}
	for _, raw := range []string{`[]`, `[1]`, `[1,2,3]`, `[1,1001]`, `["2",3]`, `[null,2]`} {
		if _, valid := sceneDashPattern([]byte(raw)); valid {
			t.Fatalf("invalid dash accepted: %s", raw)
		}
	}
	for value, want := range map[string]string{"rgba(10,20,30,0)": "#0a141e00", "rgba(10,20,30,1)": "#0a141eff", "rgba(10,20,30,0.5)": "#0a141e80", "#abcd": "#abcd"} {
		got, valid := sceneColor(value)
		if !valid || got != want {
			t.Fatalf("%s => %q, %v (want %q)", value, got, valid, want)
		}
	}
}

func TestLinearGradientKeepsPathClosure(t *testing.T) {
	for _, closed := range []string{"true", "false"} {
		for _, axis := range []string{"linear.east", "linear.south"} {
			raw := []byte(`{"v":"1","d":[{"c":"ht.Shape","i":1,"p":{"points":{"__a":[{"x":10,"y":10},{"x":50,"y":10},{"x":50,"y":50}]},"closePath":` + closed + `},"s":{"shape.background":"#808080","shape.gradient":"` + axis + `","shape.gradient.color":"#ffffff"}}]}`)
			r, err := ConvertHT(raw, 100, 100, "editable")
			if err != nil || len(r.Diagnostics) != 0 || !strings.Contains(string(r.Scene), `"gradientDirection":"`+axis+`"`) || !strings.Contains(string(r.Scene), `"gradientColor":"#ffffff"`) {
				t.Fatalf("%v: %s %+v", err, r.Scene, r.Diagnostics)
			}
			if strings.Contains(string(r.Scene), `"fillOpenPath":true`) != (closed == "false") {
				t.Fatal("gradient changed path closure")
			}
		}
	}
}
