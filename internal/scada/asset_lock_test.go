package scada

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"mini-scada/internal/assets"
	"mini-scada/internal/assets/lifecycle"
)

// lockTestScreen creates a screen plus a stored image so the interleaving tests
// can reference a real asset file.
func lockTestScreen(t *testing.T, name, slug string) (Service, *sql.DB, Screen, assets.Image) {
	t.Helper()
	service, db := lifecycleService(t)
	screen := mustScreen(t, service, name, slug)
	_, meta := reviewPublishPNG(t, service.AssetRoot)
	return service, db, screen, meta
}

func acquireTestLifecycleLock(t *testing.T, root string) *lifecycle.Lock {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	lock, err := lifecycle.Acquire(ctx, root)
	if err != nil {
		t.Fatalf("acquire lifecycle lock: %v", err)
	}
	return lock
}

func waitForVersionCount(t *testing.T, db *sql.DB, screenID string, want int) {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM screen_versions WHERE screen_id=?`, screenID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("screen_versions=%d want %d", count, want)
	}
}

func waitForDraft(t *testing.T, db *sql.DB, screenID, want string, wantVersion int) {
	t.Helper()
	var draft sql.NullString
	var version int
	if err := db.QueryRow(`SELECT draft_version_id,version FROM screens WHERE id=?`, screenID).Scan(&draft, &version); err != nil {
		t.Fatal(err)
	}
	if draft.String != want || version != wantVersion {
		t.Fatalf("draft=%q version=%d want draft=%q version=%d", draft.String, version, want, wantVersion)
	}
}

// Controlled interleaving: the online GC holds the lifecycle lock after its
// final reference check, then deletes the file before a save can register a
// reference. The save must wait for the lock and re-verify the file inside it,
// so it fails without leaving a version or a version_assets row behind.
func TestSaveDraftRejectsFileDeletedInGarbageCollectorWindow(t *testing.T) {
	service, db, screen, meta := lockTestScreen(t, "锁窗口保存", "lock-save-delete")
	lock := acquireTestLifecycleLock(t, service.AssetRoot)
	result := make(chan error, 1)
	go func() {
		_, err := service.SaveDraft(screen.ID, 1, reviewPublishScene(meta.Hash))
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("save did not wait for the lifecycle lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := os.Remove(reviewAssetPath(service.AssetRoot, meta)); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("save registered a reference after the GC deleted the file")
		}
		if !strings.Contains(err.Error(), "asset unavailable") {
			t.Fatalf("unexpected save error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("save did not resume after the lifecycle lock was released")
	}
	waitForVersionCount(t, db, screen.ID, 0)
	waitForDraft(t, db, screen.ID, "", 1)
}

// Same window, but the GC candidate file is tampered with instead of deleted.
func TestSaveDraftRejectsFileTamperedInGarbageCollectorWindow(t *testing.T) {
	service, db, screen, meta := lockTestScreen(t, "锁窗口篡改", "lock-save-tamper")
	lock := acquireTestLifecycleLock(t, service.AssetRoot)
	result := make(chan error, 1)
	go func() {
		_, err := service.SaveDraft(screen.ID, 1, reviewPublishScene(meta.Hash))
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("save did not wait for the lifecycle lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	path := reviewAssetPath(service.AssetRoot, meta)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-8] ^= 0xff
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "asset unavailable") {
			t.Fatalf("save accepted a tampered file: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("save did not resume after the lifecycle lock was released")
	}
	waitForVersionCount(t, db, screen.ID, 0)
}

// A save that waits for the lock and then finds an intact file succeeds, and
// the committed reference points at a readable file with the right digest.
func TestSaveDraftSucceedsAfterLockReleaseAndReferenceIsReadable(t *testing.T) {
	service, db, screen, meta := lockTestScreen(t, "锁正常保存", "lock-save-ok")
	lock := acquireTestLifecycleLock(t, service.AssetRoot)
	result := make(chan struct {
		id  string
		err error
	}, 1)
	go func() {
		id, err := service.SaveDraft(screen.ID, 1, reviewPublishScene(meta.Hash))
		result <- struct {
			id  string
			err error
		}{id, err}
	}()
	time.Sleep(100 * time.Millisecond)
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	var saved struct {
		id  string
		err error
	}
	select {
	case saved = <-result:
	case <-time.After(10 * time.Second):
		t.Fatal("save did not resume after the lifecycle lock was released")
	}
	if saved.err != nil {
		t.Fatalf("save after lock release: %v", saved.err)
	}
	var hash string
	if err := db.QueryRow(`SELECT asset_hash FROM version_assets WHERE version_id=? AND kind='image'`, saved.id).Scan(&hash); err != nil || hash != meta.Hash {
		t.Fatalf("registered reference: %q %v", hash, err)
	}
	if _, reloaded, err := assets.LoadImage(service.AssetRoot, hash); err != nil || reloaded.Hash != meta.Hash {
		t.Fatalf("registered reference is not readable: %v", err)
	}
}

// The save path also re-verifies preview images inside the lock.
func TestSaveDraftWithPreviewsRejectsTamperedPreviewInLockWindow(t *testing.T) {
	service, db := lifecycleService(t)
	screen := mustScreen(t, service, "预览锁窗口", "lock-preview")
	_, preview := reviewPublishPNG(t, service.AssetRoot)
	lock := acquireTestLifecycleLock(t, service.AssetRoot)
	result := make(chan error, 1)
	go func() {
		_, err := service.SaveDraftWithPreviews(screen.ID, 1, []byte(minimalScene), []assets.Image{preview})
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("save did not wait for the lifecycle lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	path := reviewAssetPath(service.AssetRoot, preview)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-8] ^= 0xff
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "preview unavailable") {
			t.Fatalf("preview was not re-verified inside the lock: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("save did not resume after the lifecycle lock was released")
	}
	waitForVersionCount(t, db, screen.ID, 0)
}

// DuplicateScreen must verify the source draft's files under the same lock.
func TestDuplicateScreenRejectsSourceFileDeletedInLockWindow(t *testing.T) {
	service, db := lifecycleService(t)
	source := mustScreen(t, service, "复制源", "lock-dup-source")
	_, meta := reviewPublishPNG(t, service.AssetRoot)
	if _, err := service.SaveDraft(source.ID, 1, reviewPublishScene(meta.Hash)); err != nil {
		t.Fatal(err)
	}
	lock := acquireTestLifecycleLock(t, service.AssetRoot)
	result := make(chan error, 1)
	go func() {
		_, err := service.DuplicateScreen(source.ID, "副本", "lock-dup-copy", nil)
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("duplicate did not wait for the lifecycle lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := os.Remove(reviewAssetPath(service.AssetRoot, meta)); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("duplicate copied a reference whose file was deleted")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("duplicate did not resume after the lifecycle lock was released")
	}
	var copies int
	if err := db.QueryRow(`SELECT count(*) FROM screens WHERE name_norm='副本'`).Scan(&copies); err != nil || copies != 0 {
		t.Fatalf("failed duplicate left a screen behind: %d %v", copies, err)
	}
}

// RestoreDraft verifies the historical version's files under the same lock.
func TestRestoreDraftRejectsSourceFileDeletedInLockWindow(t *testing.T) {
	service, db := lifecycleService(t)
	screen := mustScreen(t, service, "恢复画面", "lock-restore")
	_, meta := reviewPublishPNG(t, service.AssetRoot)
	versionID, err := service.SaveDraft(screen.ID, 1, reviewPublishScene(meta.Hash))
	if err != nil {
		t.Fatal(err)
	}
	lock := acquireTestLifecycleLock(t, service.AssetRoot)
	result := make(chan error, 1)
	go func() {
		_, err := service.RestoreDraft(context.Background(), screen.ID, versionID, 2)
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("restore did not wait for the lifecycle lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err = os.Remove(reviewAssetPath(service.AssetRoot, meta)); err != nil {
		t.Fatal(err)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("restore copied a reference whose file was deleted")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("restore did not resume after the lifecycle lock was released")
	}
	waitForVersionCount(t, db, screen.ID, 1)
	waitForDraft(t, db, screen.ID, versionID, 2)
}
