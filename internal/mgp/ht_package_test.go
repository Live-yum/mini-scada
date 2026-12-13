package mgp_test

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"mini-scada/internal/importer"
	"mini-scada/internal/mgp"
)

func TestHTPackageCanBeImported(t *testing.T) {
	var preview bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	img.Set(0, 0, color.White)
	if err := png.Encode(&preview, img); err != nil {
		t.Fatal(err)
	}
	result := &mgp.Result{EditableHT: []byte(`{"v":"8.1.3","d":[{"c":"ht.Node","i":1,"p":{"name":"背景","position":{"x":200,"y":100},"width":400,"height":200}}]}`), PreviewPNG: preview.Bytes()}
	raw, err := mgp.HTPackage(result, "测试目录", "测试泵", mgp.ModeEditable)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(archive.File) != 2 {
		t.Fatalf("ZIP: %v", err)
	}
	if archive.File[0].Name != "storage/displays/测试目录/测试泵.json" || archive.File[1].Name != "storage/displays/测试目录/测试泵.png" {
		t.Fatalf("entries: %s %s", archive.File[0].Name, archive.File[1].Name)
	}
	r, err := archive.File[1].Open()
	if err != nil {
		t.Fatal(err)
	}
	config, err := png.DecodeConfig(r)
	r.Close()
	if err != nil || config.Width != 256 || config.Height != 128 {
		t.Fatalf("thumbnail: %+v %v", config, err)
	}
	imported, err := importer.ReadZIP(raw, "editable")
	if err != nil || len(imported.Screens) != 1 {
		t.Fatalf("mini-scada import: %+v %v", imported, err)
	}
	for _, bad := range []string{"../other", "a/b", "a\\b", "..", " a"} {
		if _, err := mgp.HTPackage(result, bad, "x", mgp.ModeEditable); err == nil {
			t.Errorf("accepted unsafe root %q", bad)
		}
	}
	if _, err := mgp.HTPackage(result, "ok", "x", mgp.ModeAppearance); err == nil {
		t.Fatal("accepted missing appearance HT")
	}
}
