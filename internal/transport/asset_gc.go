package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mini-scada/internal/scada"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mini-scada/internal/assets/lifecycle"
)

// onlineAssetGC is a referenced-aware, delayed cleaner for screen assets. It is
// deliberately narrower than scadactl assets: files are removed only when no
// version references their hash, they are older than the grace period, and a
// fresh reference check immediately before deletion still reports them unused.
type assetGCState struct {
	mu     sync.Mutex
	report *assetGCReport
}

type assetGCReport struct {
	At                time.Time `json:"at"`
	Status            string    `json:"status"`
	Files             int       `json:"files"`
	Referenced        int       `json:"referenced"`
	Candidates        int       `json:"candidates"`
	CandidateBytes    int64     `json:"candidateBytes"`
	Deleted           int       `json:"deleted"`
	DeletedBytes      int64     `json:"deletedBytes"`
	MissingReferenced int       `json:"missingReferenced"`
	Skipped           int       `json:"skipped"`
}

// assetGCBeforeRecheck is a test hook invoked once per candidate immediately
// before the final per-file reference check. Production leaves it nil.
var assetGCBeforeRecheck func(hash string)

// assetGCWhileLocked is a test hook invoked once per candidate while the asset
// lifecycle lock is held and before the final per-file reference check.
// Production leaves it nil.
var assetGCWhileLocked func(hash string)

// assetGCLockWait bounds how long the collector waits for the asset lifecycle
// lock for one candidate. On timeout the candidate is skipped, never deleted
// without the lock; the next scheduled run retries. A variable so tests can
// shorten the bound without changing production semantics.
var assetGCLockWait = 30 * time.Second

func (s *server) assetGCSnapshot() any {
	if s.assetGC == nil {
		return nil
	}
	s.assetGC.mu.Lock()
	defer s.assetGC.mu.Unlock()
	if s.assetGC.report == nil {
		return nil
	}
	report := *s.assetGC.report
	return report
}

func envDuration(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed <= 0 {
		slog.Warn("invalid duration env, using default", "name", name, "default", fallback.String())
		return fallback
	}
	return parsed
}

// startAssetGC runs the cleaner in the background. It is enabled by default with
// a 24h grace period and a 6h interval; MINISCADA_ASSET_GC=off disables it.
func (s *server) startAssetGC(ctx context.Context, root string) {
	if s.assetGC == nil {
		s.assetGC = &assetGCState{}
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("MINISCADA_ASSET_GC")), "off") {
		slog.Info("online asset GC disabled")
		return
	}
	interval := envDuration("MINISCADA_ASSET_GC_INTERVAL", 6*time.Hour)
	minAge := envDuration("MINISCADA_ASSET_GC_MIN_AGE", 24*time.Hour)
	// 纳入 server 统一的后台 WaitGroup：ctx 取消后 Run 的关闭屏障会 join 本协程。
	s.backgroundWG.Add(1)
	go func() {
		defer s.backgroundWG.Done()
		first := time.NewTimer(10 * time.Minute)
		defer first.Stop()
		select {
		case <-ctx.Done():
			return
		case <-first.C:
		}
		run := func() {
			runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			report, err := collectOrphanAssets(runCtx, s.db, root, minAge, time.Now())
			if err != nil {
				slog.Warn("online asset GC failed", "error", err)
				return
			}
			report.At = time.Now().UTC()
			s.assetGC.mu.Lock()
			s.assetGC.report = &report
			s.assetGC.mu.Unlock()
			if report.Deleted > 0 {
				slog.Info("online asset GC removed orphan assets", "deleted", report.Deleted, "bytes", report.DeletedBytes)
			}
		}
		run()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

type assetOrphanFile struct {
	hash    string
	dir     string
	size    int64
	modTime time.Time
}

func validStageID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// loadStagedAssetHashes protects assets referenced by active (not yet committed
// or cancelled) staged screens. Canonical assets are stored before a screen is
// committed, so version_assets alone is insufficient: a background GC could
// otherwise delete an image that only a pending staging file references.
func loadStagedAssetHashes(ctx context.Context, db *sql.DB, dataDir string) (map[string]bool, error) {
	refs := map[string]bool{}
	rows, err := db.QueryContext(ctx, `SELECT f.batch_id,s.id FROM import_screens s JOIN import_files f ON f.id=s.file_id JOIN import_batches b ON b.id=f.batch_id WHERE b.status='staged' AND s.status='staged'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type stagedScreen struct{ batch, screen string }
	screens := make([]stagedScreen, 0)
	for rows.Next() {
		var item stagedScreen
		if err = rows.Scan(&item.batch, &item.screen); err != nil {
			return nil, err
		}
		if !validStageID(item.batch) || !validStageID(item.screen) {
			return nil, fmt.Errorf("invalid staged screen identifier")
		}
		screens = append(screens, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, item := range screens {
		path := filepath.Join(dataDir, "staging", "imports", item.batch+"-"+item.screen+".json")
		info, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("read staged scene %s: %w", item.screen, err)
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > scada.MaxSceneBytes {
			return nil, fmt.Errorf("invalid staged scene %s", item.screen)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var scene struct {
			Assets []struct {
				Hash string `json:"hash"`
			} `json:"assets"`
		}
		if err = json.Unmarshal(raw, &scene); err != nil {
			return nil, fmt.Errorf("invalid staged scene %s: %w", item.screen, err)
		}
		for _, asset := range scene.Assets {
			if len(asset.Hash) != 64 {
				return nil, fmt.Errorf("invalid staged asset hash")
			}
			refs[asset.Hash] = true
		}
	}
	return refs, nil
}

// hasActiveStagedBatch reports whether any import batch is still staging. The
// GC defers deletions in that case: a staged import writes content-addressed
// files before its database references become visible to other connections.
func hasActiveStagedBatch(ctx context.Context, db *sql.DB) (bool, error) {
	var count int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM import_batches WHERE status='staged'`).Scan(&count)
	return count > 0, err
}

// collectOrphanAssets scans the canonical content-addressed layout and deletes
// unreferenced files older than minAge. Database rows are intentionally kept;
// assetsctl already documents that rows are cleaned separately.
//
// Scanning and candidate selection happen outside any lock (slow directory and
// database reads must not block writers). The final reference re-check and the
// unlink of each candidate happen while holding the cross-process asset
// lifecycle lock, which reference writers (screen version commits, staged
// imports) also hold from "verify file" through "persist references". This is
// what makes "check then delete" safe against a concurrently committed
// reference, including reuse of an old content hash.
func collectOrphanAssets(ctx context.Context, db *sql.DB, root string, minAge time.Duration, now time.Time) (assetGCReport, error) {
	report := assetGCReport{Status: "reported"}
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		report.Status = "empty"
		return report, nil
	}
	if err != nil {
		return report, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return report, fmt.Errorf("asset root is not a directory")
	}
	assetsByHash := map[string]int64{}
	rows, err := db.QueryContext(ctx, `SELECT sha256,created_ms FROM assets`)
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var hash string
		var created int64
		if err = rows.Scan(&hash, &created); err != nil {
			rows.Close()
			return report, err
		}
		assetsByHash[hash] = created
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return report, err
	}

	loadReferenced := func() (map[string]bool, error) {
		refs, err := loadStagedAssetHashes(ctx, db, filepath.Dir(filepath.Clean(root)))
		if err != nil {
			return nil, err
		}
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT asset_hash FROM version_assets`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var hash string
			if err = rows.Scan(&hash); err != nil {
				rows.Close()
				return nil, err
			}
			refs[hash] = true
		}
		rows.Close()
		return refs, rows.Err()
	}
	referenced, err := loadReferenced()
	if err != nil {
		return report, err
	}
	files := map[string]assetOrphanFile{}
	entries, err := os.ReadDir(root)
	if err != nil {
		return report, err
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		// Dot-prefixed entries are infrastructure (.lifecycle.lock, the quota
		// .write.lock, atomic .pending-* files), not assets or anomalies.
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if !entry.IsDir() || len(entry.Name()) != 2 {
			report.Skipped++
			continue
		}
		dir := filepath.Join(root, entry.Name())
		children, err := os.ReadDir(dir)
		if err != nil {
			return report, err
		}
		for _, child := range children {
			if strings.HasPrefix(child.Name(), ".") {
				continue
			}
			if child.IsDir() || len(child.Name()) != 64 || !strings.HasPrefix(child.Name(), entry.Name()) {
				report.Skipped++
				continue
			}
			fileInfo, err := child.Info()
			if err != nil {
				return report, err
			}
			if !fileInfo.Mode().IsRegular() {
				report.Skipped++
				continue
			}
			files[child.Name()] = assetOrphanFile{hash: child.Name(), dir: dir, size: fileInfo.Size(), modTime: fileInfo.ModTime()}
		}
	}
	report.Files = len(files)
	candidates := make([]assetOrphanFile, 0)
	for hash, file := range files {
		if referenced[hash] {
			report.Referenced++
			continue
		}
		created := file.modTime
		if ms := assetsByHash[hash]; ms > 0 {
			if t := time.UnixMilli(ms); t.After(created) {
				created = t
			}
		}
		if created.After(now.Add(-minAge)) {
			continue
		}
		candidates = append(candidates, file)
	}
	for hash := range referenced {
		if _, ok := files[hash]; !ok {
			report.MissingReferenced++
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].hash < candidates[j].hash })
	report.Candidates = len(candidates)
	for _, candidate := range candidates {
		report.CandidateBytes += candidate.size
	}
	if len(candidates) == 0 {
		report.Status = "nothing-to-delete"
		return report, nil
	}
	// Do not delete while any import batch is still staging. Staging writes
	// canonical files before registering their references; a concurrent GC must
	// defer rather than race that write→register window.
	activeStaged, err := hasActiveStagedBatch(ctx, db)
	if err != nil {
		return report, err
	}
	if activeStaged {
		report.Status = "deferred"
		return report, nil
	}
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		if assetGCBeforeRecheck != nil {
			assetGCBeforeRecheck(candidate.hash)
		}
		deleted, err := removeOrphanAsset(ctx, root, candidate, loadReferenced)
		if err != nil {
			return report, err
		}
		if deleted {
			report.Deleted++
			report.DeletedBytes += candidate.size
		} else {
			report.Skipped++
		}
	}
	report.Status = "applied"
	return report, nil
}

// removeOrphanAsset deletes one candidate only while holding the cross-process
// asset lifecycle lock. Inside the lock it re-reads every reference (screen
// versions plus active staged scenes) and re-stats the file, so a writer that
// is establishing a reference cannot interleave with the final check→delete
// window. If the lock cannot be taken the file is kept: the collector never
// deletes without exclusive ownership, and the next scheduled run retries.
func removeOrphanAsset(ctx context.Context, root string, candidate assetOrphanFile, loadReferenced func() (map[string]bool, error)) (bool, error) {
	lockCtx, cancel := context.WithTimeout(ctx, assetGCLockWait)
	lock, err := lifecycle.Acquire(lockCtx, root)
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			// Another writer, a manual assetsctl run or a second collector owns
			// the lock. Skipping is fail-closed; retry on the next run.
			return false, nil
		}
		return false, err
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			slog.Warn("asset lifecycle lock release failed", "error", releaseErr)
		}
	}()
	if assetGCWhileLocked != nil {
		assetGCWhileLocked(candidate.hash)
	}
	fresh, err := loadReferenced()
	if err != nil {
		return false, err
	}
	if fresh[candidate.hash] {
		return false, nil
	}
	path := filepath.Join(candidate.dir, candidate.hash)
	fileInfo, err := os.Lstat(path)
	if err != nil || !fileInfo.Mode().IsRegular() || fileInfo.Size() != candidate.size {
		return false, nil
	}
	if err = os.Remove(path); err != nil {
		return false, nil
	}
	return true, nil
}
