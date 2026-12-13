package importer

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestHTMGPSymbolHierarchyAndSourceIdentity(t *testing.T) {
	raw := []byte(`{"v":"1","d":[
		{"c":"ht.Data","i":1,"p":{},"a":{"mgp.id":1397,"mgp.type":33,"mgp.symbol":{"sourcePath":"objects/115","name":"模拟量设定值","libraryName":"ZTB_HGB_设定值","sourceBounds":{"x":374,"y":111,"width":99,"height":21},"relations":[{"feature":"Tag","id":2}]}}},
		{"c":"ht.Text","i":2,"p":{"parent":{"__i":1},"position":{"x":400,"y":120},"width":40,"height":20},"s":{"text":"888"}},
		{"c":"ht.Data","i":3,"p":{},"a":{"mgp.id":1397,"mgp.type":33,"mgp.symbol":{"sourcePath":"objects/116","name":"另一组合","libraryName":"Other"}}}
	]}`)
	result, err := ConvertHT(raw, 600, 400, "editable")
	if err != nil {
		t.Fatal(err)
	}
	var scene struct {
		Objects []struct {
			ID       string `json:"id"`
			ParentID string `json:"parentId"`
			Compat   struct {
				Symbol struct {
					Path     string          `json:"sourcePath"`
					Name     string          `json:"name"`
					Bounds   map[string]any  `json:"sourceBounds"`
					Baseline json.RawMessage `json:"boundsBaseline"`
				} `json:"mgpSymbol"`
				Source struct {
					Attributes map[string]json.RawMessage `json:"a"`
				} `json:"source"`
			} `json:"compat"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(result.Scene, &scene); err != nil {
		t.Fatal(err)
	}
	group, child, other := scene.Objects[0], scene.Objects[1], scene.Objects[2]
	if child.ParentID != group.ID || group.Compat.Symbol.Path != "objects/115" || group.Compat.Symbol.Name != "模拟量设定值" || group.Compat.Symbol.Bounds["width"] != float64(99) || len(group.Compat.Symbol.Baseline) == 0 {
		t.Fatalf("lost hierarchy or identity: %+v %+v", group, child)
	}
	if other.Compat.Symbol.Path != "objects/116" || other.Compat.Symbol.Name != "另一组合" {
		t.Fatalf("repeated source id was confused: %+v", other)
	}
	if len(group.Compat.Source.Attributes["mgp.symbol"]) == 0 {
		t.Fatal("source relations were not preserved")
	}
}

func TestHTMGPSymbolRealPump(t *testing.T) {
	path := os.Getenv("MINISCADA_HT_MGP_GROUP_HT")
	if path == "" {
		t.Skip("real Python-exported HT file not configured")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ConvertHT(raw, 0, 0, "editable")
	if err != nil {
		t.Fatal(err)
	}
	var scene struct {
		Objects []struct {
			ID, ParentID string
			Compat       struct {
				Symbol struct {
					Path              string `json:"sourcePath"`
					Name, LibraryName string
					SourceBounds      map[string]float64 `json:"sourceBounds"`
					BoundsBaseline    []json.RawMessage  `json:"boundsBaseline"`
				} `json:"mgpSymbol"`
				Source struct {
					Attributes map[string]json.RawMessage `json:"a"`
				} `json:"source"`
			} `json:"compat"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(result.Scene, &scene); err != nil {
		t.Fatal(err)
	}
	for _, group := range scene.Objects {
		symbol := group.Compat.Symbol
		if symbol.Path != "objects/115" {
			continue
		}
		if symbol.Name != "模拟量设定值" || symbol.LibraryName != "ZTB_HGB_设定值" || symbol.SourceBounds["x"] != 374 || symbol.SourceBounds["width"] != 99.23681640625 || len(symbol.BoundsBaseline) < 6 {
			t.Fatalf("incorrect symbol identity or source bounds: %+v", symbol)
		}
		var metadata struct {
			Relations []json.RawMessage `json:"relations"`
		}
		if err := json.Unmarshal(group.Compat.Source.Attributes["mgp.symbol"], &metadata); err != nil || len(metadata.Relations) != 14 {
			t.Fatalf("source relations lost: %v, %d", err, len(metadata.Relations))
		}
		for _, child := range scene.Objects {
			if child.ParentID == group.ID {
				return
			}
		}
		t.Fatal("group children lost")
	}
	t.Fatal("source group missing")
}

func TestHTMGPSymbolPythonGoParity(t *testing.T) {
	htPath, mgpPath := os.Getenv("MINISCADA_HT_MGP_GROUP_HT"), os.Getenv("MINISCADA_HT_MGP_PARITY_MGP")
	if htPath == "" || mgpPath == "" {
		t.Skip("real MGP and Python HT paths not configured")
	}
	ht, err := os.ReadFile(htPath)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(mgpPath)
	if err != nil {
		t.Fatal(err)
	}
	py, err := ConvertHT(ht, 0, 0, "editable")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINISCADA_MGP_ISOLATION", "inproc")
	goResult, err := runMGPWithGo(context.Background(), raw, "editable", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extract := func(scene []byte) map[string]any {
		var doc struct {
			Objects []struct {
				Compat struct {
					Source struct {
						A map[string]json.RawMessage `json:"a"`
					} `json:"source"`
				} `json:"compat"`
			} `json:"objects"`
		}
		if err := json.Unmarshal(scene, &doc); err != nil {
			t.Fatal(err)
		}
		for _, object := range doc.Objects {
			var metadata map[string]any
			if json.Unmarshal(object.Compat.Source.A["mgp.symbol"], &metadata) == nil && metadata["sourcePath"] == "objects/115" {
				return metadata
			}
		}
		t.Fatal("pump symbol absent")
		return nil
	}
	if a, b := extract(py.Scene), extract(goResult.Result.Scene); !reflect.DeepEqual(a, b) {
		t.Fatalf("Python and Go symbol metadata differ:\nPython: %v\nGo: %v", a, b)
	}
}
