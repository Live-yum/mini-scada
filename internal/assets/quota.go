package assets

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultScreenQuota bounds the screen asset directory. Importer staging keeps its
// own bounded area; this quota covers the write path that publishes screen assets.
const DefaultScreenQuota int64 = 1 << 30

var ErrQuotaExceeded = errors.New("asset directory quota exceeded")
var ErrAssetLockBusy = errors.New("asset write lock busy")

const assetLockName = ".write.lock"

// StoreImageWithQuota serializes writers with a cross-process lock file, checks
// the current directory usage and only then stores the image. The lock makes the
// check-then-write sequence safe between processes sharing one data directory.
func StoreImageWithQuota(root string, data []byte, quota int64) (Image, error) {
	meta, err := ValidateImage(data)
	if err != nil {
		return Image{}, err
	}
	if quota <= 0 {
		return Image{}, fmt.Errorf("invalid asset quota")
	}
	if meta.Size > quota {
		return Image{}, ErrQuotaExceeded
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return Image{}, err
	}
	release, err := acquireAssetLock(filepath.Join(root, assetLockName), 3*time.Second, 2*time.Minute)
	if err != nil {
		return Image{}, err
	}
	defer release()
	used, err := directoryUsage(root)
	if err != nil {
		return Image{}, err
	}
	if used+meta.Size > quota {
		return Image{}, ErrQuotaExceeded
	}
	return StoreImage(root, data)
}

// directoryUsage counts regular files only, ignoring the lock file and any
// dot-prefixed temporary files that a concurrent StoreImage may be publishing.
func directoryUsage(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

// acquireAssetLock creates an exclusive lock file, retrying briefly. A lock older
// than staleAfter is treated as abandoned (crash) and removed once.
func acquireAssetLock(path string, timeout, staleAfter time.Duration) (func(), error) {
	deadline := time.Now().Add(timeout)
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, _ = file.WriteString(strconv.FormatInt(time.Now().UnixMilli(), 10))
			_ = file.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		info, statErr := os.Stat(path)
		if statErr == nil && time.Since(info.ModTime()) > staleAfter {
			if removeErr := os.Remove(path); removeErr == nil || os.IsNotExist(removeErr) {
				continue
			}
		}
		if time.Now().After(deadline) {
			return nil, ErrAssetLockBusy
		}
		time.Sleep(20 * time.Millisecond)
	}
}
