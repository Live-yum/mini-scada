package mgphtctl

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"mini-scada/internal/importer"
)

func TestRunFixtureAndReimport(t *testing.T) {
	source := filepath.Join("..", "..", "mgp", "testdata", "fixtures", "fixture_rect.mgp")
	for _, mode := range []string{"editable", "appearance"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			output := filepath.Join(dir, "page.zip")
			args := []string{"-input", source, "-output", output, "-root", "测试目录", "-name", "测试画面", "-mode", mode}
			var stdout, stderr bytes.Buffer
			if rc := runArgs(args, &stdout, &stderr); rc != 0 {
				t.Fatalf("exit %d: %s", rc, stderr.String())
			}
			if !json.Valid(bytes.TrimSpace(stdout.Bytes())) {
				t.Fatal("missing JSON diagnostics")
			}
			first, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			archive, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
			if err != nil || len(archive.File) != 2 {
				t.Fatalf("ZIP: %+v %v", archive, err)
			}
			model, err := fs.ReadFile(archive, "storage/displays/测试目录/测试画面.json")
			if err != nil || !json.Valid(model) {
				t.Fatalf("bad model: %v", err)
			}
			thumb, err := fs.ReadFile(archive, "storage/displays/测试目录/测试画面.png")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(thumb))
			if err != nil || cfg.Width > 256 || cfg.Height > 256 {
				t.Fatalf("thumbnail: %+v %v", cfg, err)
			}
			imported, err := importer.ReadZIP(first, mode)
			if err != nil || len(imported.Screens) != 1 {
				t.Fatalf("stage reader: %+v %v", imported, err)
			}
			if rc := runArgs(args, io.Discard, io.Discard); rc != 1 {
				t.Fatalf("existing output exit=%d", rc)
			}
			last, err := os.ReadFile(output)
			if err != nil || !bytes.Equal(last, first) {
				t.Fatalf("existing output changed: %v", err)
			}
			names, err := os.ReadDir(dir)
			if err != nil || len(names) != 1 || names[0].Name() != "page.zip" {
				t.Fatalf("temporary file leaked: %+v %v", names, err)
			}
		})
	}
	if rc := runArgs([]string{"-h"}, io.Discard, io.Discard); rc != 0 {
		t.Fatalf("help exit=%d", rc)
	}
	if rc := runArgs([]string{"--unrecognized"}, io.Discard, io.Discard); rc != 2 {
		t.Fatalf("bad flag exit=%d", rc)
	}
}

func TestWriteHTArchiveFailureAndCompetingDestination(t *testing.T) {
	for _, compete := range []bool{false, true} {
		t.Run(fmt.Sprint(compete), func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "page.zip")
			failure := errors.New("intentional writer failure")
			err := writeHTArchive(target, func(w io.Writer) error {
				if _, err := io.WriteString(w, "partial archive"); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("output was published during writer callback: %v", err)
				}
				if !compete {
					return failure
				}
				return os.WriteFile(target, []byte("another writer"), 0600)
			})
			if err == nil || !compete && !errors.Is(err, failure) {
				t.Fatalf("wrong error: %v", err)
			}
			names, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !compete && len(names) != 0 {
				t.Fatalf("partial files escaped: %v", names)
			}
			if compete {
				data, err := os.ReadFile(target)
				if len(names) != 1 || err != nil || string(data) != "another writer" {
					t.Fatalf("competing output harmed: %q %v", data, err)
				}
			}
		})
	}
}
