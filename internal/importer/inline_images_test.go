package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"reflect"
	"strings"
	"testing"

	"mini-scada/internal/assets"
	"mini-scada/internal/scada"
)

func inlineTestImage(t *testing.T, format string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	img.Set(0, 0, color.RGBA{R: 230, G: 30, B: 10, A: 255})
	var out bytes.Buffer
	var err error
	if format == "jpeg" {
		err = jpeg.Encode(&out, img, nil)
	} else {
		err = png.Encode(&out, img)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func inlineTestResult(t *testing.T, value string, mutate func(map[string]any), style any) Result {
	t.Helper()
	properties := map[string]any{"image": value, "position": map[string]any{"x": 30, "y": 40}, "width": 20, "height": 10}
	if mutate != nil {
		mutate(properties)
	}
	object := map[string]any{"c": "ht.Node", "i": 1, "p": properties, "a": map[string]any{"mgp.id": "source-1"}}
	if style != nil {
		object["s"] = style
	}
	raw, err := json.Marshal(map[string]any{"v": "1", "d": []any{object}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ConvertHT(raw, 100, 100, "editable")
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func inlineTestBudget(stores *int) *inlineImageBudget {
	budget := newInlineImageBudget("unused")
	budget.store = func(_ string, data []byte) (assets.Image, error) {
		*stores++
		return assets.ValidateImage(data)
	}
	return budget
}

func inlineTestScene(t *testing.T, raw json.RawMessage) (map[string]any, map[string]any) {
	t.Helper()
	var scene map[string]any
	if err := json.Unmarshal(raw, &scene); err != nil {
		t.Fatal(err)
	}
	objects := scene["objects"].([]any)
	return scene, objects[0].(map[string]any)
}

func hasInlineDiagnostic(items []Diagnostic, code string) bool {
	for _, item := range items {
		if item.Code == code {
			return true
		}
	}
	return false
}

func TestInlineImagesConvertAndDeduplicate(t *testing.T) {
	for _, format := range []string{"png", "jpeg"} {
		t.Run(format, func(t *testing.T) {
			data := inlineTestImage(t, format)
			value := "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(data)
			input := inlineTestResult(t, value, func(p map[string]any) { p["dataBindings"] = []any{} }, map[string]any{})
			_, oldObject := inlineTestScene(t, input.Scene)
			stores := 0
			budget := inlineTestBudget(&stores)
			result, err := convertInlineImages(input, budget)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = scada.Validate(result.Scene); err != nil {
				t.Fatalf("converted scene: %v", err)
			}
			scene, object := inlineTestScene(t, result.Scene)
			resources := scene["assets"].([]any)
			if object["type"] != "image" || len(resources) != 1 || stores != 1 {
				t.Fatalf("conversion: object=%v assets=%d stores=%d", object["type"], len(resources), stores)
			}
			asset := resources[0].(map[string]any)
			geometry := object["geometry"].(map[string]any)
			if geometry["width"] != float64(20) || geometry["height"] != float64(10) || geometry["assetHash"] != asset["hash"] || asset["mime"] != "image/"+format || asset["kind"] != "image" {
				t.Fatalf("asset metadata: %#v %#v", geometry, asset)
			}
			if !reflect.DeepEqual(object["transform"], oldObject["transform"]) || !reflect.DeepEqual(object["compat"], oldObject["compat"]) {
				t.Fatal("source transform or inert compatibility data changed")
			}
			if hasInlineDiagnostic(result.Diagnostics, "UNSUPPORTED_OBJECT") || hasInlineDiagnostic(result.Diagnostics, "UNSUPPORTED_IMAGE") || !hasInlineDiagnostic(result.Diagnostics, "UNRESOLVED_BINDING") || !hasInlineDiagnostic(result.Diagnostics, "INLINE_IMAGES_IMPORTED") {
				t.Fatalf("diagnostics: %#v", result.Diagnostics)
			}
			if _, err = convertInlineImages(input, budget); err != nil || stores != 1 {
				t.Fatalf("batch deduplication: %d %v", stores, err)
			}
		})
	}
}

func TestInlineImagesRotatedAndTampered(t *testing.T) {
	data := inlineTestImage(t, "png")
	valid := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	// 旋转图片按 convertGeometry 的矩阵导入为 image，不再回退占位。
	input := inlineTestResult(t, valid, func(p map[string]any) { p["rotation"] = 1 }, nil)
	stores := 0
	result, err := convertInlineImages(input, inlineTestBudget(&stores))
	if err != nil {
		t.Fatal(err)
	}
	scene, object := inlineTestScene(t, result.Scene)
	if object["type"] != "image" || stores != 1 || len(scene["assets"].([]any)) != 1 {
		t.Fatalf("rotated image not converted: object=%v stores=%d", object["type"], stores)
	}
	matrix, _ := object["transform"].([]any)
	if len(matrix) != 6 || matrix[0] == float64(1) && matrix[1] == float64(0) {
		// rotation=1 rad must produce a non-identity linear part.
		if len(matrix) == 6 && matrix[0] == float64(1) && matrix[1] == float64(0) {
			t.Fatalf("transform has no rotation: %v", matrix)
		}
	}
	// 篡改后的矩阵不得通过校验：仍应保持占位。
	tampered := inlineTestResult(t, valid, func(p map[string]any) { p["rotation"] = 1 }, nil)
	var sceneRaw map[string]json.RawMessage
	if json.Unmarshal(tampered.Scene, &sceneRaw) != nil {
		t.Fatal("scene")
	}
	var objs []json.RawMessage
	if json.Unmarshal(sceneRaw["objects"], &objs) != nil {
		t.Fatal("objects")
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(objs[0], &obj) != nil {
		t.Fatal("object")
	}
	obj["transform"] = json.RawMessage(`[1,0,0,1,0,0]`)
	if objs[0], err = json.Marshal(obj); err != nil {
		t.Fatal(err)
	}
	if sceneRaw["objects"], err = json.Marshal(objs); err != nil {
		t.Fatal(err)
	}
	if tampered.Scene, err = json.Marshal(sceneRaw); err != nil {
		t.Fatal(err)
	}
	stores = 0
	result, err = convertInlineImages(tampered, inlineTestBudget(&stores))
	if err != nil {
		t.Fatal(err)
	}
	_, object = inlineTestScene(t, result.Scene)
	if object["type"] != "placeholder" || stores != 0 || !hasInlineDiagnostic(result.Diagnostics, "UNSUPPORTED_IMAGE") {
		t.Fatalf("tampered transform must fall back: object=%v stores=%d", object["type"], stores)
	}
}

func TestInlineImagesConservativeFallbacks(t *testing.T) {
	data := inlineTestImage(t, "png")
	valid := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)-6] ^= 0xff
	for _, tc := range []struct {
		name, value string
		mutate      func(map[string]any)
		style       any
	}{
		{"external", "https://example.invalid/p.png", nil, nil},
		{"unknown image type", "data:image/svg+xml;base64,PHN2Zz4=", nil, nil},
		{"noncanonical encoding", valid + "\n", nil, nil},
		{"corrupt PNG", "data:image/png;base64," + base64.StdEncoding.EncodeToString(corrupt), nil, nil},
		{"wrong MIME", "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data), nil, nil},
		{"unknown geometry", valid, func(p map[string]any) { p["anchor"] = "left" }, nil},
		{"missing position", valid, func(p map[string]any) { delete(p, "position") }, nil},
		{"unknown style", valid, nil, map[string]any{"image.stretch": "center"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := inlineTestResult(t, tc.value, tc.mutate, tc.style)
			stores := 0
			result, err := convertInlineImages(input, inlineTestBudget(&stores))
			if err != nil {
				t.Fatal(err)
			}
			scene, object := inlineTestScene(t, result.Scene)
			if object["type"] != "placeholder" || len(scene["assets"].([]any)) != 0 || stores != 0 || !hasInlineDiagnostic(result.Diagnostics, "UNSUPPORTED_IMAGE") {
				t.Fatalf("fallback: object=%v stores=%d diagnostics=%#v", object["type"], stores, result.Diagnostics)
			}
		})
	}
}

func TestInlineImagesRejectAmbiguousSourceAndStorageFailure(t *testing.T) {
	data := inlineTestImage(t, "png")
	value := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	quoted, _ := json.Marshal(value)
	raw := fmt.Sprintf(`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"position":{"x":30,"y":40},"width":20,"height":10,"image":%s,"image":%s}}]}`, quoted, quoted)
	input, err := ConvertHT([]byte(raw), 100, 100, "editable")
	if err != nil {
		t.Fatal(err)
	}
	stores := 0
	result, err := convertInlineImages(input, inlineTestBudget(&stores))
	if err != nil {
		t.Fatal(err)
	}
	_, object := inlineTestScene(t, result.Scene)
	if object["type"] != "placeholder" || stores != 0 || !hasInlineDiagnostic(result.Diagnostics, "UNSUPPORTED_IMAGE") {
		t.Fatalf("duplicate key accepted: %v %#v", object["type"], result.Diagnostics)
	}
	input = inlineTestResult(t, value, nil, nil)
	budget := newInlineImageBudget("unused")
	budget.store = func(string, []byte) (assets.Image, error) { return assets.Image{}, errors.New("disk failed") }
	if _, err = convertInlineImages(input, budget); err == nil || len(budget.images) != 0 {
		t.Fatalf("storage failure not reported: %v", err)
	}
}

func TestInlineImagePixelAndBatchBudgets(t *testing.T) {
	data := inlineTestImage(t, "png")
	oversized := append([]byte(nil), data...)
	binary.BigEndian.PutUint32(oversized[16:20], 4001)
	binary.BigEndian.PutUint32(oversized[20:24], 4000)
	binary.BigEndian.PutUint32(oversized[29:33], crc32.ChecksumIEEE(oversized[12:29]))
	stores := 0
	budget := inlineTestBudget(&stores)
	if meta, err := budget.accept(oversized, "image/png", map[string]bool{}, 0); err != nil || meta.Hash != "" || stores != 0 {
		t.Fatalf("oversized image: %#v %v", meta, err)
	}
	if meta, err := budget.accept(data, "image/png", map[string]bool{}, inlineMaxScenePixels); err != nil || meta.Hash != "" || stores != 0 {
		t.Fatalf("scene pixel budget: %#v %v", meta, err)
	}
	budget.pixels = inlineMaxBatchPixels
	if meta, err := budget.accept(data, "image/png", map[string]bool{}, 0); err != nil || meta.Hash != "" || stores != 0 {
		t.Fatalf("batch pixel budget: %#v %v", meta, err)
	}
	budget.pixels, budget.bytes = 0, inlineMaxBatchBytes
	if meta, err := budget.accept(data, "image/png", map[string]bool{}, 0); err != nil || meta.Hash != "" || stores != 0 {
		t.Fatalf("batch byte budget: %#v %v", meta, err)
	}
	budget.bytes = 0
	seen := map[string]bool{}
	for i := 0; i < inlineMaxSceneImages; i++ {
		seen[fmt.Sprintf("%064x", i)] = true
	}
	if meta, err := budget.accept(data, "image/png", seen, 0); err != nil || meta.Hash != "" || stores != 0 {
		t.Fatalf("scene image count: %#v %v", meta, err)
	}
	// A cached valid image is still counted once per scene, but repeated uses
	// within a single scene do not consume another copy of its pixel budget.
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	meta, err := assets.ValidateImage(data)
	if err != nil {
		t.Fatal(err)
	}
	budget.images[hash] = meta
	seen = map[string]bool{hash: true}
	if got, err := budget.accept(data, "image/png", seen, inlineMaxScenePixels); err != nil || got.Hash != hash || stores != 0 {
		t.Fatalf("cached repeat: %#v %v", got, err)
	}
	if _, _, err := decodeInlineImage("data:image/png;base64," + strings.Repeat("A", base64.StdEncoding.EncodedLen(assets.MaxImageBytes)+4)); err == nil {
		t.Fatal("oversized base64 accepted")
	}
}
