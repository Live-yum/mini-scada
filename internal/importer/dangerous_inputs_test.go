package importer

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const minimalHT = `{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"name":"背景","width":100,"height":100},"s":{"shape":"rect"}}]}`

// zipEntry lets tests craft hostile headers (symlinks, NUL names, duplicate
// Unicode names) that a normal writer API would not produce.
type zipEntry struct {
	name    string
	content []byte
	mode    os.FileMode
}

func zipWith(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		if entry.mode != 0 {
			header.SetMode(entry.mode)
		}
		w, err := z.CreateHeader(header)
		if err != nil {
			t.Fatalf("create %q: %v", entry.name, err)
		}
		if _, err = w.Write(entry.content); err != nil {
			t.Fatalf("write %q: %v", entry.name, err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDangerousZIPMatrix(t *testing.T) {
	zeroes := make([]byte, 1<<20) // compresses far beyond the 200:1 ratio limit
	tooMany := make([]zipEntry, 0, maxEntries+1)
	for i := 0; i <= maxEntries; i++ {
		tooMany = append(tooMany, zipEntry{name: "storage/displays/root/f" + strings.Repeat("x", 6) + ".json", content: []byte(minimalHT)})
	}
	cases := []struct {
		name    string
		entries []zipEntry
	}{
		{"traversal", []zipEntry{{name: "storage/displays/../../escape.json", content: []byte(minimalHT)}}},
		{"absolute", []zipEntry{{name: "/storage/displays/root/s.json", content: []byte(minimalHT)}}},
		{"backslash", []zipEntry{{name: "storage\\displays\\root\\s.json", content: []byte(minimalHT)}}},
		{"symlink", []zipEntry{
			{name: "storage/displays/root/s.json", content: []byte(minimalHT)},
			{name: "storage/displays/root/link.json", content: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
		}},
		{"nul name", []zipEntry{{name: "storage/displays/root/s\x00.json", content: []byte(minimalHT)}}},
		{"case duplicate", []zipEntry{
			{name: "storage/displays/root/S.json", content: []byte(minimalHT)},
			{name: "storage/displays/root/s.json", content: []byte(minimalHT)},
		}},
		{"unicode duplicate", []zipEntry{
			{name: "storage/displays/root/caf\u00e9.json", content: []byte(minimalHT)},
			{name: "storage/displays/root/cafe\u0301.json", content: []byte(minimalHT)},
		}},
		{"compression bomb", []zipEntry{
			{name: "storage/displays/root/s.json", content: []byte(minimalHT)},
			{name: "assets/blob.bin", content: zeroes},
		}},
		{"invalid png", []zipEntry{
			{name: "storage/displays/root/s.json", content: []byte(minimalHT)},
			{name: "storage/displays/root/s.png", content: []byte("not a png")},
		}},
		{"too many entries", tooMany},
	}
	for _, tc := range cases {
		if _, err := ReadZIP(zipWith(t, tc.entries), "editable"); err == nil {
			t.Fatalf("%s: hostile archive accepted", tc.name)
		}
	}
}

func TestZIPUnknownEntriesAreDiagnosticOnly(t *testing.T) {
	result, err := ReadZIP(zipWith(t, []zipEntry{
		{name: "storage/displays/root/s.json", content: []byte(minimalHT)},
		{name: "storage/displays/root/notes.txt", content: []byte("hello")},
		{name: "extras/plugin.exe", content: []byte("MZ")},
	}), "editable")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Screens) != 1 {
		t.Fatalf("screens = %d", len(result.Screens))
	}
	found := map[string]bool{}
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == "UNREGISTERED_ENTRY" && diagnostic.Severity == "warning" {
			for _, name := range []string{"notes.txt", "plugin.exe"} {
				if strings.Contains(diagnostic.Message, name) {
					found[name] = true
				}
			}
		}
	}
	if len(found) != 2 {
		t.Fatalf("unknown entries not reported: %+v", result.Diagnostics)
	}
}

func TestExternalAndScriptImageReferencesStayInert(t *testing.T) {
	for _, value := range []string{
		"https://attacker.invalid/payload.png",
		"http://127.0.0.1:1/x.png",
		"//attacker.invalid/x.png",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"data:text/html;base64,PHNjcmlwdD4=",
	} {
		raw, err := json.Marshal(map[string]any{"v": "1", "d": []any{map[string]any{
			"c": "ht.Node", "i": 1,
			"p": map[string]any{"image": value, "position": map[string]any{"x": 10, "y": 10}, "width": 20, "height": 20},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		result, err := ConvertHT(raw, 100, 100, "editable")
		if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		var scene struct {
			Assets  []any `json:"assets"`
			Objects []struct {
				Placeholder bool `json:"placeholder"`
			} `json:"objects"`
		}
		if err = json.Unmarshal(result.Scene, &scene); err != nil {
			t.Fatal(err)
		}
		if len(scene.Assets) != 0 {
			t.Fatalf("%q: an asset was fabricated", value)
		}
		for _, object := range scene.Objects {
			if !object.Placeholder && len(result.Diagnostics) == 0 {
				t.Fatalf("%q: image reference imported without diagnostic", value)
			}
		}
	}
}

func TestNonFiniteGeometryRejected(t *testing.T) {
	for _, raw := range []string{
		`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"position":{"x":1e999,"y":0},"width":1,"height":1}}]}`,
		`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"position":{"x":0,"y":0},"width":-1,"height":1}}]}`,
		`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"position":{"x":0,"y":0},"width":"wide","height":1}}]}`,
	} {
		if _, err := ConvertHT([]byte(raw), 100, 100, "editable"); err == nil {
			t.Fatalf("non-finite or invalid geometry accepted: %s", raw)
		}
	}
}
