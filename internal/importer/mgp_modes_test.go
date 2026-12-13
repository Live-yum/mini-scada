package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func converterOutputWithAppearance(t *testing.T, source []byte) string {
	t.Helper()
	dir := t.TempDir()
	editable := []byte(`{"v":"1","d":[]}`)
	appearance := []byte(`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"name":"bg","position":{"x":1,"y":1},"width":2,"height":2},"s":{"shape":"rect"}}]}`)
	files := map[string][]byte{
		"editable.ht.json":   editable,
		"appearance.ht.json": appearance,
		"preview.png":        fixturePNG(t),
		"candidates.json":    []byte(`{"points":[],"issues":[]}`),
		"diagnostics.json":   []byte(`{"items":[]}`),
	}
	manifestFiles := []map[string]any{}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		mime := "application/json"
		if strings.HasSuffix(name, ".png") {
			mime = "image/png"
		}
		manifestFiles = append(manifestFiles, map[string]any{"name": name, "sha256": hex.EncodeToString(sum[:]), "mime": mime, "size": len(data)})
	}
	sourceHash := sha256.Sum256(source)
	manifest := map[string]any{"schemaVersion": 1, "sourceSha256": hex.EncodeToString(sourceHash[:]), "converterVersion": "test", "width": 2, "height": 2, "parsed": 1, "expected": 1, "status": "partial", "files": manifestFiles}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "manifest.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMGPAppearanceAndHybridUseConvertedArtifacts(t *testing.T) {
	source := []byte("mode-source")
	dir := converterOutputWithAppearance(t, source)
	editableDir := t.TempDir()
	// Editable output keeps the four-file manifest and no appearance layer.
	for _, name := range []string{"editable.ht.json", "preview.png", "candidates.json", "diagnostics.json"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(editableDir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var manifest map[string]any
	rawManifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatal(err)
	}
	entries := manifest["files"].([]any)
	kept := []any{}
	for _, entry := range entries {
		if entry.(map[string]any)["name"] != "appearance.ht.json" {
			kept = append(kept, entry)
		}
	}
	manifest["files"] = kept
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(editableDir, "manifest.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}
	editableOut, err := validateMGPOutput(editableDir, source, "editable")
	if err != nil || editableOut.Result.ObjectCount != 0 {
		t.Fatalf("editable output: %+v %v", editableOut.Result, err)
	}
	appearanceOut, err := validateMGPOutput(dir, source, "appearance")
	if err != nil {
		t.Fatal(err)
	}
	if appearanceOut.Result.ObjectCount != 1 || len(appearanceOut.PreviewPNG) == 0 || len(appearanceOut.AppearanceHT) == 0 {
		t.Fatalf("appearance output: objects=%d preview=%d appearance=%d", appearanceOut.Result.ObjectCount, len(appearanceOut.PreviewPNG), len(appearanceOut.AppearanceHT))
	}
	hybridOut, err := validateMGPOutput(dir, source, "hybrid")
	if err != nil {
		t.Fatal(err)
	}
	if hybridOut.Result.ObjectCount != 0 || len(hybridOut.PreviewPNG) == 0 {
		t.Fatalf("hybrid output: objects=%d preview=%d", hybridOut.Result.ObjectCount, len(hybridOut.PreviewPNG))
	}
	for mode, output := range map[string]mgpOutput{"editable": editableOut, "appearance": appearanceOut, "hybrid": hybridOut} {
		codes := map[string]bool{}
		for _, diagnostic := range output.Result.Diagnostics {
			codes[diagnostic.Code] = true
		}
		if codes["MGP_PREVIEW_NOT_RETAINED"] {
			t.Fatalf("%s repeats obsolete preview-retention claim", mode)
		}
		if !codes["MGP_BINDINGS_UNVERIFIED"] {
			t.Fatalf("%s omits unverified candidate/binding warning", mode)
		}
		want := map[string]string{"editable": "MGP_MODE_EDITABLE", "appearance": "MGP_STATIC_APPEARANCE", "hybrid": "MGP_HYBRID_UNVERIFIED"}[mode]
		if !codes[want] {
			t.Fatalf("%s missing mode limitation %s", mode, want)
		}
	}
}
