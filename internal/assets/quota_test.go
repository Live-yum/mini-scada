package assets

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func quotaPNG(t *testing.T, seed uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: seed, G: 1, B: 1, A: 255})
	img.Set(1, 0, color.RGBA{R: 2, G: seed, B: 1, A: 255})
	img.Set(0, 1, color.RGBA{R: 3, G: 2, B: seed, A: 255})
	img.Set(1, 1, color.RGBA{R: 4, G: 4, B: 4, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStoreImageWithQuota(t *testing.T) {
	root := t.TempDir()
	data := quotaPNG(t, 10)
	meta, err := StoreImageWithQuota(root, data, int64(len(data))+1000)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Size != int64(len(data)) {
		t.Fatalf("stored size %d", meta.Size)
	}
	if _, err = StoreImageWithQuota(root, data, int64(len(data))-1); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("oversized single image: %v", err)
	}
	// The first image already occupies the directory; a second different image
	// must be rejected once the remaining quota is smaller than its size.
	second := quotaPNG(t, 20)
	if _, err = StoreImageWithQuota(root, second, int64(len(data))+int64(len(second))-1); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("directory quota: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, assetLockName)); !os.IsNotExist(err) {
		t.Fatalf("lock file left behind: %v", err)
	}
	if _, err = StoreImageWithQuota(root, data, 0); err == nil {
		t.Fatal("zero quota accepted")
	}
}

func TestStoreImageWithQuotaConcurrentWriters(t *testing.T) {
	root := t.TempDir()
	first := quotaPNG(t, 30)
	second := quotaPNG(t, 40)
	quota := int64(len(first)) + 50
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, data := range [][]byte{first, second} {
		wg.Add(1)
		go func(payload []byte) {
			defer wg.Done()
			_, err := StoreImageWithQuota(root, payload, quota)
			results <- err
		}(data)
	}
	wg.Wait()
	close(results)
	success, exceeded := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrQuotaExceeded):
			exceeded++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if success != 1 || exceeded != 1 {
		t.Fatalf("success=%d exceeded=%d", success, exceeded)
	}
}

func TestAssetLockStaleAndBusy(t *testing.T) {
	root := t.TempDir()
	lockPath := filepath.Join(root, assetLockName)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, []byte("holder"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := acquireAssetLock(lockPath, 100*time.Millisecond, time.Minute); !errors.Is(err, ErrAssetLockBusy) {
		t.Fatalf("fresh lock: %v", err)
	}
	old := time.Now().Add(-3 * time.Minute)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}
	release, err := acquireAssetLock(lockPath, 500*time.Millisecond, time.Minute)
	if err != nil {
		t.Fatalf("stale lock: %v", err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("lock not acquired: %v", err)
	}
	release()
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("lock not released: %v", err)
	}
}

func TestDirectoryUsageIgnoresDotFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "visible"), bytes.Repeat([]byte("x"), 10), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".write.lock"), bytes.Repeat([]byte("y"), 20), 0600); err != nil {
		t.Fatal(err)
	}
	used, err := directoryUsage(root)
	if err != nil {
		t.Fatal(err)
	}
	if used != 10 {
		t.Fatalf("usage included dot files: %d", used)
	}
}
