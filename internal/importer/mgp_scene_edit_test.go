package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

var sceneEditTestManifest = mgpManifest{SourceSHA256: strings.Repeat("a", 64), ConverterVersion: "test", Status: "partial"}

func mgpSceneEditFixture(t testing.TB, extraObjects int, mode string) (json.RawMessage, json.RawMessage, []Diagnostic) {
	t.Helper()
	var ht strings.Builder
	ht.WriteString(`{"v":"8.1.3","p":{"future":{"wide":9007199254740999}},"d":[
		{"c":"ht.Data","i":1,"p":{},"a":{"mgp.id":77,"mgp.type":33}},
		{"c":"ht.Text","i":2,"p":{"parent":{"__i":1},"position":{"x":25,"y":20},"width":35,"height":10},"s":{"text":"A<&\r\nB","text.font":"12px Arial"},"a":{"mgp.id":77,"mgp.type":31}},
		{"c":"ht.Data","i":3,"p":{},"a":{"mgp.id":77,"mgp.type":33}}`)
	for i := 0; i < extraObjects; i++ {
		fmt.Fprintf(&ht, `,{"c":"ht.Node","i":%d,"p":{"position":{"x":%d,"y":%d},"width":4,"height":3},"s":{"shape":"rect","shape.background":"#567cfc"},"a":{"future":"<&>"}}`, i+4, i%1000, i%700)
	}
	ht.WriteString(`]}`)
	scene, err := ConvertHT([]byte(ht.String()), 1200, 900, mode)
	if err != nil {
		t.Fatal(err)
	}
	inventory := json.RawMessage(`{"objects":[{"path":"objects/0","objectId":77,"type":33,"name":"符号 <泵>","libraryName":"Library"}]}`)
	diagnostics := make([]Diagnostic, 0, 2)
	for _, raw := range []string{
		`{"sourcePath":"objects/0/children/0","sourceType":31,"htObjectIds":[2],"sourceTextLayout":{"auto_scale":1,"format_flags":0,"scale_ratio":0.8}}`,
		`{"sourcePath":"objects/0","sourceType":33,"htObjectIds":[1],"sourceGroupBounds":{"x":8,"y":9,"width":35,"height":10}}`,
	} {
		details, err := mgpDiagnosticDetails(json.RawMessage(raw), sceneEditTestManifest)
		if err != nil {
			t.Fatal(err)
		}
		diagnostics = append(diagnostics, Diagnostic{Code: "MODEL_WARNING", Details: details})
	}
	return scene.Scene, inventory, diagnostics
}

// Do the same passes with an encode/decode boundary between each one, as on
// the original import path. Keep this out of the production call path.
func mgpSceneEditSeparatePasses(raw, inventory json.RawMessage, diagnostics []Diagnostic, manifest mgpManifest, mode string, matches int) (json.RawMessage, error) {
	first, err := applyMGPTextLayout(raw, diagnostics)
	if err != nil {
		return nil, err
	}
	second, err := applyMGPSymbolIdentity(first, inventory, diagnostics)
	if err != nil {
		return nil, err
	}
	edit := mgpSceneEdit{raw: second}
	return edit.markMGPImportReview(manifest, mode, matches)
}

func TestMGPSceneSharedEditParity(t *testing.T) {
	for _, mode := range []string{"editable", "appearance", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			raw, inventory, diagnostics := mgpSceneEditFixture(t, 3, mode)
			baseDiag, fusedDiag := append([]Diagnostic(nil), diagnostics...), append([]Diagnostic(nil), diagnostics...)
			want, err := mgpSceneEditSeparatePasses(raw, inventory, baseDiag, sceneEditTestManifest, mode, 2)
			if err != nil {
				t.Fatal(err)
			}
			got, err := enrichMGPScene(raw, inventory, fusedDiag, sceneEditTestManifest, mode, 2)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) || !reflect.DeepEqual(fusedDiag, baseDiag) {
				t.Fatal("shared edit changed final scene bytes or diagnostic bytes")
			}
			// Check the important cross-pass obligation independently of parity:
			// the group snapshot must see the child's already-mapped text style.
			var scene struct {
				Objects []struct {
					ID, ParentID string
					Style        map[string]any
					Compat       struct {
						Symbol struct {
							Path     string `json:"sourcePath"`
							Baseline []struct {
								ID    string
								Style map[string]any
							} `json:"boundsBaseline"`
						} `json:"mgpSymbol"`
					}
				}
			}
			if err := json.Unmarshal(got, &scene); err != nil {
				t.Fatal(err)
			}
			parent, child, repeatedID := scene.Objects[0], scene.Objects[1], scene.Objects[2]
			symbol := parent.Compat.Symbol
			if child.ParentID != parent.ID || symbol.Path != "objects/0" || repeatedID.Compat.Symbol.Path != "" ||
				len(symbol.Baseline) != 2 || symbol.Baseline[1].ID != child.ID ||
				symbol.Baseline[1].Style["textScaleX"] != 0.8 || child.Style["textWrap"] != "none" {
				t.Fatalf("lost exact source identity, hierarchy or text snapshot: %+v", symbol)
			}
			for _, key := range []string{`"wide":9007199254740999`, `"requiresReview":true`, `"candidateCount":2`, `"sourceInteractionsExecuted":false`} {
				if !bytes.Contains(got, []byte(key)) {
					t.Fatalf("lost exact metadata %s", key)
				}
			}
		})
	}
}

func BenchmarkMGPSceneEdits(b *testing.B) {
	raw, inventory, diagnostics := mgpSceneEditFixture(b, 4997, "editable")
	for _, step := range []struct {
		name string
		run  func(json.RawMessage, json.RawMessage, []Diagnostic, mgpManifest, string, int) (json.RawMessage, error)
	}{
		{"SeparatePasses", mgpSceneEditSeparatePasses}, {"SharedPasses", enrichMGPScene},
	} {
		b.Run(step.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for b.Loop() {
				if _, err := step.run(raw, inventory, append([]Diagnostic(nil), diagnostics...), sceneEditTestManifest, "editable", 2); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Normal HT pages do not need the MGP text metadata pass. Exercise absent,
// supported, unconfirmed and structurally invalid metadata at the public HT
// conversion entry point, not by calling the internal helper in isolation.
func TestHTTextMetadataFastPath(t *testing.T) {
	tcs := []struct {
		name, layout, status string
		bad                  bool
	}{
		{name: "normal HT with no source layout"},
		{name: "confirmed layout", layout: `{"auto_scale":1,"format_flags":0,"scale_ratio":0.8}`, status: "applied"},
		{name: "layout needs review", layout: `{"auto_scale":1,"format_flags":null,"scale_ratio":0.8}`, status: "unconfirmed"},
		{name: "layout is not an object", layout: `[]`, bad: true},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			layout := ""
			if tc.layout != "" {
				layout = `,"mgp.textLayout":` + tc.layout
			}
			ht := `{"v":"8.1.3","d":[{"c":"ht.Text","i":1,"p":{"position":{"x":20,"y":20},"width":14,"height":15,"dataBindings":{}},"s":{"text":"A<&\r\nB"},"a":{"mgp.id":77,"mgp.type":31` + layout + `}}]}`
			result, err := ConvertHT([]byte(ht), 100, 80, "editable")
			if tc.bad {
				if err == nil || !strings.Contains(err.Error(), "MGP text layout") {
					t.Fatalf("invalid embedded layout no longer rejected as layout metadata: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var scene struct {
				Objects []struct {
					Geometry struct{ Text string }
					Style    map[string]any
					Bindings []json.RawMessage
					Actions  []json.RawMessage
				}
			}
			if err := json.Unmarshal(result.Scene, &scene); err != nil {
				t.Fatal(err)
			}
			object := scene.Objects[0]
			if object.Geometry.Text != "A<&\r\nB" || len(object.Bindings) != 0 || len(object.Actions) != 0 ||
				(object.Style["textWrap"] == "none") != (tc.status == "applied") {
				t.Fatalf("text, metadata mapping, or inert bindings changed: %+v", object)
			}
			if tc.status == "" {
				again, err := applyMGPTextLayout(result.Scene, result.Diagnostics)
				if err != nil || !bytes.Equal(again, result.Scene) {
					t.Fatalf("ordinary HT must be byte-equal to conventional pass: %v", err)
				}
			}
			status, bindingWarning := "", false
			for _, d := range result.Diagnostics {
				switch d.Code {
				case "UNRESOLVED_BINDING":
					bindingWarning = true
				case "MODEL_WARNING":
					var detail struct {
						Mapping struct{ Status string } `json:"textLayoutMapping"`
					}
					if err := json.Unmarshal(d.Details, &detail); err != nil {
						t.Fatal(err)
					}
					status = detail.Mapping.Status
				}
			}
			if status != tc.status || !bindingWarning {
				t.Fatalf("unexpected diagnostics status=%q binding=%t", status, bindingWarning)
			}
		})
	}
}
