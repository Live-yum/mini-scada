package importctl

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeStore map[string]fileRow

func (f fakeStore) Files() (map[string]fileRow, error) { return f, nil }

func setupFiles(t *testing.T) (string, fakeStore) {
	t.Helper()
	root := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now().Add(-time.Hour)
	ids := map[string]string{
		"cancelled": strings.Repeat("a", 32),
		"committed": strings.Repeat("b", 32),
		"staged":    strings.Repeat("c", 32),
		"failed":    strings.Repeat("d", 32),
		"recent":    strings.Repeat("e", 32),
		"orphan":    strings.Repeat("f", 32),
		"missing":   strings.Repeat("1", 32),
	}
	store := fakeStore{}
	write := func(name, content string, mod time.Time) {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write(ids["cancelled"], "cancelled-old", old)
	write(ids["committed"], "committed-old", old)
	write(ids["staged"], "staged-old", old)
	write(ids["failed"], "failed-old", old)
	write(ids["recent"], "recent", recent)
	write(ids["orphan"], "orphan-old", old)
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for key, status := range map[string]string{"cancelled": "cancelled", "committed": "committed", "staged": "staged", "failed": "failed", "recent": "committed"} {
		file := ids[key]
		info, err := os.Stat(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		store[file] = fileRow{size: info.Size(), storage: "originals/" + file, status: status, updatedMS: info.ModTime().UnixMilli()}
	}
	store[ids["missing"]] = fileRow{size: 10, storage: "originals/" + ids["missing"], status: "committed", updatedMS: old.UnixMilli()}
	return root, store
}

func TestImportCTLDryRunAndApply(t *testing.T) {
	root, store := setupFiles(t)
	var out bytes.Buffer
	if err := run(store, root, 24*time.Hour, time.Now(), false, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "候删除 3 个") {
		t.Fatalf("candidate count: %s", text)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 7 {
		t.Fatalf("dry-run removed files: %d", len(entries))
	}
	wrong := bytes.Buffer{}
	if err := run(store, root, 24*time.Hour, time.Now(), true, strings.NewReader("DELETE ORIGINALS 2\n"), &wrong); err == nil {
		t.Fatal("wrong confirmation accepted")
	}
	entries, _ = os.ReadDir(root)
	if len(entries) != 7 {
		t.Fatal("wrong confirmation deleted files")
	}
	applied := bytes.Buffer{}
	if err := run(store, root, 24*time.Hour, time.Now(), true, strings.NewReader("DELETE ORIGINALS 3\n"), &applied); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(applied.String(), "已删除 3 个") {
		t.Fatalf("delete count: %s", applied.String())
	}
	left, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, entry := range left {
		names[entry.Name()] = true
	}
	if !names[strings.Repeat("c", 32)] || !names[strings.Repeat("d", 32)] {
		t.Fatalf("staged/failed removed: %v", names)
	}
	if names[strings.Repeat("a", 32)] || names[strings.Repeat("b", 32)] || names[strings.Repeat("f", 32)] {
		t.Fatalf("terminal/orphan not removed: %v", names)
	}
	if !names["notes.txt"] {
		t.Fatal("unexpected entry removed")
	}
}

func TestImportCTLRejectsInvalidGrace(t *testing.T) {
	root, store := setupFiles(t)
	if err := run(store, root, -time.Hour, time.Now(), false, strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Fatal("negative grace accepted")
	}
	if err := run(store, root, 0, time.Now(), false, strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatalf("zero grace should be accepted: %v", err)
	}
}

var _ = errors.Is
