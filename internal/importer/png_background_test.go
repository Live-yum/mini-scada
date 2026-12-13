package importer

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"testing"

	"mini-scada/internal/scada"
)

func TestPNGBackgroundUsesVisibleBottomLayerAndReusesAsset(t *testing.T) {
	png := fixturePNG(t)
	sum := sha256.Sum256(png)
	hash := hex.EncodeToString(sum[:])
	layerID := "png-background-layer-" + hash[:12]
	objectID := "png-background-" + hash[:12]
	source, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "mode": "hybrid", "canvas": map[string]any{"width": 2, "height": 2},
		"layers": []any{map[string]any{"id": layerID, "visible": false}},
		"assets": []any{map[string]any{"hash": hash, "mime": "image/png", "kind": "image"}},
		"objects": []any{map[string]any{"id": objectID, "type": "image", "layerId": layerID, "z": -2,
			"transform": []int{1, 0, 0, 1, 0, 0}, "geometry": map[string]any{"assetHash": hash, "width": 2, "height": 2},
			"style": map[string]any{}, "bindings": []any{}, "actions": []any{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	attached, err := attachPNGBackground(source, png, image.Config{Width: 2, Height: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = scada.Validate(attached); err != nil {
		t.Fatalf("invalid scene: %v", err)
	}
	var scene struct {
		Layers []struct {
			ID      string `json:"id"`
			Visible bool   `json:"visible"`
		} `json:"layers"`
		Objects []struct {
			ID      string `json:"id"`
			LayerID string `json:"layerId"`
		} `json:"objects"`
		Assets []any `json:"assets"`
	}
	if err = json.Unmarshal(attached, &scene); err != nil {
		t.Fatal(err)
	}
	if len(scene.Layers) != 2 || !scene.Layers[0].Visible || scene.Layers[0].ID == layerID || scene.Layers[1].Visible {
		t.Fatalf("background layer must be visible, unique and below the unchanged hidden source: %+v", scene.Layers)
	}
	if len(scene.Objects) != 2 || scene.Objects[0].LayerID != scene.Layers[0].ID || scene.Objects[0].ID == objectID || scene.Objects[1].ID != objectID {
		t.Fatalf("background identity or layer incorrect: %+v", scene.Objects)
	}
	if len(scene.Assets) != 1 {
		t.Fatalf("existing PNG asset must be reused: %+v", scene.Assets)
	}
}

func zipWithPNG(t *testing.T, jsonName string, sceneJSON []byte, png []byte) []byte {
	t.Helper()
	var raw bytes.Buffer
	writer := zip.NewWriter(&raw)
	entry, err := writer.Create(jsonName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = entry.Write(sceneJSON); err != nil {
		t.Fatal(err)
	}
	base := jsonName[:len(jsonName)-len(".json")]
	entry, err = writer.Create(base + ".png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = entry.Write(png); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

func TestZIPAppearanceKeepsPNGForStageAttachment(t *testing.T) {
	png := fixturePNG(t)
	sum := sha256.Sum256(png)
	hash := hex.EncodeToString(sum[:])
	raw := zipWithPNG(t, "storage/displays/root/demo.json",
		[]byte(`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"name":"背景","width":2,"height":2},"s":{"shape":"rect"}}]}`), png)
	result, err := ReadZIP(raw, "appearance")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Screens) != 1 || len(result.PNGData) != 1 {
		t.Fatalf("screens=%d pngs=%d", len(result.Screens), len(result.PNGData))
	}
	var source struct {
		Assets []any `json:"assets"`
	}
	if err = json.Unmarshal(result.Screens[0].Result.Scene, &source); err != nil {
		t.Fatal(err)
	}
	if len(source.Assets) != 0 {
		t.Fatalf("ReadZIP must not attach assets before inline conversion")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(result.PNGData["storage/displays/root/demo"]))
	if err != nil || format != "png" {
		t.Fatalf("png payload: %v %v", format, err)
	}
	attached, err := attachPNGBackground(result.Screens[0].Result.Scene, result.PNGData["storage/displays/root/demo"], cfg)
	if err != nil {
		t.Fatal(err)
	}
	var scene struct {
		Assets []struct {
			Hash string `json:"hash"`
			Mime string `json:"mime"`
			Kind string `json:"kind"`
		} `json:"assets"`
		Objects []struct {
			Type     string `json:"type"`
			Locked   bool   `json:"locked"`
			Geometry struct {
				AssetHash string  `json:"assetHash"`
				Width     float64 `json:"width"`
				Height    float64 `json:"height"`
			} `json:"geometry"`
		} `json:"objects"`
	}
	if err = json.Unmarshal(attached, &scene); err != nil {
		t.Fatal(err)
	}
	if len(scene.Objects) < 2 || scene.Objects[0].Type != "image" || !scene.Objects[0].Locked || scene.Objects[0].Geometry.AssetHash != hash || scene.Objects[0].Geometry.Width != 2 || scene.Objects[0].Geometry.Height != 2 {
		t.Fatalf("background object: %+v", scene.Objects)
	}
	if len(scene.Assets) != 1 || scene.Assets[0].Hash != hash || scene.Assets[0].Mime != "image/png" || scene.Assets[0].Kind != "image" {
		t.Fatalf("assets: %+v", scene.Assets)
	}
}

func TestZIPEditableKeepsPNGAsDiagnosticOnly(t *testing.T) {
	png := fixturePNG(t)
	raw := zipWithPNG(t, "storage/displays/root/demo.json",
		[]byte(`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"name":"背景","width":2,"height":2},"s":{"shape":"rect"}}]}`), png)
	result, err := ReadZIP(raw, "editable")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.PNGData) != 0 {
		t.Fatalf("editable retained PNG data for staging")
	}
	var found bool
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == "PNG_NOT_IMPORTED" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected PNG_NOT_IMPORTED: %+v", result.Diagnostics)
	}
	var scene struct {
		Assets []any `json:"assets"`
	}
	if err = json.Unmarshal(result.Screens[0].Result.Scene, &scene); err != nil {
		t.Fatal(err)
	}
	if len(scene.Assets) != 0 {
		t.Fatalf("editable scene gained assets: %+v", scene.Assets)
	}
}

func zipJSONOnly(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var raw bytes.Buffer
	writer := zip.NewWriter(&raw)
	entry, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = entry.Write(content); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

func TestZIPCanvasFromRequestFallback(t *testing.T) {
	raw := zipJSONOnly(t, "storage/displays/root/nocanvas.json",
		[]byte(`{"v":"1","p":{},"d":[{"c":"ht.Node","i":1,"p":{"name":"x","position":{"x":5,"y":5},"width":10,"height":10},"s":{"shape":"rect"}}]}`))
	if _, err := ReadZIP(raw, "editable"); err == nil {
		t.Fatal("expected canvas dimensions error without fallback")
	}
	result, err := ReadZIP(raw, "editable", 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, diagnostic := range result.Screens[0].Result.Diagnostics {
		if diagnostic.Code == "CANVAS_FROM_REQUEST" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected CANVAS_FROM_REQUEST: %+v", result.Screens[0].Result.Diagnostics)
	}
	var scene struct {
		Canvas struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"canvas"`
	}
	if err = json.Unmarshal(result.Screens[0].Result.Scene, &scene); err != nil {
		t.Fatal(err)
	}
	if scene.Canvas.Width != 800 || scene.Canvas.Height != 600 {
		t.Fatalf("canvas: %+v", scene.Canvas)
	}
}
