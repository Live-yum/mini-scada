package transport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/backup"
)

const backupTaskTimeout = 10 * time.Minute

var (
	errBackupTaskBusy    = errors.New("backup or restore already active")
	errRestoreDataDir    = errors.New("live data directory unavailable")
	errRestoreInsideData = errors.New("restore destination is in the live data directory")
	errRestoreParent     = errors.New("restore parent must be an existing directory")
)

type backupTask struct {
	ID          string           `json:"id"`
	Status      string           `json:"status"`
	Kind        string           `json:"kind"`
	CreatedMS   int64            `json:"createdMs"`
	StartedMS   int64            `json:"startedMs,omitempty"`
	FinishedMS  int64            `json:"finishedMs,omitempty"`
	SizeBytes   int64            `json:"sizeBytes,omitempty"`
	Error       string           `json:"error,omitempty"`
	HasIoTDB    bool             `json:"hasIoTDBSnapshot"`
	Manifest    *backup.Manifest `json:"manifest,omitempty"`
	SourceID    string           `json:"sourceId,omitempty"`
	Destination string           `json:"destination,omitempty"`
	path        string
}

func (s *server) registerBackups(r *gin.RouterGroup) {
	r.POST("/backups", s.createBackup)
	r.GET("/backups", s.listBackups)
	r.GET("/backups/:id", s.backupStatus)
	r.GET("/backups/:id/download", s.downloadBackup)
	r.POST("/backups/:id/restore", s.restoreBackup)
}

// admitBackupTask reserves the one process-local slot across backups and
// restores. Only queued/running tasks count; terminal status frees the slot.
func (s *server) admitBackupTask(task *backupTask, prepare func() error) error {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	for _, item := range s.backups {
		if item.Status == "queued" || item.Status == "running" {
			return errBackupTaskBusy
		}
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return err
		}
	}
	if s.backups == nil {
		s.backups = make(map[string]*backupTask)
	}
	s.backups[task.ID] = task
	if len(s.backups) > 20 {
		for id, item := range s.backups {
			if id != task.ID && item.Status != "queued" && item.Status != "running" {
				delete(s.backups, id)
				break
			}
		}
	}
	return nil
}

func failBackupTaskBusy(c *gin.Context) {
	failFields(c, http.StatusConflict, "CONFLICT", "已有备份或恢复任务正在处理，请完成后再试", [2]string{"task", "busy"})
}

// createBackup starts an online SQLite+assets archive task. SQLite is copied
// with VACUUM INTO in the same way as the offline CLI; assets are immutable
// content-addressed files, so this is a consistent point-in-time snapshot of
// the configuration and current asset tree. IoTDB history is not included; the
// task reports that explicitly.
func (s *server) createBackup(c *gin.Context) {
	if s.dataDir == "" {
		fail(c, 500, "INTERNAL_ERROR", "数据目录不可用")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var req struct {
		Kind string `json:"kind"`
	}
	// A malformed body must be rejected, not silently treated as the default
	// "full" request: a client that sends garbage should not believe it asked
	// for a specific backup kind. An absent body still means full.
	raw, e := io.ReadAll(c.Request.Body)
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "请求体无效")
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if e = decodeStrict(raw, &req); e != nil {
			failFields(c, 400, "VALIDATION_ERROR", "请求体无效", [2]string{"body", "invalid_json"})
			return
		}
	}
	if req.Kind != "" && req.Kind != "full" {
		fail(c, 400, "VALIDATION_ERROR", "备份类型必须是 full")
		return
	}
	dir := filepath.Join(s.dataDir, "backups")
	id := random(16)
	path := filepath.Join(dir, "backup-"+id+".zip")
	task := &backupTask{ID: id, Status: "queued", Kind: "full", CreatedMS: now(), path: path}
	if e = s.admitBackupTask(task, func() error { return os.MkdirAll(dir, 0700) }); e != nil {
		if errors.Is(e, errBackupTaskBusy) {
			failBackupTaskBusy(c)
		} else {
			fail(c, 500, "INTERNAL_ERROR", "备份目录不可用")
		}
		return
	}
	assets := filepath.Join(s.dataDir, "assets")
	if info, e := os.Lstat(assets); e != nil || !info.IsDir() {
		assets = ""
	}
	originals := filepath.Join(s.dataDir, "import-originals")
	if info, e := os.Lstat(originals); e != nil || !info.IsDir() {
		originals = ""
	}
	go s.runBackupTask(task, filepath.Join(s.dataDir, "config.db"), assets, originals)
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"id": id, "status": "queued", "kind": "full"}, "requestId": c.GetString("requestId")})
}

func (s *server) runBackupTask(task *backupTask, db, assets, originals string) {
	started := now()
	s.backupMu.Lock()
	task.Status = "running"
	task.StartedMS = started
	s.backupMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), backupTaskTimeout)
	defer cancel()
	manifest, err := func() (backup.Manifest, error) {
		if s.snapshotDB != nil {
			temp, err := os.MkdirTemp("", "mini-scada-online-backup-")
			if err != nil {
				return backup.Manifest{}, err
			}
			// Remove staging before marking the task terminal, so the next
			// accepted operation cannot overlap this task's disk cleanup.
			defer os.RemoveAll(temp)
			db = filepath.Join(temp, "config.db")
			if err := s.snapshotDB(ctx, s.db, db); err != nil {
				return backup.Manifest{}, err
			}
		}
		if err := backup.Create(ctx, backup.Options{Database: db, Assets: assets, Originals: originals, Output: task.path, ConfirmStopped: true}); err != nil {
			return backup.Manifest{}, err
		}
		return backup.Verify(ctx, task.path)
	}()
	finished := now()
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	task.FinishedMS = finished
	if err != nil {
		task.Status = "failed"
		task.Error = err.Error()
		_ = os.Remove(task.path)
		return
	}
	task.Status = "completed"
	task.Manifest = &manifest
	if info, statErr := os.Stat(task.path); statErr == nil {
		task.SizeBytes = info.Size()
	}
	task.HasIoTDB = manifest.HasIoTDBSnapshot
}

func (s *server) listBackups(c *gin.Context) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	items := make([]*backupTask, 0, len(s.backups))
	for _, task := range s.backups {
		copyTask := *task
		items = append(items, &copyTask)
	}
	ok(c, gin.H{"items": items, "total": len(items)})
}

func (s *server) backupTaskByID(c *gin.Context) (*backupTask, bool) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	task, found := s.backups[c.Param("id")]
	if !found {
		return nil, false
	}
	copyTask := *task
	return &copyTask, true
}

func (s *server) backupStatus(c *gin.Context) {
	task, found := s.backupTaskByID(c)
	if !found {
		fail(c, 404, "NOT_FOUND", "备份任务不存在")
		return
	}
	ok(c, task)
}

func (s *server) downloadBackup(c *gin.Context) {
	task, found := s.backupTaskByID(c)
	if !found {
		fail(c, 404, "NOT_FOUND", "备份任务不存在")
		return
	}
	if task.Kind != "full" || task.Status != "completed" {
		fail(c, 409, "CONFLICT", "备份任务尚未完成")
		return
	}
	info, e := os.Lstat(task.path)
	if e != nil || !info.Mode().IsRegular() {
		fail(c, 404, "NOT_FOUND", "备份文件不存在")
		return
	}
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", "attachment; filename=\""+strings.TrimPrefix(filepath.Base(task.path), "backup-")+"\"")
	c.File(task.path)
}

func (s *server) restoreBackup(c *gin.Context) {
	if s.dataDir == "" {
		fail(c, 500, "INTERNAL_ERROR", "数据目录不可用")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var req struct {
		Destination    string `json:"destination"`
		ConfirmStopped bool   `json:"confirmStopped"`
	}
	if e := c.ShouldBindJSON(&req); e != nil || !req.ConfirmStopped || strings.TrimSpace(req.Destination) == "" {
		fail(c, 400, "VALIDATION_ERROR", "恢复目标目录必填，且必须确认应用与 IoTDB 已停止")
		return
	}
	task, found := s.backupTaskByID(c)
	if !found || task.Kind != "full" || task.Status != "completed" || task.path == "" {
		fail(c, 409, "CONFLICT", "备份任务不存在或尚未完成")
		return
	}
	dst, e := filepath.Abs(req.Destination)
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "恢复目标目录无效")
		return
	}
	dst = filepath.Clean(dst)
	resolvedDst, e := resolveRestoreDestination(s.dataDir, dst)
	switch {
	case errors.Is(e, errRestoreDataDir):
		fail(c, 500, "INTERNAL_ERROR", "数据目录不可用")
		return
	case errors.Is(e, errRestoreInsideData):
		fail(c, 400, "VALIDATION_ERROR", "恢复目标不能位于当前数据目录内")
		return
	case e != nil:
		fail(c, 400, "VALIDATION_ERROR", "恢复目标的父目录必须存在且可访问")
		return
	}
	if _, e = os.Lstat(resolvedDst); !errors.Is(e, os.ErrNotExist) {
		fail(c, 409, "CONFLICT", "恢复目标已存在")
		return
	}
	id := random(16)
	restore := &backupTask{ID: id, Kind: "restore", Status: "queued", CreatedMS: now(), SourceID: task.ID, Destination: dst}
	if e = s.admitBackupTask(restore, nil); e != nil {
		failBackupTaskBusy(c)
		return
	}
	go s.runRestoreTask(restore, task.path, dst, resolvedDst)
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"id": id, "status": "queued", "kind": "restore"}, "requestId": c.GetString("requestId")})
}

func (s *server) runRestoreTask(task *backupTask, archive, destination, acceptedDestination string) {
	s.backupMu.Lock()
	task.Status = "running"
	task.StartedMS = now()
	s.backupMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), backupTaskTimeout)
	defer cancel()
	var manifest backup.Manifest
	resolved, err := resolveRestoreDestination(s.dataDir, destination)
	if err == nil {
		if resolved != acceptedDestination {
			err = errors.New("restore destination parent changed after acceptance")
		} else {
			// Use the checked real path, not the original spelling. This still
			// assumes trusted parent directories while the later restore runs.
			manifest, err = backup.Restore(ctx, archive, resolved, true)
		}
	}
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	task.FinishedMS = now()
	if err != nil {
		task.Status = "failed"
		task.Error = err.Error()
		return
	}
	task.Status = "completed"
	task.Manifest = &manifest
}

// resolveRestoreDestination checks both the caller's spelling (keep the
// existing live-tree policy) and the directory identities that already exist.
// Do not resolve the leaf: the existing destination must never be overwritten.
func resolveRestoreDestination(dataDir, destination string) (string, error) {
	if dataDir == "" {
		return "", errRestoreDataDir
	}
	dataAbs, err := filepath.Abs(dataDir)
	if err != nil {
		return "", errRestoreDataDir
	}
	if pathWithinDataDir(dataAbs, destination) {
		return "", errRestoreInsideData
	}
	realData, err := filepath.EvalSymlinks(dataAbs)
	if err != nil {
		return "", errRestoreDataDir
	}
	dataInfo, err := os.Stat(realData)
	if err != nil || !dataInfo.IsDir() {
		return "", errRestoreDataDir
	}
	realParent, err := filepath.EvalSymlinks(filepath.Dir(destination))
	if err != nil {
		return "", errRestoreParent
	}
	parentInfo, err := os.Stat(realParent)
	if err != nil || !parentInfo.IsDir() {
		return "", errRestoreParent
	}
	dest := filepath.Join(realParent, filepath.Base(destination))
	if pathWithinDataDir(realData, dest) || os.SameFile(dataInfo, parentInfo) {
		return "", errRestoreInsideData
	}
	return dest, nil
}

// pathWithin reports whether target equals base or is a descendant of base.
// Both paths must already be absolute; they are cleaned so "a/../b" cannot
// dodge an element-wise prefix check.
func pathWithin(base, target string) bool {
	base = filepath.Clean(base)
	target = filepath.Clean(target)
	if target == base {
		return true
	}
	prefix := base
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return len(target) > len(prefix) && strings.HasPrefix(target, prefix)
}

// pathWithinFold is pathWithin with case-insensitive comparison. Windows
// resolves paths case-insensitively, so a case-only variant has to be treated
// as the same location.
func pathWithinFold(base, target string) bool {
	base = filepath.Clean(base)
	target = filepath.Clean(target)
	if strings.EqualFold(target, base) {
		return true
	}
	prefix := base
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return len(target) > len(prefix) && strings.EqualFold(target[:len(prefix)], prefix)
}

// pathWithinDataDir protects the live data directory from restores. Exact
// comparison is used everywhere and case-insensitive comparison is added where
// the default filesystem ignores case (Windows, and macOS APFS by default).
func pathWithinDataDir(base, target string) bool {
	caseInsensitive := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	return pathWithin(base, target) || (caseInsensitive && pathWithinFold(base, target))
}
