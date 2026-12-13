package importer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"mini-scada/internal/assets"
	"mini-scada/internal/storage/staging"
)

func TestInlineStorageScanningStopsAtEntryLimit(t *testing.T) {
	root := quotaTestDir(t)
	for i := 0; i < 6; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%d", i)), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var counts []int
	used, err := assetStorageBytesWithReader(root, 100, 3, func(dir *os.File, count int) ([]os.DirEntry, error) {
		counts = append(counts, count)
		return dir.ReadDir(count)
	})
	if err == nil || used != 2 || len(counts) != 1 || counts[0] != 3 {
		t.Fatalf("entry limit: used=%d counts=%v err=%v", used, counts, err)
	}
}

func quotaTestDir(t *testing.T) string {
	t.Helper()
	// Retained because this environment forbids removing test directories.
	dir, err := os.MkdirTemp("", "miniscada-inline-quota-")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInlineStorageAccountingAndFailures(t *testing.T) {
	root := filepath.Join(quotaTestDir(t), "assets")
	if n, err := assetStorageBytes(root, 10); err != nil || n != 0 {
		t.Fatalf("missing root: %d %v", n, err)
	}
	if err := os.MkdirAll(filepath.Join(root, "ab"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ab", "file"), []byte("12345"), 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := assetStorageBytes(root, 5); err != nil || n != 5 {
		t.Fatalf("usage: %d %v", n, err)
	}
	if _, err := assetStorageBytes(root, 4); !errors.Is(err, errInlineStorageQuota) {
		t.Fatalf("quota: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "ab", "deep"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ab", "deep", "bad"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := assetStorageBytes(root, 100); err == nil {
		t.Fatal("deep entry accepted")
	}
}

func TestInlineStorageRejectsInvalidRootAndLinks(t *testing.T) {
	root := quotaTestDir(t)
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := assetStorageBytes(file, 100); err == nil {
		t.Fatal("file accepted as root")
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := assetStorageBytes(root, 100); err == nil {
		t.Fatal("link accepted")
	}
}

func TestInlineStorageBudgetDebitsUniqueWrites(t *testing.T) {
	root := quotaTestDir(t)
	if err := os.WriteFile(filepath.Join(root, "existing"), []byte("123"), 0600); err != nil {
		t.Fatal(err)
	}
	data := inlineTestImage(t, "png")
	other := inlineTestImage(t, "jpeg")
	budget := newInlineImageBudget(root)
	budget.storageLimit = int64(3 + len(data) + len(other) - 1)
	stores := 0
	budget.store = func(_ string, data []byte) (assets.Image, error) { stores++; return assets.ValidateImage(data) }
	if _, err := budget.accept(data, "image/png", map[string]bool{}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := budget.accept(data, "image/png", map[string]bool{}, 0); err != nil || stores != 1 {
		t.Fatalf("dedup: %d %v", stores, err)
	}
	if _, err := budget.accept(other, "image/jpeg", map[string]bool{}, 0); !errors.Is(err, errInlineStorageQuota) || stores != 1 {
		t.Fatalf("remaining quota: %d %v", stores, err)
	}
}

func TestInlineStageFullBatchLimitDoesNotStoreImages(t *testing.T) {
	router, _, dir := inlineStageRouter(t)
	for i := 0; i < 10; i++ {
		if got := stageUpload(t, router, "empty.json", []byte(`{"v":"1","d":[]}`)); got.Code != 200 {
			t.Fatalf("stage %d: %d %s", i, got.Code, got.Body)
		}
	}
	if got := stageUpload(t, router, "image.json", inlineHT(t, 200)); got.Code != 429 {
		t.Fatalf("full batch: %d %s", got.Code, got.Body)
	}
	if _, err := os.Lstat(staging.AssetRoot(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("image storage was touched: %v", err)
	}
}
