package transport

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var originalsBatchPattern = regexp.MustCompile("^[0-9a-f]{32}$")

type originalsGCState struct {
	mu     sync.Mutex
	report *originalsGCReport
}

type originalsGCReport struct {
	At             time.Time `json:"at"`
	Status         string    `json:"status"`
	Files          int       `json:"files"`
	Referenced     int       `json:"referenced"`
	Candidates     int       `json:"candidates"`
	CandidateBytes int64     `json:"candidateBytes"`
	Deleted        int       `json:"deleted"`
	DeletedBytes   int64     `json:"deletedBytes"`
	Missing        int       `json:"missing"`
	Skipped        int       `json:"skipped"`
}

func (s *server) originalsGCSnapshot() any {
	if s.originalsGC == nil {
		return nil
	}
	s.originalsGC.mu.Lock()
	defer s.originalsGC.mu.Unlock()
	if s.originalsGC.report == nil {
		return nil
	}
	return *s.originalsGC.report
}

// startOriginalsGC removes retained import originals for cancelled/committed
// batches (or unreferenced files) beyond a grace period. staged/failed batches
// are always kept. Enabled by default; MINISCADA_ORIGINALS_GC=off disables it.
func (s *server) startOriginalsGC(ctx context.Context, db *sql.DB, root string) {
	if s.originalsGC == nil {
		s.originalsGC = &originalsGCState{}
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("MINISCADA_ORIGINALS_GC")), "off") {
		slog.Info("online import-originals GC disabled")
		return
	}
	interval := envDuration("MINISCADA_ORIGINALS_GC_INTERVAL", 6*time.Hour)
	minAge := envDuration("MINISCADA_ORIGINALS_GC_MIN_AGE", 30*24*time.Hour)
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
			report, err := collectExpiredOriginals(runCtx, db, root, minAge, time.Now())
			if err != nil {
				slog.Warn("online import-originals GC failed", "error", err)
				return
			}
			report.At = time.Now().UTC()
			s.originalsGC.mu.Lock()
			s.originalsGC.report = &report
			s.originalsGC.mu.Unlock()
			if report.Deleted > 0 {
				slog.Info("online import-originals GC removed files", "deleted", report.Deleted, "bytes", report.DeletedBytes)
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

type originalRow struct {
	size       int64
	storageKey string
	status     string
	updatedMS  int64
}

func collectExpiredOriginals(ctx context.Context, db *sql.DB, root string, minAge time.Duration, now time.Time) (originalsGCReport, error) {
	report := originalsGCReport{Status: "reported"}
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		report.Status = "empty"
		return report, nil
	}
	if err != nil {
		return report, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return report, fmt.Errorf("import originals root is not a directory")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return report, err
	}
	rows, err := db.QueryContext(ctx, "SELECT f.batch_id,f.size_bytes,f.storage_key,b.status,b.updated_ms FROM import_files f JOIN import_batches b ON b.id=f.batch_id")
	if err != nil {
		return report, err
	}
	byBatch := map[string]originalRow{}
	for rows.Next() {
		var batch string
		var row originalRow
		if err = rows.Scan(&batch, &row.size, &row.storageKey, &row.status, &row.updatedMS); err != nil {
			rows.Close()
			return report, err
		}
		if _, duplicate := byBatch[batch]; duplicate {
			rows.Close()
			return report, fmt.Errorf("multiple import files for batch %s", batch)
		}
		byBatch[batch] = row
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return report, err
	}
	cutoff := now.Add(-minAge)
	seen := map[string]bool{}
	type candidate struct {
		batch string
		path  string
		size  int64
	}
	candidates := []candidate{}
	addCandidate := func(batch, path string, size int64) {
		candidates = append(candidates, candidate{batch, path, size})
		report.CandidateBytes += size
	}
	for _, entry := range entries {
		if entry.IsDir() || !originalsBatchPattern.MatchString(entry.Name()) {
			continue
		}
		entryInfo, statErr := entry.Info()
		if statErr != nil {
			return report, statErr
		}
		if !entryInfo.Mode().IsRegular() {
			continue
		}
		seen[entry.Name()] = true
		report.Files++
		path := filepath.Join(root, entry.Name())
		row, found := byBatch[entry.Name()]
		if !found || row.storageKey != "originals/"+entry.Name() || row.size != entryInfo.Size() {
			if !entryInfo.ModTime().After(cutoff) {
				addCandidate(entry.Name(), path, entryInfo.Size())
			}
			continue
		}
		report.Referenced++
		if row.status != "cancelled" && row.status != "committed" {
			continue
		}
		latest := entryInfo.ModTime()
		if row.updatedMS > 0 {
			if t := time.UnixMilli(row.updatedMS); t.After(latest) {
				latest = t
			}
		}
		if !latest.After(cutoff) {
			addCandidate(entry.Name(), path, entryInfo.Size())
		}
	}
	for batch, row := range byBatch {
		if !seen[batch] && row.storageKey == "originals/"+batch {
			report.Missing++
		}
	}
	report.Candidates = len(candidates)
	for _, item := range candidates {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		current, statErr := os.Lstat(item.path)
		if statErr != nil || !current.Mode().IsRegular() || current.Size() != item.size {
			report.Skipped++
			continue
		}
		if err = os.Remove(item.path); err != nil {
			return report, err
		}
		report.Deleted++
		report.DeletedBytes += item.size
	}
	if report.Deleted > 0 {
		report.Status = "applied"
	}
	return report, nil
}
