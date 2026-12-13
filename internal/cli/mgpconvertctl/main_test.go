package mgpconvertctl

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func testFiles() map[string][]byte {
	files := map[string][]byte{
		"editable.ht.json": []byte("{\"v\":\"1\",\"d\":[]}"),
		"preview.png":      []byte{0x89, 'P', 'N', 'G'},
		"candidates.json":  []byte("{\"points\":[],\"issues\":[]}"),
		"diagnostics.json": []byte("{\"items\":[]}"),
	}
	manifest := map[string]any{"schemaVersion": 1, "sourceSha256": "00", "converterVersion": "test", "width": 2, "height": 2, "parsed": 0, "expected": 0, "status": "partial"}
	entries := []map[string]any{}
	for name, data := range files {
		sum := sha256.Sum256(data)
		mime := "application/json"
		if name == "preview.png" {
			mime = "image/png"
		}
		entries = append(entries, map[string]any{"name": name, "sha256": hex.EncodeToString(sum[:]), "mime": mime, "size": len(data)})
	}
	manifest["files"] = entries
	raw, _ := json.Marshal(manifest)
	files["manifest.json"] = raw
	return files
}

func TestCommitOutputCreatesNewDirectory(t *testing.T) {
	target := filepath.Join(t.TempDir(), "out")
	if _, err := commitOutput(target, testFiles(), false); err != nil {
		t.Fatalf("commitOutput: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "preview.png")); err != nil {
		t.Fatal(err)
	}
}

func TestCommitOutputRefusesExistingWithoutForce(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "out")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	original := []byte("keep-me")
	if err := os.WriteFile(filepath.Join(target, "preview.png"), original, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := commitOutput(target, testFiles(), false); err == nil {
		t.Fatal("已存在目录且未指定 --force 时应拒绝")
	}
	got, err := os.ReadFile(filepath.Join(target, "preview.png"))
	if err != nil || string(got) != string(original) {
		t.Fatalf("已有文件被修改: %q %v", got, err)
	}
}

func TestCommitOutputForceOverwritesOnlyKnownFiles(t *testing.T) {
	target := filepath.Join(t.TempDir(), "out")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "preview.png"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "unrelated.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	overwritten, err := commitOutput(target, testFiles(), true)
	if err != nil {
		t.Fatalf("commitOutput force: %v", err)
	}
	if len(overwritten) != 1 || overwritten[0] != "preview.png" {
		t.Fatalf("overwritten = %v", overwritten)
	}
	keep, _ := os.ReadFile(filepath.Join(target, "unrelated.txt"))
	if string(keep) != "keep" {
		t.Fatal("无关文件被修改")
	}
}
