package assetsctl

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"mini-scada/internal/assets/lifecycle"
)

type fakeStore struct {
	mu         sync.Mutex
	assets     map[string]int64
	referenced map[string]bool
	refCalls   int
	refAfter   map[string]bool
}

func (f *fakeStore) Assets() (map[string]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.assets, nil
}

func (f *fakeStore) Referenced() (map[string]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refCalls++
	if f.refCalls > 1 && f.refAfter != nil {
		return f.refAfter, nil
	}
	return f.referenced, nil
}

// setReferenced simulates a concurrent commit registering an asset reference.
func (f *fakeStore) setReferenced(hash string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.referenced == nil {
		f.referenced = map[string]bool{}
	}
	f.referenced[hash] = true
}

func assetPath(t *testing.T, root, hash string) string {
	t.Helper()
	dir := filepath.Join(root, hash[:2])
	if e := os.MkdirAll(dir, 0o700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, hash)
	if e := os.WriteFile(path, []byte("image-bytes-"+hash[:8]), 0o600); e != nil {
		t.Fatal(e)
	}
	return path
}

func hashOf(char string) string { return strings.Repeat(char, 64) }

func TestAssetsctlKeepsReferencedAndYoung(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	referenced := hashOf("a")
	oldOrphan := hashOf("b")
	youngOrphan := hashOf("c")
	assetPath(t, root, referenced)
	old := assetPath(t, root, oldOrphan)
	assetPath(t, root, youngOrphan)
	oldTime := now.Add(-48 * time.Hour)
	if e := os.Chtimes(old, oldTime, oldTime); e != nil {
		t.Fatal(e)
	}
	st := &fakeStore{assets: map[string]int64{}, referenced: map[string]bool{referenced: true}}
	var out strings.Builder
	if e := run(st, root, 24*time.Hour, now, false, strings.NewReader(""), &out); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "候删除 1 个") {
		t.Fatalf("preview: %s", out.String())
	}
	// Dry run must not delete.
	if _, e := os.Stat(old); e != nil {
		t.Fatal("preview deleted a candidate")
	}
	out.Reset()
	if e := run(st, root, 24*time.Hour, now, true, strings.NewReader("DELETE ORPHANS 1\n"), &out); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(old); !os.IsNotExist(e) {
		t.Fatal("old orphan was not deleted")
	}
	if _, e := os.Stat(filepath.Join(root, referenced[:2], referenced)); e != nil {
		t.Fatal("referenced asset was deleted")
	}
	if !strings.Contains(out.String(), "已删除 1 个文件") {
		t.Fatalf("apply: %s", out.String())
	}
}

func TestAssetsctlWrongConfirmationDeletesNothing(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	orphan := hashOf("d")
	path := assetPath(t, root, orphan)
	old := now.Add(-48 * time.Hour)
	if e := os.Chtimes(path, old, old); e != nil {
		t.Fatal(e)
	}
	st := &fakeStore{assets: map[string]int64{}, referenced: map[string]bool{}}
	var out strings.Builder
	if e := run(st, root, 24*time.Hour, now, true, strings.NewReader("yes\n"), &out); e == nil {
		t.Fatal("wrong confirmation accepted")
	}
	if _, e := os.Stat(path); e != nil {
		t.Fatal("wrong confirmation still deleted the file")
	}
}

func TestAssetsctlRechecksReferencesBeforeDeleting(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	candidate := hashOf("e")
	path := assetPath(t, root, candidate)
	old := now.Add(-48 * time.Hour)
	if e := os.Chtimes(path, old, old); e != nil {
		t.Fatal(e)
	}
	// The first reference check sees nothing; a concurrent version commit adds
	// the hash before deletion. The second check must save the file.
	st := &fakeStore{assets: map[string]int64{}, referenced: map[string]bool{}, refAfter: map[string]bool{candidate: true}}
	var out strings.Builder
	if e := run(st, root, 24*time.Hour, now, true, strings.NewReader("DELETE ORPHANS 1\n"), &out); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(path); e != nil {
		t.Fatal("asset referenced between preview and delete was removed")
	}
	if !strings.Contains(out.String(), "跳过已变为引用的资源") {
		t.Fatalf("apply: %s", out.String())
	}
}

func TestAssetsctlReportsMissingReferencedAndOddEntries(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	missing := hashOf("f")
	referenced := hashOf("1")
	assetPath(t, root, referenced)
	if e := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o600); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(filepath.Join(root, "zz"), 0o700); e != nil {
		t.Fatal(e)
	}
	st := &fakeStore{assets: map[string]int64{}, referenced: map[string]bool{referenced: true, missing: true}}
	var out strings.Builder
	if e := run(st, root, 24*time.Hour, now, false, strings.NewReader(""), &out); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "被引用资源文件缺失") || !strings.Contains(out.String(), missing[:8]) {
		t.Fatalf("missing reference not reported: %s", out.String())
	}
	if !strings.Contains(out.String(), "notes.txt") {
		t.Fatalf("odd entry not reported: %s", out.String())
	}
}

func TestAssetsctlRejectsUnsafeRoot(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if e := os.Symlink(t.TempDir(), link); e != nil {
		t.Skip("symlink unavailable")
	}
	st := &fakeStore{assets: map[string]int64{}, referenced: map[string]bool{}}
	if e := run(st, link, time.Hour, time.Now(), false, strings.NewReader(""), os.Stdout); e == nil {
		t.Fatal("symlink asset root accepted")
	}
}

// TestAssetsctlWaitsForLifecycleLock proves the manual tool takes the same
// cross-process asset lifecycle lock as the online GC and reference writers: a
// reference committed while the tool waits for the lock is honoured, and the
// file is not deleted.
func TestAssetsctlWaitsForLifecycleLock(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	candidate := hashOf("2")
	path := assetPath(t, root, candidate)
	old := now.Add(-48 * time.Hour)
	if e := os.Chtimes(path, old, old); e != nil {
		t.Fatal(e)
	}
	// A writer (another goroutine or, in production, another process) holds the
	// lifecycle lock while it verifies the file and commits its reference.
	held, e := lifecycle.Acquire(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	st := &fakeStore{assets: map[string]int64{}, referenced: map[string]bool{}}
	var out strings.Builder
	done := make(chan error, 1)
	go func() {
		done <- run(st, root, 24*time.Hour, now, true, strings.NewReader("DELETE ORPHANS 1\n"), &out)
	}()
	select {
	case e = <-done:
		_ = held.Release()
		t.Fatalf("assetsctl did not wait for the lifecycle lock: %v", e)
	case <-time.After(300 * time.Millisecond):
	}
	// The writer commits its reference before releasing the lock.
	st.setReferenced(candidate)
	if e = held.Release(); e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatalf("apply: %v", e)
	}
	if _, e = os.Stat(path); e != nil {
		t.Fatal("referenced asset was deleted while the writer held the lock")
	}
	if !strings.Contains(out.String(), "跳过已变为引用的资源") {
		t.Fatalf("apply output: %s", out.String())
	}
	// The tool must not leak the lock.
	lock, e := lifecycle.Acquire(context.Background(), root)
	if e != nil {
		t.Fatalf("assetsctl leaked the lifecycle lock: %v", e)
	}
	_ = lock.Release()
}

// TestAssetsctlRefusesToDeleteWhileLockHeld proves fail-closed behaviour: when
// the lifecycle lock cannot be taken within the bound, -apply deletes nothing.
func TestAssetsctlRefusesToDeleteWhileLockHeld(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	orphan := hashOf("3")
	path := assetPath(t, root, orphan)
	old := now.Add(-48 * time.Hour)
	if e := os.Chtimes(path, old, old); e != nil {
		t.Fatal(e)
	}
	held, e := lifecycle.Acquire(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = held.Release() }()
	previous := assetLifecycleLockWait
	assetLifecycleLockWait = 200 * time.Millisecond
	defer func() { assetLifecycleLockWait = previous }()
	st := &fakeStore{assets: map[string]int64{}, referenced: map[string]bool{}}
	var out strings.Builder
	e = run(st, root, 24*time.Hour, now, true, strings.NewReader("DELETE ORPHANS 1\n"), &out)
	if e == nil {
		t.Fatal("apply succeeded while the lifecycle lock was held")
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal("file was deleted without the lifecycle lock")
	}
}

// TestAssetsctlSQLiteApplyWithLifecycleLock exercises the real read-only SQLite
// store (not the fake) together with the shared lifecycle lock: a referenced
// asset is kept, an old orphan is removed, and the lock is released afterwards.
func TestAssetsctlSQLiteApplyWithLifecycleLock(t *testing.T) {
	dir := t.TempDir()
	db, e := sql.Open("sqlite", filepath.Join(dir, "config.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	migrations, e := os.ReadFile("../../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(migrations), "\uFEFF")); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	orphan := hashOf("4")
	referenced := hashOf("5")
	root := filepath.Join(dir, "assets")
	orphanPath := assetPath(t, root, orphan)
	referencedPath := assetPath(t, root, referenced)
	for _, path := range []string{orphanPath, referencedPath} {
		if e = os.Chtimes(path, old, old); e != nil {
			t.Fatal(e)
		}
	}
	for _, hash := range []string{orphan, referenced} {
		if _, e = db.Exec(`INSERT INTO assets(sha256,mime,size_bytes,storage_key,created_ms) VALUES(?,'image/png',10,?,?)`, hash, hash, old.UnixMilli()); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('s1','s','s','s','editable',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES('v1','s1',1,'{}','x',0,'')`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO version_assets(version_id,asset_hash,kind) VALUES('v1',?,'image')`, referenced); e != nil {
		t.Fatal(e)
	}
	st := sqliteStore{db: db, dataDir: dir}
	var out strings.Builder
	if e = run(st, root, 24*time.Hour, now, true, strings.NewReader("DELETE ORPHANS 1\n"), &out); e != nil {
		t.Fatalf("apply: %v", e)
	}
	if _, e = os.Stat(orphanPath); !os.IsNotExist(e) {
		t.Fatal("old orphan was not deleted")
	}
	if _, e = os.Stat(referencedPath); e != nil {
		t.Fatal("referenced asset was deleted")
	}
	if !strings.Contains(out.String(), "已删除 1 个文件") {
		t.Fatalf("apply output: %s", out.String())
	}
	// The lifecycle lock is shared with the online GC and must be free again.
	lock, e := lifecycle.Acquire(context.Background(), root)
	if e != nil {
		t.Fatalf("assetsctl leaked the lifecycle lock: %v", e)
	}
	_ = lock.Release()
}
