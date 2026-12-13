package staging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// chdirTemp moves the process into a fresh temporary directory for tests that
// exercise the default "data" data directory, and restores the old working
// directory when the test ends. Tests in this package run sequentially.
func chdirTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(old); err != nil {
			t.Fatalf("restore working directory: %v", err)
		}
	})
	return dir
}

func TestRootCreatesStagingLayout(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	root, err := Root(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dataDir, "staging", "imports")
	if root != want {
		t.Fatalf("root = %q, want %q", root, want)
	}
	for _, p := range []string{dataDir, filepath.Join(dataDir, "staging"), root} {
		info, statErr := os.Lstat(p)
		if statErr != nil || !info.IsDir() {
			t.Fatalf("%s is not a directory: %v", p, statErr)
		}
	}
	// A second call is idempotent and returns the same root.
	again, err := Root(dataDir)
	if err != nil || again != root {
		t.Fatalf("second Root = %q, %v; want %q", again, err, root)
	}
}

func TestRootDefaultsToDataDirectory(t *testing.T) {
	dir := chdirTemp(t)
	root, err := Root("")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("data", "staging", "imports"); root != want {
		t.Fatalf("root = %q, want %q", root, want)
	}
	if _, statErr := os.Lstat(filepath.Join(dir, "data", "staging", "imports")); statErr != nil {
		t.Fatalf("default staging root missing: %v", statErr)
	}
}

func TestRootRejectsNonDirectoryComponents(t *testing.T) {
	t.Run("dataDir is a file", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		if err := os.WriteFile(dataDir, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Root(dataDir); err == nil {
			t.Fatal("Root accepted a dataDir that is a regular file")
		}
	})
	t.Run("staging is a file", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "staging"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Root(dataDir)
		if err == nil || err.Error() != "invalid staging directory" {
			t.Fatalf("Root error = %v, want invalid staging directory", err)
		}
	})
	t.Run("imports is a file", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(filepath.Join(dataDir, "staging"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "staging", "imports"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Root(dataDir); err == nil {
			t.Fatal("Root accepted a staging root that is a regular file")
		}
	})
}

func TestRootRejectsSymlinkedDirectory(t *testing.T) {
	target := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dataDir, "staging")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Root(dataDir); err == nil {
		t.Fatal("Root followed a symlinked staging directory")
	}
}

func TestPathValidation(t *testing.T) {
	root := t.TempDir()
	batch := strings.Repeat("a", 32)
	screen := strings.Repeat("0", 32)
	got, err := Path(root, batch, screen)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, batch+"-"+screen+".json"); got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
	bad := []string{
		"",
		strings.Repeat("A", 32),
		strings.Repeat("a", 31),
		strings.Repeat("a", 33),
		strings.Repeat("a", 31) + "g",
		strings.Repeat("a", 32) + "/x",
		"../" + strings.Repeat("a", 32),
		strings.Repeat("a", 32) + "\\x",
		" " + strings.Repeat("a", 31),
	}
	for _, id := range bad {
		if _, err := Path(root, id, screen); err == nil {
			t.Fatalf("accepted batch ID %q", id)
		}
		if _, err := Path(root, batch, id); err == nil {
			t.Fatalf("accepted screen ID %q", id)
		}
	}
}

func TestValidID(t *testing.T) {
	if !ValidID(strings.Repeat("0123456789abcdef", 2)) {
		t.Fatal("ValidID rejected a 32 character lowercase hex ID")
	}
	for _, id := range []string{"", strings.Repeat("a", 31), strings.Repeat("a", 33), strings.Repeat("A", 32), strings.Repeat("g", 32)} {
		if ValidID(id) {
			t.Fatalf("ValidID accepted %q", id)
		}
	}
}

func TestAssetRoot(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if got, want := AssetRoot(dataDir), filepath.Join(dataDir, "assets"); got != want {
		t.Fatalf("AssetRoot = %q, want %q", got, want)
	}
	if got, want := AssetRoot(""), filepath.Join("data", "assets"); got != want {
		t.Fatalf("AssetRoot default = %q, want %q", got, want)
	}
}

func TestOriginalRoot(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	root, err := OriginalRoot(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dataDir, "import-originals")
	if root != want {
		t.Fatalf("original root = %q, want %q", root, want)
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		t.Fatalf("original root is not a directory: %v", err)
	}
	if again, err := OriginalRoot(dataDir); err != nil || again != root {
		t.Fatalf("second OriginalRoot = %q, %v; want %q", again, err, root)
	}
}

func TestOriginalRootRejectsFile(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "import-originals"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OriginalRoot(dataDir); err == nil {
		t.Fatal("OriginalRoot accepted a regular file")
	}
}

func TestOriginalRootRejectsSymlink(t *testing.T) {
	target := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dataDir, "import-originals")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := OriginalRoot(dataDir); err == nil {
		t.Fatal("OriginalRoot followed a symlinked directory")
	}
}
