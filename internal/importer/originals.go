package importer

import (
	"errors"
	"io/fs"
	"mini-scada/internal/storage/staging"
	"os"
	"path/filepath"
	"strconv"
)

const (
	defaultOriginalsQuotaBytes int64 = 2 << 30 // 2 GiB
	defaultOriginalsMaxFiles         = 5000
	maxOriginalsScanEntries          = 20000
)

// originalsQuota resolves the retained-import-originals quota. Deployment can
// tune it with MINISCADA_ORIGINALS_QUOTA_MB (1..102400); tests may use the
// byte-level variable. A zero/negative/invalid value falls back to the default.
func originalsQuota() (int64, int) {
	if raw := os.Getenv("MINISCADA_ORIGINALS_QUOTA_BYTES"); raw != "" {
		if value, err := strconv.ParseInt(raw, 10, 64); err == nil && value > 0 && value <= 1<<40 {
			return value, originalsMaxFiles()
		}
	}
	if raw := os.Getenv("MINISCADA_ORIGINALS_QUOTA_MB"); raw != "" {
		if value, err := strconv.ParseInt(raw, 10, 64); err == nil && value > 0 && value <= 102400 {
			return value << 20, originalsMaxFiles()
		}
	}
	return defaultOriginalsQuotaBytes, originalsMaxFiles()
}

func originalsMaxFiles() int {
	if raw := os.Getenv("MINISCADA_ORIGINALS_MAX_FILES"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 && value <= 1000000 {
			return value
		}
	}
	return defaultOriginalsMaxFiles
}

type originalsUsage struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// scanOriginalUsage walks only the flat per-batch originals directory. Entries
// are regular files named by the staged batch ID; unknown entries are ignored.
func scanOriginalUsage(root string) (originalsUsage, error) {
	var usage originalsUsage
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return usage, nil
		}
		return usage, err
	}
	for i, entry := range entries {
		if i >= maxOriginalsScanEntries {
			return usage, errors.New("too many original entries to scan")
		}
		if entry.IsDir() || !staging.ValidID(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return usage, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		usage.Files++
		usage.Bytes += info.Size()
	}
	return usage, nil
}

func originalsPath(root, batch string) string {
	return filepath.Join(root, batch)
}
