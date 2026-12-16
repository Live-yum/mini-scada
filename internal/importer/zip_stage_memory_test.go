package importer

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestZIPStageScreenCapAndPublicRead(t *testing.T) {
	entries := make([]zipEntry, 0, maxZIPStageScreens+1)
	for i := maxZIPStageScreens; i >= 0; i-- {
		entries = append(entries, zipEntry{
			name: fmt.Sprintf("storage/displays/root/screen-%03d.json", i), content: []byte(minimalHT),
		})
	}
	raw := zipWith(t, entries)
	oversize, err := readZIPForStage(raw, "editable")
	if !errors.Is(err, errZIPTooManyScreens) || len(oversize.Screens) != 0 {
		t.Fatalf("oversize stage: count=%d err=%v", len(oversize.Screens), err)
	}
	got, err := ReadZIP(raw, "editable")
	if err != nil || len(got.Screens) != maxZIPStageScreens+1 {
		t.Fatalf("public read: count=%d err=%v", len(got.Screens), err)
	}
	for i, screen := range got.Screens {
		if want := fmt.Sprintf("storage/displays/root/screen-%03d.json", i); screen.Path != want {
			t.Fatalf("screen %d: %q != %q", i, screen.Path, want)
		}
	}

	router, db, _ := stagedTestRouter(t)
	rejected := stageUpload(t, router, "many.zip", raw)
	if rejected.Code != 400 || !strings.Contains(rejected.Body.String(), "每批画面数量必须在 1 至 100 之间") {
		t.Fatalf("oversize stage HTTP: %d %s", rejected.Code, rejected.Body)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM import_batches").Scan(&count); err != nil || count != 0 {
		t.Fatalf("rejected archive created a batch: count=%d err=%v", count, err)
	}
	exact := parseStage(t, stageUpload(t, router, "exact.zip", zipWith(t, entries[:maxZIPStageScreens])))
	if len(exact.Data.Screens) != maxZIPStageScreens {
		t.Fatalf("accepted batch has %d screens", len(exact.Data.Screens))
	}
}

func TestZIPStageValidatesAndKeepsPNGBehavior(t *testing.T) {
	png := fixturePNG(t)
	raw := zipWith(t, []zipEntry{
		{name: "storage/displays/root/z.JSON", content: []byte(`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"width":2,"height":2},"s":{"shape":"rect"}}]}`)},
		{name: "storage/displays/root/z.PNG", content: png},
		{name: "other/orphan.png", content: png},
		{name: "other/ignored.txt", content: []byte("not a screen")},
	})
	for _, mode := range []string{"editable", "appearance", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			got, err := readZIPForStage(raw, mode, 15, 10)
			if err != nil || len(got.Screens) != 1 {
				t.Fatalf("stage: count=%d err=%v", len(got.Screens), err)
			}
			var inferred, requestFallback, pngWarnings, ignored int
			for _, d := range got.Screens[0].Result.Diagnostics {
				switch d.Code {
				case "CANVAS_INFERRED_FROM_PNG":
					inferred++
				case "CANVAS_FROM_REQUEST":
					requestFallback++
				}
			}
			for _, d := range got.Diagnostics {
				switch d.Code {
				case "PNG_NOT_IMPORTED":
					pngWarnings++
				case "UNREGISTERED_ENTRY":
					ignored++
				}
			}
			if inferred != 1 || requestFallback != 0 || ignored != 1 {
				t.Fatalf("PNG must beat request size fallback: inferred=%d request=%d ignored=%d", inferred, requestFallback, ignored)
			}
			if mode == "editable" {
				if got.PNGData != nil || pngWarnings != 2 {
					t.Fatalf("editable PNGs: retained=%d warnings=%d", len(got.PNGData), pngWarnings)
				}
			} else {
				if len(got.PNGData) != 2 || !bytes.Equal(got.PNGData["storage/displays/root/z"], png) ||
					!bytes.Equal(got.PNGData["other/orphan"], png) || pngWarnings != 1 {
					t.Fatalf("%s PNGs: retained=%d warnings=%d", mode, len(got.PNGData), pngWarnings)
				}
			}
		})
	}
}

func TestZIPStageStillChecksCRCOfLaterScreen(t *testing.T) {
	var raw bytes.Buffer
	zw := zip.NewWriter(&raw)
	const laterPayload = `{"v":"1","d":[],"p":{"comment":"crc-regression-fixture"}}`
	for _, entry := range []struct{ name, data string }{
		{"storage/displays/a.json", minimalHT},
		{"storage/displays/b.json", "{}"},
		{"storage/displays/c.json", laterPayload},
	} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: entry.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(entry.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	offset := bytes.Index(raw.Bytes(), []byte("crc-regression-fixture"))
	if offset < 0 {
		t.Fatal("fixture not stored verbatim")
	}
	raw.Bytes()[offset] = 'C' // corrupt a stored byte without replacing the checksum
	result, err := readZIPForStage(raw.Bytes(), "editable")
	if !errors.Is(err, zip.ErrChecksum) || len(result.Screens) != 0 {
		t.Fatalf("later entry must be checked even after a conversion error: count=%d err=%v", len(result.Screens), err)
	}
}
