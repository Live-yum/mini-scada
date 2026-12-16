package mgp_test

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"testing"

	"golang.org/x/image/draw"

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

func TestWriteHTPackageKeepsExactArchiveAndRejectsInvalidBeforeWrite(t *testing.T) {
	var preview bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 123, A: 255})
		}
	}
	if err := png.Encode(&preview, img); err != nil {
		t.Fatal(err)
	}
	editable := []byte("{\n  \"v\": \"8\", \"d\": [], \"kept\": true\n}")
	appearance := []byte("{\n  \"v\": \"8\", \"d\": [null], \"optional\": true\n}")
	result := &mgp.Result{EditableHT: editable, AppearanceHT: appearance, PreviewPNG: preview.Bytes()}
	for _, c := range []struct {
		mode  string
		model []byte
	}{{mgp.ModeEditable, editable}, {mgp.ModeAppearance, appearance}} {
		t.Run(c.mode, func(t *testing.T) {
			var streamed bytes.Buffer
			if err := mgp.WriteHTPackage(&streamed, result, "目录", "页", c.mode); err != nil {
				t.Fatal(err)
			}
			buffered, err := mgp.HTPackage(result, "目录", "页", c.mode)
			if err != nil || !bytes.Equal(buffered, streamed.Bytes()) {
				t.Fatalf("compatibility ZIP mismatch: %v", err)
			}
			archive, err := zip.NewReader(bytes.NewReader(streamed.Bytes()), int64(streamed.Len()))
			if err != nil || len(archive.File) != 2 {
				t.Fatalf("streamed ZIP: %v", err)
			}
			payload, err := fs.ReadFile(archive, "storage/displays/目录/页.json")
			if err != nil || !bytes.Equal(payload, c.model) {
				t.Fatalf("model changed: %v %q", err, payload)
			}
			thumbReader, err := archive.Open("storage/displays/目录/页.png")
			if err != nil {
				t.Fatal(err)
			}
			thumb, err := png.Decode(thumbReader)
			if closeErr := thumbReader.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if err != nil {
				t.Fatal(err)
			}
			want := image.NewRGBA(image.Rect(0, 0, 256, 128))
			draw.CatmullRom.Scale(want, want.Bounds(), img, img.Bounds(), draw.Over, nil)
			if thumb.Bounds() != want.Bounds() {
				t.Fatalf("thumbnail bounds: %v != %v", thumb.Bounds(), want.Bounds())
			}
			for y := range 128 {
				for x := range 256 {
					if color.RGBAModel.Convert(thumb.At(x, y)) != color.RGBAModel.Convert(want.At(x, y)) {
						t.Fatalf("thumbnail changed at %d,%d", x, y)
					}
				}
			}
		})
	}
	for _, bad := range []struct {
		r    mgp.Result
		root string
	}{
		{mgp.Result{EditableHT: []byte(`{"v":"8","d":[1,]}`), PreviewPNG: preview.Bytes()}, "ok"},
		{mgp.Result{EditableHT: editable, PreviewPNG: preview.Bytes()[:40]}, "ok"},
		{*result, "../escape"},
	} {
		var out bytes.Buffer
		if err := mgp.WriteHTPackage(&out, &bad.r, bad.root, "page", mgp.ModeEditable); err == nil || out.Len() != 0 {
			t.Fatalf("invalid input exposed output: %v, %d bytes", err, out.Len())
		}
	}
}
